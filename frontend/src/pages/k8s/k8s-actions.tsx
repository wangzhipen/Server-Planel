import { useState } from "react";
import { ArrowRightLeft, Ban, CircleCheck, Copy, GitBranch, History, KeyRound, Layers, Maximize2, Pause, Play, RotateCcw, Scale, SquarePen, Trash2, Container, HardDrive, Zap } from "lucide-react";

import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n, listSep } from "@/i18n";
import { ChangeReview, type ApplyOptions, type ApplyResult, type Plan } from "./k8s-change";
import { currentUtilization, utilizationTarget, withUtilizationTargets } from "./k8s-builder";
import { ConfigEditor } from "./k8s-config";
import { CreateWorkload } from "./k8s-create";
import { useSession } from "./k8s-data";
import { age, meta, type K8sCluster, type K8sObject, type K8sResource } from "./k8s-format";
import { ExpandDialog, MigrateDialog } from "./k8s-storage-ops";
import { ReleaseDialog } from "./k8s-release";
import { isSystemLockError, SystemNamespaceLock, unlockNamespace } from "./k8s-unlock";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/k8s-history";
import "@/i18n/pages/k8s-actions";
import { translate } from "@/i18n";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type ActionPayload = { action: string; replicas?: number; container?: string; image?: string; revision?: number };

/** Runs a quick action through preview → review → apply. */
function useAction(cluster: K8sCluster, resource: K8sResource, object: K8sObject) {
  const target = { resource: resource.name, namespace: meta(object).namespace || "", name: meta(object).name || "" };
  return {
    preview: async (payload: ActionPayload): Promise<Plan> => {
      const response = await v8Api.runK8sAction(cluster.id, { ...target, ...payload, preview: true });
      if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
      return response.plan as Plan;
    },
    apply: async (payload: ActionPayload, options: ApplyOptions): Promise<ApplyResult[]> => {
      const response = await v8Api.runK8sAction(cluster.id, { ...target, ...payload, ...options });
      if (!response.success) throw new Error(response.message || "apply failed");
      return (response.results || []) as ApplyResult[];
    },
  };
}

type Open = null | "scale" | "image" | "release" | "restart" | "history" | "yaml" | "copy" | "sidecar" | "suspend" | "resume" | "cordon" | "uncordon" | "expand" | "migrate" | "config";

