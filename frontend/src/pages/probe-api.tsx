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
  const { tx } = useI18n();
  const update = (index: number, patch: Partial<Assertion>) => onChange(value.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  return (
    <div className="space-y-1.5">
      {value.map((item, index) => {
        const problem = assertionProblem(item, tx);
        return (
          <div key={index} className="flex flex-wrap items-center gap-1.5">
            <Select className={`w-auto ${cn(inputClass, "w-28")}`} value={item.source} onChange={(event) => update(index, { source: event.target.value as Assertion["source"], op: event.target.value === "time" ? "lt" : item.op })} aria-label={tx("检查对象", "What to check")}>
              <option value="json">JSON</option><option value="header">{tx("响应头", "Header")}</option><option value="body">{tx("响应内容", "Body")}</option><option value="time">{tx("响应时间", "Time")}</option>
            </Select>
            {(item.source === "json" || item.source === "header") && <Input className={`w-auto ${cn(inputClass, "w-48 font-mono")}`} value={item.path || ""} placeholder={item.source === "json" ? "data.items[0].status" : "Content-Type"} onChange={(event) => update(index, { path: event.target.value })} aria-label={tx("路径", "Path")} />}
            {item.source === "time" ? <span className="text-sm text-muted-foreground">{tx("小于（毫秒）", "under (ms)")}</span> : (
              <Select className={`w-auto ${cn(inputClass, "w-32")}`} value={item.op} onChange={(event) => update(index, { op: event.target.value })} aria-label={tx("条件", "Condition")}>
                {OPS.map(({ op, zh, en }) => <option key={op} value={op}>{tx(zh, en)}</option>)}
              </Select>
            )}
            {!NO_VALUE.includes(item.op) && <Input className={`w-auto ${cn(inputClass, "w-40 font-mono")}`} value={item.value || ""} placeholder={item.source === "time" ? "800" : tx("值", "Value")} onChange={(event) => update(index, { value: event.target.value })} aria-label={tx("值", "Value")} />}
            <Button size="sm" variant="ghost" aria-label={tx("删除断言", "Remove assertion")} onClick={() => onChange(value.filter((_, i) => i !== index))}><Trash2 className="h-3.5 w-3.5" /></Button>
            {problem && <span className="text-xs text-destructive">{problem}</span>}
          </div>
        );
      })}
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" variant="outline" disabled={value.length >= 20} onClick={() => onChange([...value, { source: "json", path: "", op: "eq", value: "" }])}><Plus className="h-3.5 w-3.5" />{tx("添加断言", "Add assertion")}</Button>
        <span className="text-xs text-muted-foreground">{tx("JSON 路径如 data.items[0].id，数组长度用 items.#；全部满足才算正常。", "JSON paths like data.items[0].id, array length as items.#; all must hold.")}</span>
      </div>
    </div>
  );
}

