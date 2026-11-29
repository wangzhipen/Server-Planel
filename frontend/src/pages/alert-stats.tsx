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
      <div><CardTitle>{tx("告警统计", "Alert statistics")}</CardTitle><CardDescription>{tx("平均确认时间（MTTA）和平均恢复时间（MTTR）从告警开始算起；反复出现的告警通常值得调整规则或彻底修复。", "Mean time to acknowledge (MTTA) and to resolve (MTTR) count from when an alert started; alerts that keep coming back are usually worth a rule change or a real fix.")}</CardDescription></div>
      <div className="inline-flex shrink-0 rounded-md border p-0.5" role="group" aria-label={tx("时间范围", "Time range")}>
        {[7, 30, 90].map((value) => <PlainButton key={value} type="button" aria-pressed={days === value} onClick={() => setDays(value)}
          className={`rounded px-2.5 py-1 text-xs font-medium ${days === value ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:bg-muted"}`}>{tx("{n} 天", "{n} days", { n: value })}</PlainButton>)}
      </div>
    </CardHeader>
    <CardContent className="space-y-4">
      {result.error && <ErrorNotice error={result.error} onRetry={result.reload} compact />}
      {!stats ? !result.error && <div className="h-40 animate-pulse rounded-lg bg-muted/40" /> : <>
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
          {tile(tx("告警总数", "Alerts"), String(stats.total))}
          {tile(tx("严重 / 警告", "Critical / warning"), `${stats.critical} / ${stats.warning}`)}
          {tile("MTTA", spanText(stats.mtta, tx) || "—", tx("基于 {n} 条已确认的告警", "From {n} acknowledged alerts", { n: stats.acknowledged }))}
          {tile("MTTR", spanText(stats.mttr, tx) || "—", tx("基于 {n} 条已恢复的告警", "From {n} resolved alerts", { n: stats.resolved }))}
          {tile(tx("确认率", "Acknowledged"), stats.total ? `${Math.round(stats.acknowledged / stats.total * 100)}%` : "—")}
          {tile(tx("超时升级", "Escalated"), String(stats.escalated), tx("无人确认、转发到升级渠道的告警", "Alerts sent on to the escalation channels for being left unacknowledged"))}
        </div>
        <div>
          <p className="mb-1.5 text-xs font-medium text-muted-foreground">{tx("每天的告警", "Alerts per day")}</p>
          {/* One stacked bar per day: the bar's height is the day's total and
              the parts share it in proportion, so they always meet cleanly. */}
          <div className="flex h-28 items-end gap-[3px] border-b border-border" role="img" aria-label={tx("每天的告警数", "Alerts per day")}>
            {stats.daily.map((day) => {
              const total = day.critical + day.warning + day.other;
              return <div key={day.day} className="flex h-full min-w-0 flex-1 flex-col justify-end" title={`${day.day}: ${tx("严重 {c}，警告 {w}，其他 {o}", "critical {c}, warning {w}, other {o}", { c: day.critical, w: day.warning, o: day.other })}`}>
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
            <p className="mb-1.5 text-xs font-medium text-muted-foreground">{tx("最常出现的告警", "Most frequent alerts")}</p>
            {stats.noisiest.length ? <ul className="divide-y rounded-lg border text-sm">
              {stats.noisiest.map((item) => <li key={`${item.source}|${item.hostId}|${item.title}`} className="flex flex-wrap items-center gap-2 px-3 py-2">
                <span className="min-w-0 flex-1 truncate" title={item.title}>{item.title}</span>
                <span className="text-xs text-muted-foreground">{item.hostId ? hostName(item.hostId) : item.source}</span>
                <Badge variant={item.events >= 5 ? "warning" : "secondary"}>{tx("{n} 次", "{n}×", { n: item.events })}</Badge>
                {item.mttr ? <span className="text-xs text-muted-foreground">{tx("平均恢复 {t}", "resolves in {t}", { t: spanText(item.mttr, tx) })}</span> : null}
              </li>)}
            </ul> : <p className="text-sm text-muted-foreground">{tx("这段时间没有告警。", "No alerts in this period.")}</p>}
          </div>
          <div>
            <p className="mb-1.5 text-xs font-medium text-muted-foreground">{tx("告警最多的主机", "Hosts with the most alerts")}</p>
            {stats.hosts.length ? <ul className="space-y-1.5 text-sm">
              {stats.hosts.map((item) => <li key={item.hostId} className="space-y-0.5">
                <div className="flex justify-between gap-2"><HostLink hostId={item.hostId} name={hostName(item.hostId)} /><span className="tabular-nums text-muted-foreground">{item.events}</span></div>
                <div className="h-1.5 rounded-full bg-muted"><div className="h-1.5 rounded-full bg-primary/70" style={{ width: `${item.events / stats.hosts[0].events * 100}%` }} /></div>
              </li>)}
            </ul> : <p className="text-sm text-muted-foreground">—</p>}
          </div>
        </div>
        {stats.truncated && <p className="text-xs text-muted-foreground">{tx("告警太多，只统计了最近的 2000 条。", "Too many alerts: only the newest 2000 are counted.")}</p>}
      </>}
    </CardContent>
  </Card>;
}
