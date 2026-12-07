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
import "@/i18n/pages/lab-page";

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
      if (job.state === "failed") toast(t("labPage.didNotFinish"), job.error ? labErrorText(job.error, tx) : job.message);
      else toast(t("labPage.done"), job.message);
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
      toast(t("labPage.failed"), labErrorText(error instanceof Error ? error.message : String(error), tx));
      return false;
    } finally {
      setActing("");
      void refresh();
    }
  };

  if (!state) {
    return (
      <Card><CardContent className="flex items-center gap-2 p-5 text-sm text-muted-foreground">
        {loadError ? <><AlertTriangle className="h-4 w-4 text-warning" />{t("labPage.couldNotReadThe")}{loadError}</> : <><Loader2 className="h-4 w-4 animate-spin" />{t("labPage.readingThisComputerS")}</>}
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
      ? t("labPage.serialConsolePressEnter")
      : t("labPage.loggingInAsWith", { user: machine.username });
    consoles.open({ key: `${machine.id}:${kind}`, title: machine.name, subtitle: kind === "ssh" ? "SSH" : t("labPage.serial"), link: jsonFrameLink(url, intro, t("labPage.connectionEnded")) });
    window.setTimeout(() => dockRef.current?.scrollIntoView({ block: "nearest", behavior: "smooth" }), 50);
  };
  const power = (machine: LabMachine, action: string) => run(`${machine.id}:${action}`, () => lab(`vms/${machine.id}/${action}`, { method: "POST" }));
  const snapshot = (machine: LabMachine) => run(`${machine.id}:snapshot`, () => lab(`vms/${machine.id}/snapshots`, { method: "POST", body: JSON.stringify({ name: quickSnapshotName() }) }), t("labPage.snapshotTaken"));
  const remove = async (machine: LabMachine) => {
    if (!await confirm(t("labPage.deleteMachineItIs", { name: machine.name }), { destructive: true, confirmLabel: t("labPage.delete") })) return;
    consoles.close(`${machine.id}:ssh`);
    consoles.close(`${machine.id}:serial`);
    void run(`${machine.id}:delete`, () => lab(`vms/${machine.id}`, { method: "DELETE" }), t("labPage.movedToTheRecycle"));
  };
  const exportAs = (machine: LabMachine, format: string) => void run(`${machine.id}:export`, () => lab(`vms/${machine.id}/export`, { method: "POST", body: JSON.stringify({ format }) }), t("labPage.exportingToDownloads"));
  const enroll = (machine: LabMachine) => void run(`${machine.id}:enroll`, async () => lab(`vms/${machine.id}/enroll`, { method: "POST", body: JSON.stringify({ agentCommand: await agentInstallCommand() }) }), t("labPage.installingTheAgent"));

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
    if (failed.length) toast(t("labPage.didNotWork", { what: label, n: failed.length }), failed.join("\n"));
    else toast(t("labPage.done2", { what: label, n: ids.length }), "");
  };

  const machineActions = (machine: LabMachine) => {
    const busy = machine.busy || acting.startsWith(machine.id + ":") || acting === "batch";
    const running = machine.status === "running";
    const stopped = machine.status === "stopped";
    const sshCommand = machine.sshPort ? `ssh -i "${state.keyPath}" -p ${machine.sshPort} ${machine.username}@127.0.0.1` : "";
    const primary: LabAction[] = [];
    if (stopped) primary.push({ key: "start", label: t("labPage.start"), icon: <Play className="h-4 w-4" />, tone: "primary", disabled: busy, hint: t("labPage.startsItAndOpens"), run: () => void power(machine, "start").then((ok) => { if (ok) openConsole(machine, "serial"); }) });
    if (machine.status === "paused") primary.push({ key: "resume", label: t("labPage.resume"), icon: <Play className="h-4 w-4" />, tone: "primary", disabled: busy, run: () => void power(machine, "resume") });
    if (running) primary.push({ key: "ssh", label: t("labPage.connect"), icon: <TerminalSquare className="h-4 w-4" />, tone: "primary", hint: t("labPage.logInWithSsh"), run: () => openConsole(machine, "ssh") });
    primary.push({ key: "snapshot", label: t("labPage.snapshot"), icon: <Camera className="h-4 w-4" />, disabled: busy, hint: t("labPage.takesASnapshotNow"), run: () => void snapshot(machine) });
    if (running) primary.push({ key: "shutdown", label: t("labPage.shutDown"), icon: <Power className="h-4 w-4" />, disabled: busy, run: () => void power(machine, "shutdown") });
    const more: LabAction[] = [];
    if (running) more.push({ key: "reboot", label: t("labPage.restart"), icon: <RotateCw className="h-4 w-4" />, disabled: busy, run: () => void power(machine, "reboot") });
    if (running) more.push({ key: "pause", label: t("labPage.pause"), icon: <Pause className="h-4 w-4" />, disabled: busy, run: () => void power(machine, "pause") });
    if (running) more.push({ key: "serial", label: t("labPage.serialConsole"), icon: <Monitor className="h-4 w-4" />, run: () => openConsole(machine, "serial") });
    if (running && sshCommand) more.push({ key: "copy-ssh", label: t("labPage.copySshCommand"), icon: <Copy className="h-4 w-4" />, hint: "Windows Terminal", run: () => void navigator.clipboard.writeText(sshCommand).then(() => toast(t("labPage.sshCommandCopied"), t("labPage.pasteItIntoWindows")), () => undefined) });
    if (running) more.push({ key: "enroll", label: machine.agent ? t("labPage.reEnroll") : t("labPage.joinThePanel"), icon: <Server className="h-4 w-4" />, disabled: busy, run: () => enroll(machine) });
    if (machine.agent) more.push({ key: "hosts", label: t("labPage.openInHosts"), icon: <Server className="h-4 w-4" />, run: () => onNavigate("/hosts") });
    more.push({ key: "clone", label: t("labPage.clone"), icon: <Copy className="h-4 w-4" />, disabled: busy || !stopped, hint: stopped ? undefined : t("labPage.shutDownFirst"), run: () => setCloning(machine) });
    for (const [format, label] of [["lab", t("labPage.exportLabPackage")], ["qcow2", t("labPage.exportQcow2Disk")], ["vmdk", t("labPage.exportVmdkDisk")]] as const) {
      more.push({ key: `export-${format}`, label, icon: <PackageOpen className="h-4 w-4" />, disabled: busy || !stopped, hint: stopped ? undefined : t("labPage.shutDownFirst"), run: () => exportAs(machine, format) });
    }
    more.push({ key: "template", label: t("labPage.saveAsTemplate"), icon: <Layers className="h-4 w-4" />, disabled: busy || !stopped, hint: stopped ? t("labPage.makeNewMachinesFrom") : t("labPage.shutDownFirst"), run: () => setTemplating(machine) });
    more.push({ key: "group", label: t("labPage.setGroup"), icon: <FolderInput className="h-4 w-4" />, run: () => setGrouping([machine.id]) });
    if (!stopped) more.push({ key: "poweroff", label: t("labPage.powerOff"), icon: <Square className="h-4 w-4" />, tone: "danger", disabled: busy, hint: t("labPage.likePullingThePlug"), run: () => void power(machine, "poweroff") });
    more.push({ key: "delete", label: t("labPage.delete"), icon: <Trash2 className="h-4 w-4" />, tone: "danger", disabled: busy, run: () => void remove(machine) });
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
      attention: machine.restartNeeded ? t("labPage.changesApplyAfterA") : machine.event && ["crash-loop", "disk-full", "first-boot", "agent-failed", "start-failed"].includes(machine.event) ? t("labPage.somethingNeedsALook") : undefined,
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
        ...(machine ? [{ key: "open", label: t("labPage.openTheMachine"), run: () => { setTab("machines"); select(machine.id); } }] : []),
        { key: "diagnostics", label: t("labPage.exportDiagnostics"), run: () => void run("diagnostics", () => lab<{ path: string }>("diagnostics", { method: "POST" }).then((result) => toast(t("labPage.diagnosticsExported"), result.path))) },
      ] : undefined,
    };
  });

  const ready = engine.found;
  const anyImage = state.images.some((image) => image.cached);

  return (
    <div className="space-y-4">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-3 rounded-xl border bg-card p-3">
        <PlainButton type="button" className="grid min-w-0 flex-1 grid-cols-3 gap-3 rounded-lg text-left hover:bg-muted/40 sm:max-w-xl" title={t("labPage.openTheResourceOverview")} onClick={() => setResources(true)}>
          <Meter label="CPU" value={`${usedCpus} / ${engine.cpus}`} percent={engine.cpus ? (usedCpus / engine.cpus) * 100 : undefined} title={t("labPage.cpusGivenToRunning")} />
          <Meter label={t("labPage.memory")} value={`${gb(engine.memoryMb - engine.freeMb)} / ${gb(engine.memoryMb)}`} percent={engine.memoryMb ? ((engine.memoryMb - engine.freeMb) / engine.memoryMb) * 100 : undefined} title={t("labPage.usedOnThisComputer", { m: gb(usedMemory) })} />
          <Meter label={t("labPage.disk")} value={t("labPage.free", { f: gb(engine.diskFreeMb) })} title={state.root} />
        </PlainButton>
        <span className="text-xs text-muted-foreground">{t("labPage.ofRunning", { n: live.length, all: machines.length })}</span>
        <div className="ml-auto flex flex-wrap gap-2">
          <TaskCenter tasks={tasks} scope="desktop" />
          <PageActions primary={<Button size="sm" disabled={!ready} onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{t("labPage.newMachine")}</Button>}><Button variant="outline" size="sm" disabled={!ready} onClick={() => setImporting(true)}><PackageOpen className="h-4 w-4" />{t("labPage.import")}</Button></PageActions>
        </div>
      </div>

      {!ready && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-primary/30 bg-primary/5 p-3 text-sm">
          <div className="space-y-1">
            <p className="font-medium">{t("labPage.installQemuFirst")}</p>
            <p className="text-muted-foreground">{state.qemu.local
              ? t("labPage.theOfflinePackageAlready", { v: state.qemu.version })
              : t("labPage.downloadsQemuAboutMb", { v: state.qemu.version, mb: state.qemu.sizeMb, imb: state.qemu.installerMb ?? 0 })}</p>
            {engineJob && <JobBar job={engineJob} />}
          </div>
          <div className="flex gap-2">
            <Button variant="outline" onClick={() => void lab("engine/refresh", { method: "POST" }).then(refresh)}><RefreshCw className="h-4 w-4" />{t("labPage.checkAgain")}</Button>
            <Button disabled={Boolean(engineJob) || acting === "engine"} onClick={() => void run("engine", () => lab("engine/install", { method: "POST" }))}>
              {engineJob ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}{t("labPage.installQemu")}
            </Button>
          </div>
        </div>
      )}
      <Warnings warnings={state.warnings || []} onMove={() => setMoving(true)} />

      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="machines">{t("labPage.machines")} <span className="num ml-1 text-xs text-muted-foreground">{machines.length}</span></TabsTrigger>
          <TabsTrigger value="scenarios">{t("labPage.scenarios")}{(state.scenarioRuns || []).some((run) => run.state === "running") && <Loader2 className="ml-1 h-3 w-3 animate-spin" />}</TabsTrigger>
          <TabsTrigger value="network">{t("labPage.network")}</TabsTrigger>
          <TabsTrigger value="images">{t("labPage.imagesAndTemplates")}</TabsTrigger>
          <TabsTrigger value="settings">{t("labPage.settings")}{(state.trash || []).length > 0 && <span className="num ml-1 text-xs text-muted-foreground">{t("labPage.bin", { n: (state.trash || []).length })}</span>}{state.readiness && !readinessDone(state) && <span className="ml-1 h-1.5 w-1.5 rounded-full bg-warning" />}</TabsTrigger>
          <TabsTrigger value="guide">{t("labPage.guide")}</TabsTrigger>
        </TabsList>
        <TabsContent value="machines" className="mt-3">
          <LabWorkspace rows={rows} selectedId={selected} onSelect={select} storageKey="server-panel-vmlab-desktop"
            rowActions={(row) => { const machine = byId.get(row.id); if (!machine) return []; const { primary, more } = machineActions(machine); return [...primary, ...more]; }}
            batchActions={(ids) => {
              const chosen = ids.map((id) => byId.get(id)).filter((machine): machine is LabMachine => Boolean(machine));
              const busy = acting === "batch";
              return [
                { key: "start", label: t("labPage.start"), icon: <Play className="h-3.5 w-3.5" />, disabled: busy || !chosen.some((machine) => machine.status === "stopped"), run: () => void batch(chosen.filter((machine) => machine.status === "stopped").map((machine) => machine.id), t("labPage.start"), (machine) => lab(`vms/${machine.id}/start`, { method: "POST" })) },
                { key: "shutdown", label: t("labPage.shutDown"), icon: <Power className="h-3.5 w-3.5" />, disabled: busy || !chosen.some((machine) => machine.status === "running"), run: () => void batch(chosen.filter((machine) => machine.status === "running").map((machine) => machine.id), t("labPage.shutDown"), (machine) => lab(`vms/${machine.id}/shutdown`, { method: "POST" })) },
                { key: "snapshot", label: t("labPage.snapshot"), icon: <Camera className="h-3.5 w-3.5" />, disabled: busy, run: () => { const name = quickSnapshotName(); void batch(ids, t("labPage.snapshot"), (machine) => lab(`vms/${machine.id}/snapshots`, { method: "POST", body: JSON.stringify({ name }) })); } },
                { key: "group", label: t("labPage.group"), icon: <FolderInput className="h-3.5 w-3.5" />, disabled: busy, run: () => setGrouping(ids) },
                { key: "delete", label: t("labPage.delete"), icon: <Trash2 className="h-3.5 w-3.5" />, tone: "danger", disabled: busy, run: async () => {
                  if (!await confirm(t("labPage.deleteTheSelectedMachines", { n: chosen.length, names: chosen.map((machine) => machine.name).join(listSep()) }), { destructive: true, confirmLabel: t("labPage.delete2", { n: chosen.length }), requireText: String(chosen.length) })) return;
                  for (const machine of chosen) { consoles.close(`${machine.id}:ssh`); consoles.close(`${machine.id}:serial`); }
                  void batch(ids, t("labPage.delete"), (machine) => lab(`vms/${machine.id}`, { method: "DELETE" }));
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
              if (!await confirm(t("labPage.deleteTheDownloadedImage", { name: `${image.name} ${image.version}` }), { destructive: true })) return;
              void run(`image:${image.id}`, () => lab(`images/${image.id}`, { method: "DELETE" }));
            }} />
          {!anyImage && ready && <p className="mt-2 text-xs text-muted-foreground">{t("labPage.creatingAMachineDownloads")}</p>}
          <div className="mt-4"><TemplatesCard templates={state.templates || []} onChanged={() => void refresh()} onCreateFrom={(template) => { setFromTemplate(template); setCreating(true); }} /></div>
        </TabsContent>
        <TabsContent value="settings" className="mt-3 space-y-4">
          <Card>
            <CardHeader className="pb-3">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div>
                  <CardTitle className="flex items-center gap-2"><Monitor className="h-4 w-4" />{t("labPage.thisComputer")}</CardTitle>
                  <CardDescription>{t("labPage.machinesTakeTheirCpus")}</CardDescription>
                </div>
                <div className="flex flex-wrap gap-2">
                  <Button variant="outline" size="sm" disabled={acting === "diagnostics"} title={t("labPage.packsTheLabState")} onClick={() => void run("diagnostics", () => lab<{ path: string }>("diagnostics", { method: "POST" }).then((result) => toast(t("labPage.diagnosticsExported"), result.path)))}>{acting === "diagnostics" ? <Loader2 className="h-4 w-4 animate-spin" /> : <FileArchive className="h-4 w-4" />}{t("labPage.exportDiagnostics")}</Button>
                  <Button variant="outline" size="sm" onClick={() => void lab("engine/refresh", { method: "POST" }).then(refresh)}><RefreshCw className="h-4 w-4" />{t("labPage.checkAgain")}</Button>
                </div>
              </div>
            </CardHeader>
            <CardContent className="space-y-3">
              <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-4">
                <Fact icon={<Cpu className="h-4 w-4" />} label={t("labPage.processors")} value={t("labPage.logicalProcessors", { n: engine.cpus })} />
                <Fact icon={<MemoryStick className="h-4 w-4" />} label={t("labPage.memory")} value={`${gb(engine.freeMb)} ${t("labPage.free2")} / ${gb(engine.memoryMb)}`} detail={usedMemory ? t("labPage.machinesUse", { m: gb(usedMemory) }) : undefined} />
                <Fact icon={<HardDrive className="h-4 w-4" />} label={t("labPage.storedIn")} value={state.root} detail={t("labPage.free3", { free: gb(engine.diskFreeMb) })}
                  action={<Button variant="ghost" size="sm" className="h-6 px-2 text-xs" onClick={() => setMoving(true)}>{t("labPage.change")}</Button>} />
                <Fact icon={<Server className="h-4 w-4" />} label={t("labPage.engine")} value={engine.found ? `QEMU ${engine.version || ""}` : t("labPage.notInstalled")} detail={engine.found ? (engine.whpx ? t("labPage.hardwareAcceleratedWhpx") : t("labPage.softwareEmulationSlow")) : undefined} />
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
