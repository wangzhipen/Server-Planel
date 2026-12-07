import { uiLocale } from "@/lib/formatters";
import { EmptyState, SkeletonRows } from "@/components/ui/states";
import { useEffect, useState } from "react";
import { Archive, Cloud, Plus, RefreshCw, RotateCcw, Trash2 } from "lucide-react";

import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { invalidateAsyncCache, useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n, listSep } from "@/i18n";
import { useK8sLive, useSession } from "./k8s-data";
import { formatBytes, meta, sortObjects, type K8sCluster } from "./k8s-format";
import { TaskView } from "./k8s-storage-ops";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/k8s-backups";
import { translate } from "@/i18n";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type Volume = { claim: string; method: string; size: number; raw: number; storageClass?: string; capacity?: string };
type Backup = { id: string; clusterId: string; clusterName: string; namespace: string; target: string; state: string; error?: string; quiesce: boolean; objects: number; volumes: Volume[]; size: number; scheduleId?: string; taskId?: string; createdAt: string };
type Schedule = { id: string; clusterId: string; namespace: string; target: string; everyHours: number; at?: string; keep: number; quiesce: boolean; snapshot?: boolean; enabled: boolean; lastRun?: string; nextRun?: string };
type Target = { id: string; name: string; endpoint: string; region?: string; bucket: string; prefix?: string; accessKey: string; pathStyle: boolean };
type Data = { backups: Backup[]; schedules: Schedule[]; targets: Target[]; local: boolean };

const KEY = "k8s-backups";

const methodText = (method: string) => method === "mysql" ? translate("k8sBackups.mysqlDump") : method === "postgres" ? translate("k8sBackups.postgresqlDump") : method === "mongodb" ? translate("k8sBackups.mongodbDump") : method === "redis" ? translate("k8sBackups.redisDump") : method === "snapshot" ? translate("k8sBackups.volumeSnapshot") : translate("k8sBackups.files");

