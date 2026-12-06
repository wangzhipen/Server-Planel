// The desktop VM lab: machines, the selected one's detail and the jobs bar.
import { PageActions } from "@/components/page-shell";
import { useCallback, useEffect, useRef, useState } from "react";
import { AlertTriangle, Camera, Layers, Copy, Cpu, Download, FileArchive, FolderInput, HardDrive, Loader2, MemoryStick, Monitor, PackageOpen, Pause, Play, Plus, Power, RefreshCw, RotateCw, Server, Square, TerminalSquare, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ConsoleDock, jsonFrameLink, useConsoleTabs } from "@/components/vmlab/console-dock";
import { TaskCenter, type LabTask } from "@/components/vmlab/task-center";
import { LabWorkspace, useStoredTab, type LabAction, type WorkspaceRow } from "@/components/vmlab/workspace";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import "@/i18n/pages/inspection-fixes";
import { useI18n, listSep } from "@/i18n";
import { base, gb, lab, labErrorText, type LabMachine, type LabState, type LabTemplate } from "@/pages/vmlab-desktop-shared";
import { LabNetworkOverview, ScenariosPanel } from "@/pages/vmlab-desktop-e3";
import { LabGuide } from "@/pages/vmlab-desktop-guide";
import { BootOrderCard, MakeTemplateDialog, ResourceDialog, TemplatesCard, TrashCard } from "@/pages/vmlab-desktop-more";
import { PlainButton } from "@/components/ui/plain-button";
import { agentInstallCommand, jobTitles, quickSnapshotName, statusWords } from "@/pages/vmlab/desktop/shared";
import { Meter } from "@/pages/vmlab/desktop/usage";
import { Fact, GuardNote, ImagesCard, JobBar, Readiness, Warnings } from "@/pages/vmlab/desktop/status-cards";
import { FirstSteps, MachineDetail, readinessDone } from "@/pages/vmlab/desktop/machine-detail";
import { CloneDialog, GroupDialog, ImportDialog, StorageDialog } from "@/pages/vmlab/desktop/dialogs";
import { CreateWizard } from "@/pages/vmlab/desktop/create-wizard";