/** The edit actions for one object, as allowed by its kind. */
export function ObjectActions({ cluster, resource, object, managedBy, readOnly, nodes, pods, onDeleted }: {
  cluster: K8sCluster; resource: K8sResource; object: K8sObject; managedBy?: string; readOnly: boolean; nodes?: number;
  /** The pods the detail found (for a claim: the pods mounting it). */
  pods?: K8sObject[];
  onDeleted: () => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [open, setOpen] = useState<Open>(null);
  const session = useSession();
  if (readOnly) return null;
  const admin = session.data?.user?.role === "admin";
  const kind = resource.kind;
  const scalable = kind === "Deployment" || kind === "StatefulSet" || kind === "ReplicaSet";
  const templated = scalable || kind === "DaemonSet";
  const historic = kind === "Deployment" || kind === "StatefulSet" || kind === "DaemonSet";
  const workload = templated || kind === "CronJob" || kind === "Job";
  const remove = async (dataLoss = false) => {
    const name = meta(object).name || "";
    const namespace = meta(object).namespace || "";
    const holdsData = kind === "PersistentVolumeClaim" || kind === "Namespace";
    // Cluster-wide objects and namespaces are confirmed by typing the name.
    const typedName = !resource.namespaced ? name : "";
    // What deleting it takes with it, said in the first step: a claim's
    // data and the pods holding it, a namespace's claims.
    let claims: K8sObject[] = [];
    if (kind === "Namespace") {
      try { claims = ((await v8Api.listK8sResources(cluster.id, "persistentvolumeclaims", { query: { namespace: name } })).items || []) as K8sObject[]; } catch { /* listed by the server's own check instead */ }
    }
    const users = kind === "PersistentVolumeClaim" ? (pods || []).map((pod) => meta(pod).name).filter(Boolean) : [];
    if (holdsData && (kind === "PersistentVolumeClaim" || claims.length)) dataLoss = true;
    const message = kind === "PersistentVolumeClaim"
      ? translate("k8sActions.deleteVolumeClaimWith", { name })
        + (users.length ? translate("k8sActions.podsUseItThe", { pods: users.join(", ") }) : "")
      : kind === "Namespace"
        ? translate("k8sActions.deleteNamespaceAndEverything", { name })
          + (claims.length ? translate("k8sActions.itsClaimsLoseTheir", { list: claims.map((claim) => `${meta(claim).name}（${claim.status?.capacity?.storage || claim.spec?.resources?.requests?.storage || "?"}）`).join(listSep()) }) : "")
        : holdsData && dataLoss
          ? translate("k8sActions.itHoldsVolumesReclaimed")
          : !resource.namespaced
            ? translate("k8sActions.deleteTheClusterWide", { kind, name })
            : kind === "Pod"
              ? translate("k8sActions.deletePodAPod", { name })
              : workload
                ? translate("k8sActions.deleteThePodsIt", { kind, name })
                : translate("k8sActions.delete", { kind, name });
    const ok = await confirm(message, { title: translate("k8sActions.delete2"), confirmLabel: translate("k8sActions.delete3"), destructive: true, requireText: typedName || undefined });
    if (!ok) return;
    try {
      const response = await v8Api.deleteK8sObject(cluster.id, { resource: resource.name, namespace, name, confirmDataLoss: dataLoss, confirmName: typedName });
      if (!response.success) throw new Error((response as { message?: string }).message || "delete failed");
      toast(users.length || kind === "Namespace" ? translate("k8sActions.deleteRequested") : translate("k8sActions.deleted"), users.length ? translate("k8sActions.completesOnceThePods") : undefined);
      onDeleted();
    } catch (reason) {
      const message = errorMessage(reason, t);
      if (holdsData && !dataLoss && /confirm the data loss/.test(message)) return remove(true);
      if (admin && namespace && isSystemLockError(message)) {
        const retry = await confirm(
          translate("k8sActions.isAReadOnly", { ns: namespace }),
          { title: translate("k8sActions.unlockTheSystemNamespace"), confirmLabel: translate("k8sActions.unlockAndDelete"), destructive: true },
        );
        if (!retry) return;
        try {
          await unlockNamespace(cluster.id, namespace);
          const again = await v8Api.deleteK8sObject(cluster.id, { resource: resource.name, namespace, name, confirmDataLoss: dataLoss, confirmName: typedName });
          if (!again.success) throw new Error((again as { message?: string }).message || "delete failed");
          toast(translate("k8sActions.deleted"));
          onDeleted();
        } catch (error) {
          toast(translate("k8sActions.deleteFailed"), errorMessage(error, t));
        }
        return;
      }
      toast(translate("k8sActions.deleteFailed"), message);
    }
  };
  // Draining moves every pod off a node (before maintenance or removal).
  const drain = async () => {
    const name = meta(object).name || "";
    const ok = await confirm(
      translate("k8sActions.cordonNodeThenEvict", { name }),
      { title: translate("k8sActions.drainTheNode"), confirmLabel: translate("k8sActions.drain"), destructive: true, requireText: name },
    );
    if (!ok) return;
    try {
      const response = await v8Api.runK8sAction(cluster.id, { resource: "nodes", namespace: "", name, action: "drain" }) as { success: boolean; message?: string; drain?: { evicted: string[]; skipped: string[]; failed: string[] } };
      if (!response.success || !response.drain) throw new Error(response.message || "drain failed");
      const { evicted, skipped, failed } = response.drain;
      toast(failed.length ? translate("k8sActions.somePodsWereNot") : translate("k8sActions.nodeDrained"),
        translate("k8sActions.evictedKeptFailed", { e: evicted.length, s: skipped.length, f: failed.length }) + (failed.length ? "：" + failed.slice(0, 3).join("；") : ""));
    } catch (reason) {
      toast(translate("k8sActions.drainFailed"), errorMessage(reason, t));
    }
  };
  // Runs a CronJob once now; its schedule is not touched.
  const trigger = async () => {
    const name = meta(object).name || "";
    const ok = await confirm(
      translate("k8sActions.createAndRunA", { name }),
      { title: translate("k8sActions.runNow"), confirmLabel: translate("k8sActions.runNow2") },
    );
    if (!ok) return;
    try {
      const response = await v8Api.runK8sAction(cluster.id, { resource: "cronjobs", namespace: meta(object).namespace || "", name, action: "trigger" }) as { success: boolean; message?: string; job?: string };
      if (!response.success || !response.job) throw new Error(response.message || "trigger failed");
      toast(translate("k8sActions.started"), translate("k8sActions.jobFollowItUnder", { job: response.job }));
    } catch (reason) {
      toast(translate("k8sActions.runFailed"), errorMessage(reason, t));
    }
  };
  if (managedBy) return null;
  const button = (key: Open, icon: React.ReactNode, label: string) => <Button size="sm" variant="outline" onClick={() => setOpen(key)}>{icon}{label}</Button>;
  return (
    <div className="space-y-2">
    <SystemNamespaceLock clusterId={cluster.id} namespace={meta(object).namespace || ""} admin={admin} />
    <div className="flex flex-wrap gap-2 max-md:grid max-md:grid-cols-2 [&>button]:max-md:w-full [&>button]:max-md:justify-start">
      {scalable && button("scale", <Scale className="h-4 w-4" />, translate("k8sActions.scale"))}
      {(templated || kind === "CronJob") && button("image", <Layers className="h-4 w-4" />, translate("k8sActions.updateImage"))}
      {kind === "Deployment" && button("release", <GitBranch className="h-4 w-4" />, t("k8sRelease.open"))}
      {templated && button("restart", <RotateCcw className="h-4 w-4" />, translate("k8sActions.restart"))}
      {historic && button("history", <History className="h-4 w-4" />, translate("k8sActions.history"))}
      {kind === "Node" && admin && <Button size="sm" variant="outline" onClick={() => void drain()}><ArrowRightLeft className="h-4 w-4" />{translate("k8sActions.drain2")}</Button>}
      {kind === "Node" && (object.spec?.unschedulable ? button("uncordon", <CircleCheck className="h-4 w-4" />, translate("k8sActions.uncordon")) : button("cordon", <Ban className="h-4 w-4" />, translate("k8sActions.cordon")))}
      {kind === "CronJob" && <Button size="sm" variant="outline" onClick={() => void trigger()}><Zap className="h-4 w-4" />{translate("k8sActions.runNow3")}</Button>}
      {kind === "CronJob" && (object.spec?.suspend ? button("resume", <Play className="h-4 w-4" />, translate("k8sActions.resume")) : button("suspend", <Pause className="h-4 w-4" />, translate("k8sActions.suspend")))}
      {workload && kind !== "Job" && button("sidecar", <Container className="h-4 w-4" />, translate("k8sActions.addContainer"))}
      {workload && button("copy", <Copy className="h-4 w-4" />, translate("k8sActions.copyAsNew"))}
      {kind === "PersistentVolumeClaim" && button("expand", <Maximize2 className="h-4 w-4" />, translate("k8sActions.expand"))}
      {(kind === "Deployment" || kind === "StatefulSet") && button("migrate", <HardDrive className="h-4 w-4" />, translate("k8sActions.moveStorage"))}
      {(kind === "ConfigMap" || kind === "Secret") && button("config", <KeyRound className="h-4 w-4" />, translate("k8sActions.editKeys"))}
      {button("yaml", <SquarePen className="h-4 w-4" />, translate("k8sActions.editYaml"))}
      <Button size="sm" variant="outline" className="text-destructive" onClick={() => remove()}><Trash2 className="h-4 w-4" />{translate("k8sActions.delete3")}</Button>
      {confirmDialog}
      {open === "scale" && <ScaleDialog cluster={cluster} resource={resource} object={object} onClose={() => setOpen(null)} />}
      {open === "image" && <ImageDialog cluster={cluster} resource={resource} object={object} onClose={() => setOpen(null)} />}
      {open === "release" && <ReleaseDialog cluster={cluster} object={object} onClose={() => setOpen(null)} />}
      {open === "restart" && <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: "restart" }} title={translate("k8sActions.restart2", { name: meta(object).name || "" })} onClose={() => setOpen(null)} />}
      {(open === "cordon" || open === "uncordon") && <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: open }} title={open === "cordon" ? translate("k8sActions.cordonNoNewPods") : translate("k8sActions.uncordon")}
        description={open === "cordon" && (nodes ?? 1) <= 1 ? translate("k8sActions.thisIsTheCluster") : undefined} onClose={() => setOpen(null)} />}
      {(open === "suspend" || open === "resume") && <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: open }} title={open === "suspend" ? translate("k8sActions.suspend2") : translate("k8sActions.resume2")} onClose={() => setOpen(null)} />}
      {open === "history" && <HistoryDialog cluster={cluster} resource={resource} object={object} onClose={() => setOpen(null)} />}
      {open === "yaml" && <YamlEdit cluster={cluster} object={object} onClose={() => setOpen(null)} />}
      {open === "expand" && <ExpandDialog cluster={cluster} claim={object} onClose={() => setOpen(null)} />}
      {open === "migrate" && <MigrateDialog cluster={cluster} workload={{ ...object, kind }} onClose={() => setOpen(null)} />}
      {open === "config" && <ConfigEditor cluster={cluster} kind={kind as "ConfigMap" | "Secret"} object={object} namespace={meta(object).namespace || "default"} admin={admin} onClose={() => setOpen(null)} />}
      {(open === "copy" || open === "sidecar") && <CreateWorkload cluster={cluster} namespace={meta(object).namespace || "default"} from={object} mode={open} nodes={nodes} onClose={() => setOpen(null)} />}
    </div>
    </div>
  );
}

