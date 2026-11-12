import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, Check, Download, FolderInput, HardDrive, KeyRound, Loader2, Network, Play, Plus, RefreshCw, RotateCw, Server, Square, TerminalSquare, Trash2, X } from "lucide-react";
import { v8Api, v8VMLabConsoleURL } from "@/api/v8";
import type { V8CredentialPublic, V8VMLabCreateRequest, V8VMLabImage, V8VMLabInstance, V8VMLabNetwork } from "@/api/generated/v8";
import { PageBarActions } from "@/components/page-bar-actions";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useToast } from "@/components/ui/toast";
import { ConsoleDock, binaryLink, useConsoleTabs } from "@/components/vmlab/console-dock";
import { TaskCenter, type LabTask } from "@/components/vmlab/task-center";
import { DetailHeader, DetailTabs, Facts, LabWorkspace, Section, useStoredTab, type LabAction, type MachineStatus, type WorkspaceRow } from "@/components/vmlab/workspace";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { v8WebSocketURL } from "@/lib/network";
import { createRequestId } from "@/lib/request-id";
import { cn } from "@/lib/utils";
import { VMPowerRequests } from "@/lib/vm-power-request";
import { useAppStore } from "@/stores/app-store";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

// The panel server's own KVM lab, on the same list and detail as the lab on
// this computer. Machines run on the panel server through libvirt; every
// long step is a Task Center task.

type ServerTask = { id: string; status: string; progress: number; sourceId?: string; name?: string; message?: string; errorMessage?: string; createdAt?: string };

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}

function taskOf(value: unknown): ServerTask | undefined {
  const item = record(value);
  if (typeof item.id !== "string" || typeof item.status !== "string") return undefined;
  const progress = Number(item.progress);
  return {
    id: item.id, status: item.status, progress: Number.isFinite(progress) ? Math.max(0, Math.min(100, progress)) : 0,
    sourceId: typeof item.sourceId === "string" ? item.sourceId : undefined, name: typeof item.name === "string" ? item.name : undefined,
    message: typeof item.message === "string" ? item.message : undefined, errorMessage: typeof item.errorMessage === "string" ? item.errorMessage : undefined,
    createdAt: typeof item.createdAt === "string" ? item.createdAt : undefined,
  };
}

function requireSuccess<T extends { success?: boolean }>(response: T, message: string) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function gib(bytes: number) {
  if (!Number.isFinite(bytes) || bytes <= 0) return "—";
  const value = bytes / 1024 ** 3;
  return `${value.toFixed(value < 10 ? 1 : 0)} GiB`;
}

const finished = ["success", "failed", "cancelled", "interrupted"];
const running = (state: string) => state === "running" || state === "ready";

function statusOf(item: V8VMLabInstance): MachineStatus {
  if (running(item.state)) return "running";
  if (item.state === "stopped") return "stopped";
  if (["reserved", "provisioning", "deleting"].includes(item.state)) return "busy";
  if (item.state === "retained") return "offline";
  return "error";
}

function Meter({ label, value, percent, title }: { label: string; value: string; percent?: number; title?: string }) {
  const level = percent === undefined ? "" : percent >= 90 ? "bg-destructive" : percent >= 75 ? "bg-warning" : "bg-primary";
  return (
    <div className="min-w-0 space-y-1" title={title}>
      <div className="flex items-baseline justify-between gap-1 text-micro"><span className="text-muted-foreground">{label}</span><span className="num truncate font-medium">{value}</span></div>
      <div className="h-1 rounded-full bg-muted">{percent !== undefined && <div className={cn("h-1 rounded-full", level)} style={{ width: `${Math.max(2, Math.min(100, percent))}%` }} />}</div>
    </div>
  );
}

