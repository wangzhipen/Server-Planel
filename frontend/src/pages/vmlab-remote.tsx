import { useCallback, useEffect, useState } from "react";
import { Camera, Loader2, Monitor, Play, Power, RotateCw, Square } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8VMLabDesktop, V8VMLabDesktopList, V8VMLabDesktopMachine } from "@/api/generated/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";

// RemoteComputers lists the machines in the labs of this user's Windows
// clients, as the clients report them, and passes power actions to them;
// a client picks an action up within about ten seconds.
export function RemoteComputers({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [desktops, setDesktops] = useState<V8VMLabDesktop[] | null>(null);
  const [acting, setActing] = useState("");
  const load = useCallback(() => {
    void v8Api.call<V8VMLabDesktopList>("GET", "/api/v8/vmlab/desktops").then((answer) => setDesktops(answer.desktops || []), () => setDesktops((current) => current || []));
  }, []);
  useEffect(() => {
    load();
    const timer = window.setInterval(load, 5000);
    return () => window.clearInterval(timer);
  }, [load]);
  const act = async (desktop: V8VMLabDesktop, machine: V8VMLabDesktopMachine, action: string) => {
    if (action === "poweroff" && !await confirm(tx("强制断电「{name}」？相当于直接拔掉电源，没保存的数据会丢失。", "Power off \"{name}\"? It is like pulling the plug; unsaved data is lost.", { name: machine.name }), { destructive: true, confirmLabel: tx("强制断电", "Power off") })) return;
    setActing(`${machine.id}:${action}`);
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
  if (desktops === null) return null;
  const statusText: Record<string, string> = { running: tx("运行中", "Running"), stopped: tx("已关机", "Stopped"), paused: tx("已暂停", "Paused") };
  const actionText: Record<string, string> = { start: tx("开机", "start"), shutdown: tx("关机", "shut down"), reboot: tx("重启", "restart"), poweroff: tx("强制断电", "power off"), snapshot: tx("拍快照", "snapshot") };
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2"><Monitor className="h-4 w-4" />{tx("我的电脑上的虚拟机", "Machines on my computers")}</CardTitle>
        <CardDescription>{tx("Windows 客户端运行时会把它的虚拟机报告给面板，可以在这里开关机；客户端关闭后显示为离线。", "While the Windows client runs it reports its machines here, and they can be started and stopped from here; with the client closed the computer shows as offline.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {desktops.length === 0 && <p className="rounded-lg border border-dashed p-4 text-center text-sm text-muted-foreground">{tx("还没有电脑报告过虚拟机。在 Windows 客户端的虚拟机实验室里新建虚拟机后会出现在这里。", "No computer has reported machines yet. Machines created in the Windows client's lab show up here.")}</p>}
        {desktops.map((desktop) => {
          const recent = (desktop.actions || []).filter((action) => action.state === "failed").slice(-2);
          return (
            <div key={desktop.id} className="rounded-xl border p-3">
              <div className="flex items-center gap-2">
                <span className="status-dot" data-status={desktop.online ? "online" : "offline"} />
                <p className="font-semibold">{desktop.name || desktop.id.slice(0, 8)}</p>
                <Badge variant={desktop.online ? "success" : "secondary"}>{desktop.online ? tx("在线", "Online") : tx("离线", "Offline")}</Badge>
                <span className="ml-auto text-xs text-muted-foreground">{tx("客户端", "Client")} {desktop.client} · {tx("最后报告", "Last report")} {new Date(desktop.seenAt).toLocaleString()}</span>
              </div>
              {recent.map((action) => (
                <p key={action.id} className="mt-1 text-xs text-destructive">{tx("{action} 没有完成：{error}", "{action} did not finish: {error}", { action: actionText[action.action] || action.action, error: action.error })}</p>
              ))}
              <div className="mt-2 divide-y">
                {(desktop.machines || []).map((machine) => {
                  const pending = (desktop.actions || []).some((action) => action.machineId === machine.id && (action.state === "queued" || action.state === "sent"));
                  const busy = !desktop.online || machine.busy || pending || acting.startsWith(machine.id + ":");
                  const running = machine.status === "running";
                  return (
                    <div key={machine.id} className="flex flex-wrap items-center gap-2 py-2 text-sm">
                      <span className="status-dot" data-status={running ? "online" : machine.status === "paused" ? "unknown" : "offline"} />
                      <span className="min-w-0 font-medium">{machine.name}</span>
                      <span className="text-xs text-muted-foreground">{statusText[machine.status] || machine.status}{(pending || machine.busy) && desktop.online ? <Loader2 className="ml-1 inline h-3 w-3 animate-spin" /> : null}</span>
                      <span className="num text-xs text-muted-foreground">{machine.image} · {machine.cpus} {tx("核", "vCPU")} · {machine.memoryMb} MB{machine.labIp ? ` · ${tx("内网", "lab")} ${machine.labIp}` : ""}{running && machine.memTotalMb ? ` · CPU ${Math.round(machine.cpu)}% · ${tx("内存", "mem")} ${Math.round((machine.memUsedMb / machine.memTotalMb) * 100)}%` : ""}</span>
                      <span className="ml-auto flex gap-1">
                        {machine.status === "stopped" && <Button size="sm" variant="outline" disabled={busy} onClick={() => void act(desktop, machine, "start")}><Play className="h-3.5 w-3.5" />{tx("开机", "Start")}</Button>}
                        {running && <Button size="sm" variant="outline" disabled={busy} onClick={() => void act(desktop, machine, "shutdown")}><Power className="h-3.5 w-3.5" />{tx("关机", "Shut down")}</Button>}
                        {running && <Button size="sm" variant="outline" disabled={busy} onClick={() => void act(desktop, machine, "reboot")}><RotateCw className="h-3.5 w-3.5" />{tx("重启", "Restart")}</Button>}
                        {machine.status !== "paused" && <Button size="sm" variant="ghost" disabled={busy} title={tx("在这台电脑上给虚拟机拍一个快照，名称以 panel- 开头", "Takes a snapshot on that computer, named panel-…")} onClick={() => void act(desktop, machine, "snapshot")}><Camera className="h-3.5 w-3.5" />{tx("快照", "Snapshot")}</Button>}
                        {machine.status !== "stopped" && <Button size="sm" variant="ghost" disabled={busy} onClick={() => void act(desktop, machine, "poweroff")}><Square className="h-3.5 w-3.5" />{tx("强制断电", "Power off")}</Button>}
                        {machine.agent && <Button size="sm" variant="ghost" onClick={() => onNavigate("/hosts")}>{tx("主机列表", "Hosts")}</Button>}
                      </span>
                    </div>
                  );
                })}
                {(desktop.machines || []).length === 0 && <p className="py-2 text-xs text-muted-foreground">{tx("这台电脑上没有虚拟机", "No machines on this computer")}</p>}
              </div>
            </div>
          );
        })}
      </CardContent>
    </Card>
  );
}
