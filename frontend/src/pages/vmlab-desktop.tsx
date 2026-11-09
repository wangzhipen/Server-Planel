import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, Camera, Copy, Cpu, ScrollText, ShieldCheck, Download, HardDrive, Loader2, MemoryStick, Monitor, Pause, Play, Plus, Power, RefreshCw, RotateCcw, RotateCw, Server, Square, TerminalSquare, Trash2, X } from "lucide-react";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { loadTerminalPrefs, terminalFonts } from "@/lib/terminal-prefs";
import { cn } from "@/lib/utils";

// Virtual machines on this computer, run by the client with QEMU. The client
// serves this lab at /__local/vmlab/ on its own gateway; machines install the
// panel's Agent on first boot and then show up as ordinary hosts.

type Engine = { found: boolean; path?: string; version?: string; whpx: boolean; accel: string; cpus: number; memoryMb: number; freeMb: number; diskFreeMb: number; installerMb: number };
type LabImage = { id: string; name: string; version: string; family: string; sizeMb: number; minDiskGb: number; login: string; homepage: string; file: string; cached: boolean; bytes?: number; busy: boolean; found?: string };
type LabJob = { id: string; kind: string; target: string; state: "running" | "done" | "failed"; progress: number; message: string; error?: string; started: string };
type LabMachine = {
  id: string; name: string; imageId: string; image: string; cpus: number; memoryMb: number; diskGb: number; diskMb: number; username: string; password: boolean; agent: boolean;
  panelName?: string; status: "running" | "stopped" | "paused"; busy: boolean; sshPort?: number; accel?: string; startedAt?: string; createdAt: string;
  want?: string; event?: string; eventDetail?: string; eventAt?: string; forwards?: LabForward[]; autoSnapshots?: boolean;
};
type LabSnapshot = { name: string; at: string; auto: boolean };
type LabForward = { proto: "tcp" | "udp"; hostPort: number; guestPort: number; lan?: boolean; note?: string };
type LabDrive = { root: string; label?: string; freeMb: number; totalMb: number };
type LabState = { engine: Engine; images: LabImage[]; machines: LabMachine[]; jobs: LabJob[]; root: string; dataRoot: string; keyPath: string; clientAutostart: boolean; drives: LabDrive[]; qemu: { version: string; url: string; sizeMb: number } };

const base = "/__local/vmlab/";

async function lab<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(base + path, { ...init, headers: init?.body ? { "Content-Type": "application/json" } : undefined });
  const body = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(typeof body.error === "string" ? body.error : `HTTP ${response.status}`);
  return body as T;
}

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