function QuickReview({ cluster, resource, object, payload, title, description, onClose }: { cluster: K8sCluster; resource: K8sResource; object: K8sObject; payload: ActionPayload; title: string; description?: string; onClose: () => void }) {
  const action = useAction(cluster, resource, object);
  return <ChangeReview title={title} description={description} preview={() => action.preview(payload)} apply={(options) => action.apply(payload, options)} onClose={onClose} />;
}

function ScaleDialog({ cluster, resource, object, onClose }: { cluster: K8sCluster; resource: K8sResource; object: K8sObject; onClose: () => void }) {
  const [replicas, setReplicas] = useState<number>(object.spec?.replicas ?? 1);
  const [review, setReview] = useState(false);
  // The count before the change, kept from when the dialog opened: the object
  // refreshes after the change and read "2 → 2" (found in acceptance, r390).
  const [from] = useState<number>(object.spec?.replicas ?? 1);
  // An autoscaler would undo a manual count: change its range instead.
  const namespace = meta(object).namespace || "";
  const autoscalers = useV8Query(`k8s-hpa:${cluster.id}:${namespace}`, async (signal) => ((await v8Api.listK8sResources(cluster.id, "horizontalpodautoscalers", { signal, query: { namespace } })).items || []) as K8sObject[], [cluster.id, namespace]);
  const autoscaler = (autoscalers.data || []).find((item) => item.spec?.scaleTargetRef?.kind === resource.kind && item.spec?.scaleTargetRef?.name === meta(object).name);
  if (autoscaler) return <AutoscalerDialog cluster={cluster} autoscaler={autoscaler} onClose={onClose} />;
  if (review) return <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: "scale", replicas }} title={translate("k8sActions.replicas", { from, to: replicas })} description={translate("k8sActions.onlyTheReplicaCount")} onClose={onClose} />;
  return (
    <SmallDialog title={translate("k8sActions.scale2")} onClose={onClose} onNext={() => setReview(true)} disabled={replicas === (object.spec?.replicas ?? 1)}>
      <label className="block space-y-1 text-sm">
        <span className="font-medium">{translate("k8sActions.replicas2")}</span>
        <Input type="number" min={0} max={1000} className={`w-auto ${field}`} value={replicas} onChange={(event) => setReplicas(Math.max(0, Number(event.target.value) || 0))} />
      </label>
      {resource.kind === "StatefulSet" && <p className="text-xs text-muted-foreground">{translate("k8sActions.claimsOfRemovedStatefulset")}</p>}
    </SmallDialog>
  );
}

