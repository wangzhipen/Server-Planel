import { useCallback, useEffect, useState } from "react";
import { Camera, Monitor, Play, Power, RotateCw, Server, Square } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8VMLabDesktop, V8VMLabDesktopList, V8VMLabDesktopMachine } from "@/api/generated/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { DetailHeader, Facts, LabWorkspace, Section, type LabAction, type MachineStatus, type WorkspaceRow } from "@/components/vmlab/workspace";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";

// RemoteComputers lists the machines in the labs of this user's Windows
// clients, as the clients report them, and passes power actions to them;
// a client picks an action up within about ten seconds. It uses the same
// list and detail as the lab itself, grouped by computer.
export function RemoteComputers({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { tx } = useI18n();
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
    if (action === "poweroff" && !await confirm(tx("强制断电「{name}」？相当于直接拔掉电源，没保存的数据会丢失。", "Power off \"{name}\"? It is like pulling the plug; unsaved data is lost.", { name: machine.name }), { destructive: true, confirmLabel: tx("强制断电", "Power off") })) return;
    setActing(`${desktop.id}/${machine.id}`);
    try {
      await v8Api.call("POST", `/api/v8/vmlab/desktops/${encodeURIComponent(desktop.id)}/machines/${encodeURIComponent(machine.id)}/actions`, { action });
      toast(tx("已发送到 {pc}", "Sent to {pc}", { pc: desktop.name }), tx("客户端会在 10 秒内执行", "The client runs it within 10 seconds"));
      load();
    } catch (failure) {
      toast(tx("没有发送", "Not sent"), failure instanceof Error ? failure.message : String(failure));
    } finally {
      setActing("");
    }
  };
  if (desktops === null) return <p className="py-6 text-center text-xs text-muted-foreground">{tx("正在读取已连接的电脑…", "Loading connected computers…")}</p>;
  if (loadError && desktops.length === 0) return <p role="alert" className="rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs text-destructive">{tx("读取远程电脑失败：{err}", "Failed to load computers: {err}", { err: loadError })}</p>;
  const statusText: Record<string, string> = { running: tx("运行中", "Running"), stopped: tx("已关机", "Stopped"), paused: tx("已暂停", "Paused") };
  const actionText: Record<string, string> = { start: tx("开机", "start"), shutdown: tx("关机", "shut down"), reboot: tx("重启", "restart"), poweroff: tx("强制断电", "power off"), snapshot: tx("拍快照", "snapshot") };

  const entries = desktops.flatMap((desktop) => (desktop.machines || []).map((machine) => ({ key: `${desktop.id}/${machine.id}`, desktop, machine })));
  const byKey = new Map(entries.map((entry) => [entry.key, entry]));
  const pendingOf = (desktop: V8VMLabDesktop, machine: V8VMLabDesktopMachine) => (desktop.actions || []).some((action) => action.machineId === machine.id && (action.state === "queued" || action.state === "sent"));
  const statusOf = (desktop: V8VMLabDesktop, machine: V8VMLabDesktopMachine): MachineStatus => !desktop.online ? "offline" : machine.busy || pendingOf(desktop, machine) ? "busy" : machine.status === "running" ? "running" : machine.status === "paused" ? "paused" : "stopped";
  const rows: WorkspaceRow[] = entries.map(({ key, desktop, machine }) => ({
    id: key, name: machine.name, status: statusOf(desktop, machine),
    statusText: desktop.online ? statusText[machine.status] || machine.status : tx("电脑离线", "Computer offline"),
    group: `${desktop.name || desktop.id.slice(0, 8)}${machine.group ? ` / ${machine.group}` : ""}`,
    subtitle: `${machine.image} · ${machine.cpus}C/${machine.memoryMb} MB`, address: machine.labIp,
    cpu: machine.status === "running" && desktop.online ? machine.cpu : undefined,
    memory: machine.status === "running" && desktop.online && machine.memTotalMb ? (machine.memUsedMb / machine.memTotalMb) * 100 : undefined,
    busy: acting === key || pendingOf(desktop, machine),
    attention: (desktop.actions || []).some((action) => action.machineId === machine.id && action.state === "failed") ? tx("有没有完成的操作", "An action did not finish") : undefined,
  }));
  const actionsOf = (desktop: V8VMLabDesktop, machine: V8VMLabDesktopMachine) => {
    const busy = !desktop.online || machine.busy || pendingOf(desktop, machine) || acting === `${desktop.id}/${machine.id}`;
    const running = machine.status === "running";
    const primary: LabAction[] = [];
    if (machine.status === "stopped") primary.push({ key: "start", label: tx("开机", "Start"), icon: <Play className="h-4 w-4" />, tone: "primary", disabled: busy, run: () => void act(desktop, machine, "start") });
    if (machine.status !== "paused") primary.push({ key: "snapshot", label: tx("快照", "Snapshot"), icon: <Camera className="h-4 w-4" />, disabled: busy, hint: tx("在那台电脑上拍一个快照，名称以 panel- 开头", "Takes a snapshot on that computer, named panel-…"), run: () => void act(desktop, machine, "snapshot") });
    if (running) primary.push({ key: "shutdown", label: tx("关机", "Shut down"), icon: <Power className="h-4 w-4" />, disabled: busy, run: () => void act(desktop, machine, "shutdown") });
    const more: LabAction[] = [];
    if (running) more.push({ key: "reboot", label: tx("重启", "Restart"), icon: <RotateCw className="h-4 w-4" />, disabled: busy, run: () => void act(desktop, machine, "reboot") });
    if (machine.agent) more.push({ key: "hosts", label: tx("在主机列表查看", "Open in Hosts"), icon: <Server className="h-4 w-4" />, run: () => onNavigate("/hosts") });
    if (machine.status !== "stopped") more.push({ key: "poweroff", label: tx("强制断电", "Power off"), icon: <Square className="h-4 w-4" />, tone: "danger", disabled: busy, run: () => void act(desktop, machine, "poweroff") });
    return { primary, more };
  };

  return (
    <section className="space-y-3">
      {confirmDialog}
      <div>
        <h2 className="flex items-center gap-2 font-semibold"><Monitor className="h-4 w-4" />{tx("我的电脑上的虚拟机", "Machines on my computers")}</h2>
        <p className="text-sm text-muted-foreground">{tx("Windows 客户端运行时会把它的虚拟机报告给面板，可以在这里开关机和拍快照；客户端关闭后显示为离线。", "While the Windows client runs it reports its machines here, where they can be started, stopped and snapshotted; with the client closed the computer shows as offline.")}</p>
      </div>
      <LabWorkspace rows={rows} selectedId={selected} onSelect={setSelected} storageKey="server-panel-vmlab-remote"
        rowActions={(row) => { const entry = byKey.get(row.id); if (!entry) return []; const { primary, more } = actionsOf(entry.desktop, entry.machine); return [...primary, ...more]; }}
        batchActions={(ids) => {
          const chosen = ids.map((id) => byKey.get(id)).filter((entry): entry is NonNullable<typeof entry> => Boolean(entry) && entry!.desktop.online);
          const each = async (list: typeof chosen, action: string) => { for (const entry of list) await act(entry.desktop, entry.machine, action); };
          return [
            { key: "start", label: tx("开机", "Start"), icon: <Play className="h-3.5 w-3.5" />, disabled: !chosen.some((entry) => entry.machine.status === "stopped"), run: () => void each(chosen.filter((entry) => entry.machine.status === "stopped"), "start") },
            { key: "shutdown", label: tx("关机", "Shut down"), icon: <Power className="h-3.5 w-3.5" />, disabled: !chosen.some((entry) => entry.machine.status === "running"), run: () => void each(chosen.filter((entry) => entry.machine.status === "running"), "shutdown") },
            { key: "snapshot", label: tx("快照", "Snapshot"), icon: <Camera className="h-3.5 w-3.5" />, disabled: chosen.length === 0, run: () => void each(chosen.filter((entry) => entry.machine.status !== "paused"), "snapshot") },
          ];
        }}
        empty={<p className="rounded-xl border border-dashed p-6 text-center text-sm text-muted-foreground">{tx("还没有电脑报告过虚拟机。在 Windows 客户端的虚拟机实验室里新建虚拟机后会出现在这里。", "No computer has reported machines yet. Machines created in the Windows client's lab show up here.")}</p>}
        renderDetail={(key) => {
          const { desktop, machine } = byKey.get(key)!;
          const actions = actionsOf(desktop, machine);
          const history = (desktop.actions || []).filter((action) => action.machineId === machine.id).slice(-10).reverse();
          return (
            <div className="space-y-3">
              <DetailHeader name={machine.name} status={statusOf(desktop, machine)} statusText={desktop.online ? statusText[machine.status] || machine.status : tx("电脑离线", "Computer offline")}
                subtitle={<>{desktop.name} · {machine.image}{machine.labIp ? ` · ${machine.labIp}` : ""}</>} primary={actions.primary} more={actions.more} />
              <Section title={tx("配置", "Configuration")}>
                <Facts items={[
                  { label: tx("所在电脑", "Computer"), value: `${desktop.name}（${desktop.online ? tx("在线", "online") : tx("离线", "offline")}）` },
                  { label: tx("客户端", "Client"), value: `${desktop.client} · ${tx("最后报告", "last report")} ${new Date(desktop.seenAt).toLocaleString()}` },
                  { label: tx("系统", "System"), value: machine.image },
                  { label: tx("CPU / 内存", "CPUs / memory"), value: `${machine.cpus} ${tx("核", "vCPU")} · ${machine.memoryMb} MB` },
                  { label: tx("硬盘", "Disk"), value: `${machine.diskGb} GB` },
                  { label: tx("实验室内网", "Lab network"), value: machine.labIp || tx("未加入", "Not joined") },
                  ...(machine.status === "running" && machine.memTotalMb ? [{ label: tx("使用", "Use"), value: `CPU ${Math.round(machine.cpu)}% · ${tx("内存", "memory")} ${Math.round((machine.memUsedMb / machine.memTotalMb) * 100)}%` }] : []),
                  ...(machine.group ? [{ label: tx("分组", "Group"), value: machine.group }] : []),
                ]} />
              </Section>
              <Section title={tx("从面板发出的操作", "Actions sent from the panel")}>
                {history.length === 0 ? <p className="text-sm text-muted-foreground">{tx("还没有。", "None yet.")}</p> : (
                  <ol className="space-y-1.5">{history.map((action) => (
                    <li key={action.id} className="flex items-start gap-2 text-sm">
                      <span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", action.state === "failed" ? "bg-destructive" : action.state === "done" ? "bg-success" : "bg-primary")} />
                      <span className="min-w-0 flex-1"><span className="font-medium">{actionText[action.action] || action.action}</span>
                        <span className="text-muted-foreground"> · {({ queued: tx("排队中", "queued"), sent: tx("已送达", "delivered"), done: tx("已完成", "done"), failed: tx("没有完成", "did not finish") } as Record<string, string>)[action.state] || action.state}</span>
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