function gb(mb: number) {
  return mb >= 1024 ? `${(mb / 1024).toFixed(mb >= 10240 ? 0 : 1)} GB` : `${mb} MB`;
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

export function DesktopVMLab({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [state, setState] = useState<LabState | null>(null);
  const [loadError, setLoadError] = useState("");
  const [creating, setCreating] = useState(false);
  const [moving, setMoving] = useState(false);
  const [console, setConsole] = useState<{ machine: LabMachine; kind: "serial" | "ssh" } | null>(null);
  const [logOf, setLogOf] = useState<LabMachine | null>(null);
  const [acting, setActing] = useState("");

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
      if (job.state === "failed") toast(tx("没有完成", "Did not finish"), job.error || job.message);
      else toast(tx("已完成", "Done"), job.message);
    }
  }, [state?.jobs, toast, tx]);

  const run = async (key: string, work: () => Promise<unknown>, done?: string) => {
    setActing(key);
    try {
      await work();
      if (done) toast(done, "");
    } catch (error) {
      toast(tx("操作失败", "Failed"), error instanceof Error ? error.message : String(error));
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
  const runningJobs = state.jobs.filter((job) => job.state === "running");
  const engineJob = runningJobs.find((job) => job.kind === "engine");
  const usedMemory = state.machines.filter((machine) => machine.status !== "stopped").reduce((sum, machine) => sum + machine.memoryMb, 0);

  return (
    <div className="space-y-4">
      {confirmDialog}
      <Card>
        <CardHeader className="pb-3">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle className="flex items-center gap-2"><Monitor className="h-4 w-4" />{tx("这台电脑", "This computer")}</CardTitle>
              <CardDescription>{tx("虚拟机的 CPU、内存和硬盘都来自这台电脑，不占用面板服务器的资源；创建时自动安装面板 Agent，开机后出现在主机列表里，面板各模块都能直接管理。", "Machines take their CPUs, memory and disk from this computer, not the panel server. Each installs the panel's Agent when created and appears in the host list, where every module manages it.")}</CardDescription>
            </div>
            <Button variant="outline" size="sm" onClick={() => void lab("engine/refresh", { method: "POST" }).then(refresh)}><RefreshCw className="h-4 w-4" />{tx("重新检测", "Check again")}</Button>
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
          {!engine.found && (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-primary/30 bg-primary/5 p-3 text-sm">
              <div className="space-y-1">
                <p className="font-medium">{tx("先安装虚拟化引擎 QEMU", "Install QEMU first")}</p>
                <p className="text-muted-foreground">{tx("下载 QEMU 官方 Windows 版（{v}，约 {mb} MB，来自 qemu.weilnetz.de），校验官方 SHA-512 后安装，Windows 会弹出一次管理员确认。也可以自己安装到 C:\\Program Files\\qemu 后点「重新检测」。", "Downloads the official Windows build of QEMU ({v}, about {mb} MB, from qemu.weilnetz.de), checks its published SHA-512 and installs it; Windows asks once for administrator approval. Or install it yourself in C:\\Program Files\\qemu and press Check again.", { v: state.qemu.version, mb: state.qemu.sizeMb })}</p>
                {engineJob && <JobBar job={engineJob} />}
              </div>
              <Button disabled={Boolean(engineJob) || acting === "engine"} onClick={() => void run("engine", () => lab("engine/install", { method: "POST" }))}>
                {engineJob ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}{tx("安装 QEMU", "Install QEMU")}
              </Button>
            </div>
          )}
          {!engine.whpx && (
            <div className="flex gap-2 rounded-lg border border-warning/30 bg-warning/5 p-3 text-sm">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" />
              <div className="space-y-1">
                <p className="font-medium">{tx("硬件加速没有开启，虚拟机会很慢", "Hardware acceleration is off, so machines will be slow")}</p>
                <p className="text-muted-foreground">{tx("打开「控制面板 → 程序 → 启用或关闭 Windows 功能」，勾选「Windows 虚拟机监控程序平台」，确定后重启电脑。家庭版也有这个选项，不需要 Hyper-V。重启后点「重新检测」。", "Open Control Panel → Programs → Turn Windows features on or off, tick Windows Hypervisor Platform, then restart. Home editions have it too; Hyper-V is not needed. Press Check again after restarting.")}</p>
              </div>
            </div>
          )}
        </CardContent>
      </Card>

      {runningJobs.filter((job) => job.kind !== "engine").length > 0 && (
        <Card><CardContent className="space-y-2 p-4">{runningJobs.filter((job) => job.kind !== "engine").map((job) => <JobBar key={job.id} job={job} />)}</CardContent></Card>
      )}

      <Card>
        <CardHeader className="pb-3">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <CardTitle className="flex items-center gap-2"><Server className="h-4 w-4" />{tx("虚拟机", "Machines")} <span className="text-sm font-normal text-muted-foreground">{state.machines.length}</span></CardTitle>
            <Button disabled={!engine.found} onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{tx("新建虚拟机", "New machine")}</Button>
          </div>
        </CardHeader>
        <CardContent>
          {state.machines.length === 0 ? (
            <p className="rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground">{engine.found ? tx("还没有虚拟机。点「新建虚拟机」，选一个系统镜像和配置，几分钟后就能在主机列表里看到它。", "No machines yet. Press New machine, pick an image and a size, and it shows up in the host list a few minutes later.") : tx("安装 QEMU 后就可以新建虚拟机。", "Install QEMU to create machines.")}</p>
          ) : (<>
            <GuardNote autostart={state.clientAutostart} />
            <div className="grid gap-3 lg:grid-cols-2">
              {state.machines.map((machine) => (
                <MachineCard key={machine.id} machine={machine} keyPath={state.keyPath} acting={acting} onConsole={(kind) => setConsole({ machine, kind })} onLog={() => setLogOf(machine)} onChanged={() => void refresh()} onNavigate={onNavigate}
                  onPower={(action) => void run(`${machine.id}:${action}`, () => lab(`vms/${machine.id}/${action}`, { method: "POST" }))}
                  onEnroll={() => void run(`${machine.id}:enroll`, async () => lab(`vms/${machine.id}/enroll`, { method: "POST", body: JSON.stringify({ agentCommand: await agentInstallCommand() }) }), tx("正在安装 Agent", "Installing the Agent"))}
                  onDelete={async () => {
                    if (!await confirm(tx("删除虚拟机「{name}」？它的硬盘会一起删除，无法恢复。面板里对应的主机记录需要另外删除。", "Delete machine \"{name}\"? Its disk is deleted with it and cannot be recovered. Remove its host from the panel separately.", { name: machine.name }), { destructive: true, confirmLabel: tx("删除", "Delete"), requireText: machine.name })) return;
                    void run(`${machine.id}:delete`, () => lab(`vms/${machine.id}`, { method: "DELETE" }), tx("已删除", "Deleted"));
                  }} />
              ))}
            </div>
          </>)}
        </CardContent>
      </Card>

      <ImagesCard images={state.images} acting={acting} onDownload={(image) => void run(`image:${image.id}`, () => lab(`images/${image.id}/download`, { method: "POST" }))}
        onImport={(image, path) => void run(`image:${image.id}`, () => lab(`images/${image.id}/import`, { method: "POST", body: JSON.stringify({ path }) }))}
        onRemove={async (image) => {
          if (!await confirm(tx("删除已下载的镜像「{name}」？以后用它建虚拟机时会重新下载。", "Delete the downloaded image \"{name}\"? It is downloaded again when a machine needs it.", { name: `${image.name} ${image.version}` }), { destructive: true })) return;
          void run(`image:${image.id}`, () => lab(`images/${image.id}`, { method: "DELETE" }));
        }} />

      {moving && <StorageDialog state={state} onClose={() => setMoving(false)} onStarted={() => { setMoving(false); void refresh(); }} />}
      {creating && <CreateDialog state={state} onClose={() => setCreating(false)} onCreated={() => { setCreating(false); void refresh(); }} />}
      {console && <ConsoleDialog machine={console.machine} kind={console.kind} onClose={() => setConsole(null)} />}
      {logOf && <LogDialog machine={logOf} onClose={() => setLogOf(null)} />}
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
                <button key={drive.root} type="button" onClick={() => setPath(drive.root.slice(0, 2).toUpperCase() === currentDrive ? state.dataRoot : suggested(drive))}
                  className={cn("rounded-lg border bg-card p-3 text-left text-sm transition-colors hover:bg-muted", selected && "border-primary ring-1 ring-primary")}>
                  <span className="flex items-center gap-1.5 font-medium"><HardDrive className="h-4 w-4" />{drive.root.slice(0, 2)} {drive.label}</span>
                  <span className="mt-1 block text-xs text-muted-foreground">{tx("剩余 {free} / 共 {total}", "{free} free of {total}", { free: gb(drive.freeMb), total: gb(drive.totalMb) })}</span>
                  <span className="mt-1.5 block h-1 overflow-hidden rounded-full bg-muted"><span className="block h-full rounded-full bg-primary" style={{ width: `${Math.min(100, Math.round(100 * (1 - drive.freeMb / Math.max(1, drive.totalMb))))}%` }} /></span>
                </button>
              );
            })}
          </div>
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("文件夹（可以改成任意本地硬盘上的文件夹）", "Folder (any folder on a local hard disk)")}</span>
            <input className="h-9 w-full rounded-lg border border-input bg-background px-2.5 font-mono text-sm" value={path} onChange={(event) => setPath(event.target.value)} spellCheck={false} required /></label>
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
  };
  const [text, detail, warn] = words[machine.event] || [machine.event, machine.eventDetail || "", false];
  return <p title={detail || undefined} className={cn("mt-0.5 truncate text-xs", warn ? "text-warning" : "text-muted-foreground")}>{text}{detail ? ` — ${detail}` : ""}</p>;
}