export function ServerVMLab({ onNavigate }: { onNavigate: (path: string) => void }) {
  const [confirm, confirmDialog] = useConfirm();
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const { setSelectedHostId } = useAppStore();
  const [powerRequests] = useState(() => {
    try { return new VMPowerRequests(window.sessionStorage); } catch { return new VMPowerRequests(); }
  });
  const [, refreshPowerRequests] = useState(0);
  const [acting, setActing] = useState("");
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const [grouping, setGrouping] = useState<string[] | null>(null);
  const [tab, setTab] = useStoredTab("server-panel-vmlab-server-tab", "machines");
  const [selected, setSelected] = useState(() => { try { return window.localStorage.getItem("server-panel-vmlab-server-selected") || ""; } catch { return ""; } });
  const select = useCallback((id: string) => {
    setSelected(id);
    try { window.localStorage.setItem("server-panel-vmlab-server-selected", id); } catch { /* not kept */ }
  }, []);
  const consoles = useConsoleTabs();
  const dockRef = useRef<HTMLDivElement>(null);

  const session = useV8Query("current-session", (signal) => v8Api.getCurrentSession({ signal }).then((response) => requireSuccess(response, t("vmlab.operationFailed"))), [], { cacheTtlMs: 15_000 });
  const capacity = useV8Query("vmlab-capacity", (signal) => v8Api.getVMLabCapacity({ signal }).then((response) => requireSuccess(response, t("vmlab.capacityUnavailable"))), [], { cacheTtlMs: 5_000, retry: 0 });
  // A panel without KVM answers "off" once; the other lists are not asked for.
  const labOff = Boolean(capacity.error && /is off on this server/i.test(String(capacity.error.message)));
  const labReady = Boolean(capacity.data || (capacity.error && !labOff));
  const networks = useV8Query("vmlab-networks", (signal) => v8Api.listVMLabNetworks({ signal }).then((response) => requireSuccess(response, t("vmlab.operationFailed"))), [], { cacheTtlMs: 5_000, enabled: labReady });
  const credentials = useV8Query("vmlab-credentials", (signal) => v8Api.listCredentials({ signal }).then((response) => requireSuccess(response, t("vmlab.operationFailed"))), [], { cacheTtlMs: 10_000, enabled: labReady });
  const images = useV8Query("vmlab-images", (signal) => v8Api.listVMLabImages({ signal }).then((response) => requireSuccess(response, t("vmlab.operationFailed"))), [], { cacheTtlMs: 5_000, enabled: labReady });
  const instances = useV8Query("vmlab-instances", (signal) => v8Api.listVMLabInstances({ signal }).then((response) => requireSuccess(response, t("vmlab.operationFailed"))), [], { cacheTtlMs: 3_000, retry: 0, enabled: labReady });
  const taskList = useV8Query("vmlab-tasks", (signal) => v8Api.listTasks({ signal, query: { source: "vmlab", limit: 100 } }).then((response) => requireSuccess(response, t("vmlab.operationFailed"))), [], { cacheTtlMs: 2_000, retry: 0, enabled: labReady });

  const tasks = (taskList.data?.tasks || []).map(taskOf).filter((task): task is ServerTask => Boolean(task));
  const active = tasks.some((task) => !finished.includes(task.status));
  const reloadAll = useCallback(() => { images.reload(); instances.reload(); capacity.reload(); networks.reload(); credentials.reload(); taskList.reload(); }, [images.reload, instances.reload, capacity.reload, networks.reload, credentials.reload, taskList.reload]);

  // Follow the tasks; when one ends, everything it touched is read again.
  const runningIds = useRef(new Set<string>());
  useEffect(() => {
    const now = new Set(tasks.filter((task) => !finished.includes(task.status)).map((task) => task.id));
    const ended = [...runningIds.current].filter((id) => !now.has(id));
    runningIds.current = now;
    if (ended.length) {
      for (const id of ended) {
        const task = tasks.find((item) => item.id === id);
        if (task?.status === "failed" || task?.status === "interrupted") toast(tx("没有完成", "Did not finish"), task.errorMessage || task.message || task.name || "");
        else if (task?.status === "success") toast(tx("已完成", "Done"), task.name || "");
      }
      images.reload(); instances.reload(); capacity.reload(); networks.reload();
    }
  }, [tasks, toast, tx, images.reload, instances.reload, capacity.reload, networks.reload]);
  useEffect(() => {
    if (!labReady) return;
    const timer = window.setInterval(() => { taskList.reload(); if (active) instances.reload(); }, active ? 2_000 : 10_000);
    return () => window.clearInterval(timer);
  }, [labReady, active, taskList.reload, instances.reload]);

  const actorId = String(record(session.data?.user).id || "");
  const role = String(record(session.data?.user).role || "");
  const isAdmin = role === "admin";
  const canCreate = isAdmin || role === "member";
  useEffect(() => {
    if (!actorId) return;
    for (const task of tasks) if (finished.includes(task.status)) powerRequests.settled(actorId, task);
    refreshPowerRequests((value) => value + 1);
  }, [tasks, actorId, powerRequests]);

  const run = async (key: string, work: () => Promise<unknown>, done?: string) => {
    setActing(key);
    setError("");
    try {
      await work();
      if (done) toast(done, "");
      return true;
    } catch (failure) {
      const message = failure instanceof Error && failure.message === "POWER_RESULT_PENDING" ? t("vmlab.powerResultPending") : errorMessage(failure, t);
      setError(message);
      toast(tx("操作失败", "Failed"), message);
      return false;
    } finally {
      setActing("");
      instances.reload();
      capacity.reload();
      taskList.reload();
    }
  };

  const items: V8VMLabInstance[] = (instances.data?.instances || []).filter((item) => item.state !== "deleted");
  const byId = new Map(items.map((item) => [item.id, item]));
  const imageItems: V8VMLabImage[] = images.data?.images || [];
  const networkItems: V8VMLabNetwork[] = networks.data?.networks || [];
  const credentialItems: V8CredentialPublic[] = credentials.data?.credentials || [];
  const labUnavailable = labOff || Boolean(capacity.error && instances.error && /unavailable/i.test(String(capacity.error.message)));

  const header = (
    <header className="flex flex-wrap items-start justify-between gap-3">
      <div>
        <p className="text-2xl font-semibold tracking-tight">{t("vmlab.title")}</p>
        <p className="mt-1 text-sm text-muted-foreground">{t("vmlab.description")}</p>
      </div>
      <PageBarActions>
        <Button variant="outline" size="sm" onClick={reloadAll}><RefreshCw className="h-4 w-4" />{t("vmlab.refresh")}</Button>
      </PageBarActions>
    </header>
  );
  if (labUnavailable) {
    return (
      <div className="space-y-5">
        {header}
        <Card><CardContent className="flex items-start gap-3 p-5">
          <AlertTriangle className="mt-0.5 h-5 w-5 shrink-0 text-amber-500" />
          <div className="space-y-1 text-sm">
            <p className="font-medium">{tx("此服务器未启用虚拟机实验室", "The VM lab is not available on this server")}</p>
            <p className="text-muted-foreground">{tx("虚拟机实验室需要面板所在服务器支持 KVM 硬件虚拟化（/dev/kvm），并运行 VM 执行器服务。多数云服务器不开放嵌套虚拟化，可在物理机或支持嵌套虚拟化的实例上部署面板后使用。", "The VM lab needs KVM hardware virtualization (/dev/kvm) and the VM executor service on the panel server. Most cloud servers do not expose nested virtualization; use a physical host or an instance that supports it.")}</p>
          </div>
        </CardContent></Card>
      </div>
    );
  }

  const openConsole = (item: V8VMLabInstance) => {
    consoles.open({ key: item.id, title: item.name, subtitle: tx("串口", "Serial"), link: binaryLink(v8WebSocketURL(v8VMLabConsoleURL(item.id)), t("vmlab.serialConsoleNote")) });
    window.setTimeout(() => dockRef.current?.scrollIntoView({ block: "nearest", behavior: "smooth" }), 50);
  };
  const power = (item: V8VMLabInstance, operation: "start" | "stop" | "restart") => run(`${item.id}:${operation}`, async () => {
    if (!actorId) throw new Error(t("vmlab.operationFailed"));
    const payload = { idempotencyKey: powerRequests.begin(actorId, item.id, operation, createRequestId) };
    const response = requireSuccess(operation === "start" ? await v8Api.startVMLabInstance(item.id, payload) : operation === "restart" ? await v8Api.restartVMLabInstance(item.id, payload) : await v8Api.stopVMLabInstance(item.id, payload), t("vmlab.operationFailed"));
    const next = taskOf(response.task);
    if (!next) throw new Error(t("vmlab.operationFailed"));
    powerRequests.accepted(actorId, item.id, next.id);
  }, operation === "start" ? t("vmlab.startSubmitted") : operation === "restart" ? t("vmlab.restartSubmitted") : t("vmlab.stopSubmitted"));
  const reconcile = (item: V8VMLabInstance) => run(`${item.id}:reconcile`, async () => { requireSuccess(await v8Api.reconcileVMLabInstance(item.id), t("vmlab.operationFailed")); }, t("vmlab.reconciled"));
  const remove = async (item: V8VMLabInstance, mode: "keep-disks" | "purge", asked = false) => {
    if (!asked && !await confirm(mode === "purge" ? t("vmlab.confirmPurge", { name: item.name }) : t("vmlab.confirmKeepDisks", { name: item.name }), { destructive: true })) return false;
    consoles.close(item.id);
    return run(`${item.id}:delete`, async () => { requireSuccess(await v8Api.deleteVMLabInstance(item.id, { mode, confirm: true, idempotencyKey: createRequestId() }), t("vmlab.operationFailed")); }, mode === "purge" ? t("vmlab.purgeSubmitted") : t("vmlab.keepDisksSubmitted"));
  };
  const workspaceHost = async (item: V8VMLabInstance, action: "remove" | "restore") => {
    if (!await confirm(action === "remove" ? t("vmlab.confirmRemoveHost", { name: item.name }) : t("vmlab.confirmRestoreHost", { name: item.name }))) return;
    void run(`${item.id}:host`, async () => { requireSuccess(await v8Api.manageVMLabWorkspaceHost(item.id, { action, confirm: true }), t("vmlab.operationFailed")); }, action === "remove" ? t("vmlab.hostRemoved") : t("vmlab.hostRestored"));
  };

  const actionsOf = (item: V8VMLabInstance) => {
    const busy = Boolean(acting) || statusOf(item) === "busy";
    const on = running(item.state);
    const primary: LabAction[] = [];
    const recovery = actorId ? powerRequests.recovery(actorId, item.id) : undefined;
    if (recovery) primary.push({ key: "resume-power", label: t("vmlab.resumePower"), icon: <RefreshCw className="h-4 w-4" />, tone: "primary", disabled: busy, run: () => void power(item, recovery.operation) });
    if (item.state === "stopped") primary.push({ key: "start", label: tx("开机", "Start"), icon: <Play className="h-4 w-4" />, tone: "primary", disabled: busy, hint: tx("开机并打开串口控制台看启动过程", "Starts it and opens the serial console to watch it boot"), run: () => void power(item, "start").then((ok) => { if (ok) openConsole(item); }) });
    if (on || item.state === "orphaned") primary.push({ key: "console", label: tx("连接", "Connect"), icon: <TerminalSquare className="h-4 w-4" />, tone: on ? "primary" : undefined, run: () => openConsole(item) });
    if (item.state === "orphaned" && item.reconcileAvailable) primary.push({ key: "reconcile", label: t("vmlab.reconcile"), icon: <RefreshCw className="h-4 w-4" />, disabled: busy, run: () => void reconcile(item) });
    if (on) primary.push({ key: "stop", label: tx("关机", "Shut down"), icon: <Square className="h-4 w-4" />, disabled: busy, run: () => void power(item, "stop") });
    const more: LabAction[] = [];
    if (on) more.push({ key: "restart", label: tx("重启", "Restart"), icon: <RotateCw className="h-4 w-4" />, disabled: busy, run: () => void power(item, "restart") });
    if (item.state === "ready" && item.hostId) more.push({ key: "workspace", label: t("vmlab.openWorkspace"), icon: <Server className="h-4 w-4" />, run: () => { setSelectedHostId(item.hostId); onNavigate(`/hosts/${encodeURIComponent(item.hostId)}/overview`); } });
    if (item.hostId && !["deleting", "retained"].includes(item.state)) more.push({ key: "host-remove", label: t("vmlab.removeHostRecord"), icon: <Server className="h-4 w-4" />, disabled: busy, run: () => void workspaceHost(item, "remove") });
    if (!item.hostId && on) more.push({ key: "host-restore", label: t("vmlab.restoreHostRecord"), icon: <Server className="h-4 w-4" />, disabled: busy, run: () => void workspaceHost(item, "restore") });
    more.push({ key: "group", label: tx("设置分组", "Set group"), icon: <FolderInput className="h-4 w-4" />, run: () => setGrouping([item.id]) });
    if (!["retained", "deleting"].includes(item.state)) more.push({ key: "keep", label: t("vmlab.removeKeepDisks"), icon: <HardDrive className="h-4 w-4" />, tone: "danger", disabled: busy, run: () => void remove(item, "keep-disks") });
    if (item.state !== "deleting") more.push({ key: "purge", label: item.state === "retained" ? t("vmlab.purgeDisks") : t("vmlab.purgeVM"), icon: <Trash2 className="h-4 w-4" />, tone: "danger", disabled: busy, run: () => void remove(item, "purge") });
    return { primary, more };
  };

  const stateText = (item: V8VMLabInstance) => ({ running: tx("运行中", "Running"), ready: tx("运行中", "Running"), stopped: tx("已关机", "Stopped"), reserved: tx("排队中", "Queued"), provisioning: tx("创建中", "Creating"), deleting: tx("删除中", "Deleting"), failed: tx("失败", "Failed"), orphaned: tx("需核对", "Needs a check"), retained: t("vmlab.retainedState") } as Record<string, string>)[item.state] || item.state;
  const rows: WorkspaceRow[] = items.map((item) => ({
    id: item.id, name: item.name, status: statusOf(item), statusText: stateText(item), group: item.group, address: item.ipv4,
    subtitle: `${item.vCpu}C/${gib(item.memoryBytes)} · ${gib(item.diskBytes)}`,
    busy: acting.startsWith(item.id + ":") || statusOf(item) === "busy",
    attention: item.state === "orphaned" || item.state === "failed" ? item.reason || tx("需要处理", "Needs a look") : undefined,
  }));

  const centerTasks: LabTask[] = tasks.map((task) => {
    const instanceId = task.sourceId ? task.sourceId.slice(task.sourceId.lastIndexOf(":") + 1) : "";
    const machine = instanceId ? byId.get(instanceId) : undefined;
    return {
      id: task.id, title: task.name || task.sourceId || task.id,
      state: task.status === "success" ? "done" : task.status === "failed" || task.status === "interrupted" ? "failed" : task.status === "cancelled" ? "cancelled" : "running",
      progress: finished.includes(task.status) || !task.progress ? undefined : task.progress / 100,
      message: task.message, error: task.errorMessage, started: task.createdAt,
      actions: [
        ...(!finished.includes(task.status) && task.sourceId?.startsWith("image-download:") ? [{ key: "cancel", label: t("vmlab.cancel"), run: () => void run("task", async () => { requireSuccess(await v8Api.cancelTask(task.id), t("vmlab.operationFailed")); }) }] : []),
        ...(["failed", "interrupted", "cancelled"].includes(task.status) && task.sourceId?.startsWith("image-download:") ? [{ key: "retry", label: t("vmlab.retry"), tone: "primary" as const, run: () => void run("task", async () => { requireSuccess(await v8Api.retryTask(task.id), t("vmlab.operationFailed")); }) }] : []),
        ...(machine ? [{ key: "open", label: tx("查看虚拟机", "Open the machine"), run: () => { setTab("machines"); select(machine.id); } }] : []),
      ],
    };
  });

  const cap = capacity.data?.capacity;
  const cpuUsable = cap ? cap.cpuTotal - cap.cpuHostReserve : 0;
  const memUsable = cap ? cap.memoryTotalBytes - cap.memoryHostReserveBytes : 0;
  const diskUsable = cap ? cap.diskTotalBytes - cap.diskHostReserveBytes : 0;
  const executorReady = Boolean(capacity.data?.executorReady);
  const groups = [...new Set(items.map((item) => item.group || "").filter(Boolean))];

  return (
    <div className="space-y-4">
      {confirmDialog}
      {header}
      <div className="flex flex-wrap items-center gap-3 rounded-xl border bg-card p-3">
        {cap ? (
          <div className="grid min-w-0 flex-1 grid-cols-3 gap-3 sm:max-w-xl">
            <Meter label="CPU" value={`${cap.cpuCommitted} / ${cpuUsable}`} percent={cpuUsable ? (cap.cpuCommitted / cpuUsable) * 100 : undefined} title={tx("已分配给虚拟机 / 可分配（已扣除留给服务器的部分）", "Given to machines / available (after the server's reserve)")} />
            <Meter label={tx("内存", "Memory")} value={`${gib(cap.memoryCommittedBytes)} / ${gib(memUsable)}`} percent={memUsable ? (cap.memoryCommittedBytes / memUsable) * 100 : undefined} />
            <Meter label={tx("硬盘", "Disk")} value={`${gib(cap.diskCommittedBytes)} / ${gib(diskUsable)}`} percent={diskUsable ? (cap.diskCommittedBytes / diskUsable) * 100 : undefined} />
          </div>
        ) : <p className="flex flex-1 items-center gap-2 text-sm text-amber-700"><AlertTriangle className="h-4 w-4 shrink-0" />{t("vmlab.capacityUnavailable")}</p>}
        <span className="text-xs text-muted-foreground">{tx("运行中 {n} / {all} 台", "{n} of {all} running", { n: items.filter((item) => running(item.state)).length, all: items.length })}</span>
        <div className="ml-auto flex flex-wrap gap-2">
          <TaskCenter tasks={centerTasks} scope="server" />
          <Button size="sm" disabled={!canCreate || !executorReady} title={!executorReady ? capacity.data?.executorReason || t("vmlab.executorUnavailable") : undefined} onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{tx("新建虚拟机", "New machine")}</Button>
        </div>
      </div>
      {capacity.data && !executorReady && <p className="flex gap-2 rounded-lg border border-warning/40 p-3 text-xs text-warning"><AlertTriangle className="h-4 w-4 shrink-0" />{capacity.data.executorReason || t("vmlab.executorUnavailable")}</p>}
      {error && <p role="alert" className="flex items-start gap-2 rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-sm text-destructive"><span className="flex-1">{error}</span><PlainButton type="button" aria-label={tx("关闭", "Dismiss")} onClick={() => setError("")}><X className="h-4 w-4" /></PlainButton></p>}
      {instances.error && <p role="alert" className="text-sm text-destructive">{errorMessage(instances.error, t)}</p>}

      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="machines">{tx("虚拟机", "Machines")} <span className="num ml-1 text-xs text-muted-foreground">{items.length}</span></TabsTrigger>
          <TabsTrigger value="images">{tx("镜像", "Images")}</TabsTrigger>
          <TabsTrigger value="access">{tx("网络与密钥", "Networks and keys")}</TabsTrigger>
        </TabsList>
        <TabsContent value="machines" className="mt-3">
          <LabWorkspace rows={rows} selectedId={selected} onSelect={select} storageKey="server-panel-vmlab-server"
            rowActions={(row) => { const item = byId.get(row.id); if (!item) return []; const { primary, more } = actionsOf(item); return [...primary, ...more]; }}
            batchActions={(ids) => {
              const chosen = ids.map((id) => byId.get(id)).filter((item): item is V8VMLabInstance => Boolean(item));
              const busy = Boolean(acting);
              const each = async (list: V8VMLabInstance[], work: (item: V8VMLabInstance) => Promise<unknown>) => { for (const item of list) await work(item); };
              return [
                { key: "start", label: tx("开机", "Start"), icon: <Play className="h-3.5 w-3.5" />, disabled: busy || !chosen.some((item) => item.state === "stopped"), run: () => void each(chosen.filter((item) => item.state === "stopped"), (item) => power(item, "start")) },
                { key: "stop", label: tx("关机", "Shut down"), icon: <Square className="h-3.5 w-3.5" />, disabled: busy || !chosen.some((item) => running(item.state)), run: () => void each(chosen.filter((item) => running(item.state)), (item) => power(item, "stop")) },
                { key: "group", label: tx("分组", "Group"), icon: <FolderInput className="h-3.5 w-3.5" />, disabled: busy, run: () => setGrouping(ids) },
                { key: "purge", label: tx("删除", "Delete"), icon: <Trash2 className="h-3.5 w-3.5" />, tone: "danger", disabled: busy, run: async () => {
                  if (!await confirm(tx("彻底删除选中的 {n} 台虚拟机和它们的硬盘？无法恢复：{names}", "Delete the {n} selected machines and their disks? This cannot be undone: {names}", { n: chosen.length, names: chosen.map((item) => item.name).join("、") }), { destructive: true, confirmLabel: tx("删除 {n} 台", "Delete {n}", { n: chosen.length }), requireText: String(chosen.length) })) return;
                  void each(chosen.filter((item) => item.state !== "deleting"), (item) => remove(item, "purge", true));
                } },
              ];
            }}
            empty={<p className="rounded-xl border border-dashed p-8 text-center text-sm text-muted-foreground">{instances.loading ? t("core.loading") : t("vmlab.noInstances")}{!instances.loading && canCreate && executorReady && <><br /><Button size="sm" className="mt-3" onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{tx("新建虚拟机", "New machine")}</Button></>}</p>}
            renderDetail={(id) => {
              const item = byId.get(id)!;
              const actions = actionsOf(item);
              const instanceTasks = centerTasks.filter((task) => tasks.find((source) => source.id === task.id)?.sourceId?.endsWith(":" + item.id));
              return (
                <div className="space-y-3">
                  <DetailHeader name={item.name} status={statusOf(item)} statusText={stateText(item)} busy={statusOf(item) === "busy"}
                    badges={item.group ? <Badge variant="outline">{item.group}</Badge> : undefined}
                    subtitle={<>{item.imageId} · {item.vCpu} vCPU · {gib(item.memoryBytes)} · {gib(item.diskBytes)}{item.ipv4 ? ` · ${item.ipv4}` : ""}</>}
                    primary={actions.primary} more={actions.more} />
                  <DetailTabs storageKey="server-panel-vmlab-server-detail" tabs={[
                    { key: "overview", label: tx("概览", "Overview"), content: (
                      <div className="space-y-3">
                        {item.reason && <p className={cn("rounded-lg border p-3 text-sm", statusOf(item) === "error" ? "border-destructive/40 text-destructive" : "text-muted-foreground")}>{item.reason}</p>}
                        <Section title={tx("配置", "Configuration")}>
                          <Facts items={[
                            { label: tx("镜像", "Image"), value: item.imageId },
                            { label: tx("CPU / 内存", "CPUs / memory"), value: `${item.vCpu} vCPU · ${gib(item.memoryBytes)}` },
                            { label: tx("系统盘", "System disk"), value: gib(item.diskBytes) },
                            { label: tx("网络", "Network"), value: `${item.networkId}${item.ipv4 ? ` · ${item.ipv4}` : ""}` },
                            { label: tx("主机工作区", "Host workspace"), value: item.hostId ? <PlainButton type="button" className="text-primary hover:underline" onClick={() => { setSelectedHostId(item.hostId); onNavigate(`/hosts/${encodeURIComponent(item.hostId)}/overview`); }}>{t("vmlab.openWorkspace")}</PlainButton> : tx("没有", "None") },
                            { label: tx("创建时间", "Created"), value: new Date(item.createdAt).toLocaleString() },
                          ]} />
                          {item.note && <p className="mt-3 whitespace-pre-wrap rounded-lg bg-muted/40 p-2 text-sm">{item.note}</p>}
                        </Section>
                      </div>
                    ) },
                    { key: "console", label: tx("控制台", "Console"), content: (
                      <Section title={t("vmlab.serialConsole")}>
                        <p className="text-sm text-muted-foreground">{t("vmlab.serialConsoleNote")}</p>
                        <Button className="mt-3" disabled={!(running(item.state) || item.state === "orphaned")} onClick={() => openConsole(item)}><TerminalSquare className="h-4 w-4" />{t("vmlab.openConsole")}</Button>
                      </Section>
                    ) },
                    { key: "settings", label: tx("设置", "Settings"), content: <LabelForm key={item.id} item={item} onSaved={() => instances.reload()} /> },
                    { key: "tasks", label: tx("任务", "Tasks"), content: (
                      <Section>
                        {instanceTasks.length === 0 ? <p className="text-sm text-muted-foreground">{tx("最近没有这台虚拟机的任务。", "No recent tasks for this machine.")}</p> : (
                          <ol className="space-y-1.5">{instanceTasks.map((task) => (
                            <li key={task.id} className="flex items-start gap-2 text-sm">
                              <span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", task.state === "failed" ? "bg-destructive" : task.state === "running" ? "bg-primary" : "bg-success")} />
                              <span className="min-w-0 flex-1"><span className="font-medium">{task.title}</span>{(task.error || task.message) && <span className={cn("block text-xs", task.state === "failed" ? "text-destructive" : "text-muted-foreground")}>{task.error || task.message}</span>}</span>
                              <span className="num shrink-0 text-xs text-muted-foreground">{task.started ? new Date(task.started).toLocaleString() : ""}</span>
                            </li>
                          ))}</ol>
                        )}
                      </Section>
                    ) },
                  ]} />
                </div>
              );
            }} />
          <div ref={dockRef} className="mt-4 scroll-mb-4">
            <ConsoleDock tabs={consoles.tabs} active={consoles.active} onActive={consoles.setActive} onClose={consoles.close} onCloseAll={consoles.closeAll} />
          </div>
        </TabsContent>
        <TabsContent value="images" className="mt-3 space-y-3">
          <p className="text-sm text-muted-foreground">{t("vmlab.imageCatalogDescription")}</p>
          {images.error && <p role="alert" className="text-sm text-destructive">{errorMessage(images.error, t)}</p>}
          <div className="grid gap-3 lg:grid-cols-2">
            {imageItems.map((image) => (
              <article key={image.id} className="rounded-xl border bg-card p-4">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <h2 className="font-medium">{image.distribution} · {image.version}</h2>
                      <Badge variant={image.imported ? "success" : "secondary"}>{image.imported ? t("vmlab.imported") : image.verified ? t("vmlab.verifiedAwaitingImport") : t("vmlab.notCached")}</Badge>
                    </div>
                    <p className="mt-1 text-xs text-muted-foreground">{image.architecture} · {image.format} · {t("vmlab.minimumDisk")}: {image.minimumDiskGb} GiB</p>
                  </div>
                  <Button size="sm" disabled={Boolean(acting) || image.imported} onClick={() => void run(`image:${image.id}`, async () => { requireSuccess(await v8Api.downloadVMLabImage(image.id), t("vmlab.operationFailed")); }, t("vmlab.downloading"))}>
                    {acting === `image:${image.id}` ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}
                    {image.imported ? t("vmlab.imported") : image.verified ? t("vmlab.import") : t("vmlab.download")}
                  </Button>
                </div>
                <dl className="mt-3 grid gap-2 text-xs">
                  <div className="min-w-0"><dt className="text-muted-foreground">{t("vmlab.source")}</dt><dd className="truncate"><a className="text-primary underline" href={image.sourceUrl} target="_blank" rel="noreferrer">{image.sourceUrl}</a></dd></div>
                  <div className="min-w-0"><dt className="text-muted-foreground">{t("vmlab.checksum")}</dt><dd className="break-all font-mono">{image.sha256}</dd></div>
                </dl>
              </article>
            ))}
          </div>
        </TabsContent>
        <TabsContent value="access" className="mt-3 space-y-4">
          <NetworksSection networks={networkItems} isAdmin={isAdmin} onChanged={() => networks.reload()} />
          <CredentialSection credentials={credentialItems} canCreate={canCreate} onChanged={() => credentials.reload()} />
        </TabsContent>
      </Tabs>

      {creating && <CreateWizard images={imageItems} networks={networkItems.filter((network) => network.state !== "disabled")} credentials={credentialItems.filter((credential) => credential.configured && credential.hasPrivateKey)}
        names={items.map((item) => item.name)} onOpenAccess={() => { setCreating(false); setTab("access"); }} onClose={() => setCreating(false)}
        onCreated={(id) => { setCreating(false); setTab("machines"); select(id); reloadAll(); }} />}
      {grouping && <GroupDialog items={grouping.map((id) => byId.get(id)).filter((item): item is V8VMLabInstance => Boolean(item))} groups={groups} onClose={() => setGrouping(null)} onChanged={() => instances.reload()} />}
    </div>
  );
}

