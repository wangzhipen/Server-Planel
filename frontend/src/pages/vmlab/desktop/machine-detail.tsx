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
import "@/i18n/pages/machine-detail";

export function readinessDone(state: LabState) {
  const readiness = state.readiness;
  return state.engine.found && state.engine.whpx && state.clientAutostart && !(readiness?.laptop && readiness.lidSleeps);
}

// FirstSteps is the machines tab before there is any machine: what to do,
// in order, each ticked when done.
export function FirstSteps({ state, onTab, onCreate }: { state: LabState; onTab: (tab: string) => void; onCreate: () => void }) {
  const { t } = useI18n();
  const steps = [
    { done: readinessDone(state), title: t("machineDetail.prepareThisComputer"), detail: t("machineDetail.installQemuTurnOn"), action: t("machineDetail.openTheChecklist"), run: () => onTab("settings") },
    { done: state.images.some((image) => image.cached), title: t("machineDetail.downloadAnImageOptional"), detail: t("machineDetail.creatingAMachineDownloads"), action: t("machineDetail.seeImages"), run: () => onTab("images") },
    { done: false, title: t("machineDetail.createTheFirstMachine"), detail: t("machineDetail.pickASystemAnd"), action: t("machineDetail.newMachine"), run: onCreate, primary: true },
  ];
  return (
    <div className="rounded-xl border bg-card p-5">
      <div className="flex flex-wrap items-center justify-between gap-2"><p className="font-medium">{t("machineDetail.threeStepsToStart")}</p><PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => onTab("guide")}>{t("machineDetail.firstTimeReadThe")}</PlainButton></div>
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
  const { t, tx } = useI18n();
  const running = machine.status === "running";
  const badges = <>
    {machine.restartNeeded && running && <Badge variant="warning" title={t("machineDetail.cpusOrMemoryChanged")}>{t("machineDetail.restartToApply")}</Badge>}
    {machine.group && <Badge variant="outline">{machine.group}</Badge>}
    {machine.autostart && <Badge variant="secondary">{t("machineDetail.autostart")}</Badge>}
  </>;
  const history = machine.history || [];
  const failures = history.filter((entry) => entry.failed && Date.now() - new Date(entry.at).getTime() < 86400_000).length;
  return (
    <div className="space-y-3">
      <DetailHeader name={machine.name} status={machine.busy ? "busy" : machine.status} statusText={statusWords(machine, tx)} badges={badges} busy={machine.busy}
        subtitle={<>{machine.image} · {machine.cpus} {t("machineDetail.vcpu")} · {gb(machine.memoryMb)} · {machine.diskGb} GB{machine.labIp ? ` · ${machine.labIp}` : ""}</>}
        primary={actions.primary} more={actions.more} />
      <DetailTabs storageKey="server-panel-vmlab-desktop-detail" tabs={[
        { key: "overview", label: t("machineDetail.overview"), content: <Overview machine={machine} state={state} onConsole={onConsole} /> },
        { key: "console", label: t("machineDetail.console"), content: (
          <Section title={t("machineDetail.logInToThis")}>
            <p className="text-sm text-muted-foreground">{t("machineDetail.consolesOpenBelowThe")}</p>
            <div className="mt-3 flex flex-wrap gap-2">
              <Button disabled={!running} onClick={() => onConsole("ssh")}><TerminalSquare className="h-4 w-4" />SSH</Button>
              <Button variant="outline" disabled={!running} onClick={() => onConsole("serial")}><Monitor className="h-4 w-4" />{t("machineDetail.serialConsole")}</Button>
            </div>
            <p className="mt-2 text-xs text-muted-foreground">{running ? t("machineDetail.sshLogsInWith") : t("machineDetail.startTheMachineTo")}{hasConsole ? t("machineDetail.thisMachineAlreadyHas") : ""}</p>
          </Section>
        ) },
        { key: "snapshots", label: t("machineDetail.snapshots"), content: <Section><Snapshots machine={machine} onChanged={onChanged} /></Section> },
        { key: "disks", label: t("machineDetail.disks"), content: <DisksPanel machine={machine} onChanged={onChanged} /> },
        { key: "files", label: t("machineDetail.files"), content: <FilesPanel machine={machine} onChanged={onChanged} /> },
        { key: "network", label: t("machineDetail.network"), content: <NetworkPanel machine={machine} lanAddresses={state.lanAddresses || []} onChanged={onChanged} /> },
        { key: "settings", label: t("machineDetail.settings"), content: <div className="space-y-3"><IdleSetting machine={machine} onChanged={onChanged} /><SettingsPanel key={machine.id} machine={machine} onChanged={onChanged} /><ScriptView machine={machine} /></div> },
        { key: "logs", label: t("machineDetail.logs"), content: <LogView machine={machine} /> },
        { key: "events", label: t("machineDetail.events"), badge: failures ? <span className="num ml-1 rounded-full bg-destructive/15 px-1.5 text-micro text-destructive">{failures}</span> : undefined, content: <EventsPanel machine={machine} /> },
      ]} />
    </div>
  );
}