function AutoscalerDialog({ cluster, autoscaler, onClose }: { cluster: K8sCluster; autoscaler: K8sObject; onClose: () => void }) {
  const [min, setMin] = useState<number>(autoscaler.spec?.minReplicas ?? 1);
  const [max, setMax] = useState<number>(autoscaler.spec?.maxReplicas ?? 1);
  const cpuBefore = utilizationTarget(autoscaler, "cpu") ?? 0;
  const memoryBefore = utilizationTarget(autoscaler, "memory") ?? 0;
  const [cpu, setCpu] = useState<number>(cpuBefore);
  const [memory, setMemory] = useState<number>(memoryBefore);
  const [review, setReview] = useState(false);
  const targetsChanged = cpu !== cpuBefore || memory !== memoryBefore;
  const metrics = withUtilizationTargets(autoscaler.spec?.metrics, cpu, memory);
  // Targets are only sent when they change, so an autoscaler driven by
  // custom metrics alone keeps them untouched.
  const objects = [{ apiVersion: "autoscaling/v2", kind: "HorizontalPodAutoscaler", metadata: { name: meta(autoscaler).name, namespace: meta(autoscaler).namespace }, spec: { scaleTargetRef: autoscaler.spec?.scaleTargetRef, minReplicas: min, maxReplicas: max, ...(targetsChanged ? { metrics } : {}) } }];
  const percent = (value: number) => value > 0 ? value + "%" : "—";
  if (review) {
    return (
      <ChangeReview
        title={translate("k8sActions.autoscaling", { from: String(autoscaler.spec?.minReplicas ?? 1) + "–" + String(autoscaler.spec?.maxReplicas) + (targetsChanged ? " CPU " + percent(cpuBefore) + " / " + translate("k8sActions.memory") + " " + percent(memoryBefore) : ""), to: String(min) + "–" + String(max) + (targetsChanged ? " CPU " + percent(cpu) + " / " + translate("k8sActions.memory") + " " + percent(memory) : "") })}
        preview={async () => {
          const response = await v8Api.planK8sChange(cluster.id, { objects });
          if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
          return response.plan as Plan;
        }}
        apply={async ({ digest, confirmed, takeOver }) => {
          const response = await v8Api.applyK8sChange(cluster.id, { objects, digest, confirmed, takeOver });
          if (!response.success) throw new Error(response.message || "apply failed");
          return (response.results || []) as ApplyResult[];
        }}
        onClose={onClose}
      />
    );
  }
  const current = autoscaler.status?.currentReplicas;
  const valid = min >= 1 && max >= min && max <= 1000 && cpu >= 0 && cpu <= 100 && memory >= 0 && memory <= 100 && metrics.length > 0;
  const unchanged = min === (autoscaler.spec?.minReplicas ?? 1) && max === autoscaler.spec?.maxReplicas && !targetsChanged;
  const usage = (name: "cpu" | "memory") => {
    const value = currentUtilization(autoscaler, name);
    return value !== undefined ? translate("k8sActions.now", { n: value }) : "";
  };
  const target = (label: string, value: number, set: (value: number) => void, name: "cpu" | "memory") => (
    <label className="block space-y-1 text-sm">
      <span className="font-medium">{label}</span>
      <Input type="number" min={0} max={100} className={`w-auto ${field}`} value={value} onChange={(event) => set(Math.min(100, Math.max(0, Math.round(Number(event.target.value) || 0))))} />
      <span className="block text-xs text-muted-foreground">{[value > 0 ? translate("k8sActions.scaleOutAboveOn", { n: value }) : translate("k8sActions.notUsed"), usage(name)].filter(Boolean).join(" · ")}</span>
    </label>
  );
  return (
    <SmallDialog title={translate("k8sActions.autoscaling2")} onClose={onClose} onNext={() => setReview(true)} disabled={!valid || unchanged}>
      <p className="text-xs text-muted-foreground">{translate("k8sActions.replicasAreControlledBy", { name: meta(autoscaler).name || "", current: current !== undefined ? translate("k8sActions.now2", { n: current }) : "" })}</p>
      <div className="grid grid-cols-2 gap-3">
        <label className="block space-y-1 text-sm"><span className="font-medium">{translate("k8sActions.minimum")}</span><Input type="number" min={1} className={`w-auto ${field}`} value={min} onChange={(event) => setMin(Math.max(1, Number(event.target.value) || 1))} /></label>
        <label className="block space-y-1 text-sm"><span className="font-medium">{translate("k8sActions.maximum")}</span><Input type="number" min={1} className={`w-auto ${field}`} value={max} onChange={(event) => setMax(Math.max(1, Number(event.target.value) || 1))} /></label>
        {target(translate("k8sActions.cpuTarget"), cpu, setCpu, "cpu")}
        {target(translate("k8sActions.memoryTarget"), memory, setMemory, "memory")}
      </div>
      <p className="text-xs text-muted-foreground">{translate("k8sActions.utilizationIsMeasuredAgainst")}</p>
      {max < min && <p className="text-xs text-destructive">{translate("k8sActions.maximumMustNotBe")}</p>}
    </SmallDialog>
  );
}