/** Backups of the cluster's namespaces, schedules and S3 targets (administrators). */
export function K8sBackups({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const session = useSession();
  const admin = session.data?.user?.role === "admin";
  const data = useV8Query(KEY, async (signal) => (await v8Api.listK8sBackups({ signal })) as unknown as Data, [], { enabled: admin, staleWhileRevalidate: true });
  const [starting, setStarting] = useState(false);
  const [task, setTask] = useState<string | null>(null);
  const [restoring, setRestoring] = useState<Backup | null>(null);
  const [schedule, setSchedule] = useState<Schedule | "new" | null>(null);
  const [target, setTarget] = useState<Target | "new" | null>(null);
  const reload = () => { invalidateAsyncCache(KEY); data.reload(); };
  if (session.data && !admin) return <EmptyState title={translate("k8sBackups.backupsContainSecretsOnly")} className="py-6" />;
  if (data.error && !data.data) return <ErrorNotice error={data.error} onRetry={data.reload} />;
  if (!data.data) return <SkeletonRows rows={4} />;
  const { backups, schedules, targets } = data.data;
  const targetName = (id: string) => id === "local" || !id ? translate("k8sBackups.panelBackupFolder") : targets.find((item) => item.id === id)?.name || id;
  const remove = async (backup: Backup) => {
    if (!(await confirm(translate("k8sBackups.deleteTheBackupOf", { ns: backup.namespace, time: new Date(backup.createdAt).toLocaleString(uiLocale()) }), { title: translate("k8sBackups.deleteBackup"), confirmLabel: translate("k8sBackups.delete"), destructive: true }))) return;
    try {
      const response = await v8Api.deleteK8sBackup({ id: backup.id });
      if (!response.success) throw new Error((response as { message?: string }).message || "failed");
      reload();
    } catch (reason) {
      toast(translate("k8sBackups.deleteFailed"), errorMessage(reason, t));
    }
  };
  const stateBadge = (backup: Backup) => backup.state === "done" ? <Badge variant="success">{translate("k8sBackups.done")}</Badge> : backup.state === "running" ? <Badge variant="warning">{translate("k8sBackups.running")}</Badge> : <Badge variant="danger" title={backup.error}>{translate("k8sBackups.failed")}</Badge>;
  return (
    <div className="space-y-5">
      <section className="space-y-2">
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="text-sm font-medium">{translate("k8sBackups.backups")}</h4>
          <p className="text-xs text-muted-foreground">{translate("k8sBackups.backsUpANamespace")}</p>
          <div className="ml-auto flex gap-2">
            <Button size="sm" variant="ghost" onClick={reload} aria-label={translate("k8sBackups.refresh")}><RefreshCw className="h-4 w-4" /></Button>
            <Button size="sm" onClick={() => setStarting(true)}><Archive className="h-4 w-4" />{translate("k8sBackups.backUpNow")}</Button>
          </div>
        </div>
        {backups.length === 0 ? <EmptyState title={translate("k8sBackups.noBackupsYet")} className="py-6" /> : (
          <ul className="divide-y rounded-lg border">
            {backups.map((backup) => (
              <li key={backup.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 text-sm">
                <div className="min-w-0 flex-1 basis-72">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">{backup.namespace}</span>
                    <span className="text-xs text-muted-foreground">{backup.clusterName}{backup.clusterId === cluster.id ? "" : translate("k8sBackups.anotherCluster")}</span>
                    {stateBadge(backup)}
                    {backup.scheduleId && <Badge variant="outline">{translate("k8sBackups.scheduled")}</Badge>}
                  </div>
                  <p className="text-xs text-muted-foreground">{new Date(backup.createdAt).toLocaleString(uiLocale())} · {formatBytes(backup.size)} · {translate("k8sBackups.objects", { n: backup.objects })} · {backup.volumes.map((volume) => `${volume.claim}（${methodText(volume.method)}）`).join(listSep()) || translate("k8sBackups.noVolumes")} · {targetName(backup.target)}</p>
                  {backup.state === "failed" && backup.error && <p className="text-xs text-destructive">{backup.error}</p>}
                </div>
                {backup.state === "running" && backup.taskId && <Button size="sm" variant="ghost" onClick={() => setTask(backup.taskId!)}>{translate("k8sBackups.progress")}</Button>}
                {backup.state === "done" && <Button size="sm" variant="outline" onClick={() => setRestoring(backup)}><RotateCcw className="h-4 w-4" />{translate("k8sBackups.restoreHere")}</Button>}
                {backup.state !== "running" && <Button size="sm" variant="ghost" className="text-destructive" onClick={() => remove(backup)} aria-label={translate("k8sBackups.delete")}><Trash2 className="h-4 w-4" /></Button>}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="space-y-2">
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="text-sm font-medium">{translate("k8sBackups.schedules")}</h4>
          <Button size="sm" variant="outline" className="ml-auto" onClick={() => setSchedule("new")}><Plus className="h-4 w-4" />{translate("k8sBackups.addSchedule")}</Button>
        </div>
        {schedules.filter((item) => item.clusterId === cluster.id).length === 0 ? <p className="text-sm text-muted-foreground">{translate("k8sBackups.noSchedulesForThis")}</p> : (
          <ul className="divide-y rounded-lg border text-sm">
            {schedules.filter((item) => item.clusterId === cluster.id).map((item) => (
              <li key={item.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                <span className="font-medium">{item.namespace}</span>
                <span className="text-xs text-muted-foreground">{item.everyHours >= 24 ? translate("k8sBackups.everyDaySAt", { d: item.everyHours / 24, at: item.at || "" }) : translate("k8sBackups.everyH", { h: item.everyHours })} · {translate("k8sBackups.keep", { n: item.keep })} · {targetName(item.target)}{item.quiesce ? translate("k8sBackups.quiesce") : ""}</span>
                {!item.enabled && <Badge variant="secondary">{translate("k8sBackups.disabled")}</Badge>}
                <ScheduleRuns schedule={item} backups={backups} />
                <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setSchedule(item)}>{translate("k8sBackups.edit")}</Button>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="space-y-2">
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="text-sm font-medium">{translate("k8sBackups.backupLocations")}</h4>
          <p className="text-xs text-muted-foreground">{translate("k8sBackups.byDefaultBackupsGo")}</p>
          <Button size="sm" variant="outline" className="ml-auto" onClick={() => setTarget("new")}><Cloud className="h-4 w-4" />{translate("k8sBackups.addS3Minio")}</Button>
        </div>
        {targets.length > 0 && (
          <ul className="divide-y rounded-lg border text-sm">
            {targets.map((item) => (
              <li key={item.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                <span className="font-medium">{item.name}</span>
                <span className="truncate text-xs text-muted-foreground">{item.endpoint}/{item.bucket}{item.prefix ? `/${item.prefix}` : ""}</span>
                <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setTarget(item)}>{translate("k8sBackups.edit")}</Button>
              </li>
            ))}
          </ul>
        )}
      </section>

      {confirmDialog}
      {starting && <StartDialog cluster={cluster} targets={targets} onClose={() => setStarting(false)} onStarted={(id) => { setStarting(false); setTask(id); reload(); }} />}
      {task && (
        <Dialog open onOpenChange={(open) => { if (!open) { setTask(null); reload(); } }}>
          <DialogContent className="max-w-2xl [&>*]:min-w-0">
            <DialogHeader><DialogTitle>{translate("k8sBackups.taskProgress")}</DialogTitle><DialogDescription>{translate("k8sBackups.youCanCloseThis")}</DialogDescription></DialogHeader>
            <DialogBody><TaskView cluster={cluster} taskId={task} /></DialogBody>
            <DialogFooter><Button variant="outline" onClick={() => { setTask(null); reload(); }}>{translate("k8sBackups.close")}</Button></DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {restoring && <RestoreDialog cluster={cluster} backup={restoring} onClose={() => setRestoring(null)} onStarted={(id) => { setRestoring(null); setTask(id); }} />}
      {schedule && <ScheduleDialog cluster={cluster} schedule={schedule === "new" ? undefined : schedule} targets={targets} onClose={() => { setSchedule(null); reload(); }} />}
      {target && <TargetDialog target={target === "new" ? undefined : target} onClose={() => { setTarget(null); reload(); }} />}
    </div>
  );
}

function NamespaceSelect({ cluster, value, onChange }: { cluster: K8sCluster; value: string; onChange: (value: string) => void }) {
  const namespaces = useK8sLive(cluster.id, "namespaces", "");
  const names = sortObjects(namespaces.items).map((item) => meta(item).name || "").filter((name) => !["kube-system", "kube-public", "kube-node-lease"].includes(name));
  return (
    <Select className={`w-auto ${field}`} value={value} onChange={(event) => onChange(event.target.value)}>
      <option value="">{translate("k8sBackups.chooseANamespace")}</option>
      {names.map((name) => <option key={name} value={name}>{name}</option>)}
    </Select>
  );
}

function TargetSelect({ targets, value, onChange }: { targets: Target[]; value: string; onChange: (value: string) => void }) {
  return (
    <Select className={`w-auto ${field}`} value={value} onChange={(event) => onChange(event.target.value)}>
      <option value="local">{translate("k8sBackups.panelBackupFolder")}</option>
      {targets.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
    </Select>
  );
}

function StartDialog({ cluster, targets, onClose, onStarted }: { cluster: K8sCluster; targets: Target[]; onClose: () => void; onStarted: (taskId: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [namespace, setNamespace] = useState("");
  const [target, setTarget] = useState("local");
  const [quiesce, setQuiesce] = useState(false);
  const [snapshot, setSnapshot] = useState(false);
  const [busy, setBusy] = useState(false);
  const start = async () => {
    setBusy(true);
    try {
      const response = await v8Api.startK8sBackup(cluster.id, { namespace, target, quiesce, snapshot });
      if (!response.success || !response.task) throw new Error(response.message || "failed");
      onStarted((response.task as { id: string }).id);
    } catch (reason) {
      toast(translate("k8sBackups.cannotStartTheBackup"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{translate("k8sBackups.backUpNow")}</DialogTitle>
          <DialogDescription>{translate("k8sBackups.dataTravelsThroughThe")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.namespace")}</span><NamespaceSelect cluster={cluster} value={namespace} onChange={setNamespace} /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.saveTo")}</span><TargetSelect targets={targets} value={target} onChange={setTarget} /></label>
          <label className="flex items-start gap-2"><Checkbox className="mt-1" checked={quiesce} onChange={(event) => setQuiesce(event.target.checked)} />
            <span>{translate("k8sBackups.stopTheWorkloadsDuring")}</span></label>
          <label className="flex items-start gap-2"><Checkbox className="mt-1" checked={snapshot} onChange={(event) => setSnapshot(event.target.checked)} />
            <span>{translate("k8sBackups.alsoTakeVolumeSnapshots")}</span></label>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("k8sBackups.cancel")}</Button>
          <Button disabled={!namespace || busy} onClick={start}>{translate("k8sBackups.start")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function RestoreDialog({ cluster, backup, onClose, onStarted }: { cluster: K8sCluster; backup: Backup; onClose: () => void; onStarted: (taskId: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const classes = useK8sLive(cluster.id, "storageclasses", "");
  const used = Array.from(new Set(backup.volumes.map((volume) => volume.storageClass || "")));
  const classNames = sortObjects(classes.items).map((item) => meta(item).name || "");
  const namespaces = useK8sLive(cluster.id, "namespaces", "");
  const exists = (name: string) => namespaces.items.some((item) => meta(item).name === name);
  // Restoring into the source cluster defaults to a copy beside the original;
  // when the original is gone (disaster recovery) back to its own name.
  const [edited, setEdited] = useState(false);
  const [namespace, setNamespace] = useState(backup.clusterId === cluster.id ? `${backup.namespace}-restore`.slice(0, 63) : backup.namespace);
  useEffect(() => {
    if (!edited && namespaces.synced && backup.clusterId === cluster.id && !exists(backup.namespace)) setNamespace(backup.namespace);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [namespaces.synced, namespaces.items, edited]);
  const [mapping, setMapping] = useState<Record<string, string>>(() => Object.fromEntries(used.map((name) => [name, name])));
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const start = async () => {
    setBusy(true);
    try {
      const response = await v8Api.restoreK8sBackup(cluster.id, { backupId: backup.id, namespace, storageMap: mapping });
      if (!response.success || !response.task) throw new Error(response.message || "failed");
      onStarted((response.task as { id: string }).id);
    } catch (reason) {
      toast(translate("k8sBackups.cannotStartTheRestore"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  // Only a namespace that exists here is overwritten.
  const overwrite = namespaces.synced && exists(namespace);
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{translate("k8sBackups.restoreInto", { ns: backup.namespace, cluster: cluster.name })}</DialogTitle>
          <DialogDescription>{translate("k8sBackups.claimsAreCreatedAnd")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.targetNamespace")}</span><Input className={`w-auto ${field}`} value={namespace} onChange={(event) => { setEdited(true); setNamespace(event.target.value.trim().toLowerCase()); }} /></label>
          {namespaces.synced && !exists(namespace) && <p className="text-xs text-muted-foreground">{translate("k8sBackups.namespaceDoesNotExist", { ns: namespace })}</p>}
          {used.length > 0 && (
            <div className="space-y-1.5">
              <span className="font-medium">{translate("k8sBackups.storageClassMapping")}</span>
              {used.map((name) => (
                <label key={name} className="flex items-center gap-2">
                  <span className="w-36 shrink-0 truncate font-mono text-xs">{name || translate("k8sBackups.default")}</span>→
                  <Select className={`w-auto ${field}`} value={mapping[name] ?? ""} onChange={(event) => setMapping({ ...mapping, [name]: event.target.value })}>
                    <option value="">{translate("k8sBackups.thisClusterSDefault")}</option>
                    {classNames.map((item) => <option key={item} value={item}>{item}</option>)}
                  </Select>
                </label>
              ))}
            </div>
          )}
          {overwrite && (
            <label className="block space-y-1 rounded-md bg-warning/10 px-3 py-2 text-warning">
              <span>{translate("k8sBackups.thisOverwritesTheNamespace", { ns: namespace })}</span>
              <Input className={`w-auto ${field}`} value={typed} onChange={(event) => setTyped(event.target.value)} />
            </label>
          )}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("k8sBackups.cancel")}</Button>
          <Button disabled={busy || !/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(namespace) || (overwrite && typed !== namespace)} onClick={start}>{translate("k8sBackups.restore")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** When a schedule ran last (and how that backup ended) and runs next. */
function ScheduleRuns({ schedule, backups }: { schedule: Schedule; backups: Backup[] }) {
  const last = backups.filter((backup) => backup.scheduleId === schedule.id).sort((a, b) => b.createdAt.localeCompare(a.createdAt))[0];
  const when = (value: string) => new Date(value).toLocaleString(uiLocale(), { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });
  return (
    <span className="basis-full text-xs text-muted-foreground">
      {last ? translate("k8sBackups.last", { time: when(last.createdAt) }) : schedule.lastRun && !schedule.lastRun.startsWith("0001") ? translate("k8sBackups.last2", { time: when(schedule.lastRun) }) : translate("k8sBackups.notRunYet")}
      {last && <span className={last.state === "failed" ? "text-destructive" : last.state === "done" ? "text-success" : ""}>{last.state === "done" ? translate("k8sBackups.succeeded") : last.state === "failed" ? translate("k8sBackups.failed2") + (last.error ? `（${last.error}）` : "") : translate("k8sBackups.running2")}</span>}
      {schedule.enabled && schedule.nextRun ? translate("k8sBackups.next", { time: when(schedule.nextRun) }) : ""}
    </span>
  );
}

function ScheduleDialog({ cluster, schedule, targets, onClose }: { cluster: K8sCluster; schedule?: Schedule; targets: Target[]; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [namespace, setNamespace] = useState(schedule?.namespace || "");
  const [everyHours, setEveryHours] = useState(schedule?.everyHours || 24);
  const [at, setAt] = useState(schedule?.at || "03:00");
  const [keep, setKeep] = useState(schedule?.keep || 7);
  const [target, setTarget] = useState(schedule?.target || "local");
  const [quiesce, setQuiesce] = useState(schedule?.quiesce || false);
  const [snapshot, setSnapshot] = useState(schedule?.snapshot || false);
  const [enabled, setEnabled] = useState(schedule?.enabled ?? true);
  const [busy, setBusy] = useState(false);
  const save = async () => {
    setBusy(true);
    try {
      const response = await v8Api.saveK8sBackupSchedule(cluster.id, { id: schedule?.id || "", namespace, everyHours, at: everyHours >= 24 ? at : "", keep, target, quiesce, snapshot, enabled });
      if (!response.success) throw new Error(response.message || "failed");
      onClose();
    } catch (reason) {
      toast(translate("k8sBackups.saveFailed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const remove = async () => {
    try {
      const response = await v8Api.deleteK8sBackupSchedule({ id: schedule!.id });
      if (!response.success) throw new Error((response as { message?: string }).message || "delete failed");
      invalidateAsyncCache(KEY);
      onClose();
    } catch (reason) {
      toast(translate("k8sBackups.deleteFailed"), errorMessage(reason, t));
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{schedule ? translate("k8sBackups.editSchedule") : translate("k8sBackups.addSchedule2")}</DialogTitle>
          <DialogDescription>{translate("k8sBackups.olderScheduledBackupsBeyond")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <label className="block space-y-1 sm:col-span-2"><span className="font-medium">{translate("k8sBackups.namespace")}</span><NamespaceSelect cluster={cluster} value={namespace} onChange={setNamespace} /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.every")}</span>
            <Select className={`w-auto ${field}`} value={everyHours} onChange={(event) => setEveryHours(Number(event.target.value))}>
              {[[6, translate("k8sBackups.n6Hours")], [12, translate("k8sBackups.n12Hours")], [24, translate("k8sBackups.day")], [168, translate("k8sBackups.week")]].map(([value, label]) => <option key={value} value={value}>{label}</option>)}
            </Select>
          </label>
          {everyHours >= 24 && <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.at")}</span><Input className={`w-auto ${field}`} type="time" value={at} onChange={(event) => setAt(event.target.value)} /></label>}
          <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.keep2")}</span><Input className={`w-auto ${field}`} type="number" min={1} max={365} value={keep} onChange={(event) => setKeep(Number(event.target.value) || 1)} /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.saveTo")}</span><TargetSelect targets={targets} value={target} onChange={setTarget} /></label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={quiesce} onChange={(event) => setQuiesce(event.target.checked)} />{translate("k8sBackups.stopTheWorkloadsDuring2")}</label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={snapshot} onChange={(event) => setSnapshot(event.target.checked)} />{translate("k8sBackups.alsoTakeVolumeSnapshots2")}</label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={enabled} onChange={(event) => setEnabled(event.target.checked)} />{translate("k8sBackups.enabled")}</label>
        </DialogBody>
        <DialogFooter>
          {schedule && <Button variant="ghost" className="mr-auto text-destructive" onClick={remove}>{translate("k8sBackups.delete2")}</Button>}
          <Button variant="outline" onClick={onClose}>{translate("k8sBackups.cancel")}</Button>
          <Button disabled={!namespace || busy} onClick={save}>{translate("k8sBackups.save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function TargetDialog({ target, onClose }: { target?: Target; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [form, setForm] = useState({ name: target?.name || "", endpoint: target?.endpoint || "https://", region: target?.region || "", bucket: target?.bucket || "", prefix: target?.prefix || "server-panel", accessKey: target?.accessKey || "", secretKey: "", pathStyle: target?.pathStyle ?? true });
  const [busy, setBusy] = useState(false);
  const set = (patch: Partial<typeof form>) => setForm({ ...form, ...patch });
  const save = async () => {
    setBusy(true);
    try {
      const response = await v8Api.saveK8sBackupTarget({ id: target?.id || "", ...form });
      if (!response.success) throw new Error(response.message || "failed");
      toast(translate("k8sBackups.savedATestWrite"));
      onClose();
    } catch (reason) {
      toast(translate("k8sBackups.saveFailed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const remove = async () => {
    try {
      const response = await v8Api.deleteK8sBackupTarget({ id: target!.id });
      if (!response.success) throw new Error((response as { message?: string }).message || "failed");
      onClose();
    } catch (reason) {
      toast(translate("k8sBackups.deleteFailed"), errorMessage(reason, t));
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{target ? translate("k8sBackups.editLocation") : translate("k8sBackups.addS3Minio")}</DialogTitle>
          <DialogDescription>{translate("k8sBackups.savingWritesAndDeletes")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.name")}</span><Input className={`w-auto ${field}`} value={form.name} onChange={(event) => set({ name: event.target.value })} /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.endpoint")}</span><Input className={`w-auto ${field}`} value={form.endpoint} onChange={(event) => set({ endpoint: event.target.value.trim() })} placeholder="https://minio.example.com" /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.bucket")}</span><Input className={`w-auto ${field}`} value={form.bucket} onChange={(event) => set({ bucket: event.target.value.trim() })} /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.regionOptional")}</span><Input className={`w-auto ${field}`} value={form.region} onChange={(event) => set({ region: event.target.value.trim() })} placeholder="us-east-1" /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("k8sBackups.prefix")}</span><Input className={`w-auto ${field}`} value={form.prefix} onChange={(event) => set({ prefix: event.target.value.trim() })} /></label>
          <label className="block space-y-1"><span className="font-medium">Access Key</span><Input className={`w-auto ${field}`} autoComplete="off" value={form.accessKey} onChange={(event) => set({ accessKey: event.target.value.trim() })} /></label>
          <label className="block space-y-1 sm:col-span-2"><span className="font-medium">Secret Key</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={form.secretKey} onChange={(event) => set({ secretKey: event.target.value })} placeholder={target ? translate("k8sBackups.leaveEmptyToKeep") : ""} /></label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={form.pathStyle} onChange={(event) => set({ pathStyle: event.target.checked })} />{translate("k8sBackups.pathStyleAddressingMinio")}</label>
        </DialogBody>
        <DialogFooter>
          {target && <Button variant="ghost" className="mr-auto text-destructive" onClick={remove}>{translate("k8sBackups.delete")}</Button>}
          <Button variant="outline" onClick={onClose}>{translate("k8sBackups.cancel")}</Button>
          <Button disabled={busy || !form.name || !form.bucket || !form.accessKey || (!target && !form.secretKey)} onClick={save}>{translate("k8sBackups.testAndSave")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