function MachineCard({ machine, keyPath, acting, onPower, onConsole, onLog, onChanged, onEnroll, onDelete, onNavigate }: {
  machine: LabMachine; keyPath: string; acting: string; onPower: (action: string) => void; onConsole: (kind: "serial" | "ssh") => void; onLog: () => void; onChanged: () => void; onEnroll: () => void; onDelete: () => void; onNavigate: (path: string) => void;
}) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const busy = machine.busy || acting.startsWith(machine.id + ":");
  const running = machine.status === "running";
  const statusText = { running: tx("运行中", "Running"), paused: tx("已暂停", "Paused"), stopped: tx("已关机", "Stopped") }[machine.status];
  const stopping = running && machine.want === "stopped";
  const sshCommand = machine.sshPort ? `ssh -i "${keyPath}" -p ${machine.sshPort} ${machine.username}@127.0.0.1` : "";
  const copySSH = () => void navigator.clipboard.writeText(sshCommand).then(() => toast(tx("已复制 SSH 命令", "SSH command copied"), tx("在 Windows 终端里粘贴即可登录", "Paste it into Windows Terminal to log in")), () => undefined);
  return (
    <div className="rounded-xl border bg-card p-3">
      <div className="flex items-center gap-2">
        <span className="status-dot" data-status={running ? "online" : machine.status === "paused" ? "unknown" : "offline"} />
        <p className="min-w-0 truncate text-[15px] font-semibold">{machine.name}</p>
        <Badge variant={statusLook[machine.status]}>{stopping ? tx("正在关机", "Shutting down") : statusText}</Badge>
        {busy && <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" />}
        <Button variant="ghost" size="icon" className="ml-auto h-7 w-7" title={tx("删除", "Delete")} aria-label={tx("删除", "Delete")} disabled={busy} onClick={onDelete}><Trash2 className="h-4 w-4" /></Button>
      </div>
      <p className="num mt-1 truncate text-xs text-muted-foreground">{machine.image} · {machine.cpus} {tx("核", "vCPU")} · {gb(machine.memoryMb)} · {machine.diskGb} GB {tx("硬盘", "disk")}（{tx("已用", "used")} {gb(machine.diskMb)}）</p>
      <p className="mt-0.5 truncate text-xs text-muted-foreground">
        {tx("登录用户", "User")} {machine.username}{machine.password ? tx("（密钥或密码）", " (key or password)") : tx("（实验室密钥）", " (lab key)")}
        {running && machine.sshPort ? ` · SSH 127.0.0.1:${machine.sshPort}` : ""}
        {machine.accel ? ` · ${machine.accel === "whpx" ? tx("硬件加速", "accelerated") : tx("软件模拟", "emulated")}` : ""}
      </p>
      <EventLine machine={machine} />
      <p className="mt-0.5 truncate text-xs text-muted-foreground">{machine.agent ? tx("已配置面板 Agent{panel}：开机完成后会出现在主机列表", "Panel Agent configured{panel}: it appears in the host list once booted", { panel: machine.panelName ? ` · ${machine.panelName}` : "" }) : tx("没有安装面板 Agent", "No panel Agent")}</p>
      <Forwards machine={machine} onChanged={onChanged} />
      <Snapshots machine={machine} onChanged={onChanged} />
      <div className="mt-3 flex flex-wrap gap-1.5">
        {machine.status === "stopped" && <Button size="sm" disabled={busy} onClick={() => onPower("start")}><Play className="h-3.5 w-3.5" />{tx("开机", "Start")}</Button>}
        {running && <Button size="sm" variant="outline" disabled={busy} onClick={() => onPower("shutdown")}><Power className="h-3.5 w-3.5" />{tx("关机", "Shut down")}</Button>}
        {running && <Button size="sm" variant="outline" disabled={busy} onClick={() => onPower("reboot")}><RotateCw className="h-3.5 w-3.5" />{tx("重启", "Restart")}</Button>}
        {running && <Button size="sm" variant="outline" disabled={busy} onClick={() => onPower("pause")}><Pause className="h-3.5 w-3.5" />{tx("暂停", "Pause")}</Button>}
        {machine.status === "paused" && <Button size="sm" disabled={busy} onClick={() => onPower("resume")}><Play className="h-3.5 w-3.5" />{tx("继续", "Resume")}</Button>}
        {machine.status !== "stopped" && <Button size="sm" variant="outline" disabled={busy} onClick={() => onPower("poweroff")}><Square className="h-3.5 w-3.5" />{tx("强制断电", "Power off")}</Button>}
        {running && <Button size="sm" variant="outline" onClick={() => onConsole("ssh")}><TerminalSquare className="h-3.5 w-3.5" />SSH</Button>}
        {running && sshCommand && <Button size="sm" variant="ghost" title={sshCommand} onClick={copySSH}><Copy className="h-3.5 w-3.5" />{tx("复制 SSH 命令", "Copy SSH command")}</Button>}
        {running && <Button size="sm" variant="outline" onClick={() => onConsole("serial")}><Monitor className="h-3.5 w-3.5" />{tx("串口控制台", "Serial console")}</Button>}
        {running && <Button size="sm" variant="outline" disabled={busy} onClick={onEnroll}>{machine.agent ? tx("重新接入面板", "Re-enroll") : tx("接入面板", "Join the panel")}</Button>}
        <Button size="sm" variant="ghost" onClick={onLog}><ScrollText className="h-3.5 w-3.5" />{tx("运行日志", "Logs")}</Button>
        {machine.agent && <Button size="sm" variant="ghost" onClick={() => onNavigate("/hosts")}>{tx("在主机列表查看", "Open in Hosts")}</Button>}
      </div>
    </div>
  );
}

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
                  <input className="h-8 min-w-0 flex-1 rounded-lg border border-input bg-background px-2 text-xs" value={path} onChange={(event) => setPath(event.target.value)} placeholder={tx("文件或所在文件夹的完整路径，如 D:\\Downloads", "Full path of the file or its folder, e.g. D:\\Downloads")} required autoFocus />
                  <Button type="submit" size="sm" className="h-8">{tx("导入", "Import")}</Button>
                  <Button type="button" size="sm" variant="ghost" className="h-8" onClick={() => setImporting("")}>{tx("取消", "Cancel")}</Button>
                </form>
              ) : (
                <button type="button" className="mt-1 text-xs text-primary hover:underline" title={tx("文件名需为 {file}；在资源管理器里按住 Shift 右键文件可「复制为路径」", "The file must be named {file}; in Explorer, Shift+right-click it and choose Copy as path", { file: image.file })} onClick={() => { setImporting(image.id); setPath(""); }}>{tx("已经下载好了？从本地导入", "Already downloaded? Import it")}</button>
              ))}
            </div>
          );
        })}
      </CardContent>
    </Card>
  );
}

