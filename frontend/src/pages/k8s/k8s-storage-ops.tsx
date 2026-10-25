import { useEffect, useState } from "react";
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
import { useSession } from "./k8s-data";
import { age, meta, type K8sCluster, type K8sObject } from "./k8s-format";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type MigrationCheck = { sourceBytes: number; measured: boolean; copySeconds: number; downtimeSeconds: number; network: boolean; targetClass: string; nodes: string[]; findings: Array<{ code: string; zh: string; en: string }>; blocked: boolean };

export type Task = { id: string; kind: string; title: string; state: string; step: number; steps: string[]; log: string[]; error?: string; createdAt: string; updatedAt: string };

/** Grow a claim in place (when its storage class allows it). */
export function ExpandDialog({ cluster, claim, onClose }: { cluster: K8sCluster; claim: K8sObject; onClose: () => void }) {
  const current = claim.status?.capacity?.storage || claim.spec?.resources?.requests?.storage || "";
  const [size, setSize] = useState(current);
  const [review, setReview] = useState(false);
  const target = { namespace: meta(claim).namespace || "", name: meta(claim).name || "" };
  if (review) return (
    <ChangeReview title={localize("扩容 {name}：{from} → {to}", "Expand {name}: {from} → {to}", { name: target.name, from: current, to: size })}
      description={localize("存储只能扩大不能缩小。有的存储驱动需要重启使用它的 Pod 才会生效。", "Volumes can grow but not shrink; some drivers apply it when the pod restarts.")}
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
        <DialogHeader><DialogTitle>{localize("扩容存储", "Expand volume")}</DialogTitle><DialogDescription>{localize("当前容量 {size}", "Current size {size}", { size: current })}</DialogDescription></DialogHeader>
        <DialogBody>
          <label className="block space-y-1 text-sm"><span className="font-medium">{localize("新容量", "New size")}</span><input className={field} value={size} onChange={(event) => setSize(event.target.value.trim())} placeholder="20Gi" /></label>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={!size || size === current} onClick={() => setReview(true)}>{localize("预览变更", "Preview")}</Button>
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
      setExported(localize("备份已开始（数据库按导出方式备份）。备份完成后才能开始迁移，可以在“备份”页查看进度。", "The backup started (databases are exported). The migration can start once it finishes; see the Backups tab."));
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
          <DialogTitle>{localize("更换存储 / 迁移数据", "Move to other storage")}</DialogTitle>
          <DialogDescription>{localize("负载会暂停（副本数调为 0），复制并校验数据后切换到新存储，再恢复副本数。旧存储默认保留，确认无误后再删除。", "The workload is paused, data is copied and verified, the workload switches to the new storage and is resumed. The old claim is kept.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          {task ? <TaskView cluster={cluster} taskId={task.id} /> : (
            <>
              {volumes.length === 0 ? <p className="text-muted-foreground">{localize("这个负载没有挂载存储申请。", "This workload mounts no claims.")}</p> : (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                  <label className="block space-y-1"><span className="font-medium">{statefulSet ? localize("存储模板", "Claim template") : localize("卷", "Volume")}</span>
                    <select className={field} value={volume} onChange={(event) => setVolume(event.target.value)}>{volumes.map((name) => <option key={name}>{name}</option>)}</select></label>
                  <label className="block space-y-1"><span className="font-medium">{localize("目标存储类型", "Target class")}</span>
                    <select className={field} value={targetClass} onChange={(event) => setTargetClass(event.target.value)}>
                      <option value="">{localize("默认", "Default")}</option>
                      {(storage.data?.classes || []).map((item) => <option key={item.name} value={item.name}>{item.name} · {item.provisioner}</option>)}
                    </select></label>
                  <label className="block space-y-1"><span className="font-medium">{localize("新容量", "New size")}</span><input className={field} value={size} onChange={(event) => setSize(event.target.value.trim())} /></label>
                  <label className="block space-y-1"><span className="font-medium">{localize("目标节点", "Target node")}</span>
                    <select className={field} value={targetNode} onChange={(event) => setTargetNode(event.target.value)}>
                      <option value="">{localize("不指定", "Any")}</option>
                      {(check?.nodes || []).map((node) => <option key={node} value={node}>{node}</option>)}
                    </select></label>
                  <label className="block space-y-1 sm:col-span-2"><span className="font-medium">{localize("开始时间（留空立即开始）", "Start at (empty: now)")}</span>
                    <input type="datetime-local" className={field} value={startAt} onChange={(event) => setStartAt(event.target.value)} /></label>
                </div>
              )}
              <div className="space-y-1.5">
                <label className="flex items-center gap-2"><input type="checkbox" checked={copyData} onChange={(event) => setCopyData(event.target.checked)} />{localize("复制现有数据（取消则换成一块空存储）", "Copy the existing data (otherwise the new storage starts empty)")}</label>
                {copyData && <label className="flex items-center gap-2"><input type="checkbox" checked={checksum} onChange={(event) => setChecksum(event.target.checked)} />{localize("逐文件校验和（更慢，更可靠；默认核对文件数和大小）", "Compare file checksums (slower; file count and size are always checked)")}</label>}
              </div>
              <div className="space-y-1 rounded-md bg-muted px-3 py-2 text-xs">
                {check && check.sourceBytes > 0
                  ? localize("当前数据约 {size}，预计停机 {m} 分钟左右{how}。", "About {size} of data; expect roughly {m} minutes of downtime{how}.", { size: `${Math.round(check.sourceBytes / 1024 / 1024)} MB`, m: minutes, how: check.network ? localize("（跨节点网络复制）", " (copied over the network)") : "" })
                  : localize("无法获取实际用量；停机时间取决于数据量。", "Data size unknown; downtime depends on the amount of data.")}
                {check?.findings.map((finding, index) => (
                  <p key={index} className={finding.code.startsWith("BLOCK_") ? "text-destructive" : "text-amber-700 dark:text-amber-400"}>{localize(finding.zh, finding.en)}</p>
                ))}
                {statefulSet ? localize(" 每个副本单独复制；旧的有状态负载会以保留 Pod 的方式删除，再用新存储模板重建。", " Each replica is copied; the StatefulSet is recreated with the new claim template.") : ""}
              </div>
              {database && (
                <div className="flex flex-wrap items-center gap-2 rounded-md border border-dashed px-3 py-2 text-xs">
                  <span className="min-w-0 flex-1">{exported || localize("这是数据库，迁移前建议先备份整个项目（数据库会用自带工具导出，恢复更可靠）。", "This is a database: back up the project first (databases are exported with their own tools, which restores more reliably).")}</span>
                  {admin && !exported && <Button size="sm" variant="outline" disabled={busy} onClick={exportFirst}>{localize("先备份项目", "Back up first")}</Button>}
                </div>
              )}
              {error && <p className="rounded-md bg-destructive/10 px-3 py-2 text-destructive">{error}</p>}
            </>
          )}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>{task ? localize("在后台继续", "Keep running in background") : localize("取消", "Cancel")}</Button>
          {!task && <Button disabled={!volume || !size || busy || Boolean(check?.blocked)} onClick={start}>{busy ? localize("正在开始…", "Starting…") : startAt ? localize("预约迁移", "Schedule") : localize("开始迁移", "Start")}</Button>}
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
  if (!task) return <p className="text-sm text-muted-foreground">{localize("加载中…", "Loading…")}</p>;
  const act = async (action: "cancel" | "resume") => {
    try {
      await v8Api.runK8sTaskAction(cluster.id, task.id, action);
      tasks.reload();
    } catch (reason) {
      toast(localize("操作失败", "Failed"), errorMessage(reason, t));
    }
  };
  const badge = stateBadge(task.state);
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant={badge.variant}>{localize(badge.zh, badge.en)}</Badge>
        <span className="font-medium">{task.title}</span>
        {task.state === "running" && <Button size="sm" variant="outline" className="ml-auto" onClick={() => act("cancel")}>{localize("取消（安全时回退）", "Cancel (rolls back while safe)")}</Button>}
        {task.state === "failed" && <Button size="sm" className="ml-auto" onClick={() => act("resume")}>{localize("继续执行", "Resume")}</Button>}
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
      <pre className="max-h-48 overflow-auto rounded-md bg-muted/60 p-2 font-mono text-[11px] leading-5">{task.log.join("\n")}</pre>
    </div>
  );
}

