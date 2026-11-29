// The server VM lab: machines on a KVM host and the selected one's detail.
import { ErrorNotice } from "@/components/error-notice";
import { useCallback, useEffect, useRef, useState } from "react";
import { AlertTriangle, Download, FolderInput, HardDrive, Loader2, Play, Plus, Power, RefreshCw, RotateCw, Server, Square, TerminalSquare, Trash2, X } from "lucide-react";
import { v8Api, v8VMLabConsoleURL } from "@/api/v8";
import type { V8CredentialPublic, V8VMLabImage, V8VMLabInstance, V8VMLabNetwork } from "@/api/generated/v8";
import { PageBarActions } from "@/components/page-bar-actions";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useToast } from "@/components/ui/toast";
import { ConsoleDock, binaryLink, useConsoleTabs } from "@/components/vmlab/console-dock";
import { TaskCenter, type LabTask } from "@/components/vmlab/task-center";
import { DetailHeader, DetailTabs, Facts, LabWorkspace, Section, useStoredTab, type LabAction, type WorkspaceRow } from "@/components/vmlab/workspace";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, listSep } from "@/i18n";
import { v8WebSocketURL } from "@/lib/network";
import { createRequestId } from "@/lib/request-id";
import { cn } from "@/lib/utils";
import { VMPowerRequests } from "@/lib/vm-power-request";
import { useAppStore } from "@/stores/app-store";
import { PlainButton } from "@/components/ui/plain-button";
import { finished, gib, Meter, record, requireSuccess, running, type ServerTask, statusOf, taskOf } from "@/pages/vmlab/server/shared";
import { CredentialSection, GroupDialog, LabelForm, NetworksSection } from "@/pages/vmlab/server/sections";
import { CreateWizard } from "@/pages/vmlab/server/create-wizard";
import { ServerVMAutostartCard, ServerVMSnapshotsTab, ServerVMStatsCard } from "@/pages/vmlab/server/p1-panels";
import { ServerVMAdvancedTab, UserQuotaSection } from "@/pages/vmlab/server/p2-panels";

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
  const forceStop = async (item: V8VMLabInstance) => {
    if (!await confirm(tx("强制断电「{name}」？相当于直接拔掉电源，未保存的数据会丢失，仅建议在正常关机无响应时使用。", "Force power off \"{name}\"? Unsaved data will be lost; use only if graceful shutdown is hung.", { name: item.name }), { destructive: true, confirmLabel: tx("强制断电", "Force power off") })) return;
    consoles.close(item.id);
    void run(`${item.id}:force-stop`, async () => { requireSuccess(await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/force-stop`), t("vmlab.operationFailed")); }, tx("已强制断电", "Force powered off"));
  };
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
    const busy = acting.startsWith(item.id + ":") || statusOf(item) === "busy";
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
    if (on || item.state === "orphaned") more.push({ key: "force-stop", label: tx("强制断电", "Force power off"), icon: <Power className="h-4 w-4" />, tone: "danger", disabled: busy, run: () => void forceStop(item) });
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
        ) : capacity.loading ? (
          <p className="flex flex-1 items-center gap-2 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{t("core.loading")}</p>
        ) : <p className="flex flex-1 items-center gap-2 text-sm text-amber-700"><AlertTriangle className="h-4 w-4 shrink-0" />{t("vmlab.capacityUnavailable")}</p>}
        <span className="text-xs text-muted-foreground">{tx("运行中 {n} / {all} 台", "{n} of {all} running", { n: items.filter((item) => running(item.state)).length, all: items.length })}</span>
        <div className="ml-auto flex flex-wrap gap-2">
          <TaskCenter tasks={centerTasks} scope="server" />
          <Button size="sm" disabled={!canCreate || !executorReady} title={!executorReady ? capacity.data?.executorReason || t("vmlab.executorUnavailable") : undefined} onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{tx("新建虚拟机", "New machine")}</Button>
        </div>
      </div>
      {capacity.data && !executorReady && <p className="flex gap-2 rounded-lg border border-warning/40 p-3 text-xs text-warning"><AlertTriangle className="h-4 w-4 shrink-0" />{capacity.data.executorReason || t("vmlab.executorUnavailable")}</p>}
      {error && <p role="alert" className="flex items-start gap-2 rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-sm text-destructive"><span className="flex-1">{error}</span><PlainButton type="button" aria-label={tx("关闭", "Dismiss")} onClick={() => setError("")}><X className="h-4 w-4" /></PlainButton></p>}
      {instances.error && <ErrorNotice error={instances.error} onRetry={instances.reload} compact />}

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
                  if (!await confirm(tx("彻底删除选中的 {n} 台虚拟机和它们的硬盘？无法恢复：{names}", "Delete the {n} selected machines and their disks? This cannot be undone: {names}", { n: chosen.length, names: chosen.map((item) => item.name).join(listSep()) }), { destructive: true, confirmLabel: tx("删除 {n} 台", "Delete {n}", { n: chosen.length }), requireText: String(chosen.length) })) return;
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
                        <ServerVMStatsCard instanceId={item.id} running={running(item.state)} />
                      </div>
                    ) },
                    { key: "console", label: tx("控制台", "Console"), content: (
                      <Section title={t("vmlab.serialConsole")}>
                        <p className="text-sm text-muted-foreground">{t("vmlab.serialConsoleNote")}</p>
                        <Button className="mt-3" disabled={!(running(item.state) || item.state === "orphaned")} onClick={() => openConsole(item)}><TerminalSquare className="h-4 w-4" />{t("vmlab.openConsole")}</Button>
                      </Section>
                    ) },
                    { key: "snapshots", label: tx("快照", "Snapshots"), content: <ServerVMSnapshotsTab key={item.id} instanceId={item.id} onReverted={() => instances.reload()} /> },
                    { key: "advanced", label: tx("高级运维", "Advanced"), content: <ServerVMAdvancedTab key={item.id} item={item} onChanged={() => reloadAll()} /> },
                    { key: "settings", label: tx("设置", "Settings"), content: <div className="space-y-3"><LabelForm key={item.id} item={item} onSaved={() => instances.reload()} /><ServerVMAutostartCard instanceId={item.id} /></div> },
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
          {images.error && <ErrorNotice error={images.error} onRetry={images.reload} compact />}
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
                  {isAdmin && (
                    <Button size="sm" disabled={Boolean(acting) || image.imported} onClick={() => void run(`image:${image.id}`, async () => { requireSuccess(await v8Api.downloadVMLabImage(image.id), t("vmlab.operationFailed")); }, t("vmlab.downloading"))}>
                      {acting === `image:${image.id}` ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}
                      {image.imported ? t("vmlab.imported") : image.verified ? t("vmlab.import") : t("vmlab.download")}
                    </Button>
                  )}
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
          <UserQuotaSection isAdmin={isAdmin} />
          <CredentialSection credentials={credentialItems} canCreate={canCreate} onChanged={() => credentials.reload()} />
        </TabsContent>
      </Tabs>

      {creating && <CreateWizard images={imageItems} networks={networkItems.filter((network) => network.state !== "disabled")} credentials={credentialItems.filter((credential) => credential.configured && credential.hasPrivateKey)}
        names={items.map((item) => item.name)} capacity={cap} onOpenAccess={() => { setCreating(false); setTab("access"); }} onClose={() => setCreating(false)}
        onCreated={(id) => { setCreating(false); setTab("machines"); select(id); reloadAll(); }} />}
      {grouping && <GroupDialog items={grouping.map((id) => byId.get(id)).filter((item): item is V8VMLabInstance => Boolean(item))} groups={groups} onClose={() => setGrouping(null)} onChanged={() => instances.reload()} />}
    </div>
  );
}