function LabelForm({ item, onSaved }: { item: V8VMLabInstance; onSaved: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [group, setGroup] = useState(item.group || "");
  const [note, setNote] = useState(item.note || "");
  const [working, setWorking] = useState(false);
  const dirty = group.trim() !== (item.group || "") || note.trim() !== (item.note || "");
  const save = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    try {
      requireSuccess(await v8Api.setVMLabLabel(item.id, { group: group.trim(), note: note.trim() }), t("vmlab.operationFailed"));
      toast(tx("已保存", "Saved"), "");
      onSaved();
    } catch (failure) {
      toast(tx("没有保存", "Not saved"), errorMessage(failure, t));
    } finally {
      setWorking(false);
    }
  };
  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  return (
    <form onSubmit={(event) => void save(event)}>
      <Section title={tx("分组与备注", "Group and note")}>
        <div className="grid gap-2 sm:grid-cols-[14rem_1fr]">
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("分组", "Group")}</span>
            <Input className={`w-auto ${field}`} maxLength={40} value={group} onChange={(event) => setGroup(event.target.value)} placeholder={tx("如：k8s、网站", "e.g. k8s, web")} /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("备注（用途、账号提示等）", "Note (what it is for, hints)")}</span>
            <Textarea className="min-h-[4.5rem] w-full rounded-lg border border-input bg-background px-2.5 py-1.5 text-sm" maxLength={500} value={note} onChange={(event) => setNote(event.target.value)} /></label>
        </div>
        <div className="mt-3 flex justify-end"><Button type="submit" disabled={!dirty || working}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存", "Save")}</Button></div>
      </Section>
    </form>
  );
}

