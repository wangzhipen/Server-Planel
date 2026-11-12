import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, Camera, Layers, Check, Copy, Cpu, ShieldCheck, Download, FileArchive, FolderInput, HardDrive, Loader2, MemoryStick, Monitor, PackageOpen, Pause, Play, Plus, Power, RefreshCw, RotateCcw, RotateCw, Server, Square, TerminalSquare, Trash2, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ConsoleDock, jsonFrameLink, useConsoleTabs } from "@/components/vmlab/console-dock";
import { TaskCenter, type LabTask } from "@/components/vmlab/task-center";
import { DetailHeader, DetailTabs, Facts, LabWorkspace, Section, useStoredTab, type LabAction, type WorkspaceRow } from "@/components/vmlab/workspace";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { base, gb, lab, labErrorText, type LabDrive, type LabImage, type LabJob, type LabMachine, type LabSample, type LabSnapshot, type LabState, type LabTemplate, type LabWarning } from "@/pages/vmlab-desktop-shared";
import { IdleSetting, LabNetworkOverview, ScenariosPanel } from "@/pages/vmlab-desktop-e3";
import { LabGuide } from "@/pages/vmlab-desktop-guide";
import { BootOrderCard, DisksPanel, FilesPanel, MakeTemplateDialog, ResourceDialog, ScriptView, SnapshotPlan, TemplatesCard, TrashCard, scriptExample } from "@/pages/vmlab-desktop-more";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { Radio } from "@/components/ui/radio-group";

// Virtual machines on this computer, run by the client with QEMU. The client
// serves this lab at /__local/vmlab/ on its own gateway; machines install the
// panel's Agent on first boot and then show up as ordinary hosts.


// The panel's one-time Linux install one-liner for a new Agent.
async function agentInstallCommand(): Promise<string> {
  // One-time, valid 4 hours: a new machine may download its image and boot
  // before its first-boot script uses it.
  const response = await fetch("/api/v8/agent/enrollment-token", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ ttlMinutes: 240 }) });
  const body = await response.json().catch(() => ({}));
  if (!response.ok || typeof body.linuxInstallCommand !== "string" || !body.linuxInstallCommand) {
    throw new Error(typeof body.error === "string" ? body.error : "the panel did not issue an Agent install command");
  }
  return body.linuxInstallCommand;
}



// newPassword is 14 characters without look-alikes (0/O, 1/l/I), easy to
// type on a serial console.
function newPassword() {
  const alphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789";
  const random = new Uint32Array(14);
  crypto.getRandomValues(random);
  return Array.from(random, (value) => alphabet[value % alphabet.length]).join("");
}

const memoryChoices =[512, 1024, 2048, 3072, 4096, 6144, 8192, 12288, 16384];

const statusWords = (machine: LabMachine, tx: (zh: string, en: string) => string) =>
  machine.status === "running" && machine.want === "stopped" ? tx("正在关机", "Shutting down")
    : { running: tx("运行中", "Running"), paused: tx("已暂停", "Paused"), stopped: tx("已关机", "Stopped") }[machine.status];

function quickSnapshotName() {
  const now = new Date();
  const two = (value: number) => String(value).padStart(2, "0");
  return `quick-${now.getFullYear()}${two(now.getMonth() + 1)}${two(now.getDate())}-${two(now.getHours())}${two(now.getMinutes())}${two(now.getSeconds())}`;
}

const jobTitles: Record<string, [string, string]> = {
  engine: ["安装 QEMU", "Install QEMU"], image: ["镜像", "Image"], create: ["新建", "Create"], clone: ["克隆", "Clone"], export: ["导出", "Export"],
  import: ["导入", "Import"], enroll: ["接入面板", "Join the panel"], network: ["实验室内网", "Lab network"], setup: ["准备工作", "Preparation"], storage: ["更换存放位置", "Move the lab"],
  template: ["制作模板", "Make a template"], download: ["下载文件", "Download a file"], scenario: ["创建场景", "Build a scenario"],
};