function Overview({ machine, state, onConsole }: { machine: LabMachine; state: LabState; onConsole: (kind: "serial" | "ssh") => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const running = machine.status === "running";
  const sshCommand = machine.sshPort ? `ssh -i "${state.keyPath}" -p ${machine.sshPort} ${machine.username}@127.0.0.1` : "";
  return (
    <div className="space-y-3">
      <EventLine machine={machine} />
      {running && <Section title={t("machineDetail.use")}><Usage machine={machine} /></Section>}
      <Section title={t("machineDetail.configuration")}>
        <Facts items={[
          { label: t("machineDetail.system"), value: machine.image },
          { label: t("machineDetail.cpusMemory"), value: `${machine.cpus} ${t("machineDetail.vcpu")} · ${gb(machine.memoryMb)}` },
          { label: t("machineDetail.disk"), value: `${machine.diskGb} GB（${t("machineDetail.used")} ${gb(machine.diskMb)}）${(machine.disks || []).length ? t("machineDetail.dataDisks", { n: (machine.disks || []).length }) : ""}` },
          ...(machine.template ? [{ label: t("machineDetail.fromTemplate"), value: (state.templates || []).find((template) => template.id === machine.template)?.name || machine.template }] : []),
          { label: t("machineDetail.runsWith"), value: machine.accel ? (machine.accel === "whpx" ? t("machineDetail.hardwareAcceleration") : t("machineDetail.emulation")) : "—" },
          { label: t("machineDetail.created"), value: new Date(machine.createdAt).toLocaleString() },
          { label: t("machineDetail.panelAgent"), value: machine.agent ? t("machineDetail.configured", { panel: machine.panelName ? ` · ${machine.panelName}` : "" }) : t("machineDetail.notInstalled") },
        ]} />
        {machine.note && <p className="mt-3 whitespace-pre-wrap rounded-lg bg-muted/40 p-2 text-sm">{machine.note}</p>}
      </Section>
      <Section title={t("machineDetail.howToConnect")}>
        <Facts items={[
          { label: t("machineDetail.user"), value: `${machine.username}${machine.password ? t("machineDetail.keyOrPassword") : t("machineDetail.labKey")}` },
          { label: "SSH", value: running && machine.sshPort ? `127.0.0.1:${machine.sshPort}` : "—" },
          { label: t("machineDetail.labNetwork"), value: machine.labIp ? `${machine.labIp}${machine.labNetPending ? t("machineDetail.atNextStart") : ""}` : t("machineDetail.notJoined") },
          { label: t("machineDetail.portForwards"), value: (machine.forwards || []).length ? (machine.forwards || []).map((forward) => `${forward.hostPort}→${forward.guestPort}`).join(", ") : "—" },
        ]} />
        {running && (
          <div className="mt-3 flex flex-wrap gap-2">
            <Button size="sm" onClick={() => onConsole("ssh")}><TerminalSquare className="h-4 w-4" />{t("machineDetail.connectInThePage")}</Button>
            {sshCommand && <Button size="sm" variant="outline" title={sshCommand} onClick={() => void navigator.clipboard.writeText(sshCommand).then(() => toast(t("machineDetail.sshCommandCopied"), t("machineDetail.pasteItIntoWindows")), () => undefined)}><Copy className="h-4 w-4" />{t("machineDetail.copySshCommand")}</Button>}
          </div>
        )}
      </Section>
    </div>
  );
}

// NetworkPanel: the lab network card and the port forwards.
function NetworkPanel({ machine, lanAddresses, onChanged }: { machine: LabMachine; lanAddresses: string[]; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [working, setWorking] = useState(false);
  const running = machine.status === "running";
  const toggle = async () => {
    setWorking(true);
    try {
      await lab(`vms/${machine.id}/labnet`, { method: "POST", body: JSON.stringify({ on: !machine.labIp }) });
      onChanged();
    } catch (failure) {
      toast(t("machineDetail.theLabNetworkWas"), labErrorText(failure instanceof Error ? failure.message : String(failure), tx));
    } finally {
      setWorking(false);
    }
  };
  return (
    <div className="space-y-3">
      <Section title={t("machineDetail.labNetwork")} action={<Button size="sm" variant="outline" disabled={working || machine.busy} onClick={() => void toggle()}>{working && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{machine.labIp ? t("machineDetail.leave") : t("machineDetail.join")}</Button>}>
        <p className="text-sm text-muted-foreground">{machine.labIp ? t("machineDetail.atOtherMachinesOn", { ip: machine.labIp }) : t("machineDetail.notJoinedJoinedMachines")}{machine.labNetPending ? t("machineDetail.atNextStart") : ""}{running ? t("machineDetail.changingItWhileRunning") : ""}</p>
        <p className="mt-1 text-xs text-muted-foreground">{t("machineDetail.internetAccessGoesThrough")}</p>
      </Section>
      <Section title={t("machineDetail.portForwards")}>
        <p className="text-xs text-muted-foreground">{t("machineDetail.reachASiteOr")}</p>
        <Forwards machine={machine} lanAddresses={lanAddresses} onChanged={onChanged} />
      </Section>
    </div>
  );
}

// SettingsPanel edits the machine in place: size, name, password, group, note.
function SettingsPanel({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { t, tx } = useI18n();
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
        toast(t("machineDetail.saved"), answer.notes?.join("; ") || "");
      }
      if (password) {
        await lab(`vms/${machine.id}/password`, { method: "POST", body: JSON.stringify({ password }) });
        setPassword("");
        toast(t("machineDetail.passwordChanged"), "");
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
      <Section title={t("machineDetail.configuration")}>
        <p className="mb-2 text-xs text-muted-foreground">{t("machineDetail.cpusAndMemoryApply")}</p>
        <div className="grid gap-2 sm:grid-cols-2">
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("machineDetail.nameAlsoTheHostname")}</span>
            <Input className={`w-auto ${cn(field, "font-mono")}`} value={name} onChange={(event) => setName(event.target.value)} pattern="[a-z][a-z0-9-]{1,30}" required disabled={machine.busy} /></label>
          <div className="grid grid-cols-3 gap-2">
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">CPU</span>
              <Input className={`w-auto ${field}`} type="number" min={1} value={cpus} onChange={(event) => setCpus(event.target.value)} required disabled={machine.busy} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("machineDetail.memMb")}</span>
              <Input className={`w-auto ${field}`} type="number" min={512} step={256} value={memory} onChange={(event) => setMemory(event.target.value)} required disabled={machine.busy} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("machineDetail.diskGb")}</span>
              <Input className={`w-auto ${field}`} type="number" min={machine.diskGb} max={2048} value={disk} onChange={(event) => setDisk(event.target.value)} required disabled={machine.busy} /></label>
          </div>
        </div>
        <label className="mt-2 flex items-center gap-2 text-sm"><Checkbox checked={autostart} onChange={(event) => setAutostart(event.target.checked)} />{t("machineDetail.startWhenTheComputer")}</label>
      </Section>
      <Section title={t("machineDetail.groupAndNote")}>
        <div className="grid gap-2 sm:grid-cols-[14rem_1fr]">
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("machineDetail.group")}</span>
            <Input className={`w-auto ${field}`} maxLength={40} value={group} onChange={(event) => setGroup(event.target.value)} placeholder={t("machineDetail.eGK8sWeb")} /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("machineDetail.noteWhatItIs")}</span>
            <Textarea className="min-h-[4.5rem] w-full rounded-lg border border-input bg-background px-2.5 py-1.5 text-sm" maxLength={500} value={note} onChange={(event) => setNote(event.target.value)} /></label>
        </div>
      </Section>
      <Section title={t("machineDetail.loginPassword")}>
        <Input className={`w-auto ${field}`} type="text" autoComplete="new-password" minLength={8} maxLength={128} value={password} onChange={(event) => setPassword(event.target.value)} disabled={!running}
          placeholder={running ? (machine.password ? t("machineDetail.newPasswordLeaveEmpty") : t("machineDetail.setALoginPassword")) : t("machineDetail.startTheMachineTo2")} />
      </Section>
      {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
      <div className="flex justify-end gap-2">
        <Button type="button" variant="outline" disabled={!dirty || working} onClick={reset}>{t("machineDetail.reset")}</Button>
        <Button type="submit" disabled={!dirty || working}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{t("machineDetail.save")}</Button>
      </div>
    </form>
  );
}