function GroupDialog({ items, groups, onClose, onChanged }: { items: V8VMLabInstance[]; groups: string[]; onClose: () => void; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const shared = items.every((item) => (item.group || "") === (items[0]?.group || "")) ? items[0]?.group || "" : "";
  const [group, setGroup] = useState(shared);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const save = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    setError("");
    try {
      for (const item of items) requireSuccess(await v8Api.setVMLabLabel(item.id, { group: group.trim(), note: item.note || "" }), t("vmlab.operationFailed"));
      onChanged();
      onClose();
    } catch (failure) {
      setError(errorMessage(failure, t));
      onChanged();
    } finally {
      setWorking(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{tx("设置分组", "Set group")}</DialogTitle>
          <DialogDescription>{items.map((item) => item.name).join("、")}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void save(event)}>
          <Input className="h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm" maxLength={40} value={group} autoFocus onChange={(event) => setGroup(event.target.value)} placeholder={tx("分组名称；留空表示不分组", "Group name; empty for none")} />
          {groups.length > 0 && <div className="flex flex-wrap gap-1.5">{groups.map((item) => <PlainButton key={item} type="button" className={cn("rounded-full border px-2 py-0.5 text-xs", item === group ? "border-primary bg-primary/10" : "hover:bg-muted")} onClick={() => setGroup(item)}>{item}</PlainButton>)}</div>}
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={onClose}>{tx("取消", "Cancel")}</Button>
            <Button type="submit" disabled={working}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存", "Save")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function NetworksSection({ networks, isAdmin, onChanged }: { networks: V8VMLabNetwork[]; isAdmin: boolean; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [form, setForm] = useState({ id: "lab-private", cidr: "10.254.0.0/24", gateway: "10.254.0.1", poolStart: "10.254.0.100", poolEnd: "10.254.0.220" });
  const [working, setWorking] = useState(false);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    try {
      const response = requireSuccess(await v8Api.createVMLabNetwork({ ...form }), t("vmlab.operationFailed"));
      toast(t("vmlab.networkCreated"), response.network?.cidr || "");
      onChanged();
    } catch (failure) {
      toast(tx("没有创建", "Not created"), errorMessage(failure, t));
    } finally {
      setWorking(false);
    }
  };
  return (
    <Section title={<span className="flex items-center gap-2"><Network className="h-4 w-4" />{tx("网络", "Networks")}</span>}>
      {networks.length === 0 ? <p className="text-sm text-muted-foreground">{tx("还没有网络。", "No networks yet.")}</p> : (
        <ul className="space-y-1 text-sm">{networks.map((network) => <li key={network.id} className="flex flex-wrap items-center gap-2"><span className="font-medium">{network.id}</span><span className="num text-muted-foreground">{network.cidr}</span><Badge variant={network.state === "disabled" ? "secondary" : "success"}>{network.state}</Badge></li>)}</ul>
      )}
      {isAdmin && (
        <form onSubmit={(event) => void submit(event)} className="mt-3 grid gap-2 border-t pt-3 sm:grid-cols-3 xl:grid-cols-6">
          {(["id", "cidr", "gateway", "poolStart", "poolEnd"] as const).map((field) => <label key={field} className="space-y-1 text-xs"><span className="text-muted-foreground">{t(`vmlab.networkField.${field}`)}</span><Input required value={form[field]} onChange={(event) => setForm((current) => ({ ...current, [field]: event.target.value }))} className="h-9 w-full rounded-lg border bg-background px-2.5 text-sm" /></label>)}
          <div className="flex items-end"><Button type="submit" variant="outline" disabled={working}>{working ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("vmlab.addNetwork")}</Button></div>
          <p className="text-xs text-muted-foreground sm:col-span-3 xl:col-span-6">{t("vmlab.networkSafetyNote")}</p>
        </form>
      )}
    </Section>
  );
}

function CredentialSection({ credentials, canCreate, onChanged }: { credentials: V8CredentialPublic[]; canCreate: boolean; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [form, setForm] = useState({ username: "ubuntu", privateKey: "" });
  const [working, setWorking] = useState(false);
  const usable = credentials.filter((credential) => credential.configured && credential.hasPrivateKey);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    try {
      const result = requireSuccess(await v8Api.createCredential({ username: form.username.trim(), privateKey: form.privateKey }), t("vmlab.operationFailed"));
      if (!result.credential?.id || !result.credential.hasPrivateKey) throw new Error(t("vmlab.credentialSaveFailed"));
      setForm((current) => ({ ...current, privateKey: "" }));
      toast(t("vmlab.credentialSaved"), result.credential.displayName);
      onChanged();
    } catch (failure) {
      toast(tx("没有保存", "Not saved"), errorMessage(failure, t));
    } finally {
      setWorking(false);
    }
  };
  return (
    <Section title={<span className="flex items-center gap-2"><KeyRound className="h-4 w-4" />{tx("SSH 密钥", "SSH keys")}</span>}>
      {usable.length === 0 ? <p className="text-sm text-muted-foreground">{t("vmlab.sshKeyRequired")}</p> : <ul className="space-y-1 text-sm">{usable.map((credential) => <li key={credential.id}>{credential.displayName}</li>)}</ul>}
      {canCreate && (
        <form onSubmit={(event) => void submit(event)} className="mt-3 grid gap-2 border-t pt-3">
          <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("vmlab.loginUsername")}</span><Input required pattern="[A-Za-z_][A-Za-z0-9_-]{0,31}" maxLength={32} value={form.username} onChange={(event) => setForm((current) => ({ ...current, username: event.target.value }))} className="h-9 w-full max-w-xs rounded-lg border bg-background px-2.5 text-sm" /></label>
          <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("vmlab.privateKey")}</span><Textarea required rows={4} autoComplete="off" spellCheck={false} value={form.privateKey} onChange={(event) => setForm((current) => ({ ...current, privateKey: event.target.value }))} className="w-full rounded-lg border bg-background px-2.5 py-2 font-mono text-xs" /></label>
          <p className="text-xs text-muted-foreground">{t("vmlab.credentialOwnershipNote")}</p>
          <div><Button type="submit" variant="outline" disabled={working || !form.privateKey.trim()}>{working ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("vmlab.saveCredential")}</Button></div>
        </form>
      )}
    </Section>
  );
}

