import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ErrorNotice } from "@/components/error-notice";
import { useRef, useState } from "react";
import { Download, Plus, RefreshCw, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { printElement } from "@/lib/print";
import { useI18n } from "@/i18n";
import { useV8Query } from "@/hooks/use-v8-query";
import { formatTimestamp } from "@/lib/formatters";
import { save } from "@/lib/chart-export";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import { inputClass, type Tx } from "./probe-parts";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import "@/i18n/pages/probe-api";

/* Assertions, multi-step API checks, the monthly SLA report and status
   page notices. */

export type Assertion = { source: "json" | "header" | "body" | "time"; path?: string; op: string; value?: string };
export type Extract = { name: string; source: "json" | "header"; path: string };
export type Step = { name?: string; method?: string; url: string; headers?: string[]; body?: string; expectStatus?: string; assertions?: Assertion[]; extract?: Extract[] };

const OPS: Array<{ op: string; zh: string; en: string }> = [{ op: "eq", zh: "等于", en: "equals" }, { op: "ne", zh: "不等于", en: "not equal" }, { op: "contains", zh: "包含", en: "contains" }, { op: "notContains", zh: "不包含", en: "does not contain" }, { op: "exists", zh: "存在", en: "exists" }, { op: "absent", zh: "不存在", en: "is absent" }, { op: "gt", zh: "大于", en: "greater than" }, { op: "lt", zh: "小于", en: "less than" }, { op: "regex", zh: "匹配正则", en: "matches regex" }];
const NO_VALUE = ["exists", "absent"];

/** Why an assertion row cannot be saved, or "" when it is fine. */
export function assertionProblem(item: Assertion, tx: Tx) {
  if ((item.source === "json" || item.source === "header") && !item.path?.trim()) return tx("填写路径", "Enter a path");
  if (!NO_VALUE.includes(item.op) && item.source !== "time" && (item.value ?? "") === "" && item.op !== "eq") return tx("填写值", "Enter a value");
  if ((item.op === "gt" || item.op === "lt" || item.source === "time") && Number.isNaN(Number(item.value))) return tx("这里要填数字", "This needs a number");
  if (item.op === "regex") { try { new RegExp(item.value || ""); } catch { return tx("正则表达式有误", "Invalid regex"); } }
  return "";
}

export function AssertionEditor({ value, onChange }: { value: Assertion[]; onChange: (value: Assertion[]) => void }) {
  const { t, tx } = useI18n();
  const update = (index: number, patch: Partial<Assertion>) => onChange(value.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  return (
    <div className="space-y-1.5">
      {value.map((item, index) => {
        const problem = assertionProblem(item, tx);
        return (
          <div key={index} className="flex flex-wrap items-center gap-1.5">
            <Select className={`w-auto ${cn(inputClass, "w-28")}`} value={item.source} onChange={(event) => update(index, { source: event.target.value as Assertion["source"], op: event.target.value === "time" ? "lt" : item.op })} aria-label={t("probeApi.whatToCheck")}>
              <option value="json">JSON</option><option value="header">{t("probeApi.header")}</option><option value="body">{t("probeApi.body")}</option><option value="time">{t("probeApi.time")}</option>
            </Select>
            {(item.source === "json" || item.source === "header") && <Input className={`w-auto ${cn(inputClass, "w-48 font-mono")}`} value={item.path || ""} placeholder={item.source === "json" ? "data.items[0].status" : "Content-Type"} onChange={(event) => update(index, { path: event.target.value })} aria-label={t("probeApi.path")} />}
            {item.source === "time" ? <span className="text-sm text-muted-foreground">{t("probeApi.underMs")}</span> : (
              <Select className={`w-auto ${cn(inputClass, "w-32")}`} value={item.op} onChange={(event) => update(index, { op: event.target.value })} aria-label={t("probeApi.condition")}>
                {OPS.map(({ op, zh, en }) => <option key={op} value={op}>{tx(zh, en)}</option>)}
              </Select>
            )}
            {!NO_VALUE.includes(item.op) && <Input className={`w-auto ${cn(inputClass, "w-40 font-mono")}`} value={item.value || ""} placeholder={item.source === "time" ? "800" : t("probeApi.value")} onChange={(event) => update(index, { value: event.target.value })} aria-label={t("probeApi.value")} />}
            <Button size="sm" variant="ghost" aria-label={t("probeApi.removeAssertion")} onClick={() => onChange(value.filter((_, i) => i !== index))}><Trash2 className="h-3.5 w-3.5" /></Button>
            {problem && <span className="text-xs text-destructive">{problem}</span>}
          </div>
        );
      })}
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" variant="outline" disabled={value.length >= 20} onClick={() => onChange([...value, { source: "json", path: "", op: "eq", value: "" }])}><Plus className="h-3.5 w-3.5" />{t("probeApi.addAssertion")}</Button>
        <span className="text-xs text-muted-foreground">{t("probeApi.jsonPathsLikeData")}</span>
      </div>
    </div>
  );
}

/** The steps that run before the main request, such as logging in for a token. */
export function StepsEditor({ value, onChange }: { value: Step[]; onChange: (value: Step[]) => void }) {
  const { t } = useI18n();
  const update = (index: number, patch: Partial<Step>) => onChange(value.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  return (
    <div className="space-y-2">
      <p className="text-xs text-muted-foreground">{t("probeApi.stepsRunInOrder", { ref: "{{name}}" })}</p>
      {value.map((step, index) => (
        <div key={index} className="space-y-2 rounded-lg border p-2.5">
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge variant="secondary">{t("probeApi.step", { n: index + 1 })}</Badge>
            <Input className={`w-auto ${cn(inputClass, "w-36")}`} value={step.name || ""} placeholder={t("probeApi.nameEGLogin")} onChange={(event) => update(index, { name: event.target.value })} />
            <Select className={`w-auto ${cn(inputClass, "w-24")}`} value={step.method || "GET"} onChange={(event) => update(index, { method: event.target.value })}><option>GET</option><option>POST</option><option>HEAD</option></Select>
            <Input className={cn(inputClass, "min-w-[14rem] flex-1 font-mono")} value={step.url} placeholder="https://api.example.com/login" onChange={(event) => update(index, { url: event.target.value.trim() })} />
            <Input className={`w-auto ${cn(inputClass, "w-28")}`} value={step.expectStatus || ""} placeholder="2xx" onChange={(event) => update(index, { expectStatus: event.target.value })} aria-label={t("probeApi.expectedStatus")} />
            <Button size="sm" variant="ghost" aria-label={t("probeApi.removeStep")} onClick={() => onChange(value.filter((_, i) => i !== index))}><Trash2 className="h-3.5 w-3.5" /></Button>
          </div>
          <Textarea className="min-h-[48px] w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" value={(step.headers || []).join("\n")} placeholder={t("probeApi.headersOnePerLine")} onChange={(event) => update(index, { headers: event.target.value.split("\n") })} />
          {step.method === "POST" && <Textarea className="min-h-[48px] w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" value={step.body || ""} placeholder='{"username":"probe","password":"…"}' onChange={(event) => update(index, { body: event.target.value })} />}
          <AssertionEditor value={step.assertions || []} onChange={(assertions) => update(index, { assertions })} />
          <div className="space-y-1.5">
            {(step.extract || []).map((item, at) => (
              <div key={at} className="flex flex-wrap items-center gap-1.5 text-sm">
                <span className="text-muted-foreground">{t("probeApi.keep")}</span>
                <Input className={`w-auto ${cn(inputClass, "w-32 font-mono")}`} value={item.name} placeholder="token" onChange={(event) => update(index, { extract: (step.extract || []).map((e, i) => (i === at ? { ...e, name: event.target.value.trim() } : e)) })} />
                <span className="text-muted-foreground">=</span>
                <Select className={`w-auto ${cn(inputClass, "w-28")}`} value={item.source} onChange={(event) => update(index, { extract: (step.extract || []).map((e, i) => (i === at ? { ...e, source: event.target.value as Extract["source"] } : e)) })}><option value="json">JSON</option><option value="header">{t("probeApi.header")}</option></Select>
                <Input className={`w-auto ${cn(inputClass, "w-48 font-mono")}`} value={item.path} placeholder={item.source === "json" ? "data.token" : "Set-Cookie"} onChange={(event) => update(index, { extract: (step.extract || []).map((e, i) => (i === at ? { ...e, path: event.target.value } : e)) })} />
                <Button size="sm" variant="ghost" aria-label={t("probeApi.remove")} onClick={() => update(index, { extract: (step.extract || []).filter((_, i) => i !== at) })}><Trash2 className="h-3.5 w-3.5" /></Button>
              </div>
            ))}
            <Button size="sm" variant="outline" onClick={() => update(index, { extract: [...(step.extract || []), { name: "", source: "json", path: "" }] })}><Plus className="h-3.5 w-3.5" />{t("probeApi.keepAValue")}</Button>
          </div>
        </div>
      ))}
      <Button size="sm" variant="outline" disabled={value.length >= 6} onClick={() => onChange([...value, { name: "", method: "POST", url: "", extract: [] }])}><Plus className="h-3.5 w-3.5" />{t("probeApi.addAStepBefore")}</Button>
    </div>
  );
}

/** Step timings of a multi-step result. */
export function StepResults({ steps }: { steps?: Array<{ name: string; code?: number; latencyMs: number; error?: string }> }) {
  const { t } = useI18n();
  if (!steps?.length) return null;
  return (
    <ol className="space-y-0.5 text-xs">
      {steps.map((step, index) => (
        <li key={index} className={step.error ? "text-destructive" : "text-muted-foreground"}>{index + 1}. {step.name} · {step.code || "—"} · {Math.round(step.latencyMs)} ms{step.error ? ` · ${step.error}` : ""}</li>
      ))}
      <li className="text-muted-foreground">{t("probeApi.mainRequest")}</li>
    </ol>
  );
}

/* ---------------- SLA report ---------------- */

export type SLARow = { checkId: string; name: string; kind: string; target: string; availability: number; runs: number; avgLatencyMs: number; slo?: number; met?: boolean; allowedMinutes?: number; downtimeMinutes: number; incidents: number; longestMinutes: number };
export type SLAReportData = { month: string; from: string; to: string; partial: boolean; rows: SLARow[]; overall: number; met: number; missed: number };

function lastMonths(count: number) {
  const out: string[] = [];
  const now = new Date();
  for (let i = 0; i < count; i++) {
    const day = new Date(now.getFullYear(), now.getMonth() - i, 1);
    out.push(`${day.getFullYear()}-${String(day.getMonth() + 1).padStart(2, "0")}`);
  }
  return out;
}

export function slaCsv(report: SLAReportData, tx: Tx) {
  const quote = (value: unknown) => `"${String(value ?? "").replace(/"/g, '""')}"`;
  const head = [tx("拨测", "Probe"), tx("目标", "Target"), tx("可用率 %", "Availability %"), "SLO %", tx("达标", "Met"), tx("允许停机（分钟）", "Allowed downtime (min)"), tx("停机（分钟）", "Downtime (min)"), tx("故障次数", "Incidents"), tx("最长（分钟）", "Longest (min)"), tx("平均响应 ms", "Avg ms"), tx("检测次数", "Runs")];
  const lines = report.rows.map((row) => [row.name, row.target, row.availability < 0 ? "" : row.availability.toFixed(3), row.slo || "", row.met === undefined ? "" : row.met ? tx("是", "yes") : tx("否", "no"), row.allowedMinutes ?? "", row.downtimeMinutes, row.incidents, row.longestMinutes, row.avgLatencyMs, row.runs].map(quote).join(","));
  return "﻿" + [head.map(quote).join(","), ...lines].join("\n");
}

function minutes(value: number, tx: Tx) {
  if (value < 60) return tx("{n} 分钟", "{n} min", { n: Math.round(value * 10) / 10 });
  return tx("{n} 小时", "{n} h", { n: Math.round(value / 6) / 10 });
}

export function SLAReportView() {
  const { t, tx } = useI18n();
  const months = lastMonths(13);
  const [month, setMonth] = useState(months[0]);
  const report = useV8Query((signal) => v8Api.call<{ report: SLAReportData }>("GET", `/api/v8/probe/sla?month=${month}`, undefined, { signal }).then((response) => response.report), [month], { passSignal: true, timeoutMs: 30000, dedupKey: `probe-sla-${month}` });
  const data = report.data;
  const root = useRef<HTMLDivElement>(null);
  return (
    <Card ref={root}>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
        <div>
          <CardTitle className="text-base">{t("probeApi.monthlySlaReport")} · {month}</CardTitle>
          <CardDescription>{t("probeApi.eachScheduledProbeS")}</CardDescription>
        </div>
        <div data-print-hide className="flex flex-wrap gap-2">
          <Select className={`w-auto ${cn(inputClass, "w-32")}`} value={month} onChange={(event) => setMonth(event.target.value)} aria-label={t("probeApi.month")}>{months.map((item) => <option key={item} value={item}>{item}</option>)}</Select>
          <Button size="sm" variant="outline" onClick={report.reload}><RefreshCw className="h-3.5 w-3.5" />{t("probeApi.refresh")}</Button>
          <Button size="sm" variant="outline" disabled={!data?.rows.length} onClick={() => data && save(new Blob([slaCsv(data, tx)], { type: "text/csv;charset=utf-8" }), `sla-${data.month}.csv`)}><Download className="h-3.5 w-3.5" />CSV</Button>
          <Button size="sm" variant="outline" disabled={!data?.rows.length} onClick={() => printElement(root.current, t("probeApi.slaReport", { m: month }))}>{t("probeApi.printPdf")}</Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {report.error && !data ? <ErrorNotice error={report.error} onRetry={report.reload} compact /> : !data ? <RefreshCw className="mx-auto my-6 h-5 w-5 animate-spin" /> : (
          <>
            <div className="flex flex-wrap gap-2 text-sm">
              <Badge variant="secondary">{t("probeApi.overall", { v: data.overall < 0 ? "—" : `${data.overall.toFixed(3)}%` })}</Badge>
              <Badge variant="success">{t("probeApi.met", { n: data.met })}</Badge>
              {data.missed > 0 && <Badge variant="danger">{t("probeApi.missed", { n: data.missed })}</Badge>}
              {data.partial && <Badge variant="warning">{t("probeApi.monthInProgressUp")}</Badge>}
              <span className="text-xs text-muted-foreground">{formatTimestamp(data.from)} — {formatTimestamp(data.to)}</span>
            </div>
            {!data.rows.length ? <p className="text-sm text-muted-foreground">{t("probeApi.noScheduledProbesThis")}</p> : (
              <div className="overflow-x-auto">
                <Table>
                  <TableHeader><TableRow><TableHead>{t("probeApi.probe")}</TableHead><TableHead className="text-right">{t("probeApi.availability")}</TableHead><TableHead className="text-right">SLO</TableHead><TableHead className="text-right">{t("probeApi.downtimeAllowed")}</TableHead><TableHead className="text-right">{t("probeApi.incidents")}</TableHead><TableHead className="text-right">{t("probeApi.avg")}</TableHead></TableRow></TableHeader>
                  <TableBody>
                    {data.rows.map((row) => (
                      <TableRow key={row.checkId}>
                        <TableCell><p className="font-medium">{row.name}</p><p className="truncate font-mono text-xs text-muted-foreground">{row.target}</p></TableCell>
                        <TableCell className={cn("text-right tabular-nums", row.met === false && "text-destructive")}>{row.availability < 0 ? "—" : `${row.availability.toFixed(3)}%`}</TableCell>
                        <TableCell className="text-right">{row.slo ? <span className="inline-flex items-center gap-1">{row.slo}%{row.met !== undefined && <Badge variant={row.met ? "success" : "danger"}>{row.met ? t("probeApi.met2") : t("probeApi.missed2")}</Badge>}</span> : <span className="text-muted-foreground">—</span>}</TableCell>
                        <TableCell className="text-right tabular-nums">{minutes(row.downtimeMinutes, tx)}{row.allowedMinutes !== undefined && <span className="text-muted-foreground"> / {minutes(row.allowedMinutes, tx)}</span>}</TableCell>
                        <TableCell className="text-right tabular-nums">{row.incidents}{row.longestMinutes > 0 && <span className="block text-xs text-muted-foreground">{t("probeApi.longest", { m: minutes(row.longestMinutes, tx) })}</span>}</TableCell>
                        <TableCell className="text-right tabular-nums">{row.runs ? `${Math.round(row.avgLatencyMs)} ms` : "—"}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}

/* ---------------- Status page notices ---------------- */

export type Notice = { id?: string; title: string; text?: string; level: "incident" | "maintenance" | "info"; resolved?: boolean; at?: string; updatedAt?: string };

export function NoticeEditor({ value, onChange }: { value: Notice[]; onChange: (value: Notice[]) => void }) {
  const { t } = useI18n();
  const update = (index: number, patch: Partial<Notice>) => onChange(value.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  const level: Record<Notice["level"], string> = { incident: t("probeApi.incident"), maintenance: t("probeApi.maintenance"), info: t("probeApi.notice") };
  return (
    <div className="space-y-2">
      <p className="text-xs text-muted-foreground">{t("probeApi.noticesShowAtThe")}</p>
      {value.map((item, index) => (
        <div key={item.id || index} className="space-y-1.5 rounded-lg border p-2">
          <div className="flex flex-wrap items-center gap-1.5">
            <Select className={`w-auto ${cn(inputClass, "w-32")}`} value={item.level} onChange={(event) => update(index, { level: event.target.value as Notice["level"] })}>{(Object.keys(level) as Notice["level"][]).map((key) => <option key={key} value={key}>{level[key]}</option>)}</Select>
            <Input className={cn(inputClass, "min-w-[10rem] flex-1")} value={item.title} maxLength={120} placeholder={t("probeApi.titleEGDatabase")} onChange={(event) => update(index, { title: event.target.value })} />
            <label className="flex items-center gap-1 text-xs"><Checkbox checked={Boolean(item.resolved)} onChange={(event) => update(index, { resolved: event.target.checked })} />{t("probeApi.ended")}</label>
            <Button size="sm" variant="ghost" aria-label={t("probeApi.removeNotice")} onClick={() => onChange(value.filter((_, i) => i !== index))}><Trash2 className="h-3.5 w-3.5" /></Button>
          </div>
          <Textarea className="min-h-[48px] w-full rounded-lg border bg-background px-3 py-2 text-sm" value={item.text || ""} maxLength={2000} placeholder={t("probeApi.detailsOptionalImpactProgress")} onChange={(event) => update(index, { text: event.target.value })} />
          {item.at && <p className="text-xs text-muted-foreground">{t("probeApi.posted", { t: formatTimestamp(item.at) })}</p>}
        </div>
      ))}
      <Button size="sm" variant="outline" disabled={value.length >= 20} onClick={() => onChange([{ title: "", level: "incident" }, ...value])}><Plus className="h-3.5 w-3.5" />{t("probeApi.postANotice")}</Button>
    </div>
  );
}