export function DesktopVMLab({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [state, setState] = useState<LabState | null>(null);
  const [loadError, setLoadError] = useState("");
  const [creating, setCreating] = useState(false);
  const [moving, setMoving] = useState(false);
  const [importing, setImporting] = useState(false);
  const [grouping, setGrouping] = useState<string[] | null>(null);
  const [acting, setActing] = useState("");
  const [cloning, setCloning] = useState<LabMachine | null>(null);
  const [templating, setTemplating] = useState<LabMachine | null>(null);
  const [resources, setResources] = useState(false);
  const [fromTemplate, setFromTemplate] = useState<LabTemplate | null>(null);
  // A machine just created is chosen once it is in the list.
  const [pendingName, setPendingName] = useState("");
  const [tab, setTab] = useStoredTab("server-panel-vmlab-desktop-tab", "machines");
  const [selected, setSelected] = useState(() => { try { return window.localStorage.getItem("server-panel-vmlab-desktop-selected") || ""; } catch { return ""; } });
  const consoles = useConsoleTabs();
  const dockRef = useRef<HTMLDivElement>(null);
  const select = useCallback((id: string) => {
    setSelected(id);
    try { window.localStorage.setItem("server-panel-vmlab-desktop-selected", id); } catch { /* not kept */ }
  }, []);

  const refresh = useCallback(async () => {
    try {
      setState(await lab<LabState>("state"));
      setLoadError("");
    } catch (error) {
      setLoadError(error instanceof Error ? error.message : String(error));
    }
  }, []);

  const active = Boolean(state?.jobs.some((job) => job.state === "running"));
  useEffect(() => {
    void refresh();
    const timer = window.setInterval(() => { if (!document.hidden) void refresh(); }, active ? 1500 : 5000);
    return () => window.clearInterval(timer);
  }, [refresh, active]);

  // Say once when a job ends.
  const seen = useRef(new Set<string>());
  useEffect(() => {
    for (const job of state?.jobs || []) {
      if (job.state === "running" || seen.current.has(job.id)) continue;
      seen.current.add(job.id);
      if (Date.now() - new Date(job.started).getTime() > 10 * 60_000 && job.state === "done") continue;
      if (job.state === "failed") toast(tx("没有完成", "Did not finish"), job.error ? labErrorText(job.error, tx) : job.message);
      else toast(tx("已完成", "Done"), job.message);
    }
  }, [state?.jobs, toast, tx]);

  useEffect(() => {
    const made = pendingName && state?.machines.find((machine) => machine.name === pendingName);
    if (made) { select(made.id); setPendingName(""); }
  }, [pendingName, state?.machines, select]);

  const run = async (key: string, work: () => Promise<unknown>, done?: string) => {
    setActing(key);
    try {
      await work();
      if (done) toast(done, "");
      return true;
    } catch (error) {
      toast(tx("操作失败", "Failed"), labErrorText(error instanceof Error ? error.message : String(error), tx));
      return false;
    } finally {
      setActing("");
      void refresh();
    }
  };

  if (!state) {
    return (
      <Card><CardContent className="flex items-center gap-2 p-5 text-sm text-muted-foreground">
        {loadError ? <><AlertTriangle className="h-4 w-4 text-warning" />{tx("读取实验室状态失败：", "Could not read the lab: ")}{loadError}</> : <><Loader2 className="h-4 w-4 animate-spin" />{tx("正在读取这台电脑的虚拟化环境…", "Reading this computer's virtualization…")}</>}
      </CardContent></Card>
    );
  }

  const { engine } = state;
  const machines = state.machines;
  const byId = new Map(machines.map((machine) => [machine.id, machine]));
  const names = machines.map((machine) => machine.name);
  const engineJob = state.jobs.find((job) => job.state === "running" && job.kind === "engine");
  const live = machines.filter((machine) => machine.status !== "stopped");
  const usedMemory = live.reduce((sum, machine) => sum + machine.memoryMb, 0);
  const usedCpus = live.reduce((sum, machine) => sum + machine.cpus, 0);

  const openConsole = (machine: LabMachine, kind: "serial" | "ssh") => {
    const url = `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}${base}console?id=${encodeURIComponent(machine.id)}&kind=${kind}`;
    const intro = kind === "serial"
      ? tx("串口控制台：按回车显示登录提示。开机过程和网络不通时也能看到。", "Serial console: press Enter for a login prompt. It works during boot and without a network.")
      : tx("用实验室密钥以 {user} 登录，可用 sudo。", "Logging in as {user} with the lab key; sudo works.", { user: machine.username });
    consoles.open({ key: `${machine.id}:${kind}`, title: machine.name, subtitle: kind === "ssh" ? "SSH" : tx("串口", "Serial"), link: jsonFrameLink(url, intro, tx("连接已结束", "Connection ended")) });
    window.setTimeout(() => dockRef.current?.scrollIntoView({ block: "nearest", behavior: "smooth" }), 50);
  };
  const power = (machine: LabMachine, action: string) => run(`${machine.id}:${action}`, () => lab(`vms/${machine.id}/${action}`, { method: "POST" }));
  const snapshot = (machine: LabMachine) => run(`${machine.id}:snapshot`, () => lab(`vms/${machine.id}/snapshots`, { method: "POST", body: JSON.stringify({ name: quickSnapshotName() }) }), tx("已拍快照", "Snapshot taken"));
  const remove = async (machine: LabMachine) => {
    if (!await confirm(tx("删除虚拟机「{name}」？它会关机并移到回收站，7 天内可以在「设置 → 回收站」里还原，之后彻底删除。面板里对应的主机记录需要另外删除。", "Delete machine \"{name}\"? It is turned off and moved to the recycle bin, where it can be restored for 7 days (Settings → Recycle bin) before it is deleted for good. Remove its host from the panel separately.", { name: machine.name }), { destructive: true, confirmLabel: tx("删除", "Delete") })) return;
    consoles.close(`${machine.id}:ssh`);
    consoles.close(`${machine.id}:serial`);
    void run(`${machine.id}:delete`, () => lab(`vms/${machine.id}`, { method: "DELETE" }), tx("已移到回收站", "Moved to the recycle bin"));
  };
  const exportAs = (machine: LabMachine, format: string) => void run(`${machine.id}:export`, () => lab(`vms/${machine.id}/export`, { method: "POST", body: JSON.stringify({ format }) }), tx("正在导出到「下载」文件夹", "Exporting to Downloads"));
  const enroll = (machine: LabMachine) => void run(`${machine.id}:enroll`, async () => lab(`vms/${machine.id}/enroll`, { method: "POST", body: JSON.stringify({ agentCommand: await agentInstallCommand() }) }), tx("正在安装 Agent", "Installing the Agent"));

  // Several machines at once: each request in turn, one summary at the end.
  const batch = async (ids: string[], label: string, work: (machine: LabMachine) => Promise<unknown>) => {
    setActing("batch");
    const failed: string[] = [];
    for (const id of ids) {
      const machine = byId.get(id);
      if (!machine) continue;
      try { await work(machine); } catch (error) { failed.push(`${machine.name}: ${labErrorText(error instanceof Error ? error.message : String(error), tx)}`); }
    }
    setActing("");
    void refresh();
    if (failed.length) toast(tx("{what}：{n} 台没有成功", "{what}: {n} did not work", { what: label, n: failed.length }), failed.join("\n"));
    else toast(tx("{what}：已处理 {n} 台", "{what}: {n} done", { what: label, n: ids.length }), "");
  };

  const machineActions = (machine: LabMachine) => {
    const busy = machine.busy || acting.startsWith(machine.id + ":") || acting === "batch";
    const running = machine.status === "running";
    const stopped = machine.status === "stopped";
    const sshCommand = machine.sshPort ? `ssh -i "${state.keyPath}" -p ${machine.sshPort} ${machine.username}@127.0.0.1` : "";
    const primary: LabAction[] = [];
    if (stopped) primary.push({ key: "start", label: tx("开机", "Start"), icon: <Play className="h-4 w-4" />, tone: "primary", disabled: busy, hint: tx("开机并打开串口控制台看启动过程", "Starts it and opens the serial console to watch it boot"), run: () => void power(machine, "start").then((ok) => { if (ok) openConsole(machine, "serial"); }) });
    if (machine.status === "paused") primary.push({ key: "resume", label: tx("继续", "Resume"), icon: <Play className="h-4 w-4" />, tone: "primary", disabled: busy, run: () => void power(machine, "resume") });
    if (running) primary.push({ key: "ssh", label: tx("连接", "Connect"), icon: <TerminalSquare className="h-4 w-4" />, tone: "primary", hint: tx("在页面里用 SSH 登录", "Log in with SSH in the page"), run: () => openConsole(machine, "ssh") });
    primary.push({ key: "snapshot", label: tx("快照", "Snapshot"), icon: <Camera className="h-4 w-4" />, disabled: busy, hint: tx("立即拍一个快照，名称按时间生成", "Takes a snapshot now, named by the time"), run: () => void snapshot(machine) });
    if (running) primary.push({ key: "shutdown", label: tx("关机", "Shut down"), icon: <Power className="h-4 w-4" />, disabled: busy, run: () => void power(machine, "shutdown") });
    const more: LabAction[] = [];
    if (running) more.push({ key: "reboot", label: tx("重启", "Restart"), icon: <RotateCw className="h-4 w-4" />, disabled: busy, run: () => void power(machine, "reboot") });
    if (running) more.push({ key: "pause", label: tx("暂停", "Pause"), icon: <Pause className="h-4 w-4" />, disabled: busy, run: () => void power(machine, "pause") });
    if (running) more.push({ key: "serial", label: tx("串口控制台", "Serial console"), icon: <Monitor className="h-4 w-4" />, run: () => openConsole(machine, "serial") });
    if (running && sshCommand) more.push({ key: "copy-ssh", label: tx("复制 SSH 命令", "Copy SSH command"), icon: <Copy className="h-4 w-4" />, hint: "Windows Terminal", run: () => void navigator.clipboard.writeText(sshCommand).then(() => toast(tx("已复制 SSH 命令", "SSH command copied"), tx("在 Windows 终端里粘贴即可登录", "Paste it into Windows Terminal to log in")), () => undefined) });
    if (running) more.push({ key: "enroll", label: machine.agent ? tx("重新接入面板", "Re-enroll") : tx("接入面板", "Join the panel"), icon: <Server className="h-4 w-4" />, disabled: busy, run: () => enroll(machine) });
    if (machine.agent) more.push({ key: "hosts", label: tx("在主机列表查看", "Open in Hosts"), icon: <Server className="h-4 w-4" />, run: () => onNavigate("/hosts") });
    more.push({ key: "clone", label: tx("克隆", "Clone"), icon: <Copy className="h-4 w-4" />, disabled: busy || !stopped, hint: stopped ? undefined : tx("先关机", "Shut down first"), run: () => setCloning(machine) });
    for (const [format, label] of [["lab", tx("导出：实验室导出包", "Export: lab package")], ["qcow2", tx("导出：qcow2 硬盘", "Export: qcow2 disk")], ["vmdk", tx("导出：vmdk 硬盘", "Export: vmdk disk")]] as const) {
      more.push({ key: `export-${format}`, label, icon: <PackageOpen className="h-4 w-4" />, disabled: busy || !stopped, hint: stopped ? undefined : tx("先关机", "Shut down first"), run: () => exportAs(machine, format) });
    }
    more.push({ key: "template", label: tx("存为模板", "Save as template"), icon: <Layers className="h-4 w-4" />, disabled: busy || !stopped, hint: stopped ? tx("以后用它快速新建虚拟机", "Make new machines from it quickly") : tx("先关机", "Shut down first"), run: () => setTemplating(machine) });
    more.push({ key: "group", label: tx("设置分组", "Set group"), icon: <FolderInput className="h-4 w-4" />, run: () => setGrouping([machine.id]) });
    if (!stopped) more.push({ key: "poweroff", label: tx("强制断电", "Power off"), icon: <Square className="h-4 w-4" />, tone: "danger", disabled: busy, hint: tx("像拔电源，可能丢数据", "Like pulling the plug"), run: () => void power(machine, "poweroff") });
    more.push({ key: "delete", label: tx("删除", "Delete"), icon: <Trash2 className="h-4 w-4" />, tone: "danger", disabled: busy, run: () => void remove(machine) });
    return { primary, more };
  };

  const rows: WorkspaceRow[] = machines.map((machine) => {
    const stats = machine.status === "running" ? machine.stats : undefined;
    return {
      id: machine.id,
      name: machine.name,
      status: machine.busy ? "busy" : machine.status,
      statusText: statusWords(machine, tx),
      group: machine.group,
      subtitle: `${machine.image} · ${machine.cpus}C/${gb(machine.memoryMb)}`,
      address: machine.labIp,
      cpu: stats?.cpu,
      memory: stats?.memTotalMb ? ((stats.memUsedMb || 0) / stats.memTotalMb) * 100 : undefined,
      busy: machine.busy || acting.startsWith(machine.id + ":"),
      attention: machine.restartNeeded ? tx("修改的配置重启后生效", "Changes apply after a restart") : machine.event && ["crash-loop", "disk-full", "first-boot", "agent-failed", "start-failed"].includes(machine.event) ? tx("有需要处理的事件", "Something needs a look") : undefined,
    };
  });

  const tasks: LabTask[] = [...state.jobs].reverse().map((job) => {
    const [zh, en] = jobTitles[job.kind] || [job.kind, job.kind];
    const machine = byId.get(job.target);
    return {
      id: job.id,
      title: machine ? `${tx(zh, en)} · ${machine.name}` : tx(zh, en),
      state: job.state,
      progress: job.state === "running" ? job.progress : undefined,
      message: job.message,
      error: job.error ? labErrorText(job.error, tx) : undefined,
      started: job.started,
      actions: job.state === "running" && job.cancellable ? [
        { key: "cancel", label: t("inspectionFixes.cancelTask"), tone: "danger", run: () => void run("cancel:" + job.id, () => lab("jobs/" + encodeURIComponent(job.id) + "/cancel", { method: "POST" }).then(() => undefined)) },
      ] : job.state === "failed" ? [
        ...(machine ? [{ key: "open", label: tx("查看虚拟机", "Open the machine"), run: () => { setTab("machines"); select(machine.id); } }] : []),
        { key: "diagnostics", label: tx("导出诊断信息", "Export diagnostics"), run: () => void run("diagnostics", () => lab<{ path: string }>("diagnostics", { method: "POST" }).then((result) => toast(tx("诊断信息已导出", "Diagnostics exported"), result.path))) },
      ] : undefined,
    };
  });

  const ready = engine.found;
  const anyImage = state.images.some((image) => image.cached);

  return (
    <div className="space-y-4">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-3 rounded-xl border bg-card p-3">
        <PlainButton type="button" className="grid min-w-0 flex-1 grid-cols-3 gap-3 rounded-lg text-left hover:bg-muted/40 sm:max-w-xl" title={tx("点击查看资源总览", "Open the resource overview")} onClick={() => setResources(true)}>
          <Meter label="CPU" value={`${usedCpus} / ${engine.cpus}`} percent={engine.cpus ? (usedCpus / engine.cpus) * 100 : undefined} title={tx("运行中的虚拟机分到的 CPU / 这台电脑的逻辑处理器", "CPUs given to running machines / this computer's logical processors")} />
          <Meter label={tx("内存", "Memory")} value={`${gb(engine.memoryMb - engine.freeMb)} / ${gb(engine.memoryMb)}`} percent={engine.memoryMb ? ((engine.memoryMb - engine.freeMb) / engine.memoryMb) * 100 : undefined} title={tx("这台电脑已用内存；虚拟机占 {m}", "Used on this computer; machines take {m}", { m: gb(usedMemory) })} />
          <Meter label={tx("硬盘", "Disk")} value={tx("剩 {f}", "{f} free", { f: gb(engine.diskFreeMb) })} title={state.root} />
        </PlainButton>
        <span className="text-xs text-muted-foreground">{tx("运行中 {n} / {all} 台", "{n} of {all} running", { n: live.length, all: machines.length })}</span>
        <div className="ml-auto flex flex-wrap gap-2">
          <TaskCenter tasks={tasks} scope="desktop" />
          <PageActions primary={<Button size="sm" disabled={!ready} onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{tx("新建虚拟机", "New machine")}</Button>}><Button variant="outline" size="sm" disabled={!ready} onClick={() => setImporting(true)}><PackageOpen className="h-4 w-4" />{tx("导入", "Import")}</Button></PageActions>
        </div>
      </div>

      {!ready && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-primary/30 bg-primary/5 p-3 text-sm">
          <div className="space-y-1">
            <p className="font-medium">{tx("先安装虚拟化引擎 QEMU", "Install QEMU first")}</p>
            <p className="text-muted-foreground">{state.qemu.local
              ? tx("离线安装包里已带 QEMU {v}，点「安装 QEMU」直接解压到客户端目录，不用下载，也不需要管理员确认。", "The offline package already has QEMU {v}: Install QEMU unpacks it into the client's folder, with no download and no administrator prompt.", { v: state.qemu.version })
              : tx("从面板下载 QEMU {v}（约 {mb} MB），校验后解压到客户端目录，不需要管理员确认。面板没有提供时改用 QEMU 官方 Windows 安装包（约 {imb} MB，Windows 会弹出一次管理员确认）。也可以自己安装到 C:\\Program Files\\qemu 后点「重新检测」。", "Downloads QEMU {v} (about {mb} MB) from the panel, checks it and unpacks it into the client's folder, with no administrator prompt. If the panel does not offer it, the official QEMU installer for Windows is used instead (about {imb} MB; Windows asks once for administrator approval). Or install QEMU yourself in C:\\Program Files\\qemu and press Check again.", { v: state.qemu.version, mb: state.qemu.sizeMb, imb: state.qemu.installerMb ?? 0 })}</p>
            {engineJob && <JobBar job={engineJob} />}
          </div>
          <div className="flex gap-2">
            <Button variant="outline" onClick={() => void lab("engine/refresh", { method: "POST" }).then(refresh)}><RefreshCw className="h-4 w-4" />{tx("重新检测", "Check again")}</Button>
            <Button disabled={Boolean(engineJob) || acting === "engine"} onClick={() => void run("engine", () => lab("engine/install", { method: "POST" }))}>
              {engineJob ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}{tx("安装 QEMU", "Install QEMU")}
            </Button>
          </div>
        </div>
      )}
      <Warnings warnings={state.warnings || []} onMove={() => setMoving(true)} />

      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="machines">{tx("虚拟机", "Machines")} <span className="num ml-1 text-xs text-muted-foreground">{machines.length}</span></TabsTrigger>
          <TabsTrigger value="scenarios">{tx("场景", "Scenarios")}{(state.scenarioRuns || []).some((run) => run.state === "running") && <Loader2 className="ml-1 h-3 w-3 animate-spin" />}</TabsTrigger>
          <TabsTrigger value="network">{tx("网络", "Network")}</TabsTrigger>
          <TabsTrigger value="images">{tx("镜像与模板", "Images and templates")}</TabsTrigger>
          <TabsTrigger value="settings">{tx("设置", "Settings")}{(state.trash || []).length > 0 && <span className="num ml-1 text-xs text-muted-foreground">{tx("回收站 {n}", "bin {n}", { n: (state.trash || []).length })}</span>}{state.readiness && !readinessDone(state) && <span className="ml-1 h-1.5 w-1.5 rounded-full bg-warning" />}</TabsTrigger>
          <TabsTrigger value="guide">{tx("使用说明", "Guide")}</TabsTrigger>
        </TabsList>
        <TabsContent value="machines" className="mt-3">
          <LabWorkspace rows={rows} selectedId={selected} onSelect={select} storageKey="server-panel-vmlab-desktop"
            rowActions={(row) => { const machine = byId.get(row.id); if (!machine) return []; const { primary, more } = machineActions(machine); return [...primary, ...more]; }}
            batchActions={(ids) => {
              const chosen = ids.map((id) => byId.get(id)).filter((machine): machine is LabMachine => Boolean(machine));
              const busy = acting === "batch";
              return [
                { key: "start", label: tx("开机", "Start"), icon: <Play className="h-3.5 w-3.5" />, disabled: busy || !chosen.some((machine) => machine.status === "stopped"), run: () => void batch(chosen.filter((machine) => machine.status === "stopped").map((machine) => machine.id), tx("开机", "Start"), (machine) => lab(`vms/${machine.id}/start`, { method: "POST" })) },
                { key: "shutdown", label: tx("关机", "Shut down"), icon: <Power className="h-3.5 w-3.5" />, disabled: busy || !chosen.some((machine) => machine.status === "running"), run: () => void batch(chosen.filter((machine) => machine.status === "running").map((machine) => machine.id), tx("关机", "Shut down"), (machine) => lab(`vms/${machine.id}/shutdown`, { method: "POST" })) },
                { key: "snapshot", label: tx("快照", "Snapshot"), icon: <Camera className="h-3.5 w-3.5" />, disabled: busy, run: () => { const name = quickSnapshotName(); void batch(ids, tx("快照", "Snapshot"), (machine) => lab(`vms/${machine.id}/snapshots`, { method: "POST", body: JSON.stringify({ name }) })); } },
                { key: "group", label: tx("分组", "Group"), icon: <FolderInput className="h-3.5 w-3.5" />, disabled: busy, run: () => setGrouping(ids) },
                { key: "delete", label: tx("删除", "Delete"), icon: <Trash2 className="h-3.5 w-3.5" />, tone: "danger", disabled: busy, run: async () => {
                  if (!await confirm(tx("删除选中的 {n} 台虚拟机？它们会关机并移到回收站，7 天内可以还原：{names}", "Delete the {n} selected machines? They are turned off and moved to the recycle bin, where they can be restored for 7 days: {names}", { n: chosen.length, names: chosen.map((machine) => machine.name).join(listSep()) }), { destructive: true, confirmLabel: tx("删除 {n} 台", "Delete {n}", { n: chosen.length }), requireText: String(chosen.length) })) return;
                  for (const machine of chosen) { consoles.close(`${machine.id}:ssh`); consoles.close(`${machine.id}:serial`); }
                  void batch(ids, tx("删除", "Delete"), (machine) => lab(`vms/${machine.id}`, { method: "DELETE" }));
                } },
              ];
            }}
            empty={<FirstSteps state={state} onTab={setTab} onCreate={() => setCreating(true)} />}
            renderDetail={(id) => {
              const machine = byId.get(id)!;
              return <MachineDetail machine={machine} actions={machineActions(machine)} state={state} onChanged={() => void refresh()} onConsole={(kind) => openConsole(machine, kind)} hasConsole={consoles.tabs.some((item) => item.key.startsWith(machine.id + ":"))} />;
            }} />
          <div ref={dockRef} className="mt-4 scroll-mb-4">
            <ConsoleDock tabs={consoles.tabs} active={consoles.active} onActive={consoles.setActive} onClose={consoles.close} onCloseAll={consoles.closeAll} />
          </div>
        </TabsContent>
        <TabsContent value="scenarios" className="mt-3">
          <ScenariosPanel state={state} onChanged={() => void refresh()} onNavigate={onNavigate} onOpenMachine={(id) => { setTab("machines"); select(id); }} />
        </TabsContent>
        <TabsContent value="guide" className="mt-3">
          <LabGuide />
        </TabsContent>
        <TabsContent value="network" className="mt-3">
          <LabNetworkOverview state={state} onOpenMachine={(id) => { setTab("machines"); select(id); }} />
        </TabsContent>
        <TabsContent value="images" className="mt-3">
          <ImagesCard images={state.images} acting={acting} onDownload={(image) => void run(`image:${image.id}`, () => lab(`images/${image.id}/download`, { method: "POST" }))}
            onImport={(image, path) => void run(`image:${image.id}`, () => lab(`images/${image.id}/import`, { method: "POST", body: JSON.stringify({ path }) }))}
            onRemove={async (image) => {
              if (!await confirm(tx("删除已下载的镜像「{name}」？以后用它建虚拟机时会重新下载。", "Delete the downloaded image \"{name}\"? It is downloaded again when a machine needs it.", { name: `${image.name} ${image.version}` }), { destructive: true })) return;
              void run(`image:${image.id}`, () => lab(`images/${image.id}`, { method: "DELETE" }));
            }} />
          {!anyImage && ready && <p className="mt-2 text-xs text-muted-foreground">{tx("新建虚拟机时会自动下载所选镜像，也可以先在这里下载好。", "Creating a machine downloads its image; you can also download it here first.")}</p>}
          <div className="mt-4"><TemplatesCard templates={state.templates || []} onChanged={() => void refresh()} onCreateFrom={(template) => { setFromTemplate(template); setCreating(true); }} /></div>
        </TabsContent>
        <TabsContent value="settings" className="mt-3 space-y-4">
          <Card>
            <CardHeader className="pb-3">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div>
                  <CardTitle className="flex items-center gap-2"><Monitor className="h-4 w-4" />{tx("这台电脑", "This computer")}</CardTitle>
                  <CardDescription>{tx("虚拟机的 CPU、内存和硬盘都来自这台电脑，不占用面板服务器的资源；创建时自动安装面板 Agent，开机后出现在主机列表里，面板各模块都能直接管理。", "Machines take their CPUs, memory and disk from this computer, not the panel server. Each installs the panel's Agent when created and appears in the host list, where every module manages it.")}</CardDescription>
                </div>
                <div className="flex flex-wrap gap-2">
                  <Button variant="outline" size="sm" disabled={acting === "diagnostics"} title={tx("把实验室状态和各虚拟机的日志打包到「下载」文件夹（不含密码和密钥），发给支持人员排查问题", "Packs the lab state and every machine's logs into a zip in Downloads (no passwords or keys) to send to support")} onClick={() => void run("diagnostics", () => lab<{ path: string }>("diagnostics", { method: "POST" }).then((result) => toast(tx("诊断信息已导出", "Diagnostics exported"), result.path)))}>{acting === "diagnostics" ? <Loader2 className="h-4 w-4 animate-spin" /> : <FileArchive className="h-4 w-4" />}{tx("导出诊断信息", "Export diagnostics")}</Button>
                  <Button variant="outline" size="sm" onClick={() => void lab("engine/refresh", { method: "POST" }).then(refresh)}><RefreshCw className="h-4 w-4" />{tx("重新检测", "Check again")}</Button>
                </div>
              </div>
            </CardHeader>
            <CardContent className="space-y-3">
              <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-4">
                <Fact icon={<Cpu className="h-4 w-4" />} label={tx("处理器", "Processors")} value={tx("{n} 个逻辑处理器", "{n} logical processors", { n: engine.cpus })} />
                <Fact icon={<MemoryStick className="h-4 w-4" />} label={tx("内存", "Memory")} value={`${gb(engine.freeMb)} ${tx("可用", "free")} / ${gb(engine.memoryMb)}`} detail={usedMemory ? tx("虚拟机占用 {m}", "machines use {m}", { m: gb(usedMemory) }) : undefined} />
                <Fact icon={<HardDrive className="h-4 w-4" />} label={tx("存放位置", "Stored in")} value={state.root} detail={tx("剩余 {free}", "{free} free", { free: gb(engine.diskFreeMb) })}
                  action={<Button variant="ghost" size="sm" className="h-6 px-2 text-xs" onClick={() => setMoving(true)}>{tx("更改", "Change")}</Button>} />
                <Fact icon={<Server className="h-4 w-4" />} label={tx("虚拟化引擎", "Engine")} value={engine.found ? `QEMU ${engine.version || ""}` : tx("未安装", "Not installed")} detail={engine.found ? (engine.whpx ? tx("硬件加速（WHPX）", "Hardware accelerated (WHPX)") : tx("软件模拟（较慢）", "Software emulation (slow)")) : undefined} />
              </div>
              <Readiness state={state} acting={acting} onRun={(key, path, body) => void run(key, () => lab(path, { method: "POST", body: body ? JSON.stringify(body) : undefined }))} />
            </CardContent>
          </Card>
          <GuardNote autostart={state.clientAutostart} />
          <BootOrderCard machines={machines} delay={state.autostartDelay ?? 20} clientAutostart={state.clientAutostart} onChanged={() => void refresh()} />
          <TrashCard trash={state.trash || []} onChanged={() => void refresh()} onRestored={(id) => { setTab("machines"); select(id); }} />
        </TabsContent>
      </Tabs>

      {importing && <ImportDialog images={state.images} names={names} onClose={() => setImporting(false)} onChanged={() => void refresh()} />}
      {moving && <StorageDialog state={state} onClose={() => setMoving(false)} onStarted={() => { setMoving(false); void refresh(); }} />}
      {creating && <CreateWizard state={state} template={fromTemplate} onClose={() => { setCreating(false); setFromTemplate(null); }} onCreated={(first) => { setCreating(false); setFromTemplate(null); setTab("machines"); setPendingName(first); void refresh(); }} onScenarios={() => { setCreating(false); setFromTemplate(null); setTab("scenarios"); }} />}
      {templating && <MakeTemplateDialog machine={templating} onClose={() => setTemplating(null)} onStarted={() => void refresh()} />}
      {resources && <ResourceDialog state={state} onClose={() => setResources(false)} onMove={() => setMoving(true)} />}
      {cloning && <CloneDialog machine={cloning} names={names} onClose={() => setCloning(null)} onChanged={() => void refresh()} />}
      {grouping && <GroupDialog machines={grouping.map((id) => byId.get(id)).filter((machine): machine is LabMachine => Boolean(machine))} groups={[...new Set(machines.map((machine) => machine.group || "").filter(Boolean))]} onClose={() => setGrouping(null)} onChanged={() => void refresh()} />}
    </div>
  );
}
