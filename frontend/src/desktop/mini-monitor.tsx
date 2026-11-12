import { useEffect, useMemo, useState } from "react";
import { Bell, ListFilter, Lock, Pin, PinOff, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { cn } from "@/lib/utils";
import { useNativeEvent, useNativeState } from "@/desktop/native";
import { dragHandlers } from "@/desktop/window-controls";
import { Checkbox } from "@/components/ui/checkbox";
import { PlainButton } from "@/components/ui/plain-button";

// The mini monitor's page: the chosen hosts' load and the alerts firing, in a
// window small enough to keep beside other work. A click goes back to the
// panel's full window.

type MiniHost = { id: string; name: string; status: string; cpu?: number; memory?: number; disk?: number };

const refreshEvery = 20_000;

function percent(value: unknown) {
  const number = Number((value as { value?: unknown } | undefined)?.value);
  return value !== undefined && value !== null && Number.isFinite(number) ? number : undefined;
}

function Meter({ label, value }: { label: string; value?: number }) {
  return (
    <div className="min-w-0 flex-1">
      <div className="flex justify-between text-micro text-muted-foreground"><span>{label}</span><span className="num">{value === undefined ? "—" : `${Math.round(value)}%`}</span></div>
      <div className="mt-0.5 h-1 overflow-hidden rounded-full bg-muted" aria-hidden="true">
        <div className={cn("h-full rounded-full", value === undefined ? "" : value >= 90 ? "bg-destructive" : value >= 75 ? "bg-amber-500" : "bg-primary")} style={{ width: `${Math.min(100, value ?? 0)}%` }} />
      </div>
    </div>
  );
}

export function MiniMonitor() {
  const { tx } = useI18n();
  const native = useNativeState();
  const [tick, setTick] = useState(0);
  const [choosing, setChoosing] = useState(false);
  useEffect(() => {
    const timer = window.setInterval(() => setTick((value) => value + 1), refreshEvery);
    return () => window.clearInterval(timer);
  }, []);
  useNativeEvent("resume", () => setTick((value) => value + 1));
  useNativeEvent("requestClose", () => desktopPost({ t: "closeOK" }));
  useEffect(() => { desktopPost({ t: "title", title: tx("迷你监控", "Mini monitor") }); }, [tx]);

  const overview = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, refresh: tick, retry: 0 });
  const alerts = useV8Query(
    (signal) => v8Api.listMonitoringAlerts({ signal, query: "?state=firing" }).then((response) => ((response as unknown as { alerts?: Array<{ ID?: string; HostID?: string; HostName?: string; Severity?: string }> }).alerts || [])),
    [],
    { passSignal: true, refresh: tick, retry: 0 },
  );

  const all = useMemo<MiniHost[]>(() => {
    const items = ((overview.data?.overview as { hosts?: { items?: Array<Record<string, unknown>> } } | undefined)?.hosts?.items) || [];
    return items.filter((item) => item.hostId).map((item) => {
      const metrics = (item.metrics || {}) as Record<string, unknown>;
      return { id: String(item.hostId), name: String(item.name || item.hostId), status: item.status === "stale" ? "offline" : String(item.status || ""), cpu: percent(metrics.cpu), memory: percent(metrics.memory), disk: percent(metrics.disk) };
    });
  }, [overview.data]);
  const chosen = native.settings.miniHosts;
  const shown = chosen && chosen.length ? all.filter((host) => chosen.includes(host.id)) : all;
  const firing = alerts.data || [];
  const alertsOf = (host: MiniHost) => firing.filter((item) => item.HostID === host.id || (!item.HostID && item.HostName === host.name)).length;
  const toggleHost = (id: string) => {
    // Nothing ticked shows everything; the first tick narrows it to that host.
    const current = chosen || [];
    const next = current.includes(id) ? current.filter((item) => item !== id) : [...current, id];
    desktopPost({ t: "set", key: "miniHosts", value: next.length === all.length ? [] : next });
  };
  const open = (path: string) => desktopPost({ t: "adopt", path });

  return (
    <div className="flex h-screen flex-col overflow-hidden bg-background text-foreground">
      <header className="flex h-8 shrink-0 select-none items-center gap-1 border-b pl-2.5 pr-1" {...dragHandlers()}>
        <span className="pointer-events-none flex-1 truncate text-xs font-medium">{tx("迷你监控", "Mini monitor")}</span>
        <PlainButton type="button" className={cn("rounded p-1 hover:bg-muted", choosing && "bg-muted")} title={tx("选择主机", "Choose hosts")} aria-label={tx("选择主机", "Choose hosts")} aria-pressed={choosing} onClick={() => setChoosing((value) => !value)}><ListFilter className="h-3.5 w-3.5" /></PlainButton>
        <PlainButton type="button" className="rounded p-1 hover:bg-muted" title={native.pinned ? tx("取消置顶", "Stop keeping on top") : tx("保持在其他窗口之上", "Keep on top")} aria-label={tx("窗口置顶", "Keep on top")} aria-pressed={native.pinned} onClick={() => desktopPost({ t: "pin", on: !native.pinned })}>{native.pinned ? <PinOff className="h-3.5 w-3.5" /> : <Pin className="h-3.5 w-3.5" />}</PlainButton>
        <PlainButton type="button" className="rounded p-1 hover:bg-destructive hover:text-destructive-foreground" title={tx("关闭", "Close")} aria-label={tx("关闭", "Close")} onClick={() => desktopPost({ t: "close" })}><X className="h-3.5 w-3.5" /></PlainButton>
      </header>
      {native.locked ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-2 text-xs text-muted-foreground"><Lock className="h-5 w-5" />{tx("客户端已锁定", "The client is locked")}</div>
      ) : (
        <>
          <PlainButton type="button" className={cn("flex shrink-0 items-center gap-1.5 border-b px-2.5 py-1.5 text-left text-xs hover:bg-muted", firing.length > 0 && "text-destructive")} onClick={() => open("/alerts")}>
            <Bell className="h-3 w-3" />{firing.length ? tx("{n} 条告警正在触发", "{n} alerts firing", { n: firing.length }) : tx("没有告警", "No alerts firing")}
            <span className="ml-auto text-muted-foreground">{tx("主机 {online}/{total} 在线", "{online}/{total} online", { online: all.filter((host) => host.status !== "offline").length, total: all.length })}</span>
          </PlainButton>
          <div className="min-h-0 flex-1 overflow-y-auto">
            {choosing ? (
              <div className="p-1.5">
                <p className="px-1 pb-1 text-micro text-muted-foreground">{tx("勾选要显示的主机（全不选即显示全部）", "Tick the hosts to show (none ticked shows all)")}</p>
                {all.map((host) => (
                  <label key={host.id} className="flex cursor-pointer items-center gap-2 rounded px-1.5 py-1 text-xs hover:bg-muted">
                    <Checkbox checked={Boolean(chosen?.includes(host.id))} onChange={() => toggleHost(host.id)} />
                    <span className="truncate">{host.name}</span>
                  </label>
                ))}
              </div>
            ) : overview.error && !all.length ? (
              <p className="p-3 text-xs text-muted-foreground">{tx("读不到监控数据，稍后会再试。", "Couldn't read monitoring data; trying again shortly.")}</p>
            ) : !overview.data ? (
              <p className="p-3 text-xs text-muted-foreground">{tx("加载中…", "Loading…")}</p>
            ) : !shown.length ? (
              <p className="p-3 text-xs text-muted-foreground">{tx("没有主机", "No hosts")}</p>
            ) : shown.map((host) => {
              const count = alertsOf(host);
              const offline = host.status === "offline";
              return (
                <PlainButton key={host.id} type="button" className="block w-full border-b px-2.5 py-2 text-left hover:bg-muted" title={tx("在主窗口打开", "Open in the main window")} onClick={() => open(`/hosts/${encodeURIComponent(host.id)}`)}>
                  <div className="flex items-center gap-1.5 text-xs">
                    <span className="status-dot" data-status={offline ? "offline" : "online"} />
                    <span className="min-w-0 flex-1 truncate font-medium">{host.name}</span>
                    {count > 0 && <span className="rounded bg-destructive/10 px-1 text-micro text-destructive">{tx("{n} 告警", "{n} alerts", { n: count })}</span>}
                    {offline && <span className="text-micro text-muted-foreground">{tx("离线", "offline")}</span>}
                  </div>
                  {!offline && <div className="mt-1.5 flex gap-2"><Meter label="CPU" value={host.cpu} /><Meter label={tx("内存", "Mem")} value={host.memory} /><Meter label={tx("磁盘", "Disk")} value={host.disk} /></div>}
                </PlainButton>
              );
            })}
          </div>
        </>
      )}
    </div>
  );
}
