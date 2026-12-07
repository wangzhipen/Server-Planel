import { useCallback, useEffect, useState } from "react";
import { Camera, Monitor, Play, Power, RotateCw, Server, Square } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8VMLabDesktop, V8VMLabDesktopList, V8VMLabDesktopMachine } from "@/api/generated/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { DetailHeader, Facts, LabWorkspace, Section, type LabAction, type MachineStatus, type WorkspaceRow } from "@/components/vmlab/workspace";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import "@/i18n/pages/vmlab-remote";

// RemoteComputers lists the machines in the labs of this user's Windows
// clients, as the clients report them, and passes power actions to them;
// a client picks an action up within about ten seconds. It uses the same
// list and detail as the lab itself, grouped by computer.
export function RemoteComputers({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [desktops, setDesktops] = useState<V8VMLabDesktop[] | null>(null);
  const [loadError, setLoadError] = useState("");
  const [acting, setActing] = useState("");
  const [selected, setSelected] = useState("");
  const load = useCallback(() => {
    void v8Api.call<V8VMLabDesktopList>("GET", "/api/v8/vmlab/desktops").then(
      (answer) => { setDesktops(answer.desktops || []); setLoadError(""); },
      (err) => { setLoadError(err instanceof Error ? err.message : String(err)); setDesktops((current) => current || []); },
    );
  }, []);
  useEffect(() => {
    load();
    const timer = window.setInterval(() => { if (!document.hidden) load(); }, 5000);
    return () => window.clearInterval(timer);
  }, [load]);
  const act = async (desktop: V8VMLabDesktop, machine: V8VMLabDesktopMachine, action: string) => {
    if (action === "poweroff" && !await confirm(t("vmlabRemote.powerOffItIs", { name: machine.name }), { destructive: true, confirmLabel: t("vmlabRemote.powerOff") })) return;
    setActing(`${desktop.id}/${machine.id}`);
    try {
      await v8Api.call("POST", `/api/v8/vmlab/desktops/${encodeURIComponent(desktop.id)}/machines/${encodeURIComponent(machine.id)}/actions`, { action });
      toast(t("vmlabRemote.sentTo", { pc: desktop.name }), t("vmlabRemote.theClientRunsIt"));
      load();
    } catch (failure) {
      toast(t("vmlabRemote.notSent"), failure instanceof Error ? failure.message : String(failure));
    } finally {
      setActing("");
    }
  };
  if (desktops === null) return <p className="py-6 text-center text-xs text-muted-foreground">{t("vmlabRemote.loadingConnectedComputers")}</p>;
  if (loadError && desktops.length === 0) return <p role="alert" className="rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs text-destructive">{t("vmlabRemote.failedToLoadComputers", { err: loadError })}</p>;
  const statusText: Record<string, string> = { running: t("vmlabRemote.running"), stopped: t("vmlabRemote.stopped"), paused: t("vmlabRemote.paused") };
  const actionText: Record<string, string> = { start: t("vmlabRemote.start"), shutdown: t("vmlabRemote.shutDown"), reboot: t("vmlabRemote.restart"), poweroff: t("vmlabRemote.powerOff2"), snapshot: t("vmlabRemote.snapshot") };

  const entries = desktops.flatMap((desktop) => (desktop.machines || []).map((machine) => ({ key: `${desktop.id}/${machine.id}`, desktop, machine })));
  const byKey = new Map(entries.map((entry) => [entry.key, entry]));
  const pendingOf = (desktop: V8VMLabDesktop, machine: V8VMLabDesktopMachine) => (desktop.actions || []).some((action) => action.machineId === machine.id && (action.state === "queued" || action.state === "sent"));
  const statusOf = (desktop: V8VMLabDesktop, machine: V8VMLabDesktopMachine): MachineStatus => !desktop.online ? "offline" : machine.busy || pendingOf(desktop, machine) ? "busy" : machine.status === "running" ? "running" : machine.status === "paused" ? "paused" : "stopped";
  const rows: WorkspaceRow[] = entries.map(({ key, desktop, machine }) => ({
    id: key, name: machine.name, status: statusOf(desktop, machine),
    statusText: desktop.online ? statusText[machine.status] || machine.status : t("vmlabRemote.computerOffline"),
    group: `${desktop.name || desktop.id.slice(0, 8)}${machine.group ? ` / ${machine.group}` : ""}`,
    subtitle: `${machine.image} · ${machine.cpus}C/${machine.memoryMb} MB`, address: machine.labIp,
    cpu: machine.status === "running" && desktop.online ? machine.cpu : undefined,
    memory: machine.status === "running" && desktop.online && machine.memTotalMb ? (machine.memUsedMb / machine.memTotalMb) * 100 : undefined,
    busy: acting === key || pendingOf(desktop, machine),
    attention: (desktop.actions || []).some((action) => action.machineId === machine.id && action.state === "failed") ? t("vmlabRemote.anActionDidNot") : undefined,
  }));
  const actionsOf = (desktop: V8VMLabDesktop, machine: V8VMLabDesktopMachine) => {
    const busy = !desktop.online || machine.busy || pendingOf(desktop, machine) || acting === `${desktop.id}/${machine.id}`;
    const running = machine.status === "running";
    const primary: LabAction[] = [];
    if (machine.status === "stopped") primary.push({ key: "start", label: t("vmlabRemote.start2"), icon: <Play className="h-4 w-4" />, tone: "primary", disabled: busy, run: () => void act(desktop, machine, "start") });
    if (machine.status !== "paused") primary.push({ key: "snapshot", label: t("vmlabRemote.snapshot2"), icon: <Camera className="h-4 w-4" />, disabled: busy, hint: t("vmlabRemote.takesASnapshotOn"), run: () => void act(desktop, machine, "snapshot") });
    if (running) primary.push({ key: "shutdown", label: t("vmlabRemote.shutDown2"), icon: <Power className="h-4 w-4" />, disabled: busy, run: () => void act(desktop, machine, "shutdown") });
    const more: LabAction[] = [];
    if (running) more.push({ key: "reboot", label: t("vmlabRemote.restart2"), icon: <RotateCw className="h-4 w-4" />, disabled: busy, run: () => void act(desktop, machine, "reboot") });
    if (machine.agent) more.push({ key: "hosts", label: t("vmlabRemote.openInHosts"), icon: <Server className="h-4 w-4" />, run: () => onNavigate("/hosts") });
    if (machine.status !== "stopped") more.push({ key: "poweroff", label: t("vmlabRemote.powerOff"), icon: <Square className="h-4 w-4" />, tone: "danger", disabled: busy, run: () => void act(desktop, machine, "poweroff") });
    return { primary, more };
  };

  return (
    <section className="space-y-3">
      {confirmDialog}
      <div>
        <h2 className="flex items-center gap-2 font-semibold"><Monitor className="h-4 w-4" />{t("vmlabRemote.machinesOnMyComputers")}</h2>
        <p className="text-sm text-muted-foreground">{t("vmlabRemote.whileTheWindowsClient")}</p>
      </div>
      <LabWorkspace rows={rows} selectedId={selected} onSelect={setSelected} storageKey="server-panel-vmlab-remote"
        rowActions={(row) => { const entry = byKey.get(row.id); if (!entry) return []; const { primary, more } = actionsOf(entry.desktop, entry.machine); return [...primary, ...more]; }}
        batchActions={(ids) => {
          const chosen = ids.map((id) => byKey.get(id)).filter((entry): entry is NonNullable<typeof entry> => Boolean(entry) && entry!.desktop.online);
          const each = async (list: typeof chosen, action: string) => { for (const entry of list) await act(entry.desktop, entry.machine, action); };
          return [
            { key: "start", label: t("vmlabRemote.start2"), icon: <Play className="h-3.5 w-3.5" />, disabled: !chosen.some((entry) => entry.machine.status === "stopped"), run: () => void each(chosen.filter((entry) => entry.machine.status === "stopped"), "start") },
            { key: "shutdown", label: t("vmlabRemote.shutDown2"), icon: <Power className="h-3.5 w-3.5" />, disabled: !chosen.some((entry) => entry.machine.status === "running"), run: () => void each(chosen.filter((entry) => entry.machine.status === "running"), "shutdown") },
            { key: "snapshot", label: t("vmlabRemote.snapshot2"), icon: <Camera className="h-3.5 w-3.5" />, disabled: chosen.length === 0, run: () => void each(chosen.filter((entry) => entry.machine.status !== "paused"), "snapshot") },
          ];
        }}
        empty={<p className="rounded-xl border border-dashed p-6 text-center text-sm text-muted-foreground">{t("vmlabRemote.noComputerHasReported")}</p>}
        renderDetail={(key) => {
          const { desktop, machine } = byKey.get(key)!;
          const actions = actionsOf(desktop, machine);
          const history = (desktop.actions || []).filter((action) => action.machineId === machine.id).slice(-10).reverse();
          return (
            <div className="space-y-3">
              <DetailHeader name={machine.name} status={statusOf(desktop, machine)} statusText={desktop.online ? statusText[machine.status] || machine.status : t("vmlabRemote.computerOffline")}
                subtitle={<>{desktop.name} · {machine.image}{machine.labIp ? ` · ${machine.labIp}` : ""}</>} primary={actions.primary} more={actions.more} />
              <Section title={t("vmlabRemote.configuration")}>
                <Facts items={[
                  { label: t("vmlabRemote.computer"), value: `${desktop.name}（${desktop.online ? t("vmlabRemote.online") : t("vmlabRemote.offline")}）` },
                  { label: t("vmlabRemote.client"), value: `${desktop.client} · ${t("vmlabRemote.lastReport")} ${new Date(desktop.seenAt).toLocaleString()}` },
                  { label: t("vmlabRemote.system"), value: machine.image },
                  { label: t("vmlabRemote.cpusMemory"), value: `${machine.cpus} ${t("vmlabRemote.vcpu")} · ${machine.memoryMb} MB` },
                  { label: t("vmlabRemote.disk"), value: `${machine.diskGb} GB` },
                  { label: t("vmlabRemote.labNetwork"), value: machine.labIp || t("vmlabRemote.notJoined") },
                  ...(machine.status === "running" && machine.memTotalMb ? [{ label: t("vmlabRemote.use"), value: `CPU ${Math.round(machine.cpu)}% · ${t("vmlabRemote.memory")} ${Math.round((machine.memUsedMb / machine.memTotalMb) * 100)}%` }] : []),
                  ...(machine.group ? [{ label: t("vmlabRemote.group"), value: machine.group }] : []),
                ]} />
              </Section>
              <Section title={t("vmlabRemote.actionsSentFromThe")}>
                {history.length === 0 ? <p className="text-sm text-muted-foreground">{t("vmlabRemote.noneYet")}</p> : (
                  <ol className="space-y-1.5">{history.map((action) => (
                    <li key={action.id} className="flex items-start gap-2 text-sm">
                      <span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", action.state === "failed" ? "bg-destructive" : action.state === "done" ? "bg-success" : "bg-primary")} />
                      <span className="min-w-0 flex-1"><span className="font-medium">{actionText[action.action] || action.action}</span>
                        <span className="text-muted-foreground"> · {({ queued: t("vmlabRemote.queued"), sent: t("vmlabRemote.delivered"), done: t("vmlabRemote.done"), failed: t("vmlabRemote.didNotFinish") } as Record<string, string>)[action.state] || action.state}</span>
                        {action.error && <span className="block text-xs text-destructive">{action.error}</span>}</span>
                      <span className="num shrink-0 text-xs text-muted-foreground">{new Date(action.at).toLocaleString()}</span>
                    </li>
                  ))}</ol>
                )}
              </Section>
            </div>
          );
        }} />
    </section>
  );
}
