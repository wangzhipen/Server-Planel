import { HostLink } from "@/components/host-link";
import { ErrorNotice } from "@/components/error-notice";
import { useState } from "react";
import "@/i18n/pages/alert-silence";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { spanText } from "@/pages/alert-postmortem";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/alert-stats";

type StatDay = { day: string; critical: number; warning: number; other: number };
type StatAlert = { source: string; title: string; hostId?: string; events: number; repeats: number; mttr: number };
export type AlertStatsData = {
  since: string; total: number; critical: number; warning: number;
  mtta: number; mttr: number; acknowledged: number; resolved: number; escalated: number;
  daily: StatDay[]; noisiest: StatAlert[]; hosts: Array<{ hostId: string; events: number }>; truncated?: boolean;
};

/** AlertStats: how quickly alerts were noticed and fixed, and which keep coming back. */
export function AlertStats({ refresh, hostName }: { refresh: number; hostName: (id?: string) => string }) {
  const { tx, t } = useI18n();
  const [days, setDays] = useState(30);
  const result = useV8Query<{ stats: AlertStatsData }>((signal) => v8Api.call("GET", `/api/v8/alert-center/stats?days=${days}`, undefined, { signal }), [days, refresh], { passSignal: true, dedupKey: `alert-stats-${days}` });
  const stats = result.data?.stats;
  const peak = Math.max(1, ...(stats?.daily || []).map((day) => day.critical + day.warning + day.other));
  const tile = (label: string, value: string, hint?: string) => <div className="rounded-lg border bg-card p-3" title={hint}>
    <p className="text-xs text-muted-foreground">{label}</p>
    <p className="mt-1 text-xl font-semibold tabular-nums">{value}</p>
  </div>;
  return <Card>
    <CardHeader className="flex flex-col gap-3 space-y-0 md:flex-row md:items-start md:justify-between">
      <div><CardTitle>{t("alertStats.alertStatistics")}</CardTitle><CardDescription>{t("alertStats.meanTimeToAcknowledge")}</CardDescription></div>
      <div className="inline-flex shrink-0 rounded-md border p-0.5" role="group" aria-label={t("alertStats.timeRange")}>
        {[7, 30, 90].map((value) => <PlainButton key={value} type="button" aria-pressed={days === value} onClick={() => setDays(value)}
          className={`rounded px-2.5 py-1 text-xs font-medium ${days === value ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:bg-muted"}`}>{t("alertStats.days", { n: value })}</PlainButton>)}
      </div>
    </CardHeader>
    <CardContent className="space-y-4">
      {result.error && <ErrorNotice error={result.error} onRetry={result.reload} compact />}
      {!stats ? !result.error && <div className="h-40 animate-pulse rounded-lg bg-muted/40" /> : <>
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
          {tile(t("alertStats.alerts"), String(stats.total))}
          {tile(t("alertStats.criticalWarning"), `${stats.critical} / ${stats.warning}`)}
          {tile("MTTA", spanText(stats.mtta, tx) || "—", t("alertStats.fromAcknowledgedAlerts", { n: stats.acknowledged }))}
          {tile("MTTR", spanText(stats.mttr, tx) || "—", t("alertStats.fromResolvedAlerts", { n: stats.resolved }))}
          {tile(t("alertStats.acknowledged"), stats.total ? `${Math.round(stats.acknowledged / stats.total * 100)}%` : "—")}
          {tile(t("alertStats.escalated"), String(stats.escalated), t("alertStats.alertsSentOnTo"))}
        </div>
        <div>
          <p className="mb-1.5 text-xs font-medium text-muted-foreground">{t("alertStats.alertsPerDay")}</p>
          {/* One stacked bar per day: the bar's height is the day's total and
              the parts share it in proportion, so they always meet cleanly. */}
          <div className="flex h-28 items-end gap-[3px] border-b border-border" role="img" aria-label={t("alertStats.alertsPerDay2")}>
            {stats.daily.map((day) => {
              const total = day.critical + day.warning + day.other;
              return <div key={day.day} className="flex h-full min-w-0 flex-1 flex-col justify-end" title={`${day.day}: ${t("alertStats.criticalWarningOther", { c: day.critical, w: day.warning, o: day.other })}`}>
                {total ? <div className="mx-auto flex w-full max-w-6 flex-col overflow-hidden rounded-t-[3px]" style={{ height: `max(3px, ${total / peak * 100}%)` }}>
                  {day.critical ? <div className="min-h-px bg-destructive/85" style={{ flexGrow: day.critical }} /> : null}
                  {day.warning ? <div className="min-h-px bg-warning/85" style={{ flexGrow: day.warning }} /> : null}
                  {day.other ? <div className="min-h-px bg-muted-foreground/45" style={{ flexGrow: day.other }} /> : null}
                </div> : null}
              </div>;
            })}
          </div>
          <div className="mt-1.5 flex flex-wrap gap-3 text-micro text-muted-foreground">
            <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-sm bg-destructive/85" />{t("alertSilence.critical")}</span>
            <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-sm bg-warning/85" />{t("alertSilence.warning")}</span>
            <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-sm bg-muted-foreground/45" />{t("alertSilence.other")}</span>
          </div>
          <div className="mt-1 flex justify-between text-micro text-muted-foreground"><span>{stats.daily[0]?.day}</span><span>{stats.daily[stats.daily.length - 1]?.day}</span></div>
        </div>
        <div className="grid gap-4 lg:grid-cols-[2fr_1fr]">
          <div>
            <p className="mb-1.5 text-xs font-medium text-muted-foreground">{t("alertStats.mostFrequentAlerts")}</p>
            {stats.noisiest.length ? <ul className="divide-y rounded-lg border text-sm">
              {stats.noisiest.map((item) => <li key={`${item.source}|${item.hostId}|${item.title}`} className="flex flex-wrap items-center gap-2 px-3 py-2">
                <span className="min-w-0 flex-1 truncate" title={item.title}>{item.title}</span>
                <span className="text-xs text-muted-foreground">{item.hostId ? hostName(item.hostId) : item.source}</span>
                <Badge variant={item.events >= 5 ? "warning" : "secondary"}>{t("alertStats.text", { n: item.events })}</Badge>
                {item.mttr ? <span className="text-xs text-muted-foreground">{t("alertStats.resolvesIn", { t: spanText(item.mttr, tx) })}</span> : null}
              </li>)}
            </ul> : <p className="text-sm text-muted-foreground">{t("alertStats.noAlertsInThis")}</p>}
          </div>
          <div>
            <p className="mb-1.5 text-xs font-medium text-muted-foreground">{t("alertStats.hostsWithTheMost")}</p>
            {stats.hosts.length ? <ul className="space-y-1.5 text-sm">
              {stats.hosts.map((item) => <li key={item.hostId} className="space-y-0.5">
                <div className="flex justify-between gap-2"><HostLink hostId={item.hostId} name={hostName(item.hostId)} /><span className="tabular-nums text-muted-foreground">{item.events}</span></div>
                <div className="h-1.5 rounded-full bg-muted"><div className="h-1.5 rounded-full bg-primary/70" style={{ width: `${item.events / stats.hosts[0].events * 100}%` }} /></div>
              </li>)}
            </ul> : <p className="text-sm text-muted-foreground">—</p>}
          </div>
        </div>
        {stats.truncated && <p className="text-xs text-muted-foreground">{t("alertStats.tooManyAlertsOnly")}</p>}
      </>}
    </CardContent>
  </Card>;
}
