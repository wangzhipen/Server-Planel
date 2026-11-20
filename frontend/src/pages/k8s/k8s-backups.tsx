import { uiLocale } from "@/lib/formatters";
import { SkeletonRows } from "@/components/ui/states";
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

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type Volume = { claim: string; method: string; size: number; raw: number; storageClass?: string; capacity?: string };
type Backup = { id: string; clusterId: string; clusterName: string; namespace: string; target: string; state: string; error?: string; quiesce: boolean; objects: number; volumes: Volume[]; size: number; scheduleId?: string; taskId?: string; createdAt: string };
type Schedule = { id: string; clusterId: string; namespace: string; target: string; everyHours: number; at?: string; keep: number; quiesce: boolean; snapshot?: boolean; enabled: boolean; lastRun?: string; nextRun?: string };
type Target = { id: string; name: string; endpoint: string; region?: string; bucket: string; prefix?: string; accessKey: string; pathStyle: boolean };
type Data = { backups: Backup[]; schedules: Schedule[]; targets: Target[]; local: boolean };

const KEY = "k8s-backups";

const methodText = (method: string) => method === "mysql" ? localize("MySQL 导出", "MySQL dump") : method === "postgres" ? localize("PostgreSQL 导出", "PostgreSQL dump") : method === "mongodb" ? localize("MongoDB 导出", "MongoDB dump") : method === "redis" ? localize("Redis 导出", "Redis dump") : method === "snapshot" ? localize("存储快照", "Volume snapshot") : localize("文件打包", "Files");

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
  if (session.data && !admin) return <p className="rounded-lg border px-3 py-6 text-center text-sm text-muted-foreground">{localize("备份包含密钥原文，只有管理员可以查看和操作。", "Backups contain secrets; only administrators can use them.")}</p>;
  if (data.error && !data.data) return <ErrorNotice error={data.error} onRetry={data.reload} />;
  if (!data.data) return <SkeletonRows rows={4} />;
  const { backups, schedules, targets } = data.data;
  const targetName = (id: string) => id === "local" || !id ? localize("面板备份目录", "Panel backup folder") : targets.find((item) => item.id === id)?.name || id;
  const remove = async (backup: Backup) => {
    if (!(await confirm(localize("删除 {ns} 在 {time} 的备份及其文件，无法恢复。", "Delete the backup of {ns} from {time} and its files. This cannot be undone.", { ns: backup.namespace, time: new Date(backup.createdAt).toLocaleString(uiLocale()) }), { title: localize("删除备份？", "Delete backup?"), confirmLabel: localize("删除", "Delete"), destructive: true }))) return;
    try {
      const response = await v8Api.deleteK8sBackup({ id: backup.id });
      if (!response.success) throw new Error((response as { message?: string }).message || "failed");
      reload();
    } catch (reason) {
      toast(localize("删除失败", "Delete failed"), errorMessage(reason, t));
    }
  };
  const stateBadge = (backup: Backup) => backup.state === "done" ? <Badge variant="success">{localize("完成", "Done")}</Badge> : backup.state === "running" ? <Badge variant="warning">{localize("进行中", "Running")}</Badge> : <Badge variant="danger" title={backup.error}>{localize("失败", "Failed")}</Badge>;
  return (
    <div className="space-y-5">
      <section className="space-y-2">
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="text-sm font-medium">{localize("备份", "Backups")}</h4>
          <p className="text-xs text-muted-foreground">{localize("按命名空间备份对象（含密钥）和存储数据；数据库用自身工具导出，全部加密保存。可以恢复到任一集群。", "Backs up a namespace's objects (secrets included) and data; databases are exported by their own tools; everything is encrypted. Restore into any cluster.")}</p>
          <div className="ml-auto flex gap-2">
            <Button size="sm" variant="ghost" onClick={reload} aria-label={localize("刷新", "Refresh")}><RefreshCw className="h-4 w-4" /></Button>
            <Button size="sm" onClick={() => setStarting(true)}><Archive className="h-4 w-4" />{localize("立即备份", "Back up now")}</Button>
          </div>
        </div>
        {backups.length === 0 ? <p className="rounded-lg border px-3 py-6 text-center text-sm text-muted-foreground">{localize("还没有备份", "No backups yet")}</p> : (
          <ul className="divide-y rounded-lg border">
            {backups.map((backup) => (
              <li key={backup.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 text-sm">
                <div className="min-w-0 flex-1 basis-72">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">{backup.namespace}</span>
                    <span className="text-xs text-muted-foreground">{backup.clusterName}{backup.clusterId === cluster.id ? "" : localize("（其他集群）", " (another cluster)")}</span>
                    {stateBadge(backup)}
                    {backup.scheduleId && <Badge variant="outline">{localize("定时", "Scheduled")}</Badge>}
                  </div>
                  <p className="text-xs text-muted-foreground">{new Date(backup.createdAt).toLocaleString(uiLocale())} · {formatBytes(backup.size)} · {localize("{n} 个对象", "{n} objects", { n: backup.objects })} · {backup.volumes.map((volume) => `${volume.claim}（${methodText(volume.method)}）`).join(listSep()) || localize("无存储", "no volumes")} · {targetName(backup.target)}</p>
                  {backup.state === "failed" && backup.error && <p className="text-xs text-destructive">{backup.error}</p>}
                </div>
                {backup.state === "running" && backup.taskId && <Button size="sm" variant="ghost" onClick={() => setTask(backup.taskId!)}>{localize("进度", "Progress")}</Button>}
                {backup.state === "done" && <Button size="sm" variant="outline" onClick={() => setRestoring(backup)}><RotateCcw className="h-4 w-4" />{localize("恢复到此集群", "Restore here")}</Button>}
                {backup.state !== "running" && <Button size="sm" variant="ghost" className="text-destructive" onClick={() => remove(backup)} aria-label={localize("删除", "Delete")}><Trash2 className="h-4 w-4" /></Button>}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="space-y-2">
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="text-sm font-medium">{localize("定时备份", "Schedules")}</h4>
          <Button size="sm" variant="outline" className="ml-auto" onClick={() => setSchedule("new")}><Plus className="h-4 w-4" />{localize("添加计划", "Add schedule")}</Button>
        </div>
        {schedules.filter((item) => item.clusterId === cluster.id).length === 0 ? <p className="text-sm text-muted-foreground">{localize("这个集群没有定时备份", "No schedules for this cluster")}</p> : (
          <ul className="divide-y rounded-lg border text-sm">
            {schedules.filter((item) => item.clusterId === cluster.id).map((item) => (
              <li key={item.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                <span className="font-medium">{item.namespace}</span>
                <span className="text-xs text-muted-foreground">{item.everyHours >= 24 ? localize("每 {d} 天 {at}", "every {d} day(s) at {at}", { d: item.everyHours / 24, at: item.at || "" }) : localize("每 {h} 小时", "every {h} h", { h: item.everyHours })} · {localize("保留 {n} 份", "keep {n}", { n: item.keep })} · {targetName(item.target)}{item.quiesce ? localize(" · 暂停负载", " · quiesce") : ""}</span>
                {!item.enabled && <Badge variant="secondary">{localize("已停用", "Disabled")}</Badge>}
                <ScheduleRuns schedule={item} backups={backups} />
                <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setSchedule(item)}>{localize("编辑", "Edit")}</Button>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="space-y-2">
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="text-sm font-medium">{localize("备份位置", "Backup locations")}</h4>
          <p className="text-xs text-muted-foreground">{localize("默认存在面板的备份目录；数据量大时建议用 S3 / MinIO，数据分块直传，不占面板磁盘。", "By default backups go to the panel's backup folder; for large data use S3 / MinIO, streamed in parts without using the panel's disk.")}</p>
          <Button size="sm" variant="outline" className="ml-auto" onClick={() => setTarget("new")}><Cloud className="h-4 w-4" />{localize("添加 S3 / MinIO", "Add S3 / MinIO")}</Button>
        </div>
        {targets.length > 0 && (
          <ul className="divide-y rounded-lg border text-sm">
            {targets.map((item) => (
              <li key={item.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                <span className="font-medium">{item.name}</span>
                <span className="truncate text-xs text-muted-foreground">{item.endpoint}/{item.bucket}{item.prefix ? `/${item.prefix}` : ""}</span>
                <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setTarget(item)}>{localize("编辑", "Edit")}</Button>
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
            <DialogHeader><DialogTitle>{localize("任务进度", "Task progress")}</DialogTitle><DialogDescription>{localize("可以关闭这个窗口，任务在后台继续；面板重启后也会接着做。", "You can close this; the task continues in the background, even across panel restarts.")}</DialogDescription></DialogHeader>
            <DialogBody><TaskView cluster={cluster} taskId={task} /></DialogBody>
            <DialogFooter><Button variant="outline" onClick={() => { setTask(null); reload(); }}>{localize("关闭", "Close")}</Button></DialogFooter>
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
      <option value="">{localize("选择命名空间", "Choose a namespace")}</option>
      {names.map((name) => <option key={name} value={name}>{name}</option>)}
    </Select>
  );
}

function TargetSelect({ targets, value, onChange }: { targets: Target[]; value: string; onChange: (value: string) => void }) {
  return (
    <Select className={`w-auto ${field}`} value={value} onChange={(event) => onChange(event.target.value)}>
      <option value="local">{localize("面板备份目录", "Panel backup folder")}</option>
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
      toast(localize("无法开始备份", "Cannot start the backup"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{localize("立即备份", "Back up now")}</DialogTitle>
          <DialogDescription>{localize("数据经集群的 API 通道传到面板（或直传 S3），大的存储需要一些时间。", "Data travels through the cluster's API channel to the panel (or straight to S3); large volumes take a while.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <label className="block space-y-1"><span className="font-medium">{localize("命名空间", "Namespace")}</span><NamespaceSelect cluster={cluster} value={namespace} onChange={setNamespace} /></label>
          <label className="block space-y-1"><span className="font-medium">{localize("保存到", "Save to")}</span><TargetSelect targets={targets} value={target} onChange={setTarget} /></label>
          <label className="flex items-start gap-2"><Checkbox className="mt-1" checked={quiesce} onChange={(event) => setQuiesce(event.target.checked)} />
            <span>{localize("备份时暂停负载（短暂停机，数据最一致；数据库也按文件备份）", "Stop the workloads during the backup (short downtime, most consistent; databases are backed up as files)")}</span></label>
          <label className="flex items-start gap-2"><Checkbox className="mt-1" checked={snapshot} onChange={(event) => setSnapshot(event.target.checked)} />
            <span>{localize("同时创建存储快照（存储驱动支持时；快照留在集群里，原位恢复更快，文件备份照常进行）", "Also take volume snapshots (where the storage driver supports them; they stay in the cluster for a fast in-place restore, the files are still backed up)")}</span></label>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={!namespace || busy} onClick={start}>{localize("开始备份", "Start")}</Button>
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
      toast(localize("无法开始恢复", "Cannot start the restore"), errorMessage(reason, t));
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
          <DialogTitle>{localize("恢复 {ns} 到 {cluster}", "Restore {ns} into {cluster}", { ns: backup.namespace, cluster: cluster.name })}</DialogTitle>
          <DialogDescription>{localize("先创建存储申请并写回文件，再恢复对象，最后导入数据库。已存在的同名对象会被覆盖。", "Claims are created and filled first, then the objects are restored and the databases imported. Objects with the same names are overwritten.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <label className="block space-y-1"><span className="font-medium">{localize("恢复到命名空间", "Target namespace")}</span><Input className={`w-auto ${field}`} value={namespace} onChange={(event) => { setEdited(true); setNamespace(event.target.value.trim().toLowerCase()); }} /></label>
          {namespaces.synced && !exists(namespace) && <p className="text-xs text-muted-foreground">{localize("命名空间 {ns} 不存在，恢复时会新建。", "Namespace {ns} does not exist; the restore creates it.", { ns: namespace })}</p>}
          {used.length > 0 && (
            <div className="space-y-1.5">
              <span className="font-medium">{localize("存储类型对应", "Storage class mapping")}</span>
              {used.map((name) => (
                <label key={name} className="flex items-center gap-2">
                  <span className="w-36 shrink-0 truncate font-mono text-xs">{name || localize("（默认）", "(default)")}</span>→
                  <Select className={`w-auto ${field}`} value={mapping[name] ?? ""} onChange={(event) => setMapping({ ...mapping, [name]: event.target.value })}>
                    <option value="">{localize("这个集群的默认类型", "This cluster's default")}</option>
                    {classNames.map((item) => <option key={item} value={item}>{item}</option>)}
                  </Select>
                </label>
              ))}
            </div>
          )}
          {overwrite && (
            <label className="block space-y-1 rounded-md bg-warning/10 px-3 py-2 text-warning">
              <span>{localize("将覆盖正在使用的命名空间 {ns}。输入命名空间名称确认：", "This overwrites the namespace {ns} in use. Type its name to confirm:", { ns: namespace })}</span>
              <Input className={`w-auto ${field}`} value={typed} onChange={(event) => setTyped(event.target.value)} />
            </label>
          )}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={busy || !/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(namespace) || (overwrite && typed !== namespace)} onClick={start}>{localize("开始恢复", "Restore")}</Button>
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
      {last ? localize("上次 {time}：", "Last {time}: ", { time: when(last.createdAt) }) : schedule.lastRun && !schedule.lastRun.startsWith("0001") ? localize("上次 {time}", "Last {time}", { time: when(schedule.lastRun) }) : localize("还没运行过", "Not run yet")}
      {last && <span className={last.state === "failed" ? "text-destructive" : last.state === "done" ? "text-success" : ""}>{last.state === "done" ? localize("成功", "succeeded") : last.state === "failed" ? localize("失败", "failed") + (last.error ? `（${last.error}）` : "") : localize("进行中", "running")}</span>}
      {schedule.enabled && schedule.nextRun ? localize(" · 下次 {time}", " · next {time}", { time: when(schedule.nextRun) }) : ""}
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
      toast(localize("保存失败", "Save failed"), errorMessage(reason, t));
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
      toast(localize("删除失败", "Delete failed"), errorMessage(reason, t));
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{schedule ? localize("编辑定时备份", "Edit schedule") : localize("添加定时备份", "Add schedule")}</DialogTitle>
          <DialogDescription>{localize("超过保留份数时自动删除最旧的定时备份；手动备份不受影响。", "Older scheduled backups beyond the count are deleted; manual backups are kept.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <label className="block space-y-1 sm:col-span-2"><span className="font-medium">{localize("命名空间", "Namespace")}</span><NamespaceSelect cluster={cluster} value={namespace} onChange={setNamespace} /></label>
          <label className="block space-y-1"><span className="font-medium">{localize("频率", "Every")}</span>
            <Select className={`w-auto ${field}`} value={everyHours} onChange={(event) => setEveryHours(Number(event.target.value))}>
              {[[6, localize("6 小时", "6 hours")], [12, localize("12 小时", "12 hours")], [24, localize("每天", "Day")], [168, localize("每周", "Week")]].map(([value, label]) => <option key={value} value={value}>{label}</option>)}
            </Select>
          </label>
          {everyHours >= 24 && <label className="block space-y-1"><span className="font-medium">{localize("时间", "At")}</span><Input className={`w-auto ${field}`} type="time" value={at} onChange={(event) => setAt(event.target.value)} /></label>}
          <label className="block space-y-1"><span className="font-medium">{localize("保留份数", "Keep")}</span><Input className={`w-auto ${field}`} type="number" min={1} max={365} value={keep} onChange={(event) => setKeep(Number(event.target.value) || 1)} /></label>
          <label className="block space-y-1"><span className="font-medium">{localize("保存到", "Save to")}</span><TargetSelect targets={targets} value={target} onChange={setTarget} /></label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={quiesce} onChange={(event) => setQuiesce(event.target.checked)} />{localize("备份时暂停负载", "Stop the workloads during the backup")}</label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={snapshot} onChange={(event) => setSnapshot(event.target.checked)} />{localize("同时创建存储快照（存储驱动支持时）", "Also take volume snapshots (where supported)")}</label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={enabled} onChange={(event) => setEnabled(event.target.checked)} />{localize("启用", "Enabled")}</label>
        </DialogBody>
        <DialogFooter>
          {schedule && <Button variant="ghost" className="mr-auto text-destructive" onClick={remove}>{localize("删除计划", "Delete")}</Button>}
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={!namespace || busy} onClick={save}>{localize("保存", "Save")}</Button>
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
      toast(localize("已保存，测试写入成功", "Saved; a test write succeeded"));
      onClose();
    } catch (reason) {
      toast(localize("保存失败", "Save failed"), errorMessage(reason, t));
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
      toast(localize("删除失败", "Delete failed"), errorMessage(reason, t));
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{target ? localize("编辑备份位置", "Edit location") : localize("添加 S3 / MinIO", "Add S3 / MinIO")}</DialogTitle>
          <DialogDescription>{localize("保存时会写入并删除一个测试文件。密钥加密保存，之后不再显示。", "Saving writes and deletes a test object. The secret is stored encrypted and not shown again.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <label className="block space-y-1"><span className="font-medium">{localize("名称", "Name")}</span><Input className={`w-auto ${field}`} value={form.name} onChange={(event) => set({ name: event.target.value })} /></label>
          <label className="block space-y-1"><span className="font-medium">{localize("地址", "Endpoint")}</span><Input className={`w-auto ${field}`} value={form.endpoint} onChange={(event) => set({ endpoint: event.target.value.trim() })} placeholder="https://minio.example.com" /></label>
          <label className="block space-y-1"><span className="font-medium">{localize("存储桶", "Bucket")}</span><Input className={`w-auto ${field}`} value={form.bucket} onChange={(event) => set({ bucket: event.target.value.trim() })} /></label>
          <label className="block space-y-1"><span className="font-medium">{localize("区域（可选）", "Region (optional)")}</span><Input className={`w-auto ${field}`} value={form.region} onChange={(event) => set({ region: event.target.value.trim() })} placeholder="us-east-1" /></label>
          <label className="block space-y-1"><span className="font-medium">{localize("路径前缀", "Prefix")}</span><Input className={`w-auto ${field}`} value={form.prefix} onChange={(event) => set({ prefix: event.target.value.trim() })} /></label>
          <label className="block space-y-1"><span className="font-medium">Access Key</span><Input className={`w-auto ${field}`} autoComplete="off" value={form.accessKey} onChange={(event) => set({ accessKey: event.target.value.trim() })} /></label>
          <label className="block space-y-1 sm:col-span-2"><span className="font-medium">Secret Key</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={form.secretKey} onChange={(event) => set({ secretKey: event.target.value })} placeholder={target ? localize("不修改请留空", "leave empty to keep") : ""} /></label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={form.pathStyle} onChange={(event) => set({ pathStyle: event.target.checked })} />{localize("路径方式访问（MinIO 选这个；阿里云 OSS、腾讯云 COS 取消）", "Path-style addressing (MinIO: on; Aliyun OSS / Tencent COS: off)")}</label>
        </DialogBody>
        <DialogFooter>
          {target && <Button variant="ghost" className="mr-auto text-destructive" onClick={remove}>{localize("删除", "Delete")}</Button>}
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={busy || !form.name || !form.bucket || !form.accessKey || (!target && !form.secretKey)} onClick={save}>{localize("测试并保存", "Test and save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