// CreateWizard: system, size, access, confirm; one request at the end.
function CreateWizard({ images, networks, credentials, names, onOpenAccess, onClose, onCreated }: {
  images: V8VMLabImage[]; networks: V8VMLabNetwork[]; credentials: V8CredentialPublic[]; names: string[];
  onOpenAccess: () => void; onClose: () => void; onCreated: (instanceId: string) => void;
}) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const usableImages = images.filter((image) => image.imported);
  let suggestion = "vm-lab-1";
  for (let index = 1; names.includes(suggestion); index++) suggestion = `vm-lab-${index}`;
  const [form, setForm] = useState({ name: suggestion, imageId: usableImages[0]?.id || "", vCpu: "2", memoryGiB: "2", systemDiskGiB: "20", networkId: networks[0]?.id || "", ipv4: "", credentialId: credentials[0]?.id || "", username: "ubuntu", group: "" });
  const [dataDisks, setDataDisks] = useState<Array<{ sizeGiB: string; filesystem: "ext4" | "xfs"; mountPoint: string }>>([]);
  const [step, setStep] = useState(0);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const set = (patch: Partial<typeof form>) => setForm((current) => ({ ...current, ...patch }));
  const image = images.find((item) => item.id === form.imageId);
  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  const canNext = [
    Boolean(image?.imported),
    Number(form.vCpu) >= 1 && Number(form.memoryGiB) >= 1 && Number(form.systemDiskGiB) >= (image?.minimumDiskGb || 4) && dataDisks.every((disk) => Number(disk.sizeGiB) >= 1 && /^\/(srv|mnt)\/[A-Za-z0-9._/-]+$/.test(disk.mountPoint)),
    Boolean(form.networkId && form.credentialId && /^[A-Za-z_][A-Za-z0-9_-]{0,31}$/.test(form.username.trim())),
    /^[a-z][a-z0-9-]{1,39}$/.test(form.name.trim()) && !names.includes(form.name.trim()),
  ];
  const submit = async () => {
    setWorking(true);
    setError("");
    try {
      const payload: V8VMLabCreateRequest = {
        idempotencyKey: createRequestId(), name: form.name.trim(), imageId: form.imageId, vCpu: Number(form.vCpu), memoryBytes: Number(form.memoryGiB) * 1024 ** 3,
        systemDiskBytes: Number(form.systemDiskGiB) * 1024 ** 3, dataDisks: dataDisks.map((disk) => ({ sizeBytes: Number(disk.sizeGiB) * 1024 ** 3, filesystem: disk.filesystem, mountPoint: disk.mountPoint.trim() })),
        networkId: form.networkId, ipv4: form.ipv4.trim(), credentialId: form.credentialId, username: form.username.trim(), installAgent: false, agentAutostart: false, desktop: false,
      };
      const response = requireSuccess(await v8Api.createVMLabInstance(payload), t("vmlab.operationFailed"));
      const instanceId = String(record(response.instance).id || "");
      if (form.group.trim() && instanceId) await v8Api.setVMLabLabel(instanceId, { group: form.group.trim(), note: "" }).catch(() => undefined);
      toast(t("vmlab.createSubmitted"), form.name.trim());
      onCreated(instanceId);
    } catch (failure) {
      setError(errorMessage(failure, t));
    } finally {
      setWorking(false);
    }
  };
  const steps = [tx("系统", "System"), tx("配置", "Size"), tx("网络与登录", "Network and login"), tx("确认", "Confirm")];
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{tx("新建服务器虚拟机", "New server machine")}</DialogTitle>
          <DialogDescription>{t("vmlab.createDescription")}</DialogDescription>
        </DialogHeader>
        <ol className="flex flex-wrap gap-1">
          {steps.map((label, index) => (
            <li key={label}><PlainButton type="button" disabled={index > step && !canNext.slice(0, index).every(Boolean)} onClick={() => setStep(index)}
              className={cn("flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs disabled:opacity-50", index === step ? "border-primary bg-primary/10 font-medium" : "hover:bg-muted")}>
              <span className={cn("grid h-4 w-4 place-items-center rounded-full text-micro", index < step ? "bg-success text-white" : index === step ? "bg-primary text-primary-foreground" : "bg-muted")}>{index < step ? <Check className="h-3 w-3" /> : index + 1}</span>{label}
            </PlainButton></li>
          ))}
        </ol>
        <div className="min-h-[14rem] space-y-3">
          {step === 0 && (usableImages.length === 0 ? <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">{tx("还没有可用的镜像：先在「镜像」里下载并导入一个官方镜像。", "No image is ready: download and import an official image under Images first.")}</p> : (
            <div className="grid gap-2 sm:grid-cols-2">
              {usableImages.map((item) => (
                <PlainButton key={item.id} type="button" onClick={() => set({ imageId: item.id, systemDiskGiB: String(Math.max(Number(form.systemDiskGiB), item.minimumDiskGb)) })}
                  className={cn("rounded-xl border p-3 text-left text-sm", item.id === form.imageId ? "border-primary bg-primary/5" : "hover:bg-muted")}>
                  <span className="block font-medium">{item.distribution} {item.version}</span>
                  <span className="block text-xs text-muted-foreground">{item.architecture} · {t("vmlab.minimumDisk")} {item.minimumDiskGb} GiB</span>
                </PlainButton>
              ))}
            </div>
          ))}
          {step === 1 && (<>
            <div className="grid gap-3 sm:grid-cols-3">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.vcpu")}</span><Input type="number" min={1} max={64} value={form.vCpu} onChange={(event) => set({ vCpu: event.target.value })} className={`w-auto ${field}`} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.memoryGiB")}</span><Input type="number" min={1} value={form.memoryGiB} onChange={(event) => set({ memoryGiB: event.target.value })} className={`w-auto ${field}`} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.systemDiskGiB")}</span><Input type="number" min={image?.minimumDiskGb || 4} value={form.systemDiskGiB} onChange={(event) => set({ systemDiskGiB: event.target.value })} className={`w-auto ${field}`} /></label>
            </div>
            <div className="space-y-2">
              <div className="flex items-center justify-between gap-2"><span className="text-sm font-medium">{t("vmlab.dataDisks")}</span><Button type="button" size="sm" variant="outline" disabled={dataDisks.length >= 8} onClick={() => setDataDisks((current) => [...current, { sizeGiB: "10", filesystem: "ext4", mountPoint: `/srv/data${current.length ? current.length + 1 : ""}` }])}><Plus className="h-4 w-4" />{t("vmlab.addDataDisk")}</Button></div>
              {dataDisks.map((disk, index) => (
                <div key={index} className="grid gap-2 rounded-lg border p-2 sm:grid-cols-[1fr_1fr_1fr_auto]">
                  <Input type="number" min={1} max={16384} value={disk.sizeGiB} aria-label={t("vmlab.diskSizeGiB")} onChange={(event) => setDataDisks((current) => current.map((item, at) => at === index ? { ...item, sizeGiB: event.target.value } : item))} className={`w-auto ${field}`} />
                  <Select value={disk.filesystem} aria-label={t("vmlab.filesystem")} onChange={(event) => setDataDisks((current) => current.map((item, at) => at === index ? { ...item, filesystem: event.target.value as "ext4" | "xfs" } : item))} className={`w-auto ${field}`}><option value="ext4">ext4</option><option value="xfs">XFS</option></Select>
                  <Input value={disk.mountPoint} aria-label={t("vmlab.mountPoint")} onChange={(event) => setDataDisks((current) => current.map((item, at) => at === index ? { ...item, mountPoint: event.target.value } : item))} className={`w-auto ${field}`} />
                  <Button type="button" size="sm" variant="ghost" onClick={() => setDataDisks((current) => current.filter((_, at) => at !== index))}><X className="h-4 w-4" /></Button>
                </div>
              ))}
              <p className="text-xs text-muted-foreground">{t("vmlab.dataDiskNote")}</p>
            </div>
          </>)}
          {step === 2 && (<>
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.network")}</span><Select value={form.networkId} onChange={(event) => set({ networkId: event.target.value })} className={`w-auto ${field}`}><option value="">{t("vmlab.selectNetwork")}</option>{networks.map((network) => <option key={network.id} value={network.id}>{network.id} · {network.cidr}</option>)}</Select></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.addressOptional")}</span><Input value={form.ipv4} onChange={(event) => set({ ipv4: event.target.value })} placeholder={t("vmlab.addressAutoPlaceholder")} className={`w-auto ${field}`} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.loginUsername")}</span><Input value={form.username} onChange={(event) => set({ username: event.target.value })} className={`w-auto ${field}`} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.sshKeyCredential")}</span><Select value={form.credentialId} onChange={(event) => set({ credentialId: event.target.value })} className={`w-auto ${field}`}><option value="">{t("vmlab.selectCredential")}</option>{credentials.map((credential) => <option key={credential.id} value={credential.id}>{credential.displayName}</option>)}</Select></label>
            </div>
            {(networks.length === 0 || credentials.length === 0) && <p className="text-xs text-muted-foreground">{tx("还缺网络或 SSH 密钥：", "A network or an SSH key is missing: ")}<PlainButton type="button" className="text-primary hover:underline" onClick={onOpenAccess}>{tx("去「网络与密钥」添加", "add it under Networks and keys")}</PlainButton></p>}
          </>)}
          {step === 3 && (<>
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.vmName")}</span><Input value={form.name} autoFocus onChange={(event) => set({ name: event.target.value.toLowerCase() })} className={`w-auto ${field}`} />
                {!canNext[3] && <span className="block text-xs text-destructive">{names.includes(form.name.trim()) ? tx("已有同名虚拟机", "A machine with this name exists") : tx("小写字母开头，2–40 位小写字母、数字或 -", "Starts with a letter; 2–40 lowercase letters, digits or -")}</span>}</label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("分组（可选）", "Group (optional)")}</span><Input maxLength={40} value={form.group} onChange={(event) => set({ group: event.target.value })} className={`w-auto ${field}`} /></label>
            </div>
            <dl className="grid gap-x-4 gap-y-1.5 rounded-lg border p-3 text-sm sm:grid-cols-2">
              {[
                [tx("系统", "System"), image ? `${image.distribution} ${image.version}` : "—", 0],
                [tx("配置", "Size"), `${form.vCpu} vCPU · ${form.memoryGiB} GiB · ${form.systemDiskGiB} GiB${dataDisks.length ? tx(" + {n} 块数据盘", " + {n} data disks", { n: dataDisks.length }) : ""}`, 1],
                [tx("网络", "Network"), `${form.networkId}${form.ipv4 ? ` · ${form.ipv4}` : ""}`, 2],
                [tx("登录", "Login"), form.username, 2],
              ].map(([label, value, at]) => (
                <div key={String(label)} className="flex items-baseline gap-2"><dt className="w-12 shrink-0 text-xs text-muted-foreground">{label}</dt><dd className="num min-w-0 flex-1 truncate">{value}</dd>
                  <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setStep(Number(at))}>{tx("修改", "Change")}</PlainButton></div>
              ))}
            </dl>
          </>)}
        </div>
        {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
        <div className="flex items-center justify-between gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>{tx("取消", "Cancel")}</Button>
          <div className="flex gap-2">
            {step > 0 && <Button type="button" variant="outline" onClick={() => setStep(step - 1)}>{tx("上一步", "Back")}</Button>}
            {step < 3 ? <Button type="button" disabled={!canNext[step]} onClick={() => setStep(step + 1)}>{tx("下一步", "Next")}</Button>
              : <Button type="button" disabled={working || !canNext.every(Boolean)} onClick={() => void submit()}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{t("vmlab.create")}</Button>}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