function CreateDialog({ state, onClose, onCreated }: { state: LabState; onClose: () => void; onCreated: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const { engine } = state;
  const names = new Set(state.machines.map((machine) => machine.name));
  let suggestion = "lab-1";
  for (let index = 1; names.has(suggestion); index++) suggestion = `lab-${index}`;
  const [name, setName] = useState(suggestion);
  const [imageId, setImageId] = useState(state.images.find((image) => image.cached)?.id || state.images[0]?.id || "");
  const [cpus, setCpus] = useState(Math.min(2, engine.cpus));
  const [memoryMb, setMemoryMb] = useState(2048);
  const [diskGb, setDiskGb] = useState(20);
  const [username, setUsername] = useState("lab");
  const [password, setPassword] = useState(newPassword);
  const [agent, setAgent] = useState(true);
  const [start, setStart] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const image = state.images.find((item) => item.id === imageId);
  const maxMemory = Math.max(512, engine.memoryMb - 1024);
  const memoryTight = memoryMb > engine.freeMb - 512;

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setSubmitting(true);
    setError("");
    try {
      const agentCommand = agent ? await agentInstallCommand() : "";
      await lab("vms", { method: "POST", body: JSON.stringify({ name: name.trim(), imageId, cpus, memoryMb, diskGb, username: username.trim(), password, agentCommand, start }) });
      toast(tx("已开始创建", "Creating"), tx("{name}：{what}", "{name}: {what}", { name, what: image?.cached ? tx("正在准备硬盘", "preparing the disk") : tx("先下载镜像", "downloading the image first") }));
      onCreated();
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setSubmitting(false);
    }
  };

  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{tx("新建虚拟机", "New machine")}</DialogTitle>
          <DialogDescription>{tx("在这台电脑上运行，最小化安装、没有图形界面。硬盘保存在 {root}（剩余 {free}），可在「存放位置」里更改。", "Runs on this computer: a minimal install with no desktop. Its disk is kept in {root} ({free} free); change it under Stored in.", { root: state.root, free: gb(engine.diskFreeMb) })}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void submit(event)}>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("名称（也是主机名）", "Name (also the host name)")}</span>
              <input className={field} value={name} onChange={(event) => setName(event.target.value.toLowerCase())} pattern="[a-z][a-z0-9-]{1,30}" required /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("系统镜像", "Image")}</span>
              <select className={field} value={imageId} onChange={(event) => { setImageId(event.target.value); const next = state.images.find((item) => item.id === event.target.value); if (next && diskGb < next.minDiskGb) setDiskGb(next.minDiskGb); }}>
                {state.images.map((item) => <option key={item.id} value={item.id}>{item.name} {item.version}{item.cached ? "" : tx("（需下载约 {s}）", " (download about {s})", { s: gb(item.sizeMb) })}</option>)}
              </select></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">CPU（{tx("最多 {n} 核", "up to {n}", { n: engine.cpus })}）</span>
              <input className={field} type="number" min={1} max={engine.cpus} value={cpus} onChange={(event) => setCpus(Number(event.target.value))} required /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("内存", "Memory")}（{tx("可用 {f}", "{f} free", { f: gb(engine.freeMb) })}）</span>
              <select className={field} value={memoryMb} onChange={(event) => setMemoryMb(Number(event.target.value))}>
                {memoryChoices.filter((value) => value <= maxMemory).map((value) => <option key={value} value={value}>{gb(value)}</option>)}
              </select></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("硬盘（GB，按需占用）", "Disk (GB, used as written)")}</span>
              <input className={field} type="number" min={image?.minDiskGb || 4} max={2048} value={diskGb} onChange={(event) => setDiskGb(Number(event.target.value))} required /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("登录用户（有 sudo 权限）", "User (with sudo)")}</span>
              <input className={field} value={username} onChange={(event) => setUsername(event.target.value)} pattern="[a-z_][a-z0-9_-]{0,31}" required /></label>
          </div>
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("密码（已随机生成，可改；串口控制台和其他 SSH 工具登录用它。清空则只能用实验室密钥登录）", "Password (generated; change it if you like. The serial console and other SSH tools log in with it; clear it to allow the lab key only)")}</span>
            <span className="flex gap-1.5"><input className={cn(field, "font-mono")} type="text" autoComplete="off" spellCheck={false} minLength={8} value={password} onChange={(event) => setPassword(event.target.value)} />
              <Button type="button" variant="outline" size="icon" className="h-9 w-9 shrink-0" title={tx("复制密码", "Copy password")} aria-label={tx("复制密码", "Copy password")} disabled={!password} onClick={() => void navigator.clipboard.writeText(password).then(() => toast(tx("已复制密码", "Password copied"), ""), () => undefined)}><Copy className="h-4 w-4" /></Button>
              <Button type="button" variant="outline" size="icon" className="h-9 w-9 shrink-0" title={tx("重新生成", "Generate another")} aria-label={tx("重新生成", "Generate another")} onClick={() => setPassword(newPassword())}><RefreshCw className="h-4 w-4" /></Button></span></label>
          <label className="flex items-start gap-2 text-sm"><input type="checkbox" className="mt-1" checked={agent} onChange={(event) => setAgent(event.target.checked)} />
            <span>{tx("安装面板 Agent 并自动接入面板（推荐）：开机后出现在主机列表，监控、终端、文件、Docker、K8s 等模块都能直接用。", "Install the panel's Agent and join the panel (recommended): it appears in the host list, and monitoring, terminal, files, Docker, K8s and the rest work on it.")}</span></label>
          <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={start} onChange={(event) => setStart(event.target.checked)} />{tx("创建后立即开机", "Start once created")}</label>
          {memoryTight && <p className="flex items-center gap-1.5 text-xs text-warning"><AlertTriangle className="h-3.5 w-3.5" />{tx("这台电脑当前可用内存不多，开机后 Windows 可能变慢。", "This computer has little free memory now; Windows may slow down once it starts.")}</p>}
          {!engine.whpx && <p className="flex items-center gap-1.5 text-xs text-warning"><AlertTriangle className="h-3.5 w-3.5" />{tx("硬件加速未开启：首次开机可能需要 5 到 10 分钟。", "Without hardware acceleration the first boot can take 5 to 10 minutes.")}</p>}
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2 pt-1">
            <Button type="button" variant="outline" onClick={onClose}>{tx("取消", "Cancel")}</Button>
            <Button type="submit" disabled={submitting || !imageId}>{submitting && <Loader2 className="h-4 w-4 animate-spin" />}{tx("创建", "Create")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function ConsoleDialog({ machine, kind, onClose }: { machine: LabMachine; kind: "serial" | "ssh"; onClose: () => void }) {
  const { tx } = useI18n();
  const container = useRef<HTMLDivElement>(null);
  const [status, setStatus] = useState<"connecting" | "open" | "closed">("connecting");
  useEffect(() => {
    const element = container.current;
    if (!element) return;
    let disposed = false;
    const terminal = new XTerm({ cursorBlink: true, scrollback: 5000, fontSize: 13, fontFamily: terminalFonts[loadTerminalPrefs().font]?.family || terminalFonts.default.family, theme: { background: "#0b1016", foreground: "#e2e8f0" } });
    terminal.open(element);
    if (kind === "serial") terminal.writeln(`\x1b[90m${tx("串口控制台：按回车显示登录提示。开机过程和网络不通时也能看到。", "Serial console: press Enter for a login prompt. It works during boot and without a network.")}\x1b[0m`);
    const socket = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}${base}console?id=${encodeURIComponent(machine.id)}&kind=${kind}`);
    const send = (frame: Record<string, unknown>) => { if (socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify(frame)); };
    let fit: { fit: () => void } | null = null;
    const resize = () => { fit?.fit(); send({ type: "resize", cols: terminal.cols, rows: terminal.rows }); };
    socket.onopen = () => { if (!disposed) { setStatus("open"); resize(); terminal.focus(); } };
    socket.onmessage = (event) => {
      if (disposed) return;
      try {
        const frame = JSON.parse(String(event.data)) as { type: string; data?: string; error?: string; exitCode?: number };
        if (frame.type === "output" && frame.data) terminal.write(frame.data);
        else if (frame.type === "error") terminal.writeln(`\r\n\x1b[31m${frame.error}\x1b[0m`);
        else if (frame.type === "exit") terminal.writeln(`\r\n\x1b[90m${tx("连接已结束", "Connection ended")}\x1b[0m`);
      } catch { /* not a frame */ }
    };
    socket.onclose = () => { if (!disposed) setStatus("closed"); };
    const input = terminal.onData((data) => send({ type: "input", data }));
    void import("@xterm/addon-fit").then(({ FitAddon }) => {
      if (disposed) return;
      const addon = new FitAddon();
      terminal.loadAddon(addon);
      fit = addon;
      resize();
    });
    const observer = new ResizeObserver(() => resize());
    observer.observe(element);
    return () => {
      disposed = true;
      observer.disconnect();
      input.dispose();
      socket.close();
      terminal.dispose();
    };
  }, [machine.id, kind, tx]);
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="flex h-[min(80vh,720px)] max-w-5xl flex-col">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">{machine.name} · {kind === "ssh" ? "SSH" : tx("串口控制台", "Serial console")}
            <Badge variant={status === "open" ? "success" : status === "closed" ? "secondary" : "default"}>{status === "open" ? tx("已连接", "Connected") : status === "closed" ? tx("已断开", "Closed") : tx("连接中", "Connecting")}</Badge></DialogTitle>
          <DialogDescription>{kind === "ssh" ? tx("用实验室密钥以 {user} 登录，可用 sudo。", "Logged in as {user} with the lab key; sudo works.", { user: machine.username }) : tx("和插在机器上的显示器一样，只能一个窗口同时使用。", "Like a screen plugged into the machine: one window at a time.")}</DialogDescription>
        </DialogHeader>
        <div ref={container} className={cn("min-h-0 flex-1 overflow-hidden rounded-lg bg-[#0b1016] p-2")} />
        <div className="flex justify-end"><Button variant="outline" onClick={onClose}><X className="h-4 w-4" />{tx("关闭", "Close")}</Button></div>
      </DialogContent>
    </Dialog>
  );
}

// Terminal colour and cursor sequences, which a log shows as noise.
const terminalCodes = new RegExp(String.fromCharCode(27) + "(\[[0-9;?]*[A-Za-z]|[()][0-9A-Za-z]|[=>])|\r", "g");

// LogDialog shows the end of a machine's serial console log (what it printed
// while booting and running) or QEMU's own log, to see why something failed.
function LogDialog({ machine, onClose }: { machine: LabMachine; onClose: () => void }) {
  const { tx } = useI18n();
  const [kind, setKind] = useState<"serial" | "qemu">("serial");
  const [text, setText] = useState<string | null>(null);
  const [error, setError] = useState("");
  const bottom = useRef<HTMLDivElement>(null);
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
  useEffect(() => { bottom.current?.scrollIntoView({ block: "end" }); }, [text]);
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="flex h-[min(80vh,720px)] max-w-5xl flex-col">
        <DialogHeader>
          <DialogTitle>{machine.name} · {tx("运行日志", "Logs")}</DialogTitle>
          <DialogDescription>{kind === "serial" ? tx("虚拟机串口输出的最后一段：开机过程、内核消息和登录提示。开机失败时从这里看原因。", "The end of the machine's serial output: booting, kernel messages and the login prompt. When a boot fails, the reason is here.") : tx("虚拟化引擎 QEMU 自己的输出，启动失败或意外退出时查看。", "QEMU's own output, for when the machine would not start or stopped unexpectedly.")}</DialogDescription>
        </DialogHeader>
        <div className="flex items-center gap-2">
          <Button size="sm" variant={kind === "serial" ? "default" : "outline"} onClick={() => setKind("serial")}>{tx("系统输出", "System output")}</Button>
          <Button size="sm" variant={kind === "qemu" ? "default" : "outline"} onClick={() => setKind("qemu")}>QEMU</Button>
          <Button size="sm" variant="ghost" className="ml-auto" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{tx("刷新", "Refresh")}</Button>
        </div>
        <div className="min-h-0 flex-1 overflow-auto rounded-lg bg-[#0b1016] p-3">
          {error ? <p className="text-sm text-destructive">{error}</p>
            : text === null ? <Loader2 className="h-4 w-4 animate-spin text-slate-400" />
            : <pre className="whitespace-pre-wrap break-all font-mono text-xs leading-relaxed text-slate-200">{text || tx("还没有输出。", "Nothing yet.")}</pre>}
          <div ref={bottom} />
        </div>
      </DialogContent>
    </Dialog>
  );
}

// Forwards lists and edits a machine's port forwards: a port on this
// computer that reaches a port inside the machine, at once while it runs.
function Forwards({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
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
          <span className="num truncate">{forward.lan ? tx("局域网", "LAN") : "127.0.0.1"}:{forward.hostPort} → {tx("虚拟机", "machine")} {forward.guestPort}/{forward.proto}</span>
          {forward.proto === "tcp" && machine.status === "running" && <a className="text-primary hover:underline" href={`http://127.0.0.1:${forward.hostPort}`} target="_blank" rel="noreferrer">{tx("打开", "Open")}</a>}
          <button type="button" className="ml-auto text-muted-foreground hover:text-destructive" title={tx("删除转发", "Remove forward")} aria-label={tx("删除转发", "Remove forward")} disabled={working}
            onClick={() => void act(() => lab(`vms/${machine.id}/forwards/${forward.proto}/${forward.hostPort}`, { method: "DELETE" }))}><X className="h-3.5 w-3.5" /></button>
        </p>
      ))}
      {adding ? (
        <form className="flex flex-wrap items-center gap-1.5 text-xs" onSubmit={(event) => void add(event)}>
          <span className="text-muted-foreground">{tx("本机端口", "This computer")}</span>
          <input className={cn(field, "w-20")} type="number" min={1024} max={65535} value={hostPort} onChange={(event) => setHostPort(event.target.value)} placeholder="8080" required autoFocus />
          <span className="text-muted-foreground">→ {tx("虚拟机端口", "machine")}</span>
          <input className={cn(field, "w-16")} type="number" min={1} max={65535} value={guestPort} onChange={(event) => setGuestPort(event.target.value)} required />
          <select className={field} value={proto} onChange={(event) => setProto(event.target.value as "tcp" | "udp")}><option value="tcp">TCP</option><option value="udp">UDP</option></select>
          <label className="flex items-center gap-1" title={tx("局域网里的其他设备也能访问；第一次使用时 Windows 防火墙会询问是否允许 QEMU", "Other devices on the network can reach it too; Windows' firewall asks once whether to allow QEMU")}><input type="checkbox" checked={lan} onChange={(event) => setLan(event.target.checked)} />{tx("允许局域网访问", "Allow the LAN")}</label>
          <Button type="submit" size="sm" className="h-7" disabled={working}>{tx("添加", "Add")}</Button>
          <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setAdding(false)}>{tx("取消", "Cancel")}</Button>
        </form>
      ) : (
        <button type="button" className="text-xs text-primary hover:underline" onClick={() => setAdding(true)}>{tx("+ 端口转发：从这台电脑访问虚拟机里的网站或服务", "+ Port forward: reach a site or service in the machine from this computer")}</button>
      )}
    </div>
  );
}

// Snapshots keep the disk as it was, to go back to before a risky change.
function Snapshots({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [open, setOpen] = useState(false);
  const [list, setList] = useState<LabSnapshot[] | null>(null);
  const [name, setName] = useState("");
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
  }, [open, load, machine.status]);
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
    if (await act(() => lab(`vms/${machine.id}/snapshots`, { method: "POST", body: JSON.stringify({ name: name.trim() }) }), tx("快照没有拍成", "The snapshot was not taken"))) setName("");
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
  const toggleAuto = (on: boolean) => void act(() => lab(`vms/${machine.id}/autosnapshots`, { method: "POST", body: JSON.stringify({ on }) }), tx("设置没有保存", "The setting was not saved"));
  const field = "h-8 rounded-lg border border-input bg-background px-2 text-sm";
  return (
    <div className="mt-1 space-y-1 text-xs">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-3">
        <button type="button" className="flex items-center gap-1 text-primary hover:underline" aria-expanded={open} onClick={() => setOpen(!open)}>
          <Camera className="h-3.5 w-3.5" />{open ? tx("收起快照", "Hide snapshots") : tx("快照：改动前保存一份，出问题可以回滚", "Snapshots: keep a copy before a change, go back if it goes wrong")}
        </button>
        <label className="flex items-center gap-1 text-muted-foreground" title={tx("运行期间每天自动拍一次，保留最近 3 个；快照会占用这台电脑的硬盘空间", "Taken once a day while running, newest 3 kept; snapshots use space on this computer's disk")}>
          <input type="checkbox" checked={!!machine.autoSnapshots} disabled={working} onChange={(event) => toggleAuto(event.target.checked)} />{tx("每天自动快照", "Daily snapshot")}
        </label>
      </div>
      {open && (
        <div className="space-y-1 rounded-lg border p-2">
          {list === null && <p className="flex items-center gap-1.5 text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{tx("读取中", "Loading")}</p>}
          {list?.length === 0 && <p className="text-muted-foreground">{tx("还没有快照。", "No snapshots yet.")}</p>}
          {list?.map((snapshot) => (
            <p key={snapshot.name} className="flex items-center gap-1.5">
              <span className="truncate font-medium">{snapshot.name}</span>
              {snapshot.auto && <Badge variant="secondary">{tx("自动", "Auto")}</Badge>}
              <span className="num text-muted-foreground">{new Date(snapshot.at).toLocaleString()}</span>
              <span className="ml-auto flex items-center gap-1">
                <Button type="button" size="sm" variant="ghost" className="h-6 px-1.5 text-xs" disabled={working || machine.busy} onClick={() => void revert(snapshot)}><RotateCcw className="h-3 w-3" />{tx("回滚", "Go back")}</Button>
                <button type="button" className="text-muted-foreground hover:text-destructive" title={tx("删除快照", "Delete snapshot")} aria-label={tx("删除快照", "Delete snapshot")} disabled={working || machine.busy} onClick={() => void remove(snapshot)}><X className="h-3.5 w-3.5" /></button>
              </span>
            </p>
          ))}
          <form className="flex flex-wrap items-center gap-1.5 pt-1" onSubmit={(event) => void take(event)}>
            <input className={cn(field, "w-48")} value={name} maxLength={40} onChange={(event) => setName(event.target.value)} placeholder={tx("快照名称，如：升级前", "Name, e.g. before upgrade")} required />
            <Button type="submit" size="sm" className="h-7" disabled={working || machine.busy}>{working ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Camera className="h-3.5 w-3.5" />}{tx("拍快照", "Take snapshot")}</Button>
            {running && <span className="text-muted-foreground">{tx("运行中也可以拍，虚拟机不会停", "Works while running; the machine keeps going")}</span>}
          </form>
        </div>
      )}
    </div>
  );
}
