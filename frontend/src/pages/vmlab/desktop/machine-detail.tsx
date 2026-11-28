// A machine's detail: overview, network, settings, log and events.
import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { Check, Copy, Loader2, Monitor, RefreshCw, TerminalSquare } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { DetailHeader, DetailTabs, Facts, Section, type LabAction } from "@/components/vmlab/workspace";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { gb, lab, labErrorText, type LabMachine, type LabState } from "@/pages/vmlab-desktop-shared";
import { IdleSetting } from "@/pages/vmlab-desktop-e3";
import { DisksPanel, FilesPanel, ScriptView } from "@/pages/vmlab-desktop-more";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
import { jobTitles, statusWords } from "@/pages/vmlab/desktop/shared";
import { Forwards, Snapshots, terminalCodes, Usage } from "@/pages/vmlab/desktop/usage";
import { EventLine } from "@/pages/vmlab/desktop/status-cards";

export function readinessDone(state: LabState) {
  const readiness = state.readiness;
  return state.engine.found && state.engine.whpx && state.clientAutostart && !(readiness?.laptop && readiness.lidSleeps);
}

// FirstSteps is the machines tab before there is any machine: what to do,
// in order, each ticked when done.
export function FirstSteps({ state, onTab, onCreate }: { state: LabState; onTab: (tab: string) => void; onCreate: () => void }) {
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

// MachineDetail is everything about one machine, in tabs.
export function MachineDetail({ machine, actions, state, onChanged, onConsole, hasConsole }: {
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
    "forward-skipped": ["部分端口转发没有生效", "Some port forwards were skipped"], "accel-fallback": ["硬件加速启动失败，已改用慢速模式开机", "Started without hardware acceleration"], "disk-repaired": ["异常停止后检查并修复了硬盘", "Disks checked and repaired after an unclean stop"], "disk-damaged": ["硬盘已损坏，未开机", "Disk damaged; not started"], "start-failed": ["自动开机没有成功", "Could not be started again"],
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