function ImageDialog({ cluster, resource, object, onClose }: { cluster: K8sCluster; resource: K8sResource; object: K8sObject; onClose: () => void }) {
  const spec = resource.kind === "CronJob" ? object.spec?.jobTemplate?.spec?.template?.spec : object.spec?.template?.spec;
  const containers: K8sObject[] = spec?.containers || [];
  const [container, setContainer] = useState(containers[0]?.name || "");
  const current = containers.find((item) => item.name === container)?.image || "";
  const [image, setImage] = useState(current);
  const [review, setReview] = useState(false);
  if (review) return <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: "image", container, image: image.trim() }} title={translate("k8sActions.updateImage")} description={translate("k8sActions.podsAreReplacedPer")} onClose={onClose} />;
  return (
    <SmallDialog title={translate("k8sActions.updateImage")} onClose={onClose} onNext={() => setReview(true)} disabled={!image.trim() || image.trim() === current}>
      {containers.length > 1 && (
        <label className="block space-y-1 text-sm">
          <span className="font-medium">{translate("k8sActions.container")}</span>
          <Select className={`w-auto ${field}`} value={container} onChange={(event) => { setContainer(event.target.value); setImage(containers.find((item) => item.name === event.target.value)?.image || ""); }}>
            {containers.map((item) => <option key={item.name} value={item.name}>{item.name}</option>)}
          </Select>
        </label>
      )}
      <label className="block space-y-1 text-sm">
        <span className="font-medium">{translate("k8sActions.newImage")}</span>
        <Input className={`w-auto ${field}`} value={image} onChange={(event) => setImage(event.target.value)} />
        <span className="block text-xs text-muted-foreground">{translate("k8sActions.current")}{current}</span>
      </label>
    </SmallDialog>
  );
}

