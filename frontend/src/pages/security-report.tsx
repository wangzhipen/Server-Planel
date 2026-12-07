import { LoadingState } from "@/components/ui/states";
import "@/i18n/pages/security-polish";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ErrorNotice } from "@/components/error-notice";
import { useState } from "react";
import { Download } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { Select } from "@/components/ui/select";
import { paperColors } from "@/lib/color-values";
import "@/i18n/pages/security-report";

type JsonRecord = Record<string, unknown>;

interface ReportHost { hostId: string; name: string; state: string; score: number | null; open: number; new: number }
interface ReportRule { rule: string; title: string; severity: string; count: number }
interface ReportEvent { id: string; severity: string; title: string; hostId: string; category: string; lastSeen: string }
export interface PeriodReport {
  from: string; to: string; days: number; score: number; open: number; openSeverity: Record<string, number>;
  new: number; newSeverity: Record<string, number>; newCategories: Record<string, number>; resolved: number; ignored: number;
  hosts: ReportHost[]; topRules: ReportRule[]; topOpen: ReportEvent[]; topSources: Array<{ ip: string; count: number }>; scans: number; scansFailed: number;
}

const SEVERITIES = ["critical", "high", "medium", "low", "info"] as const;

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

const escapeHtml = (value: string) => value.replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", "\"": "&quot;", "'": "&#39;" }[char] || char));