export function DesktopVMLab({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { tx } = useI18n();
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
    const timer = window.setInterval(() => void refresh(), active ? 1500 : 5000);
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
      actions: job.state === "failed" ? [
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
          <Button variant="outline" size="sm" disabled={!ready} onClick={() => setImporting(true)}><PackageOpen className="h-4 w-4" />{tx("导入", "Import")}</Button>
          <Button size="sm" disabled={!ready} onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{tx("新建虚拟机", "New machine")}</Button>
        </div>
      </div>

      {!ready && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-primary/30 bg-primary/5 p-3 text-sm">
          <div className="space-y-1">
            <p className="font-medium">{tx("先安装虚拟化引擎 QEMU", "Install QEMU first")}</p>
            <p className="text-muted-foreground">{state.qemu.local
              ? tx("离线安装包里已带 QEMU {v}，点「安装 QEMU」直接解压到客户端目录，不用下载，也不需要管理员确认。", "The offline package already has QEMU {v}: Install QEMU unpacks it into the client's folder, with no download and no administrator prompt.", { v: state.qemu.version })
              : tx("从面板下载 QEMU {v}（约 {mb} MB），校验后解压到客户端目录，不需要管理员确认。面板没有提供时改用 QEMU 官方 Windows 安装包（约 {imb} MB，Windows 会弹出一次管理员确认）。也可以自己安装到 C:\Program Files\qemu 后点「重新检测」。", "Downloads QEMU {v} (about {mb} MB) from the panel, checks it and unpacks it into the client's folder, with no administrator prompt. If the panel does not offer it, the official QEMU installer for Windows is used instead (about {imb} MB; Windows asks once for administrator approval). Or install QEMU yourself in C:\Program Files\qemu and press Check again.", { v: state.qemu.version, mb: state.qemu.sizeMb, imb: state.qemu.installerMb ?? 0 })}</p>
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
                  if (!await confirm(tx("删除选中的 {n} 台虚拟机？它们会关机并移到回收站，7 天内可以还原：{names}", "Delete the {n} selected machines? They are turned off and moved to the recycle bin, where they can be restored for 7 days: {names}", { n: chosen.length, names: chosen.map((machine) => machine.name).join("、") }), { destructive: true, confirmLabel: tx("删除 {n} 台", "Delete {n}", { n: chosen.length }), requireText: String(chosen.length) })) return;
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

function Fact({ icon, label, value, detail, action }: { icon: React.ReactNode; label: string; value: string; detail?: string; action?: React.ReactNode }) {
  return (
    <div className="min-w-0 rounded-lg border bg-card p-3">
      <p className="flex items-center gap-1.5 text-xs text-muted-foreground">{icon}{label}{action && <span className="-my-1 ml-auto">{action}</span>}</p>
      <p title={value} className="mt-1 truncate text-sm font-semibold">{value}</p>
      {detail && <p title={detail} className="mt-0.5 truncate text-xs text-muted-foreground">{detail}</p>}
    </div>
  );
}

// StorageDialog moves images and machine disks to a folder on another drive.
function StorageDialog({ state, onClose, onStarted }: { state: LabState; onClose: () => void; onStarted: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const currentDrive = state.root.slice(0, 2).toUpperCase();
  const suggested = (drive: LabDrive) => `${drive.root}ServerPanel-VMLab`;
  const roomiest = [...state.drives].filter((drive) => drive.root.slice(0, 2).toUpperCase() !== currentDrive).sort((a, b) => b.freeMb - a.freeMb)[0];
  const [path, setPath] = useState(roomiest ? suggested(roomiest) : state.root);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const running = state.machines.filter((machine) => machine.status !== "stopped");
  const usedMb = state.images.reduce((sum, image) => sum + Math.round((image.bytes || 0) / 1048576), 0) + state.machines.reduce((sum, machine) => sum + machine.diskMb, 0);
  const chosenDrive = path.slice(0, 2).toUpperCase();

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setSubmitting(true);
    setError("");
    try {
      await lab("storage", { method: "POST", body: JSON.stringify({ path: path.trim() }) });
      toast(tx("正在迁移", "Moving"), tx("虚拟机和镜像正在移到 {path}", "Machines and images are moving to {path}", { path: path.trim() }));
      onStarted();
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{tx("更改存放位置", "Change where the lab is stored")}</DialogTitle>
          <DialogDescription>{tx("系统镜像和虚拟机硬盘都放在这里。已有的镜像和虚拟机会一起移过去，之后新建的也放在这里。", "System images and machine disks live here. Existing images and machines move with it, and new ones are created there.")}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void submit(event)}>
          <div className="grid gap-2 sm:grid-cols-2">
            {state.drives.map((drive) => {
              const selected = chosenDrive === drive.root.slice(0, 2).toUpperCase();
              return (
                <PlainButton key={drive.root} type="button" onClick={() => setPath(drive.root.slice(0, 2).toUpperCase() === currentDrive ? state.dataRoot : suggested(drive))}
                  className={cn("rounded-lg border bg-card p-3 text-left text-sm transition-colors hover:bg-muted", selected && "border-primary ring-1 ring-primary")}>
                  <span className="flex items-center gap-1.5 font-medium"><HardDrive className="h-4 w-4" />{drive.root.slice(0, 2)} {drive.label}</span>
                  <span className="mt-1 block text-xs text-muted-foreground">{tx("剩余 {free} / 共 {total}", "{free} free of {total}", { free: gb(drive.freeMb), total: gb(drive.totalMb) })}</span>
                  <span className="mt-1.5 block h-1 overflow-hidden rounded-full bg-muted"><span className="block h-full rounded-full bg-primary" style={{ width: `${Math.min(100, Math.round(100 * (1 - drive.freeMb / Math.max(1, drive.totalMb))))}%` }} /></span>
                </PlainButton>
              );
            })}
          </div>
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("文件夹（可以改成任意本地硬盘上的文件夹）", "Folder (any folder on a local hard disk)")}</span>
            <Input className="h-9 w-full rounded-lg border border-input bg-background px-2.5 font-mono text-sm" value={path} onChange={(event) => setPath(event.target.value)} spellCheck={false} required /></label>
          <p className="text-xs text-muted-foreground">{tx("现在：{root}，占用约 {used}。换到其他硬盘时会复制后再删除原文件，复制期间不能开机或新建。", "Now: {root}, about {used}. Moving to another drive copies first and removes the originals afterwards; machines cannot start or be created meanwhile.", { root: state.root, used: gb(usedMb) })}</p>
          {running.length > 0 && <p className="flex items-center gap-1.5 text-xs text-warning"><AlertTriangle className="h-3.5 w-3.5" />{tx("先关闭这些虚拟机：{names}", "Shut these machines down first: {names}", { names: running.map((machine) => machine.name).join(", ") })}</p>}
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2 pt-1">
            <Button type="button" variant="outline" onClick={onClose}>{tx("取消", "Cancel")}</Button>
            <Button type="submit" disabled={submitting || running.length > 0 || !path.trim()}>{submitting && <Loader2 className="h-4 w-4 animate-spin" />}{tx("移到这里", "Move here")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function JobBar({ job }: { job: LabJob }) {
  return (
    <div className="space-y-1">
      <p className="flex items-center gap-2 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{job.message}<span className="num ml-auto">{Math.round(job.progress * 100)}%</span></p>
      <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className="h-full rounded-full bg-primary transition-[width] duration-500" style={{ width: `${Math.max(2, job.progress * 100)}%` }} /></div>
    </div>
  );
}

const statusLook = { running: "success", paused: "warning", stopped: "secondary" } as const;

// Readiness is the preparation list: what this computer needs before
// machines run well, each with its fix.
function Readiness({ state, acting, onRun }: { state: LabState; acting: string; onRun: (key: string, path: string, body?: unknown) => void }) {
  const { tx } = useI18n();
  const { engine, readiness } = state;
  const jobRunning = (target: string) => state.jobs.some((job) => job.state === "running" && job.target === target);
  const items: { key: string; ok: boolean; optional?: boolean; title: string; detail: string; action?: { label: string; run: () => void; busy: boolean } }[] = [
    { key: "engine", ok: engine.found, title: tx("虚拟化引擎 QEMU", "QEMU"), detail: engine.found ? `QEMU ${engine.version || ""}` : tx("见上方安装说明", "See the install step above") },
    {
      key: "accel", ok: engine.whpx, title: tx("硬件加速（Windows 虚拟机监控程序平台）", "Hardware acceleration (Windows Hypervisor Platform)"),
      detail: engine.whpx ? tx("已开启，虚拟机以接近原生的速度运行", "On; machines run at near-native speed")
        : readiness?.platformPending ? tx("已开启，重启电脑后生效；重启后点「重新检测」", "Turned on; it works after the computer restarts. Press Check again afterwards")
          : readiness && !readiness.virtFirmware ? tx("没有开启时虚拟机会很慢。CPU 的虚拟化可能在 BIOS/UEFI 里关着：开机时进入 BIOS，打开 Intel VT-x 或 AMD-V（SVM），再点下面的按钮开启 Windows 功能", "Without it machines are slow. CPU virtualization may be off in the BIOS/UEFI: enter it at power-on and turn on Intel VT-x or AMD-V (SVM), then turn the Windows feature on below")
            : tx("没有开启时虚拟机会很慢。一键开启 Windows 功能（家庭版也有，不需要 Hyper-V），之后需要重启电脑", "Without it machines are slow. Turn the Windows feature on (Home editions have it; Hyper-V is not needed); the computer must restart afterwards"),
      action: engine.whpx || readiness?.platformPending ? undefined : { label: tx("一键开启", "Turn on"), run: () => onRun("setup:platform", "setup/platform"), busy: jobRunning("setup:platform") || acting === "setup:platform" },
    },
    {
      key: "defender", ok: Boolean(readiness?.defenderExcluded), optional: true, title: tx("Defender 排除（可选）", "Defender exclusion (optional)"),
      detail: readiness?.defenderExcluded ? tx("实验室文件夹和 QEMU 已排除，扫描不会拖慢虚拟机硬盘", "The lab folder and QEMU are excluded, so scanning does not slow machine disks") : tx("Microsoft Defender 会扫描虚拟机硬盘的每次写入，明显变慢。排除实验室文件夹 {path} 和 QEMU 进程", "Microsoft Defender scans every write to machine disks, which slows them a lot. Exclude the lab folder {path} and QEMU's processes", { path: readiness?.storage || state.root }),
      action: readiness?.defenderExcluded ? undefined : { label: tx("添加排除", "Exclude"), run: () => onRun("setup:defender", "setup/defender"), busy: jobRunning("setup:defender") || acting === "setup:defender" },
    },
    {
      key: "autostart", ok: state.clientAutostart, title: tx("客户端开机时启动", "Client starts with Windows"),
      detail: state.clientAutostart ? tx("电脑重启后虚拟机会自动恢复运行", "Machines come back after the computer restarts") : tx("不开启的话，电脑重启后要手动打开客户端，虚拟机才会恢复", "Otherwise machines come back only when you open the client after a restart"),
      action: state.clientAutostart ? undefined : { label: tx("开启", "Turn on"), run: () => onRun("setup:autostart", "setup/autostart", { on: true }), busy: acting === "setup:autostart" },
    },
    ...(readiness?.laptop ? [{
      key: "lid", ok: !readiness.lidSleeps, title: tx("合上笔记本盖子时不睡眠（接通电源时）", "Lid closed does not sleep (plugged in)"),
      detail: readiness.lidSleeps ? tx("现在接通电源合盖时电脑会睡眠，虚拟机会随之暂停。可改为合盖时不采取任何操作；使用电池时保持原设置", "Plugged in, closing the lid now sleeps the computer and the machines stop with it. Set it to do nothing then; on battery it stays as it is") : tx("接通电源时合盖不会睡眠，虚拟机继续运行", "Plugged in, closing the lid does not sleep; machines keep running"),
      action: readiness.lidSleeps ? { label: tx("改为不睡眠", "Keep awake"), run: () => onRun("setup:lid", "setup/lid"), busy: acting === "setup:lid" } : undefined,
    }] : []),
    {
      key: "image", ok: state.images.some((image) => image.cached), optional: true, title: tx("系统镜像", "System image"),
      detail: state.images.some((image) => image.cached) ? tx("已有可用的镜像，新建虚拟机无需等待下载", "An image is ready, so new machines need no download") : tx("新建虚拟机时会自动下载；已经下载好的可以在下方「系统镜像」里导入", "Downloaded when you create a machine; one you already have can be imported under Images below"),
    },
  ];
  const missing = items.filter((item) => !item.ok && !item.optional).length;
  const [open, setOpen] = useState(missing > 0);
  const done = items.filter((item) => item.ok).length;
  return (
    <div className="rounded-lg border">
      <PlainButton type="button" className="flex w-full items-center gap-2 p-3 text-left text-sm" aria-expanded={open} onClick={() => setOpen(!open)}>
        {missing > 0 ? <AlertTriangle className="h-4 w-4 text-warning" /> : <ShieldCheck className="h-4 w-4 text-success" />}
        <span className="font-medium">{missing > 0 ? tx("准备清单：还有 {n} 项需要处理", "Preparation: {n} to do", { n: missing }) : tx("准备就绪", "Ready")}</span>
        <span className="num text-xs text-muted-foreground">{done}/{items.length}</span>
        <span className="ml-auto text-xs text-primary">{open ? tx("收起", "Hide") : tx("查看", "Show")}</span>
      </PlainButton>
      {open && (
        <ul className="space-y-2 border-t p-3">
          {items.map((item) => (
            <li key={item.key} className="flex items-start gap-2 text-sm">
              <span className={cn("mt-1 h-2.5 w-2.5 shrink-0 rounded-full", item.ok ? "bg-success" : item.optional ? "bg-muted-foreground/40" : "bg-warning")} />
              <div className="min-w-0 flex-1">
                <p className="font-medium">{item.title}</p>
                <p className="text-xs text-muted-foreground">{item.detail}</p>
              </div>
              {item.action && <Button size="sm" variant="outline" className="h-7 shrink-0" disabled={item.action.busy} onClick={item.action.run}>{item.action.busy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{item.action.label}</Button>}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// GuardNote says what the client does to keep machines running.
function GuardNote({ autostart }: { autostart: boolean }) {
  const { tx } = useI18n();
  return (
    <div className="mb-3 flex gap-2 rounded-lg border bg-card p-3 text-xs text-muted-foreground">
      <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-success" />
      <div className="space-y-1">
        <p>{tx("客户端在运行时会守护虚拟机：意外退出会自动重新开机（10 分钟内最多 3 次）；有虚拟机运行时电脑不会空闲睡眠；Windows 关机时先让虚拟机正常关机。关掉客户端窗口不影响虚拟机运行。", "While the client runs it looks after the machines: one that fails is started again (up to 3 times in 10 minutes), the computer does not sleep when idle while machines run, and machines shut down cleanly before Windows does. Closing the client's window leaves them running.")}</p>
        {autostart
          ? <p>{tx("电脑重启后，客户端随 Windows 启动，并把之前在运行的虚拟机自动开机。", "After the computer restarts, the client starts with Windows and starts the machines that were running.")}</p>
          : <p className="flex items-center gap-1.5 text-warning"><AlertTriangle className="h-3.5 w-3.5" />{tx("客户端没有设置开机时启动：电脑重启后虚拟机要等你打开客户端才会恢复。可在客户端「设置 → 开机时启动」打开。", "The client does not start with Windows, so after a restart machines come back only when you open it. Turn on Settings → Start with Windows in the client.")}</p>}
      </div>
    </div>
  );
}

// Warnings says what this computer is running short of for the machines.
function Warnings({ warnings, onMove }: { warnings: LabWarning[]; onMove: () => void }) {
  const { tx } = useI18n();
  if (warnings.length === 0) return null;
  return (
    <div className="mb-3 space-y-1.5">
      {warnings.map((warning) => {
        const free = gb(warning.freeMb);
        const text = {
          "disk-critical": tx("虚拟机所在硬盘只剩 {free}：写满时虚拟机会被暂停，快照和开机也会被拒绝。请清理空间或更换存放位置。", "Only {free} left on the lab's disk: machines are paused when it fills, and snapshots and starts are refused. Free space or move the lab.", { free }),
          "disk-low": tx("虚拟机所在硬盘只剩 {free}，建议尽早清理或更换存放位置。", "{free} left on the lab's disk; free space or move the lab soon.", { free }),
          "disk-overcommit": tx("虚拟机硬盘最多还能再增长 {need}，而所在硬盘只剩 {free}；都用满之前请留意空间。", "The machines' disks can still grow by {need}, but the drive has {free} free; keep an eye on space before they fill.", { need: gb(warning.needMb || 0), free }),
          "memory-low": tx("电脑可用内存只剩 {free}，虚拟机和其他程序可能明显变慢。可以关闭不用的程序或部分虚拟机。", "Only {free} of memory free; machines and programs may slow down. Close programs or some machines.", { free }),
        }[warning.kind];
        const disk = warning.kind !== "memory-low";
        return (
          <div key={warning.kind} className={cn("flex items-start gap-2 rounded-lg border p-3 text-xs", warning.level === "critical" ? "border-destructive/50 text-destructive" : "border-warning/50 text-warning")}>
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
            <p className="flex-1">{text}</p>
            {disk && <Button variant="outline" size="sm" className="h-7 shrink-0" onClick={onMove}>{tx("更换存放位置", "Move the lab")}</Button>}
          </div>
        );
      })}
    </div>
  );
}

// EventLine shows the last thing the lab did to a machine on its own.
function EventLine({ machine }: { machine: LabMachine }) {
  const { tx } = useI18n();
  if (!machine.event || !machine.eventAt) return null;
  const at = new Date(machine.eventAt);
  if (Date.now() - at.getTime() > 7 * 86400_000) return null;
  const when = at.toLocaleString();
  const words: Record<string, [string, string, boolean]> = {
    restored: [tx("{when} 电脑重启后已自动恢复运行", "{when}: started again after the computer restarted", { when }), "", false],
    "guest-shutdown": [tx("{when} 在系统内执行了关机，已保持关机", "{when}: shut down from inside; left off", { when }), "", false],
    restarted: [tx("{when} 意外退出，已自动重新开机", "{when}: stopped unexpectedly and was started again", { when }), machine.eventDetail || "", true],
    "crash-loop": [tx("{when} 10 分钟内意外退出 3 次，已停止自动重启", "{when}: failed 3 times in 10 minutes; no longer restarted", { when }), machine.eventDetail || "", true],
    "disk-full": [tx("{when} 这台电脑的硬盘写满，虚拟机已暂停；腾出空间后点「继续」", "{when}: this computer's disk is full, so the machine was paused; free some space and press Resume", { when }), machine.eventDetail || "", true],
    ready: [tx("{when} 首次启动完成，已可登录使用", "{when}: first boot finished; ready to log in", { when }), "", false],
    "first-boot": [tx("{when} 首次启动没有完成", "{when}: the first boot did not finish", { when }), machine.eventDetail || "", true],
    "agent-failed": [tx("{when} 面板 Agent 没有运行，可点「重新接入面板」", "{when}: the panel Agent is not running; press Re-enroll", { when }), machine.eventDetail || "", true],
    "hung-reset": [tx("{when} 虚拟机内的系统长时间没有响应，已自动重启", "{when}: the system inside stopped answering and was reset", { when }), machine.eventDetail || "", true],
    "forward-skipped": [tx("{when} 部分端口转发没有生效：端口被其他程序占用", "{when}: some port forwards were skipped because other programs use their ports", { when }), machine.eventDetail || "", true],
    "start-failed": [tx("{when} 自动开机没有成功", "{when}: could not be started again", { when }), machine.eventDetail || "", true],
    idle: [machine.eventDetail?.startsWith("shut down") ? tx("{when} 空闲已久，已自动关机", "{when}: shut down after being idle", { when }) : tx("{when} 空闲已久，已自动暂停；点「继续」恢复", "{when}: paused after being idle; press Resume", { when }), "", false],
  };
  const [text, detail, warn] = words[machine.event] || [machine.event, machine.eventDetail || "", false];
  return <p title={detail || undefined} className={cn("mt-0.5 truncate text-xs", warn ? "text-warning" : "text-muted-foreground")}>{text}{detail ? ` — ${detail}` : ""}</p>;
}

// CloneDialog copies a stopped machine into a new one with its own identity.
function CloneDialog({ machine, names, onClose, onChanged }: { machine: LabMachine; names: string[]; onClose: () => void; onChanged: () => void }) {
  const { tx } = useI18n();
  let suggestion = `${machine.name}-2`;
  for (let index = 3; names.includes(suggestion); index++) suggestion = `${machine.name}-${index}`;
  const [name, setName] = useState(suggestion.slice(0, 31));
  const [agent, setAgent] = useState(machine.agent);
  const [start, setStart] = useState(true);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    setError("");
    try {
      const agentCommand = agent ? await agentInstallCommand() : "";
      await lab(`vms/${machine.id}/clone`, { method: "POST", body: JSON.stringify({ name: name.trim(), agentCommand, start: start || agent }) });
      onChanged();
      onClose();
    } catch (failure) {
      setError(labErrorText(failure instanceof Error ? failure.message : String(failure), tx));
    } finally {
      setWorking(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{tx("克隆虚拟机：{name}", "Clone: {name}", { name: machine.name })}</DialogTitle>
          <DialogDescription>{tx("复制这台虚拟机的硬盘（只复制和基础镜像不同的部分）。克隆出来的是一台新主机：第一次开机时断开网络，重新生成机器标识并清除原来的面板 Agent 身份，然后再联网；快照和端口转发不复制。", "Copies this machine's disk (only what differs from its image). The clone is a new host: its first start is without a network while it gets a new machine-id and loses the original's panel Agent identity, then it starts with its network. Snapshots and port forwards are not copied.")}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void submit(event)}>
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("新名称（也是主机名）", "New name (also the hostname)")}</span>
            <Input className={`w-auto ${cn(field, "font-mono")}`} value={name} onChange={(event) => setName(event.target.value)} pattern="[a-z][a-z0-9-]{1,30}" required /></label>
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={agent} onChange={(event) => setAgent(event.target.checked)} />{tx("安装面板 Agent，作为新主机加入主机列表", "Install the panel Agent and join the host list as a new host")}</label>
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={start || agent} disabled={agent} onChange={(event) => setStart(event.target.checked)} />{tx("完成后开机", "Start it when done")}</label>
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2 pt-1">
            <Button type="button" variant="outline" onClick={onClose}>{tx("取消", "Cancel")}</Button>
            <Button type="submit" disabled={working}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{tx("克隆", "Clone")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

type LabExportFile = { path: string; name: string; sizeMb: number; modTime: string };

// ImportDialog makes a machine from an exported zip, or around a disk made by
// VMware, Hyper-V, VirtualBox or KVM.
function ImportDialog({ images, names, onClose, onChanged }: { images: LabImage[]; names: string[]; onClose: () => void; onChanged: () => void }) {
  const { tx } = useI18n();
  const [files, setFiles] = useState<LabExportFile[]>([]);
  const [path, setPath] = useState("");
  const [name, setName] = useState("");
  const [newIdentity, setNewIdentity] = useState(false);
  const [agent, setAgent] = useState(true);
  const [start, setStart] = useState(true);
  const [imageId, setImageId] = useState(images[0]?.id || "ubuntu-24.04");
  const [cpus, setCpus] = useState(2);
  const [memoryMb, setMemoryMb] = useState(2048);
  const [labNetwork, setLabNetwork] = useState(false);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  const foreign = /\.(vmdk|vhdx?|vdi|qcow2|img|raw|ova)"?\s*$/i.test(path.trim());
  const choose = (file: LabExportFile) => {
    setPath(file.path);
    const taken = names.includes(file.name);
    setName(taken ? `${file.name}-2`.slice(0, 31) : file.name);
    setNewIdentity(taken);
  };
  useEffect(() => {
    void lab<{ files: LabExportFile[] }>("imports").then((answer) => {
      setFiles(answer.files || []);
      const first = answer.files?.[0];
      if (first) choose(first);
    }, () => undefined);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    setError("");
    try {
      const agentCommand = (foreign || newIdentity) && agent ? await agentInstallCommand() : "";
      const disk = foreign ? { imageId, cpus, memoryMb, labNetwork } : {};
      await lab("imports", { method: "POST", body: JSON.stringify({ path: path.trim(), name: name.trim(), newIdentity: foreign || newIdentity, agentCommand, start: start || Boolean(agentCommand), ...disk }) });
      onChanged();
      onClose();
    } catch (failure) {
      setError(labErrorText(failure instanceof Error ? failure.message : String(failure), tx));
    } finally {
      setWorking(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{tx("导入虚拟机", "Import a machine")}</DialogTitle>
          <DialogDescription>{tx("导入实验室导出的虚拟机文件（ServerPanel-VM-….zip），或其他软件的虚拟硬盘：VMware 的 vmdk / ova、Hyper-V 的 vhd / vhdx、VirtualBox 的 vdi、KVM 的 qcow2 / raw。", "Imports a machine file the lab exported (ServerPanel-VM-….zip), or another program's disk: VMware vmdk / ova, Hyper-V vhd / vhdx, VirtualBox vdi, KVM qcow2 / raw.")}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void submit(event)}>
          {files.length > 0 && (
            <div className="space-y-1 text-sm">
              <span className="text-muted-foreground">{tx("在「下载」和桌面里找到的文件", "Found in Downloads and on the desktop")}</span>
              <div className="max-h-36 space-y-1 overflow-auto">
                {files.map((file) => (
                  <PlainButton type="button" key={file.path} onClick={() => choose(file)} className={cn("flex w-full items-center justify-between gap-2 rounded-lg border px-2.5 py-1.5 text-left text-xs", file.path === path ? "border-primary bg-primary/5" : "hover:bg-muted")}>
                    <span className="min-w-0 truncate font-mono">{file.path}</span><span className="num shrink-0 text-muted-foreground">{file.name} · {gb(file.sizeMb)}</span>
                  </PlainButton>
                ))}
              </div>
            </div>
          )}
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("文件的完整路径", "Full path of the file")}</span>
            <Input className={`w-auto ${cn(field, "font-mono")}`} value={path} onChange={(event) => setPath(event.target.value)} placeholder="D:\Downloads\ServerPanel-VM-web.zip" required /></label>
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{foreign ? tx("名称（留空则用文件名）", "Name (empty uses the file name)") : tx("名称（留空则用文件里的名称）", "Name (empty keeps the one in the file)")}</span>
            <Input className={`w-auto ${cn(field, "font-mono")}`} value={name} onChange={(event) => setName(event.target.value)} pattern="[a-z][a-z0-9-]{1,30}" /></label>
          {foreign && (
            <>
              <div className="grid grid-cols-3 gap-2">
                <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("硬盘上的系统", "System on the disk")}</span>
                  <Select className={`w-auto ${field}`} value={imageId} onChange={(event) => setImageId(event.target.value)}>
                    {images.map((image) => <option key={image.id} value={image.id}>{image.family === "rhel" ? tx("{n} 系（RHEL）", "{n} family (RHEL)", { n: image.name }) : `${image.name} ${image.version}`}</option>)}
                  </Select></label>
                <label className="space-y-1 text-sm"><span className="text-muted-foreground">CPU</span>
                  <Input className={`w-auto ${field}`} type="number" min={1} value={cpus} onChange={(event) => setCpus(Number(event.target.value))} required /></label>
                <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("内存 MB", "Memory MB")}</span>
                  <Input className={`w-auto ${field}`} type="number" min={512} step={256} value={memoryMb} onChange={(event) => setMemoryMb(Number(event.target.value))} required /></label>
              </div>
              <p className="rounded-lg border bg-muted/40 p-2 text-xs text-muted-foreground">{tx("硬盘会转换成 qcow2 存进实验室，原文件不变。系统里装了 cloud-init（云镜像都有）时，实验室的登录密钥和面板 Agent 会自动生效；没有时可以用串口控制台和硬盘里原来的账号登录。", "The disk is converted to qcow2 in the lab; the original file is left as it is. With cloud-init inside (cloud images have it) the lab's login key and the panel Agent take effect; without it, sign in on the serial console with the disk's own accounts.")}</p>
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={agent} onChange={(event) => setAgent(event.target.checked)} />{tx("安装面板 Agent，加入主机列表（需要 cloud-init）", "Install the panel Agent and join the host list (needs cloud-init)")}</label>
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={labNetwork} onChange={(event) => setLabNetwork(event.target.checked)} />{tx("加入实验室内网", "Join the lab network")}</label>
            </>
          )}
          {!foreign && <div className="space-y-1.5 text-sm">
            <label className="flex items-start gap-2"><Radio className="mt-1" checked={!newIdentity} onChange={() => setNewIdentity(false)} /><span>{tx("迁移过来：还是同一台主机，面板 Agent 保持不变（不要同时运行原来那台）", "Moved here: the same host, its panel Agent unchanged (do not run the original at the same time)")}</span></label>
            <label className="flex items-start gap-2"><Radio className="mt-1" checked={newIdentity} onChange={() => setNewIdentity(true)} /><span>{tx("作为新机器：重新生成机器标识，清除原来的 Agent 身份", "As a new machine: a new machine-id, the original's Agent identity removed")}</span></label>
          </div>}
          {!foreign && newIdentity && <label className="flex items-center gap-2 text-sm"><Checkbox checked={agent} onChange={(event) => setAgent(event.target.checked)} />{tx("安装面板 Agent，作为新主机加入主机列表", "Install the panel Agent and join the host list as a new host")}</label>}
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={start || ((foreign || newIdentity) && agent)} disabled={(foreign || newIdentity) && agent} onChange={(event) => setStart(event.target.checked)} />{tx("完成后开机", "Start it when done")}</label>
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2 pt-1">
            <Button type="button" variant="outline" onClick={onClose}>{tx("取消", "Cancel")}</Button>
            <Button type="submit" disabled={working || !path.trim()}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{tx("导入", "Import")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
// SettingsDialog changes a machine after it was made.
function ImagesCard({ images, acting, onDownload, onImport, onRemove }: { images: LabImage[]; acting: string; onDownload: (image: LabImage) => void; onImport: (image: LabImage, path: string) => void; onRemove: (image: LabImage) => void }) {
  const { tx } = useI18n();
  const [importing, setImporting] = useState("");
  const [path, setPath] = useState("");
  return (
    <Card>
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2"><HardDrive className="h-4 w-4" />{tx("系统镜像", "Images")}</CardTitle>
        <CardDescription>{tx("各发行版官方的最小化云镜像，优先从国内镜像站下载，并按官方公布的校验值验证。每个镜像只下载一次，虚拟机的硬盘只保存自己改动的部分。", "Each distribution's official minimal cloud image, fetched from a mirror in China where possible and checked against the checksum the project publishes. An image is downloaded once; a machine's disk keeps only its own changes.")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
        {images.map((image) => {
          const busy = image.busy || acting === `image:${image.id}`;
          return (
            <div key={image.id} className="rounded-lg border bg-card p-3">
              <div className="flex items-center gap-2">
                <div className="min-w-0 flex-1">
                  <p className="truncate text-sm font-medium">{image.name} {image.version}</p>
                  <p className="truncate text-xs text-muted-foreground">{image.cached ? tx("已下载 · {size}", "Downloaded · {size}", { size: gb(Math.round((image.bytes || 0) / 1048576)) }) : tx("约 {size}，首次使用时下载", "About {size}, downloaded when first used", { size: gb(image.sizeMb) })}</p>
                </div>
                {image.cached
                  ? <Button variant="ghost" size="icon" className="h-7 w-7" title={tx("删除镜像", "Delete image")} aria-label={tx("删除镜像", "Delete image")} disabled={busy} onClick={() => onRemove(image)}><Trash2 className="h-4 w-4" /></Button>
                  : image.found
                    ? <Button size="sm" disabled={busy} onClick={() => onImport(image, image.found!)}>{busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <HardDrive className="h-3.5 w-3.5" />}{tx("导入", "Import")}</Button>
                    : <Button variant="outline" size="sm" disabled={busy} onClick={() => onDownload(image)}>{busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}{tx("下载", "Download")}</Button>}
              </div>
              {!image.cached && image.found && <p className="mt-1 truncate text-xs text-success" title={image.found}>{tx("已在这台电脑上找到：{path}", "Found on this computer: {path}", { path: image.found })}</p>}
              {!image.cached && !busy && (importing === image.id ? (
                <form className="mt-2 flex items-center gap-1.5" onSubmit={(event) => { event.preventDefault(); onImport(image, path); setImporting(""); }}>
                  <Input className="h-8 min-w-0 flex-1 rounded-lg border border-input bg-background px-2 text-xs" value={path} onChange={(event) => setPath(event.target.value)} placeholder={tx("文件或所在文件夹的完整路径，如 D:\\Downloads", "Full path of the file or its folder, e.g. D:\\Downloads")} required autoFocus />
                  <Button type="submit" size="sm" className="h-8">{tx("导入", "Import")}</Button>
                  <Button type="button" size="sm" variant="ghost" className="h-8" onClick={() => setImporting("")}>{tx("取消", "Cancel")}</Button>
                </form>
              ) : (
                <PlainButton type="button" className="mt-1 text-xs text-primary hover:underline" title={tx("文件名需为 {file}；在资源管理器里按住 Shift 右键文件可「复制为路径」", "The file must be named {file}; in Explorer, Shift+right-click it and choose Copy as path", { file: image.file })} onClick={() => { setImporting(image.id); setPath(""); }}>{tx("已经下载好了？从本地导入", "Already downloaded? Import it")}</PlainButton>
              ))}
            </div>
          );
        })}
      </CardContent>
    </Card>
  );
}

// Terminal colour and cursor sequences, which a log shows as noise.
const terminalCodes = new RegExp(String.fromCharCode(27) + "(\[[0-9;?]*[A-Za-z]|[()][0-9A-Za-z]|[=>])|\r", "g");

function rate(bytesPerSecond: number) {
  if (bytesPerSecond >= 1 << 20) return `${(bytesPerSecond / (1 << 20)).toFixed(1)} MB/s`;
  if (bytesPerSecond >= 1 << 10) return `${(bytesPerSecond / (1 << 10)).toFixed(0)} KB/s`;
  return `${Math.round(bytesPerSecond)} B/s`;
}

function Meter({ label, value, percent, title }: { label: string; value: string; percent?: number; title?: string }) {
  const level = percent === undefined ? "" : percent >= 90 ? "bg-destructive" : percent >= 75 ? "bg-warning" : "bg-primary";
  return (
    <div className="min-w-0 space-y-1" title={title}>
      <div className="flex items-baseline justify-between gap-1 text-micro"><span className="shrink-0 whitespace-nowrap text-muted-foreground">{label}</span><span className="num truncate font-medium">{value}</span></div>
      <div className="h-1 rounded-full bg-muted">{percent !== undefined && <div className={cn("h-1 rounded-full", level)} style={{ width: `${Math.max(2, Math.min(100, percent))}%` }} />}</div>
    </div>
  );
}

// Sparkline draws one series over the last minutes; max fixes the top (100
// for percentages) or follows the data.
function Sparkline({ values, max, label, current }: { values: number[]; max?: number; label: string; current: string }) {
  const width = 240;
  const height = 40;
  const top = max ?? Math.max(1, ...values) * 1.15;
  const points = values.map((value, index) => `${values.length === 1 ? width : (index / (values.length - 1)) * width},${height - (Math.min(value, top) / top) * height}`).join(" ");
  return (
    <div className="space-y-0.5">
      <div className="flex items-baseline justify-between text-micro"><span className="text-muted-foreground">{label}</span><span className="num font-medium">{current}</span></div>
      <svg viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" className="h-10 w-full rounded bg-muted/40" role="img" aria-label={label}>
        {values.length > 1 && <polygon points={`0,${height} ${points} ${width},${height}`} className="fill-primary/15" />}
        {values.length > 0 && <polyline points={points} fill="none" className="stroke-primary" strokeWidth={1.5} vectorEffect="non-scaling-stroke" />}
      </svg>
    </div>
  );
}

// Usage shows what a running machine uses now, and its last minutes on demand.
function Usage({ machine }: { machine: LabMachine }) {
  const { tx } = useI18n();
  const [open, setOpen] = useState(false);
  const [samples, setSamples] = useState<LabSample[]>([]);
  useEffect(() => {
    if (!open) return;
    let alive = true;
    const load = () => void lab<{ samples: LabSample[] }>(`vms/${machine.id}/stats`).then((answer) => { if (alive) setSamples(answer.samples || []); }, () => undefined);
    load();
    const timer = window.setInterval(load, 10_000);
    return () => { alive = false; window.clearInterval(timer); };
  }, [open, machine.id]);
  const stats = machine.stats;
  if (machine.status !== "running") return null;
  if (!stats) return <p className="mt-2 text-micro text-muted-foreground">{tx("正在采集资源使用情况…", "Measuring its use…")}</p>;
  const memory = stats.memTotalMb ? `${gb(stats.memUsedMb || 0)} / ${gb(stats.memTotalMb)}` : gb(stats.hostMb || 0);
  return (
    <div className="mt-2 rounded-lg border bg-muted/20 p-2">
      <div className="grid grid-cols-2 gap-x-3 gap-y-1.5 sm:grid-cols-4">
        <Meter label="CPU" value={`${stats.cpu.toFixed(0)}%`} percent={stats.cpu} title={tx("占这台虚拟机全部 {n} 个 CPU 的比例", "Share of all {n} of its CPUs", { n: machine.cpus })} />
        <Meter label={tx("内存", "Memory")} value={memory} percent={stats.memTotalMb ? ((stats.memUsedMb || 0) / stats.memTotalMb) * 100 : undefined}
          title={stats.memTotalMb ? tx("虚拟机系统里已用的内存；占用这台电脑 {host}", "Used inside; takes {host} of this computer", { host: gb(stats.hostMb || 0) }) : tx("占用这台电脑的内存（重启虚拟机后可显示系统内的使用量）", "Taken from this computer (restart it to see the use inside)")} />
        <Meter label={tx("硬盘", "Disk")} value={stats.diskTotalMb ? `${gb(stats.diskUsedMb || 0)} / ${gb(stats.diskTotalMb)}` : "—"} percent={stats.diskTotalMb ? ((stats.diskUsedMb || 0) / stats.diskTotalMb) * 100 : undefined} title={tx("根分区的使用量", "Use of the root filesystem")} />
        <Meter label={tx("网络", "Network")} value={stats.hasNet ? `↓${rate(stats.rxBps)} ↑${rate(stats.txBps)}` : "—"} />
      </div>
      <PlainButton type="button" className="mt-1.5 text-micro text-primary hover:underline" onClick={() => setOpen(!open)}>{open ? tx("收起趋势", "Hide trends") : tx("查看最近 15 分钟趋势", "Last 15 minutes")}</PlainButton>
      {open && (
        <div className="mt-1.5 grid gap-2 sm:grid-cols-3">
          <Sparkline label="CPU %" values={samples.map((sample) => sample.cpu)} max={100} current={`${stats.cpu.toFixed(0)}%`} />
          <Sparkline label={tx("内存", "Memory")} values={samples.map((sample) => sample.memTotalMb ? sample.memUsedMb || 0 : sample.hostMb || 0)} max={stats.memTotalMb || undefined} current={memory} />
          <Sparkline label={tx("网络（收+发）", "Network (in+out)")} values={samples.map((sample) => sample.rxBps + sample.txBps)} current={stats.hasNet ? rate(stats.rxBps + stats.txBps) : "—"} />
        </div>
      )}
    </div>
  );
}
function Forwards({ machine, lanAddresses, onChanged }: { machine: LabMachine; lanAddresses: string[]; onChanged: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [adding, setAdding] = useState(false);
  const [hostPort, setHostPort] = useState("");
  const [guestPort, setGuestPort] = useState("80");
  const [proto, setProto] = useState<"tcp" | "udp">("tcp");
  const [lan, setLan] = useState(false);
  const [working, setWorking] = useState(false);
  const forwards = machine.forwards || [];
  const act = async (work: () => Promise<unknown>) => {
    setWorking(true);
    try {
      await work();
      onChanged();
      return true;
    } catch (failure) {
      toast(tx("端口转发没有改成", "The port forward was not changed"), failure instanceof Error ? failure.message : String(failure));
      return false;
    } finally {
      setWorking(false);
    }
  };
  const add = async (event: FormEvent) => {
    event.preventDefault();
    const ok = await act(() => lab(`vms/${machine.id}/forwards`, { method: "POST", body: JSON.stringify({ proto, hostPort: Number(hostPort), guestPort: Number(guestPort), lan }) }));
    if (ok) {
      setAdding(false);
      setHostPort("");
    }
  };
  const field = "h-8 rounded-lg border border-input bg-background px-2 text-sm";
  return (
    <div className="mt-2 space-y-1">
      {forwards.map((forward) => (
        <p key={`${forward.proto}:${forward.hostPort}`} className="flex items-center gap-1.5 text-xs text-muted-foreground">
          <span className="num truncate">{forward.lan ? (lanAddresses[0] || tx("局域网", "LAN")) : "127.0.0.1"}:{forward.hostPort} → {tx("虚拟机", "machine")} {forward.guestPort}/{forward.proto}</span>
          {forward.proto === "tcp" && machine.status === "running" && <a className="text-primary hover:underline" href={`http://127.0.0.1:${forward.hostPort}`} target="_blank" rel="noreferrer">{tx("打开", "Open")}</a>}
          <PlainButton type="button" className="ml-auto text-muted-foreground hover:text-destructive" title={tx("删除转发", "Remove forward")} aria-label={tx("删除转发", "Remove forward")} disabled={working}
            onClick={() => void act(() => lab(`vms/${machine.id}/forwards/${forward.proto}/${forward.hostPort}`, { method: "DELETE" }))}><X className="h-3.5 w-3.5" /></PlainButton>
        </p>
      ))}
      {adding ? (
        <form className="flex flex-wrap items-center gap-1.5 text-xs" onSubmit={(event) => void add(event)}>
          <span className="text-muted-foreground">{tx("本机端口", "This computer")}</span>
          <Input className={`w-auto ${cn(field, "w-20")}`} type="number" min={1024} max={65535} value={hostPort} onChange={(event) => setHostPort(event.target.value)} placeholder="8080" required autoFocus />
          <span className="text-muted-foreground">→ {tx("虚拟机端口", "machine")}</span>
          <Input className={`w-auto ${cn(field, "w-16")}`} type="number" min={1} max={65535} value={guestPort} onChange={(event) => setGuestPort(event.target.value)} required />
          <Select className={`w-auto ${field}`} value={proto} onChange={(event) => setProto(event.target.value as "tcp" | "udp")}><option value="tcp">TCP</option><option value="udp">UDP</option></Select>
          <label className="flex items-center gap-1" title={tx("局域网里的其他设备也能访问；第一次使用时 Windows 防火墙会询问是否允许 QEMU", "Other devices on the network can reach it too; Windows' firewall asks once whether to allow QEMU")}><Checkbox checked={lan} onChange={(event) => setLan(event.target.checked)} />{tx("允许局域网访问", "Allow the LAN")}</label>
          <Button type="submit" size="sm" className="h-7" disabled={working}>{tx("添加", "Add")}</Button>
          <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setAdding(false)}>{tx("取消", "Cancel")}</Button>
        </form>
      ) : (
        <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setAdding(true)}>{tx("+ 端口转发：从这台电脑访问虚拟机里的网站或服务", "+ Port forward: reach a site or service in the machine from this computer")}</PlainButton>
      )}
    </div>
  );
}

// Snapshots keep the disk as it was, to go back to before a risky change.
function Snapshots({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const open = true;
  const [list, setList] = useState<LabSnapshot[] | null>(null);
  const [name, setName] = useState("");
  const [note, setNote] = useState("");
  const [editing, setEditing] = useState<string | null>(null);
  const [editNote, setEditNote] = useState("");
  const [working, setWorking] = useState(false);
  const running = machine.status === "running";
  const load = useCallback(async () => {
    try {
      setList((await lab<{ snapshots: LabSnapshot[] }>(`vms/${machine.id}/snapshots`)).snapshots);
    } catch (failure) {
      setList([]);
      toast(tx("读取快照失败", "Could not read the snapshots"), failure instanceof Error ? failure.message : String(failure));
    }
  }, [machine.id, toast, tx]);
  useEffect(() => {
    if (open) void load();
  }, [open, load, machine.status, machine.history?.length]);
  const act = async (work: () => Promise<unknown>, failed: string) => {
    setWorking(true);
    try {
      await work();
      return true;
    } catch (failure) {
      toast(failed, failure instanceof Error ? failure.message : String(failure));
      return false;
    } finally {
      setWorking(false);
      if (open) void load();
      onChanged();
    }
  };
  const take = async (event: FormEvent) => {
    event.preventDefault();
    if (await act(() => lab(`vms/${machine.id}/snapshots`, { method: "POST", body: JSON.stringify({ name: name.trim(), note: note.trim() }) }), tx("快照没有拍成", "The snapshot was not taken"))) { setName(""); setNote(""); }
  };
  const revert = async (snapshot: LabSnapshot) => {
    const message = running
      ? tx("回到快照「{name}」？之后写入硬盘的内容都会丢失。虚拟机会先关闭，回滚后重新开机。", "Go back to snapshot \"{name}\"? Everything written to the disk since is lost. The machine is turned off and started again afterwards.", { name: snapshot.name })
      : tx("回到快照「{name}」？之后写入硬盘的内容都会丢失。", "Go back to snapshot \"{name}\"? Everything written to the disk since is lost.", { name: snapshot.name });
    if (!await confirm(message, { destructive: true, confirmLabel: tx("回滚", "Go back") })) return;
    await act(() => lab(`vms/${machine.id}/snapshots/${encodeURIComponent(snapshot.name)}/revert`, { method: "POST" }), tx("没有回滚成功", "Could not go back"));
  };
  const remove = async (snapshot: LabSnapshot) => {
    if (!await confirm(tx("删除快照「{name}」？虚拟机当前的内容不受影响。", "Delete snapshot \"{name}\"? The machine as it is now is not affected.", { name: snapshot.name }), { destructive: true, confirmLabel: tx("删除", "Delete") })) return;
    await act(() => lab(`vms/${machine.id}/snapshots/${encodeURIComponent(snapshot.name)}`, { method: "DELETE" }), tx("快照没有删除", "The snapshot was not deleted"));
  };
  const field = "h-8 rounded-lg border border-input bg-background px-2 text-sm";
  return (
    <div className="mt-1 space-y-1 text-xs">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-3">
        <p className="flex items-center gap-1 text-sm text-muted-foreground"><Camera className="h-4 w-4" />{tx("改动前保存一份，出问题可以回滚", "Keep a copy before a change; go back if it goes wrong")}</p>
        <SnapshotPlan machine={machine} onChanged={onChanged} />
      </div>
      {open && (
        <div className="space-y-1 rounded-lg border p-2">
          {list === null && <p className="flex items-center gap-1.5 text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{tx("读取中", "Loading")}</p>}
          {list?.length === 0 && <p className="text-muted-foreground">{tx("还没有快照。", "No snapshots yet.")}</p>}
          {list?.map((snapshot) => (
            <div key={snapshot.name} className="border-b pb-1 last:border-0">
            <p className="flex items-center gap-1.5">
              <span className="truncate font-medium">{snapshot.name}</span>
              {snapshot.auto && <Badge variant="secondary">{tx("自动", "Auto")}</Badge>}
              <span className="num text-muted-foreground">{new Date(snapshot.at).toLocaleString()}</span>
              <span className="ml-auto flex items-center gap-1">
                <Button type="button" size="sm" variant="ghost" className="h-6 px-1.5 text-xs" disabled={working || machine.busy} onClick={() => void revert(snapshot)}><RotateCcw className="h-3 w-3" />{tx("回滚", "Go back")}</Button>
                <Button type="button" size="sm" variant="ghost" className="h-6 px-1.5 text-xs" disabled={working} onClick={() => { setEditing(snapshot.name); setEditNote(snapshot.note || ""); }}>{tx("备注", "Note")}</Button>
                <PlainButton type="button" className="text-muted-foreground hover:text-destructive" title={tx("删除快照", "Delete snapshot")} aria-label={tx("删除快照", "Delete snapshot")} disabled={working || machine.busy} onClick={() => void remove(snapshot)}><X className="h-3.5 w-3.5" /></PlainButton>
              </span>
            </p>
            {editing === snapshot.name ? (
              <form className="mt-1 flex flex-wrap items-center gap-1.5" onSubmit={(event) => { event.preventDefault(); void act(() => lab(`vms/${machine.id}/snapshots/${encodeURIComponent(snapshot.name)}/note`, { method: "POST", body: JSON.stringify({ note: editNote.trim() }) }), tx("备注没有保存", "The note was not saved")).then((ok) => { if (ok) setEditing(null); }); }}>
                <Input className={cn(field, "min-w-[12rem] flex-1")} value={editNote} maxLength={200} autoFocus onChange={(event) => setEditNote(event.target.value)} placeholder={tx("这个快照是什么状态，如：装好 MySQL 8", "What state it keeps, e.g. MySQL 8 installed")} />
                <Button type="submit" size="sm" className="h-7" disabled={working}>{tx("保存", "Save")}</Button>
                <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setEditing(null)}>{tx("取消", "Cancel")}</Button>
              </form>
            ) : snapshot.note ? <p className="whitespace-pre-wrap pl-0.5 text-muted-foreground">{snapshot.note}</p> : null}
            </div>
          ))}
          <form className="flex flex-wrap items-center gap-1.5 pt-1" onSubmit={(event) => void take(event)}>
            <Input className={`w-auto ${cn(field, "w-48")}`} value={name} maxLength={40} onChange={(event) => setName(event.target.value)} placeholder={tx("快照名称，如：升级前", "Name, e.g. before upgrade")} required />
            <Input className={cn(field, "min-w-[10rem] flex-1")} value={note} maxLength={200} onChange={(event) => setNote(event.target.value)} placeholder={tx("备注（可选）", "Note (optional)")} />
            <Button type="submit" size="sm" className="h-7" disabled={working || machine.busy}>{working ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Camera className="h-3.5 w-3.5" />}{tx("拍快照", "Take snapshot")}</Button>
            {running && <span className="text-muted-foreground">{tx("运行中也可以拍，虚拟机不会停", "Works while running; the machine keeps going")}</span>}
          </form>
        </div>
      )}
    </div>
  );
}

function readinessDone(state: LabState) {
  const readiness = state.readiness;
  return state.engine.found && state.engine.whpx && state.clientAutostart && !(readiness?.laptop && readiness.lidSleeps);
}

// FirstSteps is the machines tab before there is any machine: what to do,
// in order, each ticked when done.
function FirstSteps({ state, onTab, onCreate }: { state: LabState; onTab: (tab: string) => void; onCreate: () => void }) {
  const { tx } = useI18n();
  const steps = [
    { done: readinessDone(state), title: tx("准备这台电脑", "Prepare this computer"), detail: tx("安装 QEMU、开启硬件加速、客户端随 Windows 启动", "Install QEMU, turn on acceleration, start the client with Windows"), action: tx("打开准备清单", "Open the checklist"), run: () => onTab("settings") },
    { done: state.images.some((image) => image.cached), title: tx("下载系统镜像（可选）", "Download an image (optional)"), detail: tx("新建时也会自动下载", "Creating a machine downloads it too"), action: tx("查看镜像", "See images"), run: () => onTab("images") },
    { done: false, title: tx("新建第一台虚拟机", "Create the first machine"), detail: tx("选系统和配置，几分钟后可登录，并出现在面板主机列表", "Pick a system and a size; a few minutes later you can log in and it is in the panel's host list"), action: tx("新建虚拟机", "New machine"), run: onCreate, primary: true },
  ];
  return (
    <div className="rounded-xl border bg-card p-5">
      <div className="flex flex-wrap items-center justify-between gap-2"><p className="font-medium">{tx("三步开始使用虚拟机实验室", "Three steps to start")}</p><PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => onTab("guide")}>{tx("第一次用？看使用说明", "First time? Read the guide")}</PlainButton></div>
      <ol className="mt-3 space-y-3">
        {steps.map((step, index) => (
          <li key={index} className="flex flex-wrap items-center gap-3">
            <span className={cn("grid h-7 w-7 shrink-0 place-items-center rounded-full border text-sm", step.done ? "border-success bg-success/10 text-success" : "text-muted-foreground")}>{step.done ? <Check className="h-4 w-4" /> : index + 1}</span>
            <span className="min-w-0 flex-1"><span className="block text-sm font-medium">{step.title}</span><span className="block text-xs text-muted-foreground">{step.detail}</span></span>
            <Button size="sm" variant={step.primary ? "default" : "outline"} disabled={step.primary && !state.engine.found} onClick={step.run}>{step.action}</Button>
          </li>
        ))}
      </ol>
    </div>
  );
}

// GroupDialog puts one or more machines in a group (or takes them out).
function GroupDialog({ machines, groups, onClose, onChanged }: { machines: LabMachine[]; groups: string[]; onClose: () => void; onChanged: () => void }) {
  const { tx } = useI18n();
  const shared = machines.every((machine) => (machine.group || "") === (machines[0]?.group || "")) ? machines[0]?.group || "" : "";
  const [group, setGroup] = useState(shared);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const save = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    setError("");
    try {
      for (const machine of machines) await lab(`vms/${machine.id}/config`, { method: "POST", body: JSON.stringify({ group: group.trim() }) });
      onChanged();
      onClose();
    } catch (failure) {
      setError(labErrorText(failure instanceof Error ? failure.message : String(failure), tx));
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
          <DialogDescription>{machines.length === 1 ? machines[0].name : tx("{n} 台虚拟机：{names}", "{n} machines: {names}", { n: machines.length, names: machines.map((machine) => machine.name).join("、") })}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void save(event)}>
          <Input className="h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm" list="vmlab-groups" maxLength={40} value={group} autoFocus onChange={(event) => setGroup(event.target.value)} placeholder={tx("分组名称，如：k8s、网站；留空表示不分组", "Group name, e.g. k8s or web; empty for none")} />
          <datalist id="vmlab-groups">{groups.map((item) => <option key={item} value={item} />)}</datalist>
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

// MachineDetail is everything about one machine, in tabs.
function MachineDetail({ machine, actions, state, onChanged, onConsole, hasConsole }: {
  machine: LabMachine; actions: { primary: LabAction[]; more: LabAction[] }; state: LabState; onChanged: () => void; onConsole: (kind: "serial" | "ssh") => void; hasConsole: boolean;
}) {
  const { tx } = useI18n();
  const running = machine.status === "running";
  const badges = <>
    {machine.restartNeeded && running && <Badge variant="warning" title={tx("CPU 或内存已修改，重启虚拟机后生效", "CPUs or memory changed; they apply when the machine restarts")}>{tx("重启后生效", "Restart to apply")}</Badge>}
    {machine.group && <Badge variant="outline">{machine.group}</Badge>}
    {machine.autostart && <Badge variant="secondary">{tx("开机自启", "Autostart")}</Badge>}
  </>;
  const history = machine.history || [];
  const failures = history.filter((entry) => entry.failed && Date.now() - new Date(entry.at).getTime() < 86400_000).length;
  return (
    <div className="space-y-3">
      <DetailHeader name={machine.name} status={machine.busy ? "busy" : machine.status} statusText={statusWords(machine, tx)} badges={badges} busy={machine.busy}
        subtitle={<>{machine.image} · {machine.cpus} {tx("核", "vCPU")} · {gb(machine.memoryMb)} · {machine.diskGb} GB{machine.labIp ? ` · ${machine.labIp}` : ""}</>}
        primary={actions.primary} more={actions.more} />
      <DetailTabs storageKey="server-panel-vmlab-desktop-detail" tabs={[
        { key: "overview", label: tx("概览", "Overview"), content: <Overview machine={machine} state={state} onConsole={onConsole} /> },
        { key: "console", label: tx("控制台", "Console"), content: (
          <Section title={tx("在页面里登录这台虚拟机", "Log in to this machine in the page")}>
            <p className="text-sm text-muted-foreground">{tx("控制台在页面下方打开，可以同时打开多台虚拟机的控制台，用标签切换；点右上角可铺满窗口。", "Consoles open below the list; several machines can be open at once as tabs. The corner button fills the window.")}</p>
            <div className="mt-3 flex flex-wrap gap-2">
              <Button disabled={!running} onClick={() => onConsole("ssh")}><TerminalSquare className="h-4 w-4" />SSH</Button>
              <Button variant="outline" disabled={!running} onClick={() => onConsole("serial")}><Monitor className="h-4 w-4" />{tx("串口控制台", "Serial console")}</Button>
            </div>
            <p className="mt-2 text-xs text-muted-foreground">{running ? tx("SSH 用实验室密钥登录；串口控制台像接在机器上的显示器，开机过程和网络不通时也能用，一次只能一个窗口。", "SSH logs in with the lab key; the serial console is like a screen on the machine and works during boot and without a network, one window at a time.") : tx("开机后才能连接。", "Start the machine to connect.")}{hasConsole ? tx(" 这台虚拟机已有打开的控制台。", " This machine already has a console open.") : ""}</p>
          </Section>
        ) },
        { key: "snapshots", label: tx("快照", "Snapshots"), content: <Section><Snapshots machine={machine} onChanged={onChanged} /></Section> },
        { key: "disks", label: tx("磁盘", "Disks"), content: <DisksPanel machine={machine} onChanged={onChanged} /> },
        { key: "files", label: tx("文件", "Files"), content: <FilesPanel machine={machine} onChanged={onChanged} /> },
        { key: "network", label: tx("网络", "Network"), content: <NetworkPanel machine={machine} lanAddresses={state.lanAddresses || []} onChanged={onChanged} /> },
        { key: "settings", label: tx("设置", "Settings"), content: <div className="space-y-3"><IdleSetting machine={machine} onChanged={onChanged} /><SettingsPanel key={machine.id} machine={machine} onChanged={onChanged} /><ScriptView machine={machine} /></div> },
        { key: "logs", label: tx("日志", "Logs"), content: <LogView machine={machine} /> },
        { key: "events", label: tx("事件", "Events"), badge: failures ? <span className="num ml-1 rounded-full bg-destructive/15 px-1.5 text-micro text-destructive">{failures}</span> : undefined, content: <EventsPanel machine={machine} /> },
      ]} />
    </div>
  );
}

function Overview({ machine, state, onConsole }: { machine: LabMachine; state: LabState; onConsole: (kind: "serial" | "ssh") => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const running = machine.status === "running";
  const sshCommand = machine.sshPort ? `ssh -i "${state.keyPath}" -p ${machine.sshPort} ${machine.username}@127.0.0.1` : "";
  return (
    <div className="space-y-3">
      <EventLine machine={machine} />
      {running && <Section title={tx("资源使用", "Use")}><Usage machine={machine} /></Section>}
      <Section title={tx("配置", "Configuration")}>
        <Facts items={[
          { label: tx("系统", "System"), value: machine.image },
          { label: tx("CPU / 内存", "CPUs / memory"), value: `${machine.cpus} ${tx("核", "vCPU")} · ${gb(machine.memoryMb)}` },
          { label: tx("硬盘", "Disk"), value: `${machine.diskGb} GB（${tx("已用", "used")} ${gb(machine.diskMb)}）${(machine.disks || []).length ? tx(" + {n} 块数据盘", " + {n} data disks", { n: (machine.disks || []).length }) : ""}` },
          ...(machine.template ? [{ label: tx("来自模板", "From template"), value: (state.templates || []).find((template) => template.id === machine.template)?.name || machine.template }] : []),
          { label: tx("运行方式", "Runs with"), value: machine.accel ? (machine.accel === "whpx" ? tx("硬件加速", "Hardware acceleration") : tx("软件模拟", "Emulation")) : "—" },
          { label: tx("创建时间", "Created"), value: new Date(machine.createdAt).toLocaleString() },
          { label: tx("面板 Agent", "Panel Agent"), value: machine.agent ? tx("已配置{panel}", "Configured{panel}", { panel: machine.panelName ? ` · ${machine.panelName}` : "" }) : tx("未安装", "Not installed") },
        ]} />
        {machine.note && <p className="mt-3 whitespace-pre-wrap rounded-lg bg-muted/40 p-2 text-sm">{machine.note}</p>}
      </Section>
      <Section title={tx("连接方式", "How to connect")}>
        <Facts items={[
          { label: tx("登录用户", "User"), value: `${machine.username}${machine.password ? tx("（密钥或密码）", " (key or password)") : tx("（实验室密钥）", " (lab key)")}` },
          { label: "SSH", value: running && machine.sshPort ? `127.0.0.1:${machine.sshPort}` : "—" },
          { label: tx("实验室内网", "Lab network"), value: machine.labIp ? `${machine.labIp}${machine.labNetPending ? tx("（下次开机生效）", " (at next start)") : ""}` : tx("未加入", "Not joined") },
          { label: tx("端口转发", "Port forwards"), value: (machine.forwards || []).length ? (machine.forwards || []).map((forward) => `${forward.hostPort}→${forward.guestPort}`).join(", ") : "—" },
        ]} />
        {running && (
          <div className="mt-3 flex flex-wrap gap-2">
            <Button size="sm" onClick={() => onConsole("ssh")}><TerminalSquare className="h-4 w-4" />{tx("在页面里连接", "Connect in the page")}</Button>
            {sshCommand && <Button size="sm" variant="outline" title={sshCommand} onClick={() => void navigator.clipboard.writeText(sshCommand).then(() => toast(tx("已复制 SSH 命令", "SSH command copied"), tx("在 Windows 终端里粘贴即可登录", "Paste it into Windows Terminal to log in")), () => undefined)}><Copy className="h-4 w-4" />{tx("复制 SSH 命令", "Copy SSH command")}</Button>}
          </div>
        )}
      </Section>
    </div>
  );
}

// NetworkPanel: the lab network card and the port forwards.
function NetworkPanel({ machine, lanAddresses, onChanged }: { machine: LabMachine; lanAddresses: string[]; onChanged: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [working, setWorking] = useState(false);
  const running = machine.status === "running";
  const toggle = async () => {
    setWorking(true);
    try {
      await lab(`vms/${machine.id}/labnet`, { method: "POST", body: JSON.stringify({ on: !machine.labIp }) });
      onChanged();
    } catch (failure) {
      toast(tx("内网设置没有改成", "The lab network was not changed"), labErrorText(failure instanceof Error ? failure.message : String(failure), tx));
    } finally {
      setWorking(false);
    }
  };
  return (
    <div className="space-y-3">
      <Section title={tx("实验室内网", "Lab network")} action={<Button size="sm" variant="outline" disabled={working || machine.busy} onClick={() => void toggle()}>{working && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{machine.labIp ? tx("退出", "Leave") : tx("加入", "Join")}</Button>}>
        <p className="text-sm text-muted-foreground">{machine.labIp ? tx("地址 {ip}，其他加入内网的虚拟机可以用这个固定地址访问它。", "At {ip}; other machines on the lab network reach it at this fixed address.", { ip: machine.labIp }) : tx("未加入。加入后和其他虚拟机用固定地址 10.88.0.x 互通，搭集群需要。", "Not joined. Joined machines reach each other at fixed 10.88.0.x addresses, as clusters need.")}{machine.labNetPending ? tx("（下次开机生效）", " (at next start)") : ""}{running ? tx(" 运行中修改会重启一次。", " Changing it while running restarts it once.") : ""}</p>
        <p className="mt-1 text-xs text-muted-foreground">{tx("上网走第一块网卡（NAT），无论是否加入内网都能访问外网。", "Internet access goes through the first card (NAT), joined or not.")}</p>
      </Section>
      <Section title={tx("端口转发", "Port forwards")}>
        <p className="text-xs text-muted-foreground">{tx("从这台电脑（或局域网）访问虚拟机里的网站或服务。运行中添加立即生效。", "Reach a site or service in the machine from this computer (or the LAN). Added while running, it works at once.")}</p>
        <Forwards machine={machine} lanAddresses={lanAddresses} onChanged={onChanged} />
      </Section>
    </div>
  );
}

// SettingsPanel edits the machine in place: size, name, password, group, note.
function SettingsPanel({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const running = machine.status === "running";
  const [name, setName] = useState(machine.name);
  const [cpus, setCpus] = useState(String(machine.cpus));
  const [memory, setMemory] = useState(String(machine.memoryMb));
  const [disk, setDisk] = useState(String(machine.diskGb));
  const [autostart, setAutostart] = useState(Boolean(machine.autostart));
  const [group, setGroup] = useState(machine.group || "");
  const [note, setNote] = useState(machine.note || "");
  const [password, setPassword] = useState("");
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  const changes: Record<string, string | number | boolean> = {};
  if (name.trim() !== machine.name) changes.name = name.trim();
  if (Number(cpus) !== machine.cpus) changes.cpus = Number(cpus);
  if (Number(memory) !== machine.memoryMb) changes.memoryMb = Number(memory);
  if (Number(disk) !== machine.diskGb) changes.diskGb = Number(disk);
  if (autostart !== Boolean(machine.autostart)) changes.autostart = autostart;
  if (group.trim() !== (machine.group || "")) changes.group = group.trim();
  if (note.trim() !== (machine.note || "")) changes.note = note.trim();
  const dirty = Object.keys(changes).length > 0 || password !== "";
  const save = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    setError("");
    try {
      if (Object.keys(changes).length > 0) {
        const answer = await lab<{ notes?: string[] }>(`vms/${machine.id}/config`, { method: "POST", body: JSON.stringify(changes) });
        toast(tx("已保存", "Saved"), answer.notes?.join("; ") || "");
      }
      if (password) {
        await lab(`vms/${machine.id}/password`, { method: "POST", body: JSON.stringify({ password }) });
        setPassword("");
        toast(tx("密码已修改", "Password changed"), "");
      }
      onChanged();
    } catch (failure) {
      setError(labErrorText(failure instanceof Error ? failure.message : String(failure), tx));
      onChanged();
    } finally {
      setWorking(false);
    }
  };
  const reset = () => { setName(machine.name); setCpus(String(machine.cpus)); setMemory(String(machine.memoryMb)); setDisk(String(machine.diskGb)); setAutostart(Boolean(machine.autostart)); setGroup(machine.group || ""); setNote(machine.note || ""); setPassword(""); setError(""); };
  return (
    <form className="space-y-3" onSubmit={(event) => void save(event)}>
      <Section title={tx("配置", "Configuration")}>
        <p className="mb-2 text-xs text-muted-foreground">{tx("CPU 和内存在下次开机时生效；硬盘扩容立即生效（只能增大）；改名和改密码会同步到虚拟机系统里。", "CPUs and memory apply at the next start; a disk grows at once (it can only grow); a new name and password reach the system inside.")}</p>
        <div className="grid gap-2 sm:grid-cols-2">
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("名称（也是主机名）", "Name (also the hostname)")}</span>
            <Input className={`w-auto ${cn(field, "font-mono")}`} value={name} onChange={(event) => setName(event.target.value)} pattern="[a-z][a-z0-9-]{1,30}" required disabled={machine.busy} /></label>
          <div className="grid grid-cols-3 gap-2">
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">CPU</span>
              <Input className={`w-auto ${field}`} type="number" min={1} value={cpus} onChange={(event) => setCpus(event.target.value)} required disabled={machine.busy} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("内存 MB", "Mem MB")}</span>
              <Input className={`w-auto ${field}`} type="number" min={512} step={256} value={memory} onChange={(event) => setMemory(event.target.value)} required disabled={machine.busy} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("硬盘 GB", "Disk GB")}</span>
              <Input className={`w-auto ${field}`} type="number" min={machine.diskGb} max={2048} value={disk} onChange={(event) => setDisk(event.target.value)} required disabled={machine.busy} /></label>
          </div>
        </div>
        <label className="mt-2 flex items-center gap-2 text-sm"><Checkbox checked={autostart} onChange={(event) => setAutostart(event.target.checked)} />{tx("电脑开机后自动启动（需要客户端随 Windows 启动）", "Start when the computer starts (the client must start with Windows)")}</label>
      </Section>
      <Section title={tx("分组与备注", "Group and note")}>
        <div className="grid gap-2 sm:grid-cols-[14rem_1fr]">
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("分组", "Group")}</span>
            <Input className={`w-auto ${field}`} maxLength={40} value={group} onChange={(event) => setGroup(event.target.value)} placeholder={tx("如：k8s、网站", "e.g. k8s, web")} /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("备注（用途、账号提示等）", "Note (what it is for, hints)")}</span>
            <Textarea className="min-h-[4.5rem] w-full rounded-lg border border-input bg-background px-2.5 py-1.5 text-sm" maxLength={500} value={note} onChange={(event) => setNote(event.target.value)} /></label>
        </div>
      </Section>
      <Section title={tx("登录密码", "Login password")}>
        <Input className={`w-auto ${field}`} type="text" autoComplete="new-password" minLength={8} maxLength={128} value={password} onChange={(event) => setPassword(event.target.value)} disabled={!running}
          placeholder={running ? (machine.password ? tx("新密码（留空则不改）", "New password (leave empty to keep)") : tx("设置登录密码（留空则只用密钥登录）", "Set a login password (leave empty for key-only logins)")) : tx("开机后才能修改密码", "Start the machine to change it")} />
      </Section>
      {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
      <div className="flex justify-end gap-2">
        <Button type="button" variant="outline" disabled={!dirty || working} onClick={reset}>{tx("还原", "Reset")}</Button>
        <Button type="submit" disabled={!dirty || working}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存", "Save")}</Button>
      </div>
    </form>
  );
}

// LogView shows the end of a machine's serial console log (what it printed
// while booting and running) or QEMU's own log, to see why something failed.
function LogView({ machine }: { machine: LabMachine }) {
  const { tx } = useI18n();
  const [kind, setKind] = useState<"serial" | "qemu" | "script">("serial");
  const [text, setText] = useState<string | null>(null);
  const [error, setError] = useState("");
  const box = useRef<HTMLDivElement>(null);
  const load = useCallback(async () => {
    try {
      const body = await lab<{ text: string }>(`vms/${machine.id}/log?kind=${kind}`);
      setText(body.text.replace(terminalCodes, ""));
      setError("");
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    }
  }, [machine.id, kind]);
  useEffect(() => { setText(null); void load(); }, [load]);
  useEffect(() => { if (box.current) box.current.scrollTop = box.current.scrollHeight; }, [text]);
  return (
    <Section>
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <Button size="sm" variant={kind === "serial" ? "default" : "outline"} onClick={() => setKind("serial")}>{tx("系统输出", "System output")}</Button>
        <Button size="sm" variant={kind === "qemu" ? "default" : "outline"} onClick={() => setKind("qemu")}>QEMU</Button>
        {machine.script && <Button size="sm" variant={kind === "script" ? "default" : "outline"} onClick={() => setKind("script")}>{tx("初始化脚本", "First-boot script")}</Button>}
        <Button size="sm" variant="ghost" className="ml-auto" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{tx("刷新", "Refresh")}</Button>
      </div>
      <p className="mb-2 text-xs text-muted-foreground">{kind === "script" ? tx("初始化脚本的输出（/var/log/server-panel-lab-init.log），需要虚拟机在运行。", "The first-boot script's output (/var/log/server-panel-lab-init.log); the machine must be running.") : kind === "serial" ? tx("虚拟机串口输出的最后一段：开机过程、内核消息和登录提示。开机失败时从这里看原因。", "The end of the machine's serial output: booting, kernel messages and the login prompt. When a boot fails, the reason is here.") : tx("虚拟化引擎 QEMU 自己的输出，启动失败或意外退出时查看。", "QEMU's own output, for when the machine would not start or stopped unexpectedly.")}</p>
      <div ref={box} className="h-[min(60vh,480px)] overflow-auto rounded-lg bg-[#0b1016] p-3">
        {error ? <p className="text-sm text-destructive">{error}</p>
          : text === null ? <Loader2 className="h-4 w-4 animate-spin text-slate-400" />
          : <pre className="whitespace-pre-wrap break-all font-mono text-xs leading-relaxed text-slate-200">{text || tx("还没有输出。", "Nothing yet.")}</pre>}
      </div>
    </Section>
  );
}

// EventsPanel lists what happened to the machine, newest first.
function EventsPanel({ machine }: { machine: LabMachine }) {
  const { tx } = useI18n();
  const entries = [...(machine.history || [])].reverse();
  const actionWords: Record<string, [string, string]> = {
    start: ["开机", "Started"], shutdown: ["关机", "Shut down"], reboot: ["重启", "Restarted"], pause: ["暂停", "Paused"], resume: ["继续运行", "Resumed"], poweroff: ["强制断电", "Powered off"],
    snapshot: ["拍快照", "Snapshot taken"], revert: ["回滚到快照", "Went back to a snapshot"], settings: ["修改设置", "Settings changed"],
  };
  const eventWords: Record<string, [string, string]> = {
    restored: ["电脑重启后自动恢复运行", "Started again after the computer restarted"], "guest-shutdown": ["在系统内执行了关机", "Shut down from inside"],
    restarted: ["意外退出，已自动重新开机", "Stopped unexpectedly; started again"], "crash-loop": ["10 分钟内意外退出 3 次，停止自动重启", "Failed 3 times in 10 minutes; no longer restarted"],
    "disk-full": ["电脑硬盘写满，已暂停", "This computer's disk filled; paused"], ready: ["首次启动完成", "First boot finished"], "first-boot": ["首次启动没有完成", "The first boot did not finish"],
    "agent-failed": ["面板 Agent 没有运行", "The panel Agent is not running"], "hung-reset": ["系统长时间无响应，已自动重启", "Stopped answering; reset"],
    "forward-skipped": ["部分端口转发没有生效", "Some port forwards were skipped"], "start-failed": ["自动开机没有成功", "Could not be started again"],
    "script-failed": ["初始化脚本失败", "The first-boot script failed"], script: ["初始化脚本已完成", "The first-boot script finished"], template: ["存为模板", "Saved as a template"],
    "disk:add": ["添加数据盘", "Data disk added"], "disk:remove": ["移除数据盘", "Data disk removed"], "disk:mount": ["挂载数据盘", "Data disk mounted"],
    "file:upload": ["上传文件", "File uploaded"], "file:remove": ["删除文件", "File deleted"], "trash:restore": ["从回收站还原", "Restored from the recycle bin"],
    idle: ["空闲省电自动处理", "Idle power saving acted"], "settings:idle": ["修改空闲省电", "Idle power saving changed"],
  };
  const words = (kind: string) => {
    if (kind.startsWith("action:")) { const [zh, en] = actionWords[kind.slice(7)] || [kind.slice(7), kind.slice(7)]; return tx(zh, en); }
    if (kind.startsWith("job:")) { const [zh, en] = jobTitles[kind.slice(4)] || [kind.slice(4), kind.slice(4)]; return tx(zh, en); }
    const [zh, en] = eventWords[kind] || [kind, kind];
    return tx(zh, en);
  };
  if (entries.length === 0) return <Section><p className="text-sm text-muted-foreground">{tx("还没有记录。开关机、快照、后台任务和自动处理都会记在这里。", "Nothing yet. Power actions, snapshots, background jobs and what the lab does on its own are kept here.")}</p></Section>;
  return (
    <Section>
      <ol className="space-y-1.5">
        {entries.map((entry, index) => (
          <li key={index} className="flex items-start gap-2 text-sm">
            <span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", entry.failed ? "bg-destructive" : entry.kind.startsWith("action:") ? "bg-primary" : entry.kind.startsWith("job:") ? "bg-success" : "bg-warning")} />
            <span className="min-w-0 flex-1">
              <span className="font-medium">{words(entry.kind)}</span>{entry.failed && <span className="text-destructive"> · {tx("失败", "failed")}</span>}
              {entry.detail && <span className={cn("block break-words text-xs", entry.failed ? "text-destructive" : "text-muted-foreground")}>{entry.failed ? labErrorText(entry.detail, tx) : entry.detail}</span>}
            </span>
            <span className="num shrink-0 text-xs text-muted-foreground">{new Date(entry.at).toLocaleString()}</span>
          </li>
        ))}
      </ol>
    </Section>
  );
}

const sizePresets = [
  { key: "small", cpus: 1, memoryMb: 1024, diskGb: 20, zh: "小", en: "Small" },
  { key: "standard", cpus: 2, memoryMb: 2048, diskGb: 20, zh: "标准", en: "Standard" },
  { key: "node", cpus: 2, memoryMb: 4096, diskGb: 30, zh: "集群节点", en: "Cluster node" },
] as const;

type WizardChoice = { imageId: string; cpus: number; memoryMb: number; diskGb: number; username: string; agent: boolean; labNetwork: boolean; start: boolean; autostart: boolean; group: string };
const wizardKey = "server-panel-vmlab-wizard";

// CreateWizard makes new machines in four steps: system, size, access,
// summary. It remembers the last choices, so a returning user can go
// straight to the summary.
function CreateWizard({ state, template: initialTemplate, onClose, onCreated, onScenarios }: { state: LabState; template?: LabTemplate | null; onClose: () => void; onCreated: (firstName: string) => void; onScenarios: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const { engine } = state;
  const names = new Set(state.machines.map((machine) => machine.name));
  const remembered = (() => { try { return JSON.parse(window.localStorage.getItem(wizardKey) || "null") as Partial<WizardChoice> | null; } catch { return null; } })();
  const firstImage = state.images.find((image) => image.cached)?.id || state.images[0]?.id || "";
  const [choice, setChoice] = useState<WizardChoice>(() => ({
    imageId: remembered?.imageId && state.images.some((image) => image.id === remembered.imageId) ? remembered.imageId : firstImage,
    cpus: Math.min(remembered?.cpus || 2, engine.cpus), memoryMb: remembered?.memoryMb || 2048, diskGb: remembered?.diskGb || 20, username: remembered?.username || "lab",
    agent: remembered?.agent ?? true, labNetwork: remembered?.labNetwork ?? true, start: remembered?.start ?? true, autostart: remembered?.autostart ?? false, group: remembered?.group || "",
  }));
  const set = (patch: Partial<WizardChoice>) => setChoice((current) => ({ ...current, ...patch }));
  const templates = state.templates || [];
  // A template, when one is chosen, fixes the system and sets the size.
  const [templateId, setTemplateId] = useState(initialTemplate?.id || "");
  const template = templates.find((item) => item.id === templateId);
  const pickTemplate = (item: LabTemplate | null) => {
    setTemplateId(item?.id || "");
    if (item) set({ imageId: item.imageId, cpus: Math.min(item.cpus, engine.cpus), memoryMb: item.memoryMb, diskGb: item.diskGb, username: item.username });
  };
  useEffect(() => { if (initialTemplate) pickTemplate(initialTemplate); }, []); // eslint-disable-line react-hooks/exhaustive-deps
  const [script, setScript] = useState("");
  const [step, setStep] = useState(remembered && !initialTemplate ? 3 : initialTemplate ? 1 : 0);
  let suggestion = "lab-1";
  for (let index = 1; names.has(suggestion); index++) suggestion = `lab-${index}`;
  const [name, setName] = useState(suggestion);
  const [count, setCount] = useState(1);
  const [password, setPassword] = useState(newPassword);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const image = state.images.find((item) => item.id === choice.imageId);
  const maxMemory = Math.max(512, engine.memoryMb - 1024);
  const machineNames = count === 1 ? [name.trim()] : Array.from({ length: count }, (_, index) => `${name.trim()}-${index + 1}`);
  const clash = machineNames.find((item) => names.has(item));
  const nameOk = /^[a-z][a-z0-9-]{1,28}$/.test(name.trim()) && !clash;
  const memoryAfter = engine.freeMb - choice.memoryMb * count;
  const diskNeed = (image && !image.cached && !template ? image.sizeMb * 2 : 0) + 2048;
  const minDisk = Math.max(image?.minDiskGb || 4, template?.diskGb || 0);
  const preset = sizePresets.find((item) => item.cpus === choice.cpus && item.memoryMb === choice.memoryMb && item.diskGb === choice.diskGb)?.key || "custom";
  const submit = async () => {
    setSubmitting(true);
    setError("");
    try {
      const agentCommand = choice.agent ? await agentInstallCommand() : "";
      for (const machineName of machineNames) {
        await lab("vms", { method: "POST", body: JSON.stringify({ name: machineName, imageId: choice.imageId, template: templateId || undefined, script: script.trim() || undefined, cpus: choice.cpus, memoryMb: choice.memoryMb, diskGb: choice.diskGb, username: choice.username.trim(), password, agentCommand, start: choice.start, labNetwork: choice.labNetwork, autostart: choice.autostart, group: choice.group.trim() }) });
      }
      try { window.localStorage.setItem(wizardKey, JSON.stringify(choice)); } catch { /* not kept */ }
      toast(tx("已开始创建", "Creating"), tx("{name}：{what}", "{name}: {what}", { name: machineNames.join("、"), what: template ? tx("从模板「{t}」创建", "from template {t}", { t: template.name }) : image?.cached ? tx("正在准备硬盘", "preparing the disk") : tx("先下载镜像", "downloading the image first") }));
      onCreated(machineNames[0]);
    } catch (failure) {
      setError(labErrorText(failure instanceof Error ? failure.message : String(failure), tx));
    } finally {
      setSubmitting(false);
    }
  };
  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  const steps = [tx("系统", "System"), tx("配置", "Size"), tx("登录与接入", "Access"), tx("确认", "Confirm")];
  const canNext = [Boolean(choice.imageId), choice.cpus >= 1 && choice.diskGb >= minDisk, /^[a-z_][a-z0-9_-]{0,31}$/.test(choice.username.trim()) && choice.username.trim() !== "root" && (password === "" || password.length >= 8), nameOk];
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{tx("新建虚拟机", "New machine")}</DialogTitle>
          <DialogDescription>{tx("在这台电脑上运行，最小化安装、没有图形界面。硬盘保存在 {root}（剩余 {free}）。", "Runs on this computer: a minimal install with no desktop. Its disk is kept in {root} ({free} free).", { root: state.root, free: gb(engine.diskFreeMb) })}</DialogDescription>
        </DialogHeader>
        <ol className="flex flex-wrap gap-1">
          {steps.map((label, index) => (
            <li key={label}><PlainButton type="button" disabled={index > step && !canNext.slice(0, index).every(Boolean)} onClick={() => setStep(index)}
              className={cn("flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs disabled:opacity-50", index === step ? "border-primary bg-primary/10 font-medium" : "hover:bg-muted")}>
              <span className={cn("grid h-4 w-4 place-items-center rounded-full text-micro", index < step ? "bg-success text-white" : index === step ? "bg-primary text-primary-foreground" : "bg-muted")}>{index < step ? <Check className="h-3 w-3" /> : index + 1}</span>{label}
            </PlainButton></li>
          ))}
        </ol>

        <div className="min-h-[16rem] space-y-3">
          {step === 0 && (<>
            {(state.scenarios || []).length > 0 && (
              <PlainButton type="button" onClick={onScenarios} className="flex w-full items-center gap-2 rounded-xl border border-dashed p-3 text-left text-sm hover:bg-muted">
                <Layers className="h-4 w-4 shrink-0 text-primary" />
                <span className="min-w-0 flex-1"><span className="block font-medium">{tx("从场景创建一组虚拟机", "Build a set of machines from a scenario")}</span><span className="block text-xs text-muted-foreground">{tx("K8s 高可用、LNMP、MySQL 主从、Redis 哨兵：一键建好并接入面板", "K8s HA, LNMP, MySQL replica, Redis Sentinel: built and joined to the panel in one go")}</span></span>
              </PlainButton>
            )}
            {templates.length > 0 && <>
              <p className="text-xs font-medium text-muted-foreground">{tx("从模板创建（几秒钟，带着模板里装好的软件）", "From a template (seconds, with its software installed)")}</p>
              <div className="grid gap-2 sm:grid-cols-2">
                {templates.map((item) => (
                  <PlainButton key={item.id} type="button" onClick={() => pickTemplate(item)}
                    className={cn("rounded-xl border p-3 text-left text-sm transition-colors", item.id === templateId ? "border-primary bg-primary/5" : "hover:bg-muted")}>
                    <span className="flex items-center gap-1.5 font-medium"><Layers className="h-3.5 w-3.5 text-primary" /><span className="truncate">{item.name}</span></span>
                    <span className="block truncate text-xs text-muted-foreground">{item.image} · {item.cpus}C/{gb(item.memoryMb)} · {item.diskGb} GB{item.note ? ` · ${item.note}` : ""}</span>
                  </PlainButton>
                ))}
              </div>
              <p className="text-xs font-medium text-muted-foreground">{tx("或从全新的系统镜像创建", "Or from a fresh system image")}</p>
            </>}
            <div className="grid gap-2 sm:grid-cols-2">
              {state.images.map((item) => (
                <PlainButton key={item.id} type="button" onClick={() => { setTemplateId(""); set({ imageId: item.id, diskGb: Math.max(choice.diskGb, item.minDiskGb) }); }}
                  className={cn("rounded-xl border p-3 text-left text-sm transition-colors", item.id === choice.imageId && !templateId ? "border-primary bg-primary/5" : "hover:bg-muted")}>
                  <span className="block font-medium">{item.name} {item.version}</span>
                  <span className="block text-xs text-muted-foreground">{item.cached ? tx("已下载，可立即创建", "Downloaded; ready now") : tx("首次使用需下载约 {s}", "Downloads about {s} the first time", { s: gb(item.sizeMb) })} · {tx("登录用户默认 {u}", "default user {u}", { u: item.login })}</span>
                </PlainButton>
              ))}
            </div>
            <div className="flex flex-wrap items-center gap-2 rounded-lg bg-muted/50 px-3 py-2 text-xs">
              <Server className="h-3.5 w-3.5 text-muted-foreground" />
              <span className="text-muted-foreground">{tx("要练习 K8s 高可用？「K8s 三节点高可用」场景一次建好 3 台服务器的集群并接入面板。", "Practising K8s high availability? The K8s HA scenario builds a three-server cluster joined to the panel in one go.")}</span>
              <Button type="button" size="sm" variant="outline" className="ml-auto h-7" onClick={onScenarios}>{tx("去场景", "Open Scenarios")}</Button>
            </div>
          </>)}

          {step === 1 && (<>
            <div className="grid gap-2 sm:grid-cols-4">
              {sizePresets.map((item) => (
                <PlainButton key={item.key} type="button" disabled={item.cpus > engine.cpus || item.memoryMb > maxMemory} onClick={() => set({ cpus: item.cpus, memoryMb: item.memoryMb, diskGb: Math.max(item.diskGb, minDisk) })}
                  className={cn("rounded-xl border p-3 text-left text-sm disabled:opacity-40", preset === item.key ? "border-primary bg-primary/5" : "hover:bg-muted")}>
                  <span className="block font-medium">{tx(item.zh, item.en)}</span>
                  <span className="num block text-xs text-muted-foreground [&>span]:whitespace-nowrap"><span>{item.cpus}C</span> · <span>{gb(item.memoryMb)}</span> · <span>{item.diskGb} GB</span></span>
                </PlainButton>
              ))}
              <div className={cn("rounded-xl border p-3 text-sm", preset === "custom" && "border-primary bg-primary/5")}><span className="block font-medium">{tx("自定义", "Custom")}</span><span className="block text-xs text-muted-foreground">{tx("在下面修改", "Change below")}</span></div>
            </div>
            <div className="grid gap-3 sm:grid-cols-3">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">CPU（{tx("最多 {n} 核", "up to {n}", { n: engine.cpus })}）</span>
                <Input className={`w-auto ${field}`} type="number" min={1} max={engine.cpus} value={choice.cpus} onChange={(event) => set({ cpus: Number(event.target.value) })} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("内存", "Memory")}</span>
                <Select className={`w-auto ${field}`} value={choice.memoryMb} onChange={(event) => set({ memoryMb: Number(event.target.value) })}>
                  {memoryChoices.filter((value) => value <= maxMemory).map((value) => <option key={value} value={value}>{gb(value)}</option>)}
                </Select></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("硬盘 GB（按需占用）", "Disk GB (used as written)")}</span>
                <Input className={`w-auto ${field}`} type="number" min={minDisk} max={2048} value={choice.diskGb} onChange={(event) => set({ diskGb: Number(event.target.value) })} /></label>
            </div>
            <div className="grid gap-2 rounded-lg border p-3 text-xs sm:grid-cols-2">
              <p className={cn(memoryAfter < 1024 ? "text-warning" : "text-muted-foreground")}>{tx("开机后这台电脑约剩 {m} 内存（现在可用 {f}）", "About {m} of memory left once running ({f} free now)", { m: gb(Math.max(0, memoryAfter)), f: gb(engine.freeMb) })}</p>
              <p className={cn(engine.diskFreeMb && engine.diskFreeMb < diskNeed ? "text-destructive" : "text-muted-foreground")}>{tx("现在需要约 {n} 硬盘空间，剩余 {f}", "Needs about {n} of disk now; {f} free", { n: gb(diskNeed), f: gb(engine.diskFreeMb) })}</p>
            </div>
            {!engine.whpx && <p className="flex items-center gap-1.5 text-xs text-warning"><AlertTriangle className="h-3.5 w-3.5" />{tx("硬件加速未开启：首次开机可能需要 5 到 10 分钟。", "Without hardware acceleration the first boot can take 5 to 10 minutes.")}</p>}
          </>)}

          {step === 2 && (<>
            <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("登录用户（有 sudo 权限）", "User (with sudo)")}</span>
              <Input className={`w-auto ${field}`} value={choice.username} onChange={(event) => set({ username: event.target.value })} /></label>
            <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("密码（已随机生成，可改；串口控制台和其他 SSH 工具登录用它。清空则只能用实验室密钥登录）", "Password (generated; change it if you like. The serial console and other SSH tools log in with it; clear it to allow the lab key only)")}</span>
              <span className="flex gap-1.5"><Input className={`w-auto ${cn(field, "font-mono")}`} type="text" autoComplete="off" spellCheck={false} value={password} onChange={(event) => setPassword(event.target.value)} />
                <Button type="button" variant="outline" size="icon" className="h-9 w-9 shrink-0" title={tx("复制密码", "Copy password")} aria-label={tx("复制密码", "Copy password")} disabled={!password} onClick={() => void navigator.clipboard.writeText(password).then(() => toast(tx("已复制密码", "Password copied"), ""), () => undefined)}><Copy className="h-4 w-4" /></Button>
                <Button type="button" variant="outline" size="icon" className="h-9 w-9 shrink-0" title={tx("重新生成", "Generate another")} aria-label={tx("重新生成", "Generate another")} onClick={() => setPassword(newPassword())}><RefreshCw className="h-4 w-4" /></Button></span>
              {password !== "" && password.length < 8 && <span className="block text-xs text-destructive">{tx("密码至少 8 位", "At least 8 characters")}</span>}</label>
            <label className="flex items-start gap-2 text-sm"><Checkbox className="mt-1" checked={choice.agent} onChange={(event) => set({ agent: event.target.checked })} />
              <span>{tx("安装面板 Agent 并自动接入面板（推荐）：开机后出现在主机列表，监控、终端、文件、Docker、K8s 等模块都能直接用。", "Install the panel's Agent and join the panel (recommended): it appears in the host list, and monitoring, terminal, files, Docker, K8s and the rest work on it.")}</span></label>
            <label className="flex items-start gap-2 text-sm"><Checkbox className="mt-1" checked={choice.labNetwork} onChange={(event) => set({ labNetwork: event.target.checked })} />
              <span>{tx("加入实验室内网：虚拟机之间用固定地址 10.88.0.x 互通（搭集群需要）", "Join the lab network: machines reach each other at fixed 10.88.0.x addresses (needed for clusters)")}</span></label>
            <label className="block space-y-1 text-sm">
              <span className="flex items-center gap-2 text-muted-foreground">{tx("初始化脚本（可选）：首次开机联网后以 root 运行一次", "First-boot script (optional): runs once as root once the network is up")}
                {!script && <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setScript(scriptExample)}>{tx("填入示例", "Example")}</PlainButton>}</span>
              <Textarea className="min-h-[6rem] w-full rounded-lg border border-input bg-background px-2.5 py-1.5 font-mono text-xs" spellCheck={false} maxLength={32768} value={script} onChange={(event) => setScript(event.target.value)}
                placeholder={tx("#!/bin/sh\n# 例如安装软件、拉取代码、改配置", "#!/bin/sh\n# e.g. install software, fetch code, change settings")} />
              <span className="block text-xs text-muted-foreground">{tx("没有 #! 行时用 sh 运行。创建会等脚本跑完；失败时虚拟机照常可用，输出在「日志 → 初始化脚本」。", "Run with sh when there is no #! line. Creating waits for it; if it fails, the machine still works and the output is under Logs → First-boot script.")}</span>
            </label>
          </>)}

          {step === 3 && (<>
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("名称（也是主机名）", "Name (also the host name)")}</span>
                <span className="flex gap-1.5"><Input className={`w-auto ${field}`} value={name} autoFocus onChange={(event) => setName(event.target.value.toLowerCase())} />
                  <Select className={`w-auto ${cn(field, "w-20 shrink-0")}`} value={count} onChange={(event) => setCount(Number(event.target.value))} aria-label={tx("数量", "How many")} title={tx("数量", "How many")}>
                    {[1, 2, 3, 4, 5].map((value) => <option key={value} value={value}>× {value}</option>)}
                  </Select></span>
                <span className={cn("block text-xs", clash || !nameOk ? "text-destructive" : "text-muted-foreground")}>{clash ? tx("已有名为 {name} 的虚拟机", "A machine named {name} exists", { name: clash }) : !nameOk ? tx("小写字母开头，2–29 位小写字母、数字或 -", "Starts with a letter; 2–29 lowercase letters, digits or -") : machineNames.join("、")}</span></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("分组（可选）", "Group (optional)")}</span>
                <Input className={`w-auto ${field}`} maxLength={40} value={choice.group} onChange={(event) => set({ group: event.target.value })} placeholder={tx("如：k8s、网站", "e.g. k8s, web")} /></label>
            </div>
            <dl className="grid gap-x-4 gap-y-1.5 rounded-lg border p-3 text-sm sm:grid-cols-2">
              {[
                [tx("系统", "System"), template ? tx("模板 {t}", "template {t}", { t: template.name }) : image ? `${image.name} ${image.version}` : "—", 0],
                [tx("配置", "Size"), `${choice.cpus} ${tx("核", "vCPU")} · ${gb(choice.memoryMb)} · ${choice.diskGb} GB`, 1],
                [tx("登录", "Login"), `${choice.username}${password ? tx(" · 密码或密钥", " · password or key") : tx(" · 仅密钥", " · key only")}`, 2],
                [tx("接入", "Joins"), [choice.agent ? tx("面板", "the panel") : "", choice.labNetwork ? tx("内网", "lab network") : "", script.trim() ? tx("初始化脚本", "script") : ""].filter(Boolean).join(" · ") || "—", 2],
              ].map(([label, value, at]) => (
                <div key={String(label)} className="flex items-baseline gap-2"><dt className="w-12 shrink-0 text-xs text-muted-foreground">{label}</dt><dd className="num min-w-0 flex-1 truncate">{value}</dd>
                  <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setStep(Number(at))}>{tx("修改", "Change")}</PlainButton></div>
              ))}
            </dl>
            <label className="flex items-center gap-2 text-sm"><Checkbox checked={choice.start} onChange={(event) => set({ start: event.target.checked })} />{tx("创建后立即开机", "Start once created")}</label>
            <label className="flex items-center gap-2 text-sm"><Checkbox checked={choice.autostart} onChange={(event) => set({ autostart: event.target.checked })} />{tx("电脑开机后自动启动（需要客户端随 Windows 启动）", "Start when the computer starts (the client must start with Windows)")}</label>
            <p className="text-xs text-muted-foreground">{template || image?.cached ? tx("预计 1–3 分钟后可以登录。", "Ready to log in after about 1–3 minutes.") : tx("需要先下载镜像，预计 3–10 分钟（取决于网速）。", "The image is downloaded first: about 3–10 minutes, depending on the connection.")}{!engine.whpx ? tx(" 没有硬件加速，首次开机还要再多几分钟。", " Without acceleration the first boot takes a few minutes more.") : ""}</p>
          </>)}
        </div>

        {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
        <div className="flex items-center justify-between gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>{tx("取消", "Cancel")}</Button>
          <div className="flex gap-2">
            {step > 0 && <Button type="button" variant="outline" onClick={() => setStep(step - 1)}>{tx("上一步", "Back")}</Button>}
            {step < 3 ? <Button type="button" disabled={!canNext[step]} onClick={() => setStep(step + 1)}>{tx("下一步", "Next")}</Button>
              : <Button type="button" disabled={submitting || !canNext.every(Boolean)} onClick={() => void submit()}>{submitting && <Loader2 className="h-4 w-4 animate-spin" />}{count > 1 ? tx("创建 {n} 台", "Create {n}", { n: count }) : tx("创建", "Create")}</Button>}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