function HistoryDialog({ cluster, resource, object, onClose }: { cluster: K8sCluster; resource: K8sResource; object: K8sObject; onClose: () => void }) {
  const history = useV8Query(`k8s-history:${cluster.id}:${resource.name}:${meta(object).namespace}:${meta(object).name}`, async (signal) => {
    const response = await v8Api.getK8sHistory(cluster.id, { signal, query: { resource: resource.name, namespace: meta(object).namespace || "", name: meta(object).name || "" } });
    return {
      revisions: (response.revisions || []) as Array<{ revision: number; created: string; images: string[]; current: boolean; cause?: string; replicas: number }>,
      changes: (response.changes || []) as Array<{ id: string; user: string; action: string; verb: string; summary: string; diff?: string; at: string }>,
    };
  }, [cluster.id, resource.name, meta(object).name]);
  const [target, setTarget] = useState<number | null>(null);
  const [opened, setOpened] = useState("");
  const { t } = useI18n();
  if (target !== null) return <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: "rollback", revision: target }} title={translate("k8sActions.rollBackToRevision", { n: target })} onClose={onClose} />;
  return (
    <Dialog open onOpenChange={(value) => !value && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{translate("k8sActions.revisionHistory")}</DialogTitle>
          <DialogDescription>{translate("k8sActions.fromTheClusterS")}</DialogDescription>
        </DialogHeader>
        <DialogBody>
          {history.loading && !history.data && <p className="text-sm text-muted-foreground">{translate("k8sActions.loading")}</p>}
          {history.error && <p className="text-sm text-destructive">{String(history.error)}</p>}
          <ul className="divide-y rounded-lg border">
            {(history.data?.revisions || []).map((item) => (
              <li key={item.revision} className="flex items-center justify-between gap-3 px-3 py-2 text-sm">
                <div className="min-w-0">
                  <p className="flex items-center gap-2 font-medium">#{item.revision} {item.current && <Badge variant="success">{translate("k8sActions.current2")}</Badge>}</p>
                  <p className="truncate font-mono text-xs text-muted-foreground">{item.images.join(", ")}</p>
                  <p className="text-xs text-muted-foreground">{age(item.created)}{item.cause ? ` · ${item.cause}` : ""}</p>
                </div>
                {!item.current && <Button size="sm" variant="outline" onClick={() => setTarget(item.revision)}>{translate("k8sActions.rollBack")}</Button>}
              </li>
            ))}
          </ul>
          {Boolean(history.data?.changes.length) && (
            <section className="mt-4 space-y-2">
              <p className="text-sm font-medium">{t("k8sHistory.changesTitle")}</p>
              {history.data!.changes.some((change) => change.action === "outside") && <p className="text-xs text-muted-foreground">{t("k8sHistory.outsideHint")}</p>}
              <ul className="divide-y rounded-lg border">
                {history.data!.changes.map((change) => (
                  <li key={change.id} className="px-3 py-2 text-sm">
                    <PlainButton type="button" className="flex w-full items-center justify-between gap-3 text-left" onClick={() => setOpened(opened === change.id ? "" : change.id)} disabled={!change.diff}>
                      <span className="min-w-0">
                        <span className="font-medium">{change.user}</span>
                        <span className="text-muted-foreground"> · {t(change.verb === "create" ? "k8sHistory.verb_create" : change.verb === "delete" || change.verb === "deletecollection" ? "k8sHistory.verb_delete" : "k8sHistory.verb_update")} · {change.action === "outside" ? <Badge variant="warning">{t("k8sHistory.outside")}</Badge> : change.action.replace(/^k8s\./, "")}</span>
                        {change.summary && <span className="block truncate font-mono text-xs text-muted-foreground">{change.summary}</span>}
                      </span>
                      <span className="shrink-0 text-xs text-muted-foreground">{age(change.at)}</span>
                    </PlainButton>
                    {opened === change.id && change.diff && <pre className="mt-2 max-h-64 overflow-auto rounded bg-muted p-2 font-mono text-xs">{change.diff}</pre>}
                  </li>
                ))}
              </ul>
            </section>
          )}
        </DialogBody>
        <DialogFooter><Button variant="outline" onClick={onClose}>{translate("k8sActions.close")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Editable YAML of one object (status and server fields removed). */
export function editableObject(object: K8sObject) {
  const copy = structuredClone(object);
  delete copy.status;
  for (const key of ["uid", "resourceVersion", "generation", "creationTimestamp", "managedFields", "selfLink"]) delete copy.metadata?.[key];
  if (copy.metadata?.annotations) {
    delete copy.metadata.annotations["kubectl.kubernetes.io/last-applied-configuration"];
    delete copy.metadata.annotations["deployment.kubernetes.io/revision"];
    delete copy.metadata.annotations["server-panel.io/task"];
    if (!Object.keys(copy.metadata.annotations).length) delete copy.metadata.annotations;
  }
  return copy;
}

export function YamlEdit({ cluster, object, initial, title, onClose }: { cluster: K8sCluster; object?: K8sObject; initial?: string; title?: string; onClose: () => void }) {
  const loaded = useV8Query(`k8s-edit-yaml:${cluster.id}:${meta(object || {}).uid || "new"}`, async () => {
    if (!object) return initial || "";
    const response = await v8Api.convertK8sYAML({ objects: [editableObject(object)] });
    return response.yaml || "";
  }, [cluster.id, meta(object || {}).uid]);
  const [text, setText] = useState<string | null>(null);
  const [review, setReview] = useState(false);
  const value = text ?? loaded.data ?? "";
  const hidden = value.includes("[REDACTED]");
  if (review) return (
    <ChangeReview
      title={title || translate("k8sActions.applyYaml")}
      preview={async () => {
        const response = await v8Api.planK8sChange(cluster.id, { yaml: value });
        if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
        return response.plan as Plan;
      }}
      apply={async (options) => {
        const response = await v8Api.applyK8sChange(cluster.id, { yaml: value, ...options });
        if (!response.success) throw new Error(response.message || "apply failed");
        return (response.results || []) as ApplyResult[];
      }}
      onClose={() => setReview(false)}
      onApplied={() => window.setTimeout(onClose, 1500)}
    />
  );
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-3xl [&>*]:min-w-0">
        <DialogHeader>
          <DialogTitle>{title || (object ? translate("k8sActions.edit", { name: meta(object).name || "" }) : translate("k8sActions.applyYaml2"))}</DialogTitle>
          <DialogDescription>{translate("k8sActions.dryRunAndDiff")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-2">
          <Textarea rows={22} className="font-mono text-xs" value={value} onChange={(event) => setText(event.target.value)} spellCheck={false} placeholder={"apiVersion: v1\nkind: ConfigMap\n…"} />
          {hidden && <p className="text-xs text-warning">{translate("k8sActions.theYamlHasHidden")}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("k8sActions.cancel")}</Button>
          <Button disabled={!value.trim() || hidden} onClick={() => setReview(true)}>{translate("k8sActions.preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function SmallDialog({ title, onClose, onNext, disabled, children }: { title: string; onClose: () => void; onNext: () => void; disabled?: boolean; children: React.ReactNode }) {
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader><DialogTitle>{title}</DialogTitle></DialogHeader>
        <DialogBody className="space-y-3">{children}</DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("k8sActions.cancel")}</Button>
          <Button disabled={disabled} onClick={onNext}>{translate("k8sActions.preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