/** Security report for the last 7 or 30 days, viewable and downloadable. */
export function ReportPanel({ hostLabel, severityLabel, categoryLabel, stateLabel }: { hostLabel: (id: string) => string; severityLabel: (value: string) => string; categoryLabel: (value: string) => string; stateLabel: (value: string) => string }) {
  const { t } = useI18n();
  const [days, setDays] = useState(7);
  const report = useV8Query((signal) => v8Api.call<JsonRecord>("GET", `/api/v8/security/report?days=${days}`, undefined, { signal }).then((value) => record(value).report as PeriodReport), [days], { passSignal: true, dedupKey: `security-period-report:${days}` });
  const data = report.data;
  // No host has been checked yet: 100 would read as "all clear".
  const unscored = Boolean(data?.hosts.length) && Boolean(data?.hosts.every((host) => host.score === null));
  const counts = (values: Record<string, number>) => SEVERITIES.filter((key) => values[key]).map((key) => `${severityLabel(key)} ${values[key]}`).join(listSep()) || t("securityReport.none");
  const download = () => {
    if (!data) return;
    const rows = (cells: string[][]) => cells.map((row) => `<tr>${row.map((cell) => `<td>${escapeHtml(cell)}</td>`).join("")}</tr>`).join("");
    const html = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>${escapeHtml(t("securityReport.securityReport"))}</title>
<style>body{font:14px/1.6 system-ui,-apple-system,"Microsoft YaHei",sans-serif;max-width:860px;margin:32px auto;padding:0 16px;color:${paperColors.text}}h1{font-size:22px}h2{font-size:16px;margin-top:28px;border-bottom:1px solid ${paperColors.rule};padding-bottom:4px}table{border-collapse:collapse;width:100%}td,th{border:1px solid ${paperColors.rule};padding:6px 8px;text-align:left;vertical-align:top}th{background:${paperColors.shade}}.big{font-size:32px;font-weight:600}.muted{color:${paperColors.muted}}</style></head><body>
<h1>${escapeHtml(t("securityReport.securityCenterReport"))}</h1>
<p class="muted">${escapeHtml(`${formatTimestamp(data.from)} — ${formatTimestamp(data.to)}`)}</p>
<p><span class="big">${unscored ? "—" : data.score}</span> / 100 ${escapeHtml(t("securityReport.weightedToTheWeakest"))}</p>
<table>${rows([
      [t("securityReport.newInPeriod"), `${data.new}（${counts(data.newSeverity)}）`],
      [t("securityReport.resolvedIgnored"), `${data.resolved} / ${data.ignored}`],
      [t("securityReport.openNow"), `${data.open}（${counts(data.openSeverity)}）`],
      [t("securityReport.checksRun"), `${data.scans}${data.scansFailed ? t("securityReport.failed", { n: data.scansFailed }) : ""}`],
    ])}</table>
<h2>${escapeHtml(t("securityReport.hosts"))}</h2><table><tr><th>${escapeHtml(t("securityReport.host"))}</th><th>${escapeHtml(t("securityReport.state"))}</th><th>${escapeHtml(t("securityReport.score"))}</th><th>${escapeHtml(t("securityReport.open"))}</th><th>${escapeHtml(t("securityReport.new"))}</th></tr>${rows(data.hosts.map((host) => [host.name || hostLabel(host.hostId), stateLabel(host.state), host.score === null ? "—" : String(host.score), String(host.open), String(host.new)]))}</table>
<h2>${escapeHtml(t("securityReport.handleFirstCriticalHigh"))}</h2>${data.topOpen.length ? `<table>${rows(data.topOpen.map((event) => [severityLabel(event.severity), event.title, hostLabel(event.hostId), formatTimestamp(event.lastSeen)]))}</table>` : `<p>${escapeHtml(t("securityReport.noOpenCriticalOr"))}</p>`}
<h2>${escapeHtml(t("securityReport.mostFrequentFindings"))}</h2>${data.topRules.length ? `<table>${rows(data.topRules.map((rule) => [rule.title, severityLabel(rule.severity), String(rule.count)]))}</table>` : `<p>${escapeHtml(t("securityReport.noNewEvents"))}</p>`}
<h2>${escapeHtml(t("securityReport.sourceAddresses"))}</h2>${data.topSources.length ? `<table>${rows(data.topSources.map((source) => [source.ip, String(source.count)]))}</table>` : `<p>${escapeHtml(t("securityReport.noSourceAddressesRecorded"))}</p>`}
<p class="muted">${escapeHtml(t("securityReport.generatedByTheServer"))} ${escapeHtml(formatTimestamp(data.to))}</p>
</body></html>`;
    const link = document.createElement("a");
    link.href = URL.createObjectURL(new Blob([html], { type: "text/html;charset=utf-8" }));
    link.download = `security-report-${data.to.slice(0, 10)}-${data.days}d.html`;
    link.click();
    window.setTimeout(() => URL.revokeObjectURL(link.href), 1000);
  };
  const select = "h-9 rounded-lg border bg-background px-2 text-sm";
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <Select className={`w-auto ${select}`} value={days} onChange={(event) => setDays(Number(event.target.value))} aria-label={t("securityReport.period")}>
          <option value={7}>{t("securityReport.last7Days")}</option>
          <option value={30}>{t("securityReport.last30Days")}</option>
        </Select>
        {data ? <span className="text-xs text-muted-foreground">{formatTimestamp(data.from)} — {formatTimestamp(data.to)}</span> : null}
        <Button size="sm" variant="outline" className="ml-auto" onClick={download} disabled={!data}><Download className="h-4 w-4" />{t("securityReport.downloadHtmlPrintableTo")}</Button>
      </div>
      {report.loading && !data ? <LoadingState /> : report.error ? <ErrorNotice error={report.error} onRetry={report.reload} compact /> : data ? <>
        <div className="grid gap-4 md:grid-cols-4">
          <Stat label={t("securityReport.securityScore")} value={unscored ? "—" : String(data.score)} hint={unscored ? t("securityPolish.unscored") : undefined} tone={unscored ? "text-muted-foreground" : data.score >= 90 ? "text-success" : data.score >= 70 ? "text-warning" : "text-destructive"} />
          <Stat label={t("securityReport.newInPeriod")} value={String(data.new)} hint={counts(data.newSeverity)} />
          <Stat label={t("securityReport.resolvedIgnored")} value={`${data.resolved} / ${data.ignored}`} />
          <Stat label={t("securityReport.openNow")} value={String(data.open)} hint={counts(data.openSeverity)} />
        </div>
        <div className="grid gap-4 xl:grid-cols-2">
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{t("securityReport.hosts")}</CardTitle><CardDescription>{t("securityReport.checksRunFailed", { n: data.scans, f: data.scansFailed })}</CardDescription></CardHeader>
            <CardContent>
              <Table className="min-w-[520px]">
                <TableHeader><TableRow><TableHead>{t("securityReport.host")}</TableHead><TableHead>{t("securityReport.state")}</TableHead><TableHead>{t("securityReport.score")}</TableHead><TableHead>{t("securityReport.open")}</TableHead><TableHead>{t("securityReport.new")}</TableHead></TableRow></TableHeader>
                <TableBody>{data.hosts.map((host) => <TableRow key={host.hostId}><TableCell className="font-medium">{host.name || hostLabel(host.hostId)}</TableCell><TableCell>{stateLabel(host.state)}</TableCell><TableCell className="tabular-nums">{host.score ?? "—"}</TableCell><TableCell>{host.open}</TableCell><TableCell>{host.new}</TableCell></TableRow>)}</TableBody>
              </Table>
            </CardContent>
          </Card>
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{t("securityReport.mostFrequentFindings")}</CardTitle><CardDescription>{Object.entries(data.newCategories).map(([key, count]) => `${categoryLabel(key)} ${count}`).join(" · ") || t("securityReport.noNewEvents2")}</CardDescription></CardHeader>
            <CardContent className="space-y-1.5 text-sm">
              {data.topRules.length ? data.topRules.map((rule) => <div key={rule.title} className="flex items-center gap-2"><Badge variant={rule.severity === "critical" || rule.severity === "high" ? "danger" : rule.severity === "medium" ? "warning" : "outline"}>{severityLabel(rule.severity)}</Badge><span className="min-w-0 flex-1 truncate">{rule.title}</span><span className="text-xs text-muted-foreground">{t("securityReport.text", { n: rule.count })}</span></div>) : <p className="text-muted-foreground">{t("securityReport.noNewEvents")}</p>}
            </CardContent>
          </Card>
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{t("securityReport.handleFirst")}</CardTitle><CardDescription>{t("securityReport.criticalAndHighEvents")}</CardDescription></CardHeader>
            <CardContent className="space-y-1.5 text-sm">
              {data.topOpen.length ? data.topOpen.map((event) => <div key={event.id} className="flex items-center gap-2"><Badge variant="danger">{severityLabel(event.severity)}</Badge><span className="min-w-0 flex-1 truncate">{event.title}</span><span className="text-xs text-muted-foreground">{hostLabel(event.hostId)}</span></div>) : <p className="text-success">{t("securityReport.noOpenCriticalOr")}</p>}
            </CardContent>
          </Card>
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{t("securityReport.sourceAddresses")}</CardTitle></CardHeader>
            <CardContent className="space-y-1 font-mono text-sm">
              {data.topSources.length ? data.topSources.map((source) => <div key={source.ip} className="flex justify-between"><span>{source.ip}</span><span className="text-muted-foreground">{source.count}</span></div>) : <p className="font-sans text-muted-foreground">{t("securityReport.noSourceAddressesRecorded")}</p>}
            </CardContent>
          </Card>
        </div>
      </> : null}
    </div>
  );
}

function Stat({ label, value, hint, tone }: { label: string; value: string; hint?: string; tone?: string }) {
  return (
    <Card>
      <CardHeader className="pb-1"><CardDescription>{label}</CardDescription></CardHeader>
      <CardContent><span className={cn("text-3xl font-semibold tabular-nums", tone)}>{value}</span>{hint ? <p className="mt-1 text-xs text-muted-foreground">{hint}</p> : null}</CardContent>
    </Card>
  );
}
