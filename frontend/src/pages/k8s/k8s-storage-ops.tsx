import { useEffect, useState } from "react";
import { EmptyState, LoadingState } from "@/components/ui/states";
import { CheckCircle2, Circle, Loader2, XCircle } from "lucide-react";

import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { invalidateAsyncCache, useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { ChangeReview, type ApplyResult, type Plan } from "./k8s-change";
import { useK8sLive, useSession } from "./k8s-data";
import { age, meta, sortObjects, type K8sCluster, type K8sObject } from "./k8s-format";
import { ObjectsReview } from "./k8s-network";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/k8s-storage-ops";
import { translate } from "@/i18n";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type MigrationCheck = { sourceBytes: number; measured: boolean; copySeconds: number; downtimeSeconds: number; network: boolean; targetClass: string; nodes: string[]; findings: Array<{ code: string; zh: string; en: string }>; blocked: boolean };

export type Task = { id: string; kind: string; title: string; state: string; step: number; steps: string[]; log: string[]; error?: string; createdAt: string; updatedAt: string };

/** Grow a claim in place (when its storage class allows it). */
export function ExpandDialog({ cluster, claim, onClose }: { cluster: K8sCluster; claim: K8sObject; onClose: () => void }) {
  const current = claim.status?.capacity?.storage || claim.spec?.resources?.requests?.storage || "";
  const [size, setSize] = useState(current);
  const [review, setReview] = useState(false);
  const target = { namespace: meta(claim).namespace || "", name: meta(claim).name || "" };
  // Only classes that allow volume expansion can grow a claim (local-path
  // cannot): say so up front instead of after the preview fails.
  const className = claim.spec?.storageClassName || "";
  const storageClass = useV8Query(`k8s-storageclass:${cluster.id}:${className}`, async (signal) => ((await v8Api.getK8sResource(cluster.id, "storageclasses", className, { signal })).detail as { object?: K8sObject }).object || null, [cluster.id, className], { enabled: className !== "" });
  const expandable = storageClass.data ? storageClass.data.allowVolumeExpansion === true : null;
  if (review) return (
    <ChangeReview title={translate("k8sStorageOps.expand", { name: target.name, from: current, to: size })}
      description={translate("k8sStorageOps.volumesCanGrowBut")}
      preview={async (): Promise<Plan> => {
        const response = await v8Api.expandK8sClaim(cluster.id, { ...target, size, preview: true });
        if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
        return response.plan as Plan;
      }}
      apply={async (options): Promise<ApplyResult[]> => {
        const response = await v8Api.expandK8sClaim(cluster.id, { ...target, size, ...options });
        if (!response.success) throw new Error(response.message || "apply failed");
        return (response.results || []) as ApplyResult[];
      }}
      onClose={onClose} />
  );
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader><DialogTitle>{translate("k8sStorageOps.expandVolume")}</DialogTitle><DialogDescription>{translate("k8sStorageOps.currentSize", { size: current })}</DialogDescription></DialogHeader>
        <DialogBody>
          {expandable === false ? (
            <p className="rounded-md bg-warning/10 px-3 py-2 text-sm">{translate("k8sStorageOps.storageClassCannotExpand", { name: className })}</p>
          ) : (
            <label className="block space-y-1 text-sm"><span className="font-medium">{translate("k8sStorageOps.newSize")}</span><Input className={`w-auto ${field}`} value={size} onChange={(event) => setSize(event.target.value.trim())} placeholder="20Gi" /></label>
          )}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("k8sStorageOps.cancel")}</Button>
          <Button disabled={!size || size === current || expandable === false} onClick={() => setReview(true)}>{translate("k8sStorageOps.preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Move a workload's volume to other (or bigger) storage as a resumable task. */
export function MigrateDialog({ cluster, workload, onClose }: { cluster: K8sCluster; workload: K8sObject; onClose: () => void }) {
  const { t } = useI18n();
  const statefulSet = workload.kind === "StatefulSet";
  const volumes: string[] = statefulSet
    ? (workload.spec?.volumeClaimTemplates || []).map((item: K8sObject) => item.metadata?.name)
    : (workload.spec?.template?.spec?.volumes || []).filter((item: K8sObject) => item.persistentVolumeClaim).map((item: K8sObject) => item.name);
  const storage = useV8Query(`k8s-storage:${cluster.id}`, async (signal) => (await v8Api.getK8sStorage(cluster.id, { signal })).storage as { classes: Array<{ name: string; default: boolean; provisioner: string }>; claims: Array<{ namespace: string; name: string; requested: string; capacity?: string; usedBytes?: number }> }, [cluster.id], { timeoutMs: 90_000 });
  const [volume, setVolume] = useState(volumes[0] || "");
  const [targetClass, setTargetClass] = useState("");
  const [size, setSize] = useState("10Gi");
  const [copyData, setCopyData] = useState(true);
  const [checksum, setChecksum] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [task, setTask] = useState<Task | null>(null);
  const [targetNode, setTargetNode] = useState("");
  const [startAt, setStartAt] = useState("");
  const payload = { kind: workload.kind, namespace: meta(workload).namespace || "", workload: meta(workload).name || "", volume, targetClass, targetSize: size, copyData, checksum, targetNode, startAt: startAt ? new Date(startAt).toISOString() : "" };
  const [check, setCheck] = useState<MigrationCheck | null>(null);
  const checkKey = JSON.stringify(payload);
  useEffect(() => {
    if (!volume || !size) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      v8Api.checkK8sMigration(cluster.id, payload, { signal: controller.signal })
        .then((response) => setCheck(response.success ? response.check as MigrationCheck : null))
        .catch(() => undefined);
    }, 400);
    return () => { window.clearTimeout(timer); controller.abort(); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cluster.id, checkKey]);
  const minutes = check ? Math.max(1, Math.round(check.downtimeSeconds / 60)) : 0;
  // Databases: offer an application-level export before moving the files.
  const session = useSession();
  const admin = session.data?.user?.role === "admin";
  const database = (workload.spec?.template?.spec?.containers || []).some((container: K8sObject) => /mysql|mariadb|postgres|mongo|redis/i.test(String(container.image || "")));
  const [exported, setExported] = useState("");
  const exportFirst = async () => {
    setBusy(true);
    setError("");
    try {
      const response = await v8Api.startK8sBackup(cluster.id, { namespace: meta(workload).namespace || "", target: "local", quiesce: false });
      if (!response.success) throw new Error(response.message || "failed");
      setExported(translate("k8sStorageOps.theBackupStartedDatabases"));
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const start = async () => {
    setBusy(true);
    setError("");
    try {
      const response = await v8Api.migrateK8sStorage(cluster.id, payload);
      if (!response.success || !response.task) throw new Error(response.message || "failed");
      setTask(response.task as Task);
      invalidateAsyncCache(`k8s-tasks:${cluster.id}`);
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-2xl [&>*]:min-w-0">
        <DialogHeader>
          <DialogTitle>{translate("k8sStorageOps.moveToOtherStorage")}</DialogTitle>
          <DialogDescription>{translate("k8sStorageOps.theWorkloadIsPaused")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          {task ? <TaskView cluster={cluster} taskId={task.id} /> : (
            <>
              {volumes.length === 0 ? <p className="text-muted-foreground">{translate("k8sStorageOps.thisWorkloadMountsNo")}</p> : (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                  <label className="block space-y-1"><span className="font-medium">{statefulSet ? translate("k8sStorageOps.claimTemplate") : translate("k8sStorageOps.volume")}</span>
                    <Select className={`w-auto ${field}`} value={volume} onChange={(event) => setVolume(event.target.value)}>{volumes.map((name) => <option key={name}>{name}</option>)}</Select></label>
                  <label className="block space-y-1"><span className="font-medium">{translate("k8sStorageOps.targetClass")}</span>
                    <Select className={`w-auto ${field}`} value={targetClass} onChange={(event) => setTargetClass(event.target.value)}>
                      <option value="">{translate("k8sStorageOps.default")}</option>
                      {(storage.data?.classes || []).map((item) => <option key={item.name} value={item.name}>{item.name} · {item.provisioner}</option>)}
                    </Select></label>
                  <label className="block space-y-1"><span className="font-medium">{translate("k8sStorageOps.newSize")}</span><Input className={`w-auto ${field}`} value={size} onChange={(event) => setSize(event.target.value.trim())} /></label>
                  <label className="block space-y-1"><span className="font-medium">{translate("k8sStorageOps.targetNode")}</span>
                    <Select className={`w-auto ${field}`} value={targetNode} onChange={(event) => setTargetNode(event.target.value)}>
                      <option value="">{translate("k8sStorageOps.any")}</option>
                      {(check?.nodes || []).map((node) => <option key={node} value={node}>{node}</option>)}
                    </Select></label>
                  <label className="block space-y-1 sm:col-span-2"><span className="font-medium">{translate("k8sStorageOps.startAtEmptyNow")}</span>
                    <Input type="datetime-local" className={`w-auto ${field}`} value={startAt} onChange={(event) => setStartAt(event.target.value)} /></label>
                </div>
              )}
              <div className="space-y-1.5">
                <label className="flex items-center gap-2"><Checkbox checked={copyData} onChange={(event) => setCopyData(event.target.checked)} />{translate("k8sStorageOps.copyTheExistingData")}</label>
                {copyData && <label className="flex items-center gap-2"><Checkbox checked={checksum} onChange={(event) => setChecksum(event.target.checked)} />{translate("k8sStorageOps.compareFileChecksumsSlower")}</label>}
              </div>
              <div className="space-y-1 rounded-md bg-muted px-3 py-2 text-xs">
                {check && check.sourceBytes > 0
                  ? translate("k8sStorageOps.aboutOfDataExpect", { size: `${Math.round(check.sourceBytes / 1024 / 1024)} MB`, m: minutes, how: check.network ? translate("k8sStorageOps.copiedOverTheNetwork") : "" })
                  : translate("k8sStorageOps.dataSizeUnknownDowntime")}
                {check?.findings.map((finding, index) => (
                  <p key={index} className={finding.code.startsWith("BLOCK_") ? "text-destructive" : "text-amber-700 dark:text-amber-400"}>{localize(finding.zh, finding.en)}</p>
                ))}
                {statefulSet ? translate("k8sStorageOps.eachReplicaIsCopied") : ""}
              </div>
              {database && (
                <div className="flex flex-wrap items-center gap-2 rounded-md border border-dashed px-3 py-2 text-xs">
                  <span className="min-w-0 flex-1">{exported || translate("k8sStorageOps.thisIsADatabase")}</span>
                  {admin && !exported && <Button size="sm" variant="outline" disabled={busy} onClick={exportFirst}>{translate("k8sStorageOps.backUpFirst")}</Button>}
                </div>
              )}
              {error && <p className="rounded-md bg-destructive/10 px-3 py-2 text-destructive">{error}</p>}
            </>
          )}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>{task ? translate("k8sStorageOps.keepRunningInBackground") : translate("k8sStorageOps.cancel")}</Button>
          {!task && <Button disabled={!volume || !size || busy || Boolean(check?.blocked)} onClick={start}>{busy ? translate("k8sStorageOps.starting") : startAt ? translate("k8sStorageOps.schedule") : translate("k8sStorageOps.start")}</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

const stateBadge = (state: string) => state === "succeeded" ? { variant: "success" as const, zh: "完成", en: "Done" }
  : state === "running" ? { variant: "warning" as const, zh: "进行中", en: "Running" }
  : state === "rolledBack" || state === "cancelled" ? { variant: "secondary" as const, zh: "已回退", en: "Rolled back" }
  : { variant: "danger" as const, zh: "失败", en: "Failed" };

/** One task's steps and log, refreshed while it runs. */
export function TaskView({ cluster, taskId }: { cluster: K8sCluster; taskId: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const tasks = useV8Query(`k8s-tasks:${cluster.id}`, async (signal) => ((await v8Api.listK8sTasks(cluster.id, { signal })).tasks || []) as Task[], [cluster.id], { staleWhileRevalidate: true, cacheTtlMs: 0 });
  const task = tasks.data?.find((item) => item.id === taskId);
  const running = !task || task.state === "running";
  const { reload } = tasks;
  useEffect(() => {
    if (!running) return;
    const timer = window.setInterval(reload, 3000);
    return () => window.clearInterval(timer);
  }, [running, reload]);
  if (!task) return <LoadingState className="py-6" />;
  const act = async (action: "cancel" | "resume") => {
    try {
      await v8Api.runK8sTaskAction(cluster.id, task.id, action);
      tasks.reload();
    } catch (reason) {
      toast(translate("k8sStorageOps.failed"), errorMessage(reason, t));
    }
  };
  const badge = stateBadge(task.state);
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant={badge.variant}>{localize(badge.zh, badge.en)}</Badge>
        <span className="font-medium">{task.title}</span>
        {task.state === "running" && <Button size="sm" variant="outline" className="ml-auto" onClick={() => act("cancel")}>{translate("k8sStorageOps.cancelRollsBackWhile")}</Button>}
        {task.state === "failed" && <Button size="sm" className="ml-auto" onClick={() => act("resume")}>{translate("k8sStorageOps.resume")}</Button>}
      </div>
      <ol className="space-y-1 text-sm">
        {task.steps.map((step, index) => {
          const done = index < task.step || task.state === "succeeded";
          const current = index === task.step && task.state === "running";
          const failed = index === task.step && task.state === "failed";
          return (
            <li key={index} className={cn("flex items-center gap-2", !done && !current && !failed && "text-muted-foreground")}>
              {done ? <CheckCircle2 className="h-4 w-4 text-success" /> : current ? <Loader2 className="h-4 w-4 animate-spin text-primary" /> : failed ? <XCircle className="h-4 w-4 text-destructive" /> : <Circle className="h-4 w-4" />}
              {step}
            </li>
          );
        })}
      </ol>
      {task.error && <p className="rounded-md bg-destructive/10 px-3 py-2 text-xs text-destructive">{task.error}</p>}
      <pre className="max-h-48 overflow-auto rounded-md bg-muted/60 p-2 font-mono text-micro leading-5">{task.log.join("\n")}</pre>
    </div>
  );
}

/** A cluster's long tasks, or only those of some kinds (the storage tab
 * lists storage migrations, not K3s upgrades). */
export function TaskList({ cluster, kinds }: { cluster: K8sCluster; kinds?: string[] }) {
  const all = useV8Query(`k8s-tasks:${cluster.id}`, async (signal) => ((await v8Api.listK8sTasks(cluster.id, { signal })).tasks || []) as Task[], [cluster.id], { staleWhileRevalidate: true });
  const tasks = { data: all.data?.filter((task) => !kinds || kinds.includes(task.kind)) };
  const [open, setOpen] = useState<string | null>(null);
  if (!tasks.data?.length) return <EmptyState title={translate("k8sStorageOps.noLongTasksYet")} className="py-6" />;
  return (
    <ul className="space-y-2">
      {tasks.data.map((task) => {
        const badge = stateBadge(task.state);
        return (
          <li key={task.id} className="rounded-lg border p-3 text-sm">
            <PlainButton type="button" className="flex w-full flex-wrap items-center gap-2 text-left" onClick={() => setOpen(open === task.id ? null : task.id)}>
              <Badge variant={badge.variant}>{localize(badge.zh, badge.en)}</Badge>
              <span className="font-medium">{task.title}</span>
              <span className="ml-auto text-xs text-muted-foreground">{Math.min(task.step + 1, task.steps.length)}/{task.steps.length} · {age(task.updatedAt)}</span>
            </PlainButton>
            {open === task.id && <div className="mt-3"><TaskView cluster={cluster} taskId={task.id} /></div>}
          </li>
        );
      })}
    </ul>
  );
}

/** A new volume claim: name, namespace, size, storage class and access mode. */
export function NewClaimDialog({ cluster, namespace: initialNamespace, onClose }: { cluster: K8sCluster; namespace: string; onClose: () => void }) {
  const namespaces = useK8sLive(cluster.id, "namespaces", "");
  const classes = useK8sLive(cluster.id, "storageclasses", "");
  const defaultClass = classes.items.find((item) => meta(item).annotations?.["storageclass.kubernetes.io/is-default-class"] === "true");
  const [name, setName] = useState("");
  const [namespace, setNamespace] = useState(initialNamespace || "default");
  const [size, setSize] = useState("1Gi");
  const [storageClass, setStorageClass] = useState("");
  const [mode, setMode] = useState("ReadWriteOnce");
  const [review, setReview] = useState(false);
  const valid = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(name) && /^\d+(\.\d+)?(Ki|Mi|Gi|Ti)$/.test(size);
  const chosen = classes.items.find((item) => meta(item).name === (storageClass || meta(defaultClass || {}).name));
  // local-path and other node-local drivers mount on one node only.
  const singleNode = /local-path|hostpath|local/i.test(String(chosen?.provisioner || ""));
  const object: K8sObject = {
    apiVersion: "v1", kind: "PersistentVolumeClaim",
    metadata: { name, namespace } as K8sObject,
    spec: { accessModes: [mode], resources: { requests: { storage: size } }, ...(storageClass ? { storageClassName: storageClass } : {}) },
  };
  if (review) return <ObjectsReview cluster={cluster} objects={[object]} title={translate("k8sStorageOps.createVolumeClaim", { name })} onClose={() => setReview(false)} onApplied={() => window.setTimeout(onClose, 1200)} />;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{translate("k8sStorageOps.newVolumeClaim")}</DialogTitle>
          <DialogDescription>{translate("k8sStorageOps.mountItFromA")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <label className="block space-y-1"><span className="font-medium">{translate("k8sStorageOps.name")}</span><Input className={`w-auto ${field}`} value={name} onChange={(event) => setName(event.target.value.trim().toLowerCase())} placeholder="data" /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sStorageOps.namespace")}</span>
            <Select className={`w-auto ${field}`} value={namespace} onChange={(event) => setNamespace(event.target.value)}>
              {sortObjects(namespaces.items).map((item) => <option key={meta(item).name} value={meta(item).name}>{meta(item).name}</option>)}
              {!namespaces.items.some((item) => meta(item).name === namespace) && <option value={namespace}>{namespace}</option>}
            </Select>
          </label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sStorageOps.size")}</span><Input className={`w-auto ${field}`} value={size} onChange={(event) => setSize(event.target.value.trim())} placeholder="10Gi" /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sStorageOps.storageClass")}</span>
            <Select className={`w-auto ${field}`} value={storageClass} onChange={(event) => setStorageClass(event.target.value)}>
              <option value="">{defaultClass ? translate("k8sStorageOps.default2", { name: meta(defaultClass).name || "" }) : translate("k8sStorageOps.clusterDefault")}</option>
              {sortObjects(classes.items).map((item) => <option key={meta(item).name} value={meta(item).name}>{meta(item).name}</option>)}
            </Select>
          </label>
          <label className="block space-y-1 sm:col-span-2"><span className="font-medium">{translate("k8sStorageOps.accessMode")}</span>
            <Select className={`w-auto ${field}`} value={mode} onChange={(event) => setMode(event.target.value)}>
              <option value="ReadWriteOnce">{translate("k8sStorageOps.oneNodeReadWrite")}</option>
              <option value="ReadWriteMany">{translate("k8sStorageOps.manyNodesReadWrite")}</option>
              <option value="ReadOnlyMany">{translate("k8sStorageOps.manyNodesReadOnly")}</option>
            </Select>
          </label>
          {singleNode && mode !== "ReadWriteOnce" && <p className="rounded-md bg-warning/10 px-3 py-2 text-xs sm:col-span-2">{translate("k8sStorageOps.theChosenStorageClass")}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("k8sStorageOps.cancel")}</Button>
          <Button disabled={!valid} onClick={() => setReview(true)}>{translate("k8sStorageOps.preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Shared storage on an NFS export: the NFS subdir provisioner (one folder
 * per claim on the export) and a storage class for it. Claims then mount on
 * any node, unlike local-path. */
export function NfsStorageDialog({ cluster, onClose }: { cluster: K8sCluster; onClose: () => void }) {
  const [server, setServer] = useState("");
  const [path, setPath] = useState("/srv/nfs");
  const [name, setName] = useState("nfs");
  const [makeDefault, setMakeDefault] = useState(false);
  const [review, setReview] = useState(false);
  const valid = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(name) && /^[A-Za-z0-9.-]+$/.test(server) && path.startsWith("/");
  const namespace = "sp-nfs";
  const app = `nfs-${name}`.slice(0, 50);
  const provisioner = `server-panel.io/nfs-${name}`;
  const labels = { app, "app.kubernetes.io/managed-by": "server-panel" };
  const objects: K8sObject[] = [
    { apiVersion: "v1", kind: "Namespace", metadata: { name: namespace, labels: { "app.kubernetes.io/managed-by": "server-panel" } } },
    { apiVersion: "v1", kind: "ServiceAccount", metadata: { name: app, namespace } },
    { apiVersion: "rbac.authorization.k8s.io/v1", kind: "ClusterRole", metadata: { name: `${app}-runner` }, rules: [
      { apiGroups: [""], resources: ["nodes"], verbs: ["get", "list", "watch"] },
      { apiGroups: [""], resources: ["persistentvolumes"], verbs: ["get", "list", "watch", "create", "delete"] },
      { apiGroups: [""], resources: ["persistentvolumeclaims"], verbs: ["get", "list", "watch", "update"] },
      { apiGroups: ["storage.k8s.io"], resources: ["storageclasses"], verbs: ["get", "list", "watch"] },
      { apiGroups: [""], resources: ["events"], verbs: ["create", "update", "patch"] },
    ] },
    { apiVersion: "rbac.authorization.k8s.io/v1", kind: "ClusterRoleBinding", metadata: { name: `${app}-runner` }, subjects: [{ kind: "ServiceAccount", name: app, namespace }], roleRef: { kind: "ClusterRole", name: `${app}-runner`, apiGroup: "rbac.authorization.k8s.io" } },
    { apiVersion: "rbac.authorization.k8s.io/v1", kind: "Role", metadata: { name: `${app}-leader`, namespace }, rules: [
      { apiGroups: [""], resources: ["endpoints"], verbs: ["get", "list", "watch", "create", "update", "patch"] },
      { apiGroups: ["coordination.k8s.io"], resources: ["leases"], verbs: ["get", "list", "watch", "create", "update", "patch"] },
    ] },
    { apiVersion: "rbac.authorization.k8s.io/v1", kind: "RoleBinding", metadata: { name: `${app}-leader`, namespace }, subjects: [{ kind: "ServiceAccount", name: app, namespace }], roleRef: { kind: "Role", name: `${app}-leader`, apiGroup: "rbac.authorization.k8s.io" } },
    { apiVersion: "apps/v1", kind: "Deployment", metadata: { name: app, namespace, labels }, spec: {
      replicas: 1, strategy: { type: "Recreate" }, selector: { matchLabels: { app } },
      template: { metadata: { labels }, spec: {
        serviceAccountName: app,
        containers: [{
          name: "provisioner", image: "k8s.m.daocloud.io/sig-storage/nfs-subdir-external-provisioner:v4.0.2",
          env: [{ name: "PROVISIONER_NAME", value: provisioner }, { name: "NFS_SERVER", value: server }, { name: "NFS_PATH", value: path }],
          volumeMounts: [{ name: "nfs-root", mountPath: "/persistentvolumes" }],
          resources: { requests: { cpu: "10m", memory: "32Mi" }, limits: { cpu: "200m", memory: "128Mi" } },
        }],
        volumes: [{ name: "nfs-root", nfs: { server, path } }],
      } },
    } },
    { apiVersion: "storage.k8s.io/v1", kind: "StorageClass", metadata: { name, ...(makeDefault ? { annotations: { "storageclass.kubernetes.io/is-default-class": "true" } } : {}) },
      provisioner, reclaimPolicy: "Delete", allowVolumeExpansion: true, volumeBindingMode: "Immediate",
      // A deleted claim's folder is renamed archived-..., not removed.
      parameters: { archiveOnDelete: "true" } },
  ];
  if (review) return <ObjectsReview cluster={cluster} objects={objects} title={translate("k8sStorageOps.addNfsSharedStorage", { name })} description={translate("k8sStorageOps.deploysTheNfsProvisioner", { ns: namespace, name })} onClose={() => setReview(false)} onApplied={() => window.setTimeout(onClose, 1200)} />;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{translate("k8sStorageOps.addNfsSharedStorage2")}</DialogTitle>
          <DialogDescription>{translate("k8sStorageOps.eachClaimGetsA")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <label className="block space-y-1"><span className="font-medium">{translate("k8sStorageOps.nfsServer")}</span><Input className={`w-auto ${field}`} value={server} onChange={(event) => setServer(event.target.value.trim())} placeholder="192.168.1.10" /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sStorageOps.exportPath")}</span><Input className={`w-auto ${field}`} value={path} onChange={(event) => setPath(event.target.value.trim())} /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sStorageOps.storageClassName")}</span><Input className={`w-auto ${field}`} value={name} onChange={(event) => setName(event.target.value.trim().toLowerCase())} /></label>
          <label className="flex items-center gap-2 self-end pb-2"><Checkbox checked={makeDefault} onChange={(event) => setMakeDefault(event.target.checked)} />{translate("k8sStorageOps.makeItTheDefault")}</label>
          <p className="rounded-md bg-muted px-3 py-2 text-xs sm:col-span-2">{translate("k8sStorageOps.everyNodeNeedsThe")}</p>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("k8sStorageOps.cancel")}</Button>
          <Button disabled={!valid} onClick={() => setReview(true)}>{translate("k8sStorageOps.preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
