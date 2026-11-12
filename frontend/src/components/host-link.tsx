import { useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { FolderOpen, Gauge, Server, SquareTerminal } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { openAppPath } from "@/lib/app-navigate";
import { openContextMenu } from "@/lib/context-menu";
import { hostMenuItems, startHostDrag } from "@/lib/entity-menus";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";

/* A host named anywhere in the panel: a link to its page, and on hover a
   small card with its state, address and load, plus terminal, files and
   monitoring one click away. */

type Metric = { available?: boolean; value?: number };
export type HostGlance = { hostId: string; name: string; address: string; status: string; lastSampleAt?: string; metrics?: Record<string, Metric> };

/** The host's entry in the monitoring overview, if it has one. */
export function findGlance(overview: unknown, hostId: string): HostGlance | undefined {
  const data = overview && typeof overview === "object" ? (overview as { overview?: { hosts?: { items?: HostGlance[] } } }).overview : undefined;
  return data?.hosts?.items?.find((item) => item.hostId === hostId);
}

export function percent(metric?: Metric) {
  if (!metric?.available || typeof metric.value !== "number" || !Number.isFinite(metric.value)) return undefined;
  return Math.max(0, Math.min(100, metric.value));
}

const OPEN_DELAY = 350;
const CLOSE_DELAY = 150;

export function HostLink({ hostId, name, className, children }: { hostId: string; name?: string; className?: string; children?: ReactNode }) {
  const [open, setOpen] = useState(false);
  const [anchor, setAnchor] = useState<DOMRect | null>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  if (!hostId) return <span className={className}>{children ?? name}</span>;
  const show = () => {
    window.clearTimeout(timer.current);
    // A modal dialog blocks the page around it, so there the name is just a link.
    if (trigger.current?.closest("[role=dialog]")) return;
    timer.current = window.setTimeout(() => { setAnchor(trigger.current?.getBoundingClientRect() ?? null); setOpen(true); }, OPEN_DELAY);
  };
  const hide = () => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setOpen(false), CLOSE_DELAY);
  };
  return (
    <>
      <PlainButton
        ref={trigger}
        type="button"
        className={cn("inline max-w-full truncate rounded-sm text-left underline-offset-2 hover:text-primary hover:underline focus-visible:underline", className)}
        onClick={(event) => { event.stopPropagation(); setOpen(false); openAppPath(`/hosts/${encodeURIComponent(hostId)}/overview`); }}
        onMouseEnter={show}
        onMouseLeave={hide}
        draggable
        onDragStart={(event) => { window.clearTimeout(timer.current); setOpen(false); startHostDrag(event, hostId, name); }}
        onContextMenu={(event) => { window.clearTimeout(timer.current); setOpen(false); openContextMenu(event, hostMenuItems(hostId, name), name || hostId); }}
        onFocus={show}
        onBlur={hide}
      >
        {children ?? name ?? hostId}
      </PlainButton>
      {open && anchor && createPortal(<HostCard hostId={hostId} fallbackName={name} anchor={anchor} onEnter={() => window.clearTimeout(timer.current)} onLeave={hide} onPicked={() => setOpen(false)} />, document.body)}
    </>
  );
}

function HostCard({ hostId, fallbackName, anchor, onEnter, onLeave, onPicked }: { hostId: string; fallbackName?: string; anchor: DOMRect; onEnter: () => void; onLeave: () => void; onPicked: () => void }) {
  const { tx } = useI18n();
  // The same query (and cache) as the overview page.
  const overview = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, dedupKey: "dashboard-monitoring-overview", staleWhileRevalidate: true });
  const glance = findGlance(overview.data, hostId);
  const online = glance?.status === "online";
  const width = 260;
  const left = Math.max(8, Math.min(anchor.left, window.innerWidth - width - 8));
  const below = anchor.bottom + 6 + 180 < window.innerHeight;
  const style = below ? { left, top: anchor.bottom + 6, width } : { left, bottom: window.innerHeight - anchor.top + 6, width };
  const go = (page: string) => { onPicked(); openAppPath(`/hosts/${encodeURIComponent(hostId)}/${page}`); };
  const bars: Array<[string, number | undefined]> = [[tx("CPU", "CPU"), percent(glance?.metrics?.cpu)], [tx("内存", "Memory"), percent(glance?.metrics?.memory)], [tx("磁盘", "Disk"), percent(glance?.metrics?.disk)]];
  return (
    <div role="dialog" aria-label={glance?.name || fallbackName || hostId} className="fixed z-[80] rounded-xl border bg-card p-3 text-sm shadow-elev3" style={style} onMouseEnter={onEnter} onMouseLeave={onLeave}>
      <div className="flex items-center gap-2">
        <span className="status-dot" data-status={online ? "online" : glance && (glance.status === "offline" || glance.status === "stale") ? "offline" : "unknown"} />
        <span className="truncate font-medium">{glance?.name || fallbackName || hostId}</span>
        <span className={cn("ml-auto shrink-0 text-xs", online ? "text-success" : "text-muted-foreground")}>{!glance ? (overview.loading ? "…" : "") : online ? tx("在线", "Online") : tx("离线", "Offline")}</span>
      </div>
      {glance?.address ? <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">{glance.address}</p> : null}
      {glance ? (
        <div className="mt-2 space-y-1">
          {bars.map(([label, value]) => (
            <div key={label} className="flex items-center gap-2 text-xs">
              <span className="w-8 text-muted-foreground">{label}</span>
              <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted"><span className={cn("block h-full rounded-full", value === undefined ? "" : value >= 90 ? "bg-destructive" : value >= 75 ? "bg-warning" : "bg-primary")} style={{ width: `${value ?? 0}%` }} /></span>
              <span className="num w-10 text-right">{value === undefined ? "—" : `${Math.round(value)}%`}</span>
            </div>
          ))}
          {glance.lastSampleAt ? <p className="text-micro text-muted-foreground">{tx("采样于 {t}", "Sampled {t}", { t: formatTimestamp(glance.lastSampleAt) })}</p> : null}
        </div>
      ) : !overview.loading ? <p className="mt-2 text-xs text-muted-foreground">{tx("没有这台主机的监控数据", "No monitoring data for this host")}</p> : null}
      <div className="mt-2 grid grid-cols-4 gap-1 border-t pt-2">
        {([["overview", Server, tx("详情", "Details")], ["terminal", SquareTerminal, tx("终端", "Terminal")], ["files", FolderOpen, tx("文件", "Files")], ["monitoring", Gauge, tx("监控", "Monitor")]] as const).map(([page, Icon, label]) => (
          <PlainButton key={page} type="button" onClick={() => go(page)} className="flex flex-col items-center gap-0.5 rounded-md py-1 text-micro text-muted-foreground hover:bg-accent hover:text-foreground"><Icon className="h-3.5 w-3.5" />{label}</PlainButton>
        ))}
      </div>
    </div>
  );
}