/** The steps that run before the main request, such as logging in for a token. */
export function StepsEditor({ value, onChange }: { value: Step[]; onChange: (value: Step[]) => void }) {
  const { tx } = useI18n();
  const update = (index: number, patch: Partial<Step>) => onChange(value.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  return (
    <div className="space-y-2">
      <p className="text-xs text-muted-foreground">{tx("前置步骤按顺序执行（例如先登录拿 token），每步可以提取值，后面的步骤和主请求用 {ref} 引用。多步骤拨测只从面板节点执行。", "Steps run in order before the main request (log in for a token, say). Each can keep values that later steps and the main request use as {ref}. Multi-step checks run from the panel node only.", { ref: "{{name}}" })}</p>
      {value.map((step, index) => (
        <div key={index} className="space-y-2 rounded-lg border p-2.5">
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge variant="secondary">{tx("步骤 {n}", "Step {n}", { n: index + 1 })}</Badge>
            <Input className={`w-auto ${cn(inputClass, "w-36")}`} value={step.name || ""} placeholder={tx("名称，如 登录", "Name, e.g. login")} onChange={(event) => update(index, { name: event.target.value })} />
            <Select className={`w-auto ${cn(inputClass, "w-24")}`} value={step.method || "GET"} onChange={(event) => update(index, { method: event.target.value })}><option>GET</option><option>POST</option><option>HEAD</option></Select>
            <Input className={cn(inputClass, "min-w-[14rem] flex-1 font-mono")} value={step.url} placeholder="https://api.example.com/login" onChange={(event) => update(index, { url: event.target.value.trim() })} />
            <Input className={`w-auto ${cn(inputClass, "w-28")}`} value={step.expectStatus || ""} placeholder="2xx" onChange={(event) => update(index, { expectStatus: event.target.value })} aria-label={tx("预期状态码", "Expected status")} />
            <Button size="sm" variant="ghost" aria-label={tx("删除步骤", "Remove step")} onClick={() => onChange(value.filter((_, i) => i !== index))}><Trash2 className="h-3.5 w-3.5" /></Button>
          </div>
          <Textarea className="min-h-[48px] w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" value={(step.headers || []).join("\n")} placeholder={tx("请求头，每行一个", "Headers, one per line")} onChange={(event) => update(index, { headers: event.target.value.split("\n") })} />
          {step.method === "POST" && <Textarea className="min-h-[48px] w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" value={step.body || ""} placeholder='{"username":"probe","password":"…"}' onChange={(event) => update(index, { body: event.target.value })} />}
          <AssertionEditor value={step.assertions || []} onChange={(assertions) => update(index, { assertions })} />
          <div className="space-y-1.5">
            {(step.extract || []).map((item, at) => (
              <div key={at} className="flex flex-wrap items-center gap-1.5 text-sm">
                <span className="text-muted-foreground">{tx("提取", "Keep")}</span>
                <Input className={`w-auto ${cn(inputClass, "w-32 font-mono")}`} value={item.name} placeholder="token" onChange={(event) => update(index, { extract: (step.extract || []).map((e, i) => (i === at ? { ...e, name: event.target.value.trim() } : e)) })} />
                <span className="text-muted-foreground">=</span>
                <Select className={`w-auto ${cn(inputClass, "w-28")}`} value={item.source} onChange={(event) => update(index, { extract: (step.extract || []).map((e, i) => (i === at ? { ...e, source: event.target.value as Extract["source"] } : e)) })}><option value="json">JSON</option><option value="header">{tx("响应头", "Header")}</option></Select>
                <Input className={`w-auto ${cn(inputClass, "w-48 font-mono")}`} value={item.path} placeholder={item.source === "json" ? "data.token" : "Set-Cookie"} onChange={(event) => update(index, { extract: (step.extract || []).map((e, i) => (i === at ? { ...e, path: event.target.value } : e)) })} />
                <Button size="sm" variant="ghost" aria-label={tx("删除", "Remove")} onClick={() => update(index, { extract: (step.extract || []).filter((_, i) => i !== at) })}><Trash2 className="h-3.5 w-3.5" /></Button>
              </div>
            ))}
            <Button size="sm" variant="outline" onClick={() => update(index, { extract: [...(step.extract || []), { name: "", source: "json", path: "" }] })}><Plus className="h-3.5 w-3.5" />{tx("提取一个值", "Keep a value")}</Button>
          </div>
        </div>
      ))}
      <Button size="sm" variant="outline" disabled={value.length >= 6} onClick={() => onChange([...value, { name: "", method: "POST", url: "", extract: [] }])}><Plus className="h-3.5 w-3.5" />{tx("添加前置步骤", "Add a step before")}</Button>
    </div>
  );
}

/** Step timings of a multi-step result. */
export function StepResults({ steps }: { steps?: Array<{ name: string; code?: number; latencyMs: number; error?: string }> }) {
  const { tx } = useI18n();
  if (!steps?.length) return null;
  return (
    <ol className="space-y-0.5 text-xs">
      {steps.map((step, index) => (
        <li key={index} className={step.error ? "text-destructive" : "text-muted-foreground"}>{index + 1}. {step.name} · {step.code || "—"} · {Math.round(step.latencyMs)} ms{step.error ? ` · ${step.error}` : ""}</li>
      ))}
      <li className="text-muted-foreground">{tx("→ 主请求", "→ main request")}</li>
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
          <CardTitle className="text-base">{tx("SLA 月报", "Monthly SLA report")} · {month}</CardTitle>
          <CardDescription>{tx("每个定时拨测当月的可用率、对照 SLO 的达标情况、允许和实际的停机时间。SLO 在拨测的告警规则里设置。", "Each scheduled probe's availability for the month, whether it kept its SLO, and the downtime allowed and taken. Set the SLO in the probe's alert rules.")}</CardDescription>
        </div>
        <div data-print-hide className="flex flex-wrap gap-2">
          <Select className={`w-auto ${cn(inputClass, "w-32")}`} value={month} onChange={(event) => setMonth(event.target.value)} aria-label={tx("月份", "Month")}>{months.map((item) => <option key={item} value={item}>{item}</option>)}</Select>
          <Button size="sm" variant="outline" onClick={report.reload}><RefreshCw className="h-3.5 w-3.5" />{tx("刷新", "Refresh")}</Button>
          <Button size="sm" variant="outline" disabled={!data?.rows.length} onClick={() => data && save(new Blob([slaCsv(data, tx)], { type: "text/csv;charset=utf-8" }), `sla-${data.month}.csv`)}><Download className="h-3.5 w-3.5" />CSV</Button>
          <Button size="sm" variant="outline" disabled={!data?.rows.length} onClick={() => printElement(root.current, tx("SLA 月报 {m}", "SLA report {m}", { m: month }))}>{tx("打印 / PDF", "Print / PDF")}</Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {report.error && !data ? <ErrorNotice error={report.error} onRetry={report.reload} compact /> : !data ? <RefreshCw className="mx-auto my-6 h-5 w-5 animate-spin" /> : (
          <>
            <div className="flex flex-wrap gap-2 text-sm">
              <Badge variant="secondary">{tx("整体可用率 {v}", "Overall {v}", { v: data.overall < 0 ? "—" : `${data.overall.toFixed(3)}%` })}</Badge>
              <Badge variant="success">{tx("达标 {n}", "Met {n}", { n: data.met })}</Badge>
              {data.missed > 0 && <Badge variant="danger">{tx("未达标 {n}", "Missed {n}", { n: data.missed })}</Badge>}
              {data.partial && <Badge variant="warning">{tx("本月进行中，截至现在", "Month in progress, up to now")}</Badge>}
              <span className="text-xs text-muted-foreground">{formatTimestamp(data.from)} — {formatTimestamp(data.to)}</span>
            </div>
            {!data.rows.length ? <p className="text-sm text-muted-foreground">{tx("这个月没有定时拨测。", "No scheduled probes this month.")}</p> : (
              <div className="overflow-x-auto">
                <Table>
                  <TableHeader><TableRow><TableHead>{tx("拨测", "Probe")}</TableHead><TableHead className="text-right">{tx("可用率", "Availability")}</TableHead><TableHead className="text-right">SLO</TableHead><TableHead className="text-right">{tx("停机 / 允许", "Downtime / allowed")}</TableHead><TableHead className="text-right">{tx("故障", "Incidents")}</TableHead><TableHead className="text-right">{tx("平均响应", "Avg")}</TableHead></TableRow></TableHeader>
                  <TableBody>
                    {data.rows.map((row) => (
                      <TableRow key={row.checkId}>
                        <TableCell><p className="font-medium">{row.name}</p><p className="truncate font-mono text-xs text-muted-foreground">{row.target}</p></TableCell>
                        <TableCell className={cn("text-right tabular-nums", row.met === false && "text-destructive")}>{row.availability < 0 ? "—" : `${row.availability.toFixed(3)}%`}</TableCell>
                        <TableCell className="text-right">{row.slo ? <span className="inline-flex items-center gap-1">{row.slo}%{row.met !== undefined && <Badge variant={row.met ? "success" : "danger"}>{row.met ? tx("达标", "Met") : tx("未达标", "Missed")}</Badge>}</span> : <span className="text-muted-foreground">—</span>}</TableCell>
                        <TableCell className="text-right tabular-nums">{minutes(row.downtimeMinutes, tx)}{row.allowedMinutes !== undefined && <span className="text-muted-foreground"> / {minutes(row.allowedMinutes, tx)}</span>}</TableCell>
                        <TableCell className="text-right tabular-nums">{row.incidents}{row.longestMinutes > 0 && <span className="block text-xs text-muted-foreground">{tx("最长 {m}", "longest {m}", { m: minutes(row.longestMinutes, tx) })}</span>}</TableCell>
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
  const { tx } = useI18n();
  const update = (index: number, patch: Partial<Notice>) => onChange(value.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  const level: Record<Notice["level"], string> = { incident: tx("故障处理中", "Incident"), maintenance: tx("计划维护", "Maintenance"), info: tx("公告", "Notice") };
  return (
    <div className="space-y-2">
      <p className="text-xs text-muted-foreground">{tx("公告显示在状态页顶部；标记为已结束后移到「近 30 天公告」。", "Notices show at the top of the page; once ended they move to the last 30 days' list.")}</p>
      {value.map((item, index) => (
        <div key={item.id || index} className="space-y-1.5 rounded-lg border p-2">
          <div className="flex flex-wrap items-center gap-1.5">
            <Select className={`w-auto ${cn(inputClass, "w-32")}`} value={item.level} onChange={(event) => update(index, { level: event.target.value as Notice["level"] })}>{(Object.keys(level) as Notice["level"][]).map((key) => <option key={key} value={key}>{level[key]}</option>)}</Select>
            <Input className={cn(inputClass, "min-w-[10rem] flex-1")} value={item.title} maxLength={120} placeholder={tx("标题，如 数据库升级", "Title, e.g. Database upgrade")} onChange={(event) => update(index, { title: event.target.value })} />
            <label className="flex items-center gap-1 text-xs"><Checkbox checked={Boolean(item.resolved)} onChange={(event) => update(index, { resolved: event.target.checked })} />{tx("已结束", "Ended")}</label>
            <Button size="sm" variant="ghost" aria-label={tx("删除公告", "Remove notice")} onClick={() => onChange(value.filter((_, i) => i !== index))}><Trash2 className="h-3.5 w-3.5" /></Button>
          </div>
          <Textarea className="min-h-[48px] w-full rounded-lg border bg-background px-3 py-2 text-sm" value={item.text || ""} maxLength={2000} placeholder={tx("详情（可选）：影响范围、进展、预计恢复时间", "Details (optional): impact, progress, expected recovery")} onChange={(event) => update(index, { text: event.target.value })} />
          {item.at && <p className="text-xs text-muted-foreground">{tx("发布于 {t}", "Posted {t}", { t: formatTimestamp(item.at) })}</p>}
        </div>
      ))}
      <Button size="sm" variant="outline" disabled={value.length >= 20} onClick={() => onChange([{ title: "", level: "incident" }, ...value])}><Plus className="h-3.5 w-3.5" />{tx("发布公告", "Post a notice")}</Button>
    </div>
  );
}