// LogView shows the end of a machine's serial console log (what it printed
// while booting and running) or QEMU's own log, to see why something failed.
function LogView({ machine }: { machine: LabMachine }) {
  const { t } = useI18n();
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
        <Button size="sm" variant={kind === "serial" ? "default" : "outline"} onClick={() => setKind("serial")}>{t("machineDetail.systemOutput")}</Button>
        <Button size="sm" variant={kind === "qemu" ? "default" : "outline"} onClick={() => setKind("qemu")}>QEMU</Button>
        {machine.script && <Button size="sm" variant={kind === "script" ? "default" : "outline"} onClick={() => setKind("script")}>{t("machineDetail.firstBootScript")}</Button>}
        <Button size="sm" variant="ghost" className="ml-auto" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{t("machineDetail.refresh")}</Button>
      </div>
      <p className="mb-2 text-xs text-muted-foreground">{kind === "script" ? t("machineDetail.theFirstBootScript") : kind === "serial" ? t("machineDetail.theEndOfThe") : t("machineDetail.qemuSOwnOutput")}</p>
      <div ref={box} className="h-[min(60vh,480px)] overflow-auto rounded-lg bg-[#0b1016] p-3">
        {error ? <p className="text-sm text-destructive">{error}</p>
          : text === null ? <Loader2 className="h-4 w-4 animate-spin text-slate-400" />
          : <pre className="whitespace-pre-wrap break-all font-mono text-xs leading-relaxed text-slate-200">{text || t("machineDetail.nothingYet")}</pre>}
      </div>
    </Section>
  );
}

// EventsPanel lists what happened to the machine, newest first.
function EventsPanel({ machine }: { machine: LabMachine }) {
  const { t, tx } = useI18n();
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
  if (entries.length === 0) return <Section><p className="text-sm text-muted-foreground">{t("machineDetail.nothingYetPowerActions")}</p></Section>;
  return (
    <Section>
      <ol className="space-y-1.5">
        {entries.map((entry, index) => (
          <li key={index} className="flex items-start gap-2 text-sm">
            <span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", entry.failed ? "bg-destructive" : entry.kind.startsWith("action:") ? "bg-primary" : entry.kind.startsWith("job:") ? "bg-success" : "bg-warning")} />
            <span className="min-w-0 flex-1">
              <span className="font-medium">{words(entry.kind)}</span>{entry.failed && <span className="text-destructive"> · {t("machineDetail.failed")}</span>}
              {entry.detail && <span className={cn("block break-words text-xs", entry.failed ? "text-destructive" : "text-muted-foreground")}>{entry.failed ? labErrorText(entry.detail, tx) : entry.detail}</span>}
            </span>
            <span className="num shrink-0 text-xs text-muted-foreground">{new Date(entry.at).toLocaleString()}</span>
          </li>
        ))}
      </ol>
    </Section>
  );
}
