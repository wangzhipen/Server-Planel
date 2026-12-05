// Hosts offline for over a day, on the hosts page, with what to do about
// each: look into it, or disable it until it is needed again.
import { useState } from "react";
import { PowerOff } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import type { HostsController } from "@/pages/hosts-page";
import "@/i18n/pages/long-offline";

const DAY = 24 * 60 * 60 * 1000;
const SNOOZE_KEY = "hosts.longOffline.snoozedUntil";

export type LongOffline = { id: string; name: string; days: number };

/** Enabled hosts the monitoring overview has seen offline for a day or more,
 * longest first. A host with no sample at all is left out: it may never
 * have connected, which the list already says. */
export function longOfflineHosts(items: Array<Record<string, unknown>>, hosts: Array<{ id: string; name?: string; enabled?: boolean }>, now = Date.now()): LongOffline[] {
  const byId = new Map(hosts.map((host) => [host.id, host]));
  const out: LongOffline[] = [];
  for (const item of items) {
    const id = String(item.hostId || "");
    const host = byId.get(id);
    if (!host || host.enabled === false || String(item.status || "").toLowerCase() !== "offline") continue;
    const seen = typeof item.lastSampleAt === "string" ? Date.parse(item.lastSampleAt) : NaN;
    if (!Number.isFinite(seen) || now - seen < DAY) continue;
    out.push({ id, name: host.name || id, days: Math.floor((now - seen) / DAY) });
  }
  return out.sort((a, b) => b.days - a.days);
}

function snoozed() {
  try { return Number(window.localStorage.getItem(SNOOZE_KEY) || 0) > Date.now(); } catch { return false; }
}

export function LongOfflineNotice({ fm }: { fm: HostsController }) {
  const { t } = useI18n();
  const [hidden, setHidden] = useState(snoozed);
  const overview = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, dedupKey: "monitoring-overview", cacheTtlMs: 5000, enabled: !hidden });
  const items = (overview.data as { overview?: { hosts?: { items?: Array<Record<string, unknown>> } } } | undefined)?.overview?.hosts?.items || [];
  const list = longOfflineHosts(items, (fm.hosts.data?.hosts || []) as Array<{ id: string; name?: string; enabled?: boolean }>);
  if (hidden || !fm.isAdmin || !list.length) return null;
  const snooze = () => {
    try { window.localStorage.setItem(SNOOZE_KEY, String(Date.now() + 7 * DAY)); } catch { /* shows again next visit */ }
    setHidden(true);
  };
  return (
    <section aria-labelledby="long-offline-title" className="rounded-xl border border-warning/40 bg-warning/5 p-4">
      <div className="flex flex-wrap items-start gap-3">
        <PowerOff className="mt-0.5 h-4 w-4 shrink-0 text-warning" />
        <div className="min-w-0 flex-1">
          <h2 id="long-offline-title" className="text-sm font-semibold">{t("longOffline.title", { n: list.length })}</h2>
          <p className="text-xs text-muted-foreground">{t("longOffline.body")}</p>
        </div>
        <Button size="sm" variant="ghost" onClick={snooze}>{t("longOffline.later")}</Button>
      </div>
      <ul className="mt-3 space-y-2">
        {list.map((host) => (
          <li key={host.id} className="flex flex-wrap items-center gap-2 rounded-lg border bg-card px-3 py-2">
            <span className="min-w-0 flex-1 break-all text-sm font-medium">{host.name}</span>
            <span className="text-xs text-muted-foreground">{t("longOffline.since", { d: host.days })}</span>
            <Button size="sm" variant="outline" onClick={() => fm.onNavigate(`/hosts/${encodeURIComponent(host.id)}/overview`)}>{t("longOffline.open")}</Button>
            <Button size="sm" variant="outline" disabled={fm.hostActionBusy !== null} onClick={() => { fm.setPendingState({ id: host.id, enabled: false }); fm.setStateError(null); }}>{t("longOffline.disable")}</Button>
          </li>
        ))}
      </ul>
    </section>
  );
}
