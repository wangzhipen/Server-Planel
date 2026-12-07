import type { ReactNode } from "react";
import { FolderOpen, Gauge, Server, SquareTerminal } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { openAppPath } from "@/lib/app-navigate";
import { openContextMenu } from "@/lib/context-menu";
import { hostMenuItems, startHostDrag } from "@/lib/entity-menus";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { HoverCard, useHoverCard } from "@/components/hover-card";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/host-link";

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

export function HostLink({ hostId, name, className, children }: { hostId: string; name?: string; className?: string; children?: ReactNode }) {
  const card = useHoverCard<HTMLButtonElement>();
  if (!hostId) return <span className={className}>{children ?? name}</span>;
  return (
    <>
      <PlainButton
        ref={card.trigger}
        type="button"
        className={cn("inline max-w-full truncate rounded-sm text-left underline-offset-2 hover:text-primary hover:underline focus-visible:underline", className)}
        {...card.events}
        onClick={(event) => { event.stopPropagation(); card.close(); openAppPath(`/hosts/${encodeURIComponent(hostId)}/overview`); }}
        draggable
        onDragStart={(event) => { card.close(); startHostDrag(event, hostId, name); }}
        onContextMenu={(event) => { card.close(); openContextMenu(event, hostMenuItems(hostId, name), name || hostId); }}
      >
        {children ?? name ?? hostId}
      </PlainButton>
      {card.anchor && <HostCard hostId={hostId} fallbackName={name} anchor={card.anchor} onEnter={card.keep} onLeave={card.hide} onPicked={card.close} />}
    </>
  );
}

/** A host's name inside a row that is itself a button: the card on hover, and
 * a click belongs to the row. */
export function HostName({ hostId, name, className, children }: { hostId: string; name?: string; className?: string; children?: ReactNode }) {
  const card = useHoverCard<HTMLSpanElement>();
  if (!hostId) return <span className={className}>{children ?? name}</span>;
  return (
    <>
      <span ref={card.trigger} className={className} onMouseEnter={card.events.onMouseEnter} onMouseLeave={card.events.onMouseLeave} onClick={card.close}>{children ?? name ?? hostId}</span>
      {card.anchor && <HostCard hostId={hostId} fallbackName={name} anchor={card.anchor} onEnter={card.keep} onLeave={card.hide} onPicked={card.close} />}
    </>
  );
}

function HostCard({ hostId, fallbackName, anchor, onEnter, onLeave, onPicked }: { hostId: string; fallbackName?: string; anchor: DOMRect; onEnter: () => void; onLeave: () => void; onPicked: () => void }) {
  const { t } = useI18n();
  // The same query (and cache) as the overview page.
  const overview = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, dedupKey: "dashboard-monitoring-overview", staleWhileRevalidate: true });
  const glance = findGlance(overview.data, hostId);
  const online = glance?.status === "online";
  const go = (page: string) => { onPicked(); openAppPath(`/hosts/${encodeURIComponent(hostId)}/${page}`); };
  const bars: Array<[string, number | undefined]> = [[t("hostLink.cpu"), percent(glance?.metrics?.cpu)], [t("hostLink.memory"), percent(glance?.metrics?.memory)], [t("hostLink.disk"), percent(glance?.metrics?.disk)]];
  return (
    <HoverCard anchor={anchor} label={glance?.name || fallbackName || hostId} onEnter={onEnter} onLeave={onLeave}>
      <div className="flex items-center gap-2">
        <span className="status-dot" data-status={online ? "online" : glance && (glance.status === "offline" || glance.status === "stale") ? "offline" : "unknown"} />
        <span className="truncate font-medium">{glance?.name || fallbackName || hostId}</span>
        <span className={cn("ml-auto shrink-0 text-xs", online ? "text-success" : "text-muted-foreground")}>{!glance ? (overview.loading ? "…" : "") : online ? t("hostLink.online") : t("hostLink.offline")}</span>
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
          {glance.lastSampleAt ? <p className="text-micro text-muted-foreground">{t("hostLink.sampled", { t: formatTimestamp(glance.lastSampleAt) })}</p> : null}
        </div>
      ) : !overview.loading ? <p className="mt-2 text-xs text-muted-foreground">{t("hostLink.noMonitoringDataFor")}</p> : null}
      <div className="mt-2 grid grid-cols-4 gap-1 border-t pt-2">
        {([["overview", Server, t("hostLink.details")], ["terminal", SquareTerminal, t("hostLink.terminal")], ["files", FolderOpen, t("hostLink.files")], ["monitoring", Gauge, t("hostLink.monitor")]] as const).map(([page, Icon, label]) => (
          <PlainButton key={page} type="button" onClick={() => go(page)} className="flex flex-col items-center gap-0.5 rounded-md py-1 text-micro text-muted-foreground hover:bg-accent hover:text-foreground"><Icon className="h-3.5 w-3.5" />{label}</PlainButton>
        ))}
      </div>
    </HoverCard>
  );
}