/** All long tasks of a cluster. */
export function TaskList({ cluster }: { cluster: K8sCluster }) {
  const tasks = useV8Query(`k8s-tasks:${cluster.id}`, async (signal) => ((await v8Api.listK8sTasks(cluster.id, { signal })).tasks || []) as Task[], [cluster.id], { staleWhileRevalidate: true });
  const [open, setOpen] = useState<string | null>(null);
  if (!tasks.data?.length) return <p className="py-6 text-center text-sm text-muted-foreground">{localize("还没有长任务（存储迁移等会出现在这里）", "No long tasks yet (storage migrations appear here)")}</p>;
  return (
    <ul className="space-y-2">
      {tasks.data.map((task) => {
        const badge = stateBadge(task.state);
        return (
          <li key={task.id} className="rounded-lg border p-3 text-sm">
            <button type="button" className="flex w-full flex-wrap items-center gap-2 text-left" onClick={() => setOpen(open === task.id ? null : task.id)}>
              <Badge variant={badge.variant}>{localize(badge.zh, badge.en)}</Badge>
              <span className="font-medium">{task.title}</span>
              <span className="ml-auto text-xs text-muted-foreground">{Math.min(task.step + 1, task.steps.length)}/{task.steps.length} · {age(task.updatedAt)}</span>
            </button>
            {open === task.id && <div className="mt-3"><TaskView cluster={cluster} taskId={task.id} /></div>}
          </li>
        );
      })}
    </ul>
  );
}
