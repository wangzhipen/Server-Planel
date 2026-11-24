import { ErrorNotice } from "@/components/error-notice";
import { PageBarActions } from "@/components/page-bar-actions";
import { uiLocale } from "@/lib/formatters";
import { useRemembered } from "@/lib/remembered";
import { useEffect, useMemo, useState } from "react";
import { Bell, BellOff, Copy, Download, ListPlus, Pause, Pencil, Play, Plus, Radar, RefreshCw, Search, Settings2, Trash2, Upload, Wrench } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, localize } from "@/i18n";
import { englishServerMessage } from "@/errors/server-messages";
import { errorMessage, responseError } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { useConfirm } from "@/components/confirm-dialog";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { AlertList, DomainCheck, NodePicker, ProbeSettings, QuickTest, ResultTable, SpecFields, averageMs, fmtMs, inputClass, kindLabel, pct, type AlertRecord, type ProbeNode, type ProbeResult, type ProbeSpec, type Tx } from "./probe-parts";
import { ProbeMap } from "./probe-map";
import { ChinaQuality } from "./probe-china";
import { LoadFailed } from "@/components/load-failed";
import { SLAReportView } from "./probe-api";
import { BatchAdd, MaintenanceEditor, NodeStatsTable, StatusPages, windowText, type NodeStat, type Window } from "./probe-extras";
import { seriesColor, toneColor } from "@/lib/chart-colors";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { chineseErrorPhrases } from "@/errors/english-phrases";
import { panelOrigin } from "@/lib/desktop";

export { kindLabel, resultFacts, type ProbeResult, type ProbeSpec } from "./probe-parts";

type Rules = { failCount: number; quorum: string; latencyMs?: number; ttfbMs?: number; certDays?: number; availability?: number; slo?: number; notify?: string[]; channels?: string[]; escalateAfterMin?: number; escalateChannels?: string[]; remediationWebhook?: string };
type ErrorBudget = { target: number; days: number; allowedMinutes: number; usedMinutes: number; remaining: number };
export type ProbeCheck = { id: string; line?: string; name: string; spec: ProbeSpec; nodes: string[]; interval: number; rules: Rules; enabled: boolean; mutedUntil?: string; endAt?: string; site?: string; maintenance?: Window[]; inMaintenance?: boolean; tags?: string[]; heartbeatToken?: string; lastBeatAt?: string; state: string; stateSince?: string; lastRunAt?: string; lastSummary?: string; certNotice?: string; availNotice?: string; skipRuns?: number; availability24h: number; availability7d: number; availability30d: number; avgMs24h: number; recent?: number[]; budget?: ErrorBudget };
type Incident = { id: string; checkId: string; kind: string; startedAt: string; resolvedAt?: string; reason: string };
type Hourly = { node: string; hour: string; total: number; ok: number; avgMs: number; maxMs: number };
type Detail = ProbeCheck & { range: string; results?: ProbeResult[]; hourly?: Hourly[]; latest: ProbeResult[]; incidents: Incident[]; nodeStats?: NodeStat[] };
type Channel = { id: string; name: string; type: string; enabled: boolean; events?: string[] };

function stateBadge(check: ProbeCheck, tx: Tx) {
  if (!check.enabled) return <Badge variant="secondary">{tx("已停用", "Paused")}</Badge>;
  if (check.inMaintenance) return <Badge variant="outline"><Wrench className="h-3 w-3" />{tx("维护中", "Maintenance")}</Badge>;
  if ((check.skipRuns || 0) > 0 && check.state !== "down") return <Badge variant="warning">{tx("调度异常", "Not running")}</Badge>;
  switch (check.state) {
    case "up": return <Badge variant="success">{tx("正常", "Up")}</Badge>;
    case "down": return <Badge variant="danger">{tx("故障", "Down")}</Badge>;
    case "slow": return <Badge variant="warning">{tx("变慢", "Slow")}</Badge>;
  }
  return <Badge variant="secondary">{tx("等待首次检测", "Pending")}</Badge>;
}

/** One word for where a check stands, used for counting, filtering and sorting. */
function standing(check: ProbeCheck) {
  if (!check.enabled) return "paused";
  if (check.inMaintenance) return "maintenance";
  if ((check.skipRuns || 0) > 0 && check.state !== "down") return "schedule";
  return check.state === "up" || check.state === "down" || check.state === "slow" ? check.state : "pending";
}

const STANDING_ORDER: Record<string, number> = { down: 0, schedule: 1, slow: 2, pending: 3, up: 4, maintenance: 5, paused: 6 };

const INTERVALS = [30, 60, 300, 600, 900, 1800, 3600];

function intervalLabel(seconds: number, tx: Tx) {
  return seconds < 60 ? tx("{n} 秒", "{n}s", { n: seconds }) : seconds < 3600 ? tx("{n} 分钟", "{n} min", { n: seconds / 60 }) : tx("{n} 小时", "{n} h", { n: seconds / 3600 });
}

const ALERT_TYPES = ["down", "recover", "slow", "cert", "availability", "schedule"] as const;
const DEFAULT_ALERTS = ["down", "recover", "slow", "cert", "availability"];

type Draft = { id?: string; line?: string; name: string; spec: ProbeSpec; nodes: string[]; interval: number; rules: Rules; enabled: boolean; site?: string; endAt?: string; maintenance?: Window[]; tags?: string[]; heartbeatToken?: string };

/** datetime-local value in the browser's zone. */
function localInput(iso?: string) {
  if (!iso) return "";
  const date = new Date(iso);
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}

function CheckEditor({ draft, setDraft, nodes, onClose, onSaved }: { draft: Draft; setDraft: (draft: Draft) => void; nodes: ProbeNode[]; onClose: () => void; onSaved: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const [channels, setChannels] = useState<Channel[]>([]);
  useEffect(() => {
    v8Api.call<{ success: boolean; channels: Channel[] }>("GET", "/api/v8/notifications/channels").then((response) => setChannels(response.channels || [])).catch(() => setChannels([]));
  }, []);
  const hostNodes = draft.nodes.some((id) => id !== "panel" && !id.startsWith("public:"));
  const publicNodes = draft.nodes.some((id) => id.startsWith("public:"));
  const minimum = publicNodes ? 600 : hostNodes ? 60 : 30;
  const alertTypes = draft.rules.notify?.length ? draft.rules.notify : DEFAULT_ALERTS;
  const save = async () => {
    setBusy(true);
    try {
      const payload = { name: draft.name, spec: { ...draft.spec, headers: (draft.spec.headers || []).filter((line) => line.trim()) }, nodes: draft.nodes, interval: Math.max(draft.interval, minimum), rules: draft.rules, enabled: draft.enabled, site: draft.site, endAt: draft.endAt || "", maintenance: draft.maintenance || [], tags: (draft.tags || []).map((t) => t.trim()).filter(Boolean) };
      const response = draft.id ? await v8Api.updateProbeCheck(draft.id, payload) : await v8Api.createProbeCheck(payload);
      if (!response.success) throw responseError(response, t);
      toast(draft.id ? tx("已保存", "Saved") : tx("已创建，马上开始第一次检测", "Created; the first probe runs shortly"));
      onSaved();
    } catch (error) {
      toast(tx("保存失败", "Could not save"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const rule = (patch: Partial<Rules>) => setDraft({ ...draft, rules: { ...draft.rules, ...patch } });
  const toggleAlert = (kind: string) => rule({ notify: alertTypes.includes(kind) ? alertTypes.filter((item) => item !== kind) : [...alertTypes, kind] });
  const chosen = draft.rules.channels || [];
  const typeLabels: Record<string, string> = { down: tx("故障", "Down"), recover: tx("恢复正常", "Recovered"), slow: tx("响应变慢", "Slow"), cert: tx("证书到期", "Certificate"), availability: tx("可用率低于阈值", "Availability"), schedule: tx("调度异常（节点无法执行）", "Scheduling (nodes cannot run)") };
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-2xl grid-cols-[minmax(0,1fr)] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{draft.id ? tx("编辑定时拨测", "Edit probe") : tx("新建定时拨测", "New scheduled probe")}</DialogTitle>
          <DialogDescription>{tx("按频率从选中的节点检测；连续失败、变慢、证书快到期或可用率下降时，通过通知渠道告警。", "Probes from the chosen nodes on a schedule and alerts through your notification channels on failures, slowness, expiring certificates or low availability.")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <Input className={`w-auto ${inputClass}`} value={draft.name} placeholder={tx("名称，例如 官网首页", "Name, e.g. Home page")} onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
          <SpecFields scheduled spec={draft.spec} setSpec={(spec) => setDraft({ ...draft, spec })} />
          <div className="space-y-1.5"><p className="text-xs text-muted-foreground">{tx("检测节点", "Nodes")}</p><NodePicker nodes={nodes} kind={draft.spec.kind} value={draft.nodes} onChange={(value) => setDraft({ ...draft, nodes: value.length ? value : ["panel"] })} /></div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs text-muted-foreground">{tx("检测频率", "Every")}
              <Select className={`w-auto ${inputClass}`} value={Math.max(draft.interval, minimum)} onChange={(event) => setDraft({ ...draft, interval: Number(event.target.value) })}>
                {INTERVALS.filter((value) => value >= minimum).map((value) => <option key={value} value={value}>{intervalLabel(value, tx)}</option>)}
              </Select>
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{tx("连续失败几次告警", "Alert after failures")}
              <Select className={`w-auto ${inputClass}`} value={draft.rules.failCount} onChange={(event) => rule({ failCount: Number(event.target.value) })}>{[1, 2, 3, 5].map((value) => <option key={value} value={value}>{tx("{n} 次", "{n}", { n: value })}</option>)}</Select>
            </label>
            {draft.nodes.length > 1 && (
              <label className="space-y-1 text-xs text-muted-foreground">{tx("几个节点失败算一次失败", "A run fails when")}
                <Select className={`w-auto ${inputClass}`} value={draft.rules.quorum} onChange={(event) => rule({ quorum: event.target.value })}>
                  <option value="majority">{tx("多数节点失败（推荐，避免单点误报）", "Most nodes fail (recommended)")}</option>
                  <option value="any">{tx("任一节点失败", "Any node fails")}</option>
                  <option value="all">{tx("全部节点失败", "All nodes fail")}</option>
                </Select>
              </label>
            )}
            {draft.spec.kind !== "dns" && draft.spec.kind !== "pollution" && (
              <label className="space-y-1 text-xs text-muted-foreground">{tx("响应超过（毫秒）视为变慢，留空不检查", "Slow above (ms), empty = off")}
                <Input className={`w-auto ${inputClass}`} inputMode="numeric" value={draft.rules.latencyMs || ""} onChange={(event) => rule({ latencyMs: Number(event.target.value) || 0 })} />
              </label>
            )}
            {draft.spec.kind === "http" && (
              <label className="space-y-1 text-xs text-muted-foreground">{tx("TTFB 首字节超过（毫秒）视为变慢，留空不检查", "Slow TTFB above (ms), empty = off")}
                <Input className={`w-auto ${inputClass}`} inputMode="numeric" value={draft.rules.ttfbMs || ""} onChange={(event) => rule({ ttfbMs: Number(event.target.value) || 0 })} />
              </label>
            )}
            {(draft.spec.kind === "ssl" || draft.spec.kind === "domain" || (draft.spec.kind === "http" && draft.spec.target.startsWith("https://"))) && (
              <label className="space-y-1 text-xs text-muted-foreground">{tx("证书/域名剩余天数少于时提醒", "Warn when cert/domain expires within (days)")}
                <Input className={`w-auto ${inputClass}`} inputMode="numeric" value={draft.rules.certDays || ""} onChange={(event) => rule({ certDays: Number(event.target.value) || 0 })} />
              </label>
            )}
            <label className="space-y-1 text-xs text-muted-foreground">{tx("分组标签（逗号分隔，如 生产, 支付）", "Tags (comma separated, e.g. prod, api)")}
              <Input className={`w-auto ${inputClass}`} value={(draft.tags || []).join(", ")} placeholder="prod, core" onChange={(event) => setDraft({ ...draft, tags: event.target.value.split(/[,，]/).map((s) => s.trim()) })} />
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{tx("持续故障超过（分钟）触发升级告警，0=关闭", "Escalate alert after (min down), 0=off")}
              <Input className={`w-auto ${inputClass}`} inputMode="numeric" value={draft.rules.escalateAfterMin || ""} placeholder="15" onChange={(event) => rule({ escalateAfterMin: Number(event.target.value) || 0 })} />
            </label>
            <label className="space-y-1 text-xs text-muted-foreground sm:col-span-2">{tx("故障自愈 / 联动 Webhook（可选，故障时 POST JSON）", "Remediation Webhook URL (optional, POST JSON on down)")}
              <Input className={`w-auto ${inputClass} font-mono`} value={draft.rules.remediationWebhook || ""} placeholder="https://ops.example.com/hooks/probe-down" onChange={(event) => rule({ remediationWebhook: event.target.value.trim() })} />
            </label>
            {draft.spec.kind === "heartbeat" && draft.heartbeatToken && (
              <div className="space-y-1 rounded-lg border bg-muted/30 p-2.5 text-xs sm:col-span-2">
                <p className="font-medium text-foreground">{tx("心跳上报 URL（在定时任务结束时 curl 此地址）", "Heartbeat Push URL (curl this on job completion)")}</p>
                <p className="break-all font-mono text-muted-foreground">{`${panelOrigin()}/probe/heartbeat/${draft.heartbeatToken}`}</p>
              </div>
            )}
            <label className="space-y-1 text-xs text-muted-foreground">{tx("24 小时可用率低于（%）时告警，留空不检查", "Alert when 24h availability drops below (%), empty = off")}
              <Input className={`w-auto ${inputClass}`} inputMode="decimal" value={draft.rules.availability || ""} placeholder="99.5" onChange={(event) => rule({ availability: Math.min(100, Number(event.target.value) || 0) })} />
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{tx("可用率目标 SLO（30 天，%），留空不设", "Availability target, SLO (30 days, %), empty = none")}
              <Input className={`w-auto ${inputClass}`} inputMode="decimal" value={draft.rules.slo || ""} placeholder="99.9" onChange={(event) => rule({ slo: Math.min(99.999, Number(event.target.value) || 0) })} />
              <span className="block text-micro">{tx("设定后会算出 30 天内还允许故障多少分钟（错误预算），快用完时写进每日简报。", "The panel then works out how many minutes of downtime 30 days still allow (the error budget) and says so in the daily brief when it runs low.")}</span>
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{tx("监控期限", "Watch until")}
              <div className="flex gap-2">
                <Select className={`w-auto ${cn(inputClass, "w-28 shrink-0")}`} value={draft.endAt ? "until" : "forever"} onChange={(event) => setDraft({ ...draft, endAt: event.target.value === "until" ? new Date(Date.now() + 7 * 86400000).toISOString() : undefined })}>
                  <option value="forever">{tx("长期", "Always")}</option>
                  <option value="until">{tx("截止到", "Until")}</option>
                </Select>
                {draft.endAt && <Input type="datetime-local" className={`w-auto ${inputClass}`} value={localInput(draft.endAt)} onChange={(event) => setDraft({ ...draft, endAt: event.target.value ? new Date(event.target.value).toISOString() : undefined })} />}
              </div>
            </label>
          </div>
          <MaintenanceEditor value={draft.maintenance || []} onChange={(maintenance) => setDraft({ ...draft, maintenance })} />
          {draft.line ? <p className="rounded-lg border p-3 text-xs text-muted-foreground">{tx("这是概览卡片上的三网线路，只记录延迟和丢包，不发告警。", "This carrier line on the overview cards only records latency and loss; it never alerts.")}</p> : <div className="space-y-2 rounded-lg border p-3">
            <p className="text-sm font-medium">{tx("告警通知", "Alerts")}</p>
            <div className="flex flex-wrap gap-x-4 gap-y-1.5">{ALERT_TYPES.map((kind) => <label key={kind} className="flex items-center gap-1.5 text-xs"><Checkbox checked={alertTypes.includes(kind)} onChange={() => toggleAlert(kind)} />{typeLabels[kind]}</label>)}</div>
            <p className="pt-1 text-xs text-muted-foreground">{tx("发送到", "Send to")}</p>
            {channels.length ? (
              <div className="flex flex-wrap gap-1.5">
                <PlainButton type="button" onClick={() => rule({ channels: [] })} className={cn("h-7 rounded-full border px-3 text-xs", !chosen.length ? "border-primary bg-primary/10 text-primary" : "text-muted-foreground")}>{tx("所有订阅「拨测告警」的渠道", "Every channel subscribed to probe alerts")}</PlainButton>
                {channels.map((channel) => {
                  const on = chosen.includes(channel.id);
                  return <PlainButton key={channel.id} type="button" disabled={!channel.enabled} onClick={() => rule({ channels: on ? chosen.filter((id) => id !== channel.id) : [...chosen, channel.id] })} className={cn("h-7 rounded-full border px-3 text-xs disabled:opacity-50", on ? "border-primary bg-primary/10 text-primary" : "text-muted-foreground")}>{channel.name}{channel.enabled ? "" : tx("（已停用）", " (off)")}</PlainButton>;
                })}
              </div>
            ) : <p className="text-xs text-warning">{tx("还没有通知渠道，告警只会记录在「告警记录」里。可在「设置 → 通知」添加钉钉、企业微信、飞书、邮件等渠道。", "No notification channels yet; alerts are only recorded. Add DingTalk, WeCom, Feishu, email and more in Settings → Notifications.")}</p>}
          </div>}
          {hostNodes && <p className="text-xs text-muted-foreground">{tx("主机节点通过 Agent 用面板同一套检测代码执行（旧版 Agent 改用 curl / ping / dig 等命令），频率最快 1 分钟一次；节点无法执行时记为「调度异常」，不算目标故障。", "Host nodes probe through the Agent with the panel's own code (older Agents fall back to curl / ping / dig), at most once a minute; a node that cannot run counts as a scheduling problem, not a target failure.")}</p>}
          {publicNodes && <p className="text-xs text-muted-foreground">{tx("公共节点共享每小时额度，定时拨测最快 10 分钟一次；每组的多个探针过半正常即视为该组正常。", "Public nodes share an hourly quota, so scheduled probes run at most every 10 minutes; a group passes when at least half of its probes pass.")}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={onClose} disabled={busy}>{t("common.cancel")}</Button>
            <Button onClick={() => void save()} disabled={busy || !draft.spec.target}>{busy && <RefreshCw className="h-4 w-4 animate-spin" />}{tx("保存", "Save")}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

/** 48 most recent runs: bar height = response time, red = failed, grey = no node could run. */
function RunBars({ recent }: { recent?: number[] }) {
  const values = recent || [];
  const maximum = Math.max(1, ...values.filter((value) => value > 0));
  return (
    <div className="flex h-6 items-end gap-px" aria-hidden>
      {values.map((value, index) => <span key={index} className={cn("w-1 rounded-sm", value === -2 ? "h-1/3 bg-muted-foreground/40" : value < 0 ? "h-full bg-destructive/80" : "bg-success/70")} style={value < 0 ? undefined : { height: `${Math.max(15, (value / maximum) * 100)}%` }} />)}
    </div>
  );
}

/** Latency per node over the range, as an inline SVG chart. */
export function LatencyChart({ series, names }: { series: Record<string, Array<{ t: number; v: number; ok: boolean }>>; names: Record<string, string> }) {
  const { tx } = useI18n();
  const keys = Object.keys(series).filter((key) => series[key].length);
  const points = keys.flatMap((key) => series[key]);
  if (!points.length) return <p className="py-10 text-center text-sm text-muted-foreground">{tx("还没有数据", "No data yet")}</p>;
  const t0 = Math.min(...points.map((p) => p.t)), t1 = Math.max(...points.map((p) => p.t), t0 + 1);
  const vmax = Math.max(1, ...points.filter((p) => p.ok).map((p) => p.v)) * 1.1;
  const width = 720, height = 200, pad = 36;
  const x = (t: number) => pad + ((t - t0) / (t1 - t0)) * (width - pad - 8);
  const y = (v: number) => height - 20 - (v / vmax) * (height - 32);
  return (
    <div className="space-y-2">
      <svg viewBox={`0 0 ${width} ${height}`} className="h-52 w-full" role="img" aria-label={tx("响应时间", "Response time")}>
        {[0, 0.5, 1].map((f) => <g key={f}><line x1={pad} x2={width - 8} y1={y(vmax * f)} y2={y(vmax * f)} stroke="currentColor" className="text-border" strokeDasharray="3 3" /><text x={pad - 4} y={y(vmax * f) + 4} textAnchor="end" className="fill-muted-foreground text-micro">{fmtMs(vmax * f)}</text></g>)}
        {keys.map((key, index) => {
          const line = series[key].filter((p) => p.ok).map((p, i) => `${i ? "L" : "M"}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join(" ");
          return <g key={key}><path d={line} fill="none" stroke={seriesColor(index)} strokeWidth={1.5} />{series[key].filter((p) => !p.ok).map((p, i) => <line key={i} x1={x(p.t)} x2={x(p.t)} y1={y(vmax)} y2={y(0)} stroke={toneColor.danger} strokeOpacity={0.35} />)}</g>;
        })}
        <text x={pad} y={height - 4} className="fill-muted-foreground text-micro">{new Date(t0).toLocaleString(uiLocale())}</text>
        <text x={width - 8} y={height - 4} textAnchor="end" className="fill-muted-foreground text-micro">{new Date(t1).toLocaleString(uiLocale())}</text>
      </svg>
      <div className="flex flex-wrap gap-3 text-xs text-muted-foreground">
        {keys.map((key, index) => <span key={key} className="flex items-center gap-1.5"><span className="h-2 w-3 rounded-sm" style={{ background: seriesColor(index) }} />{names[key] || key}</span>)}
        <span className="flex items-center gap-1.5"><span className="h-3 w-0.5 bg-destructive/50" />{tx("失败", "Failed")}</span>
      </div>
    </div>
  );
}

function incidentLabel(kind: string, tx: Tx) {
  return ({ down: tx("故障", "Down"), slow: tx("响应变慢", "Slow"), cert: tx("证书将到期", "Certificate expiring"), availability: tx("可用率下降", "Low availability"), schedule: tx("调度异常", "Not running") } as Record<string, string>)[kind] || kind;
}

function durationText(from: string, to: string | undefined, tx: Tx) {
  const seconds = Math.max(0, Math.round(((to ? new Date(to).getTime() : Date.now()) - new Date(from).getTime()) / 1000));
  if (seconds < 60) return tx("{n} 秒", "{n}s", { n: seconds });
  if (seconds < 3600) return tx("{n} 分钟", "{n} min", { n: Math.round(seconds / 60) });
  if (seconds < 86400) return tx("{n} 小时", "{n} h", { n: (seconds / 3600).toFixed(1) });
  return tx("{n} 天", "{n} d", { n: (seconds / 86400).toFixed(1) });
}

function CheckDetail({ checkId, nodes, onClose, onRun, onEdit }: { checkId: string; nodes: ProbeNode[]; onClose: () => void; onRun: (check: ProbeCheck) => Promise<void>; onEdit: (check: ProbeCheck) => void }) {
  const { t, tx } = useI18n();
  const [range, setRange] = useState<"24h" | "7d" | "30d">("24h");
  const [reload, setReload] = useState(0);
  const [running, setRunning] = useState(false);
  const detail = useV8Query((signal) => v8Api.getProbeCheck(checkId, { query: `?range=${range}`, signal }).then((response) => { if (!response.success) throw responseError(response, t); return response.detail as Detail; }), [checkId, range, reload], { passSignal: true, dedupKey: `probe-detail-${checkId}-${range}-${reload}` });
  const alerts = useV8Query((signal) => v8Api.listProbeAlerts({ query: `?checkId=${encodeURIComponent(checkId)}&limit=20`, signal }).then((response) => (response.alerts || []) as AlertRecord[]), [checkId], { passSignal: true, dedupKey: `probe-alerts-${checkId}` });
  const names = useMemo(() => Object.fromEntries(nodes.map((node) => [node.id, node.name])), [nodes]);
  const series = useMemo(() => {
    const data = detail.data;
    const out: Record<string, Array<{ t: number; v: number; ok: boolean }>> = {};
    if (!data) return out;
    if (data.results) for (const result of data.results) { if (result.node === "*" || result.skipped) continue; (out[result.node] ||= []).push({ t: new Date(result.at).getTime(), v: result.latencyMs, ok: result.ok }); }
    if (data.hourly) for (const bucket of data.hourly) { if (bucket.node === "*") continue; (out[bucket.node] ||= []).push({ t: new Date(bucket.hour).getTime(), v: bucket.avgMs, ok: bucket.ok > 0 }); }
    return out;
  }, [detail.data]);
  const data = detail.data;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-4xl grid-cols-[minmax(0,1fr)] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex flex-wrap items-center gap-2">{data?.name || "…"}{data && stateBadge(data, tx)}</DialogTitle>
          <DialogDescription className="break-all font-mono">{data ? `${kindLabel(data.spec.kind, tx)} · ${data.spec.target}${data.spec.port ? `:${data.spec.port}` : ""} · ${intervalLabel(data.interval, tx)}${data.endAt ? tx(" · 截止 {d}", " · until {d}", { d: formatTimestamp(data.endAt) }) : ""}` : ""}</DialogDescription>
          {data && <div className="flex flex-wrap gap-2 pt-1">
            <Button size="sm" variant="outline" disabled={running} onClick={async () => { setRunning(true); try { await onRun(data); setReload((value) => value + 1); } finally { setRunning(false); } }}>{running ? <RefreshCw className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}{tx("立即检测", "Run now")}</Button>
            <Button size="sm" variant="outline" onClick={() => onEdit(data)}><Pencil className="h-3.5 w-3.5" />{tx("编辑", "Edit")}</Button>
          </div>}
        </DialogHeader>
        {!data && detail.error ? <LoadFailed onRetry={detail.reload} /> : null}
        {data && (
          <div className="space-y-5">
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              {[[tx("24 小时可用率", "24h availability"), pct(data.availability24h)], [tx("7 天", "7 days"), pct(data.availability7d)], [tx("30 天", "30 days"), pct(data.availability30d)], [tx("24 小时平均响应", "24h average"), averageMs(data.avgMs24h)]].map(([label, value]) => <div key={label} className="rounded-lg border p-3"><p className="text-xs text-muted-foreground">{label}</p><p className="mt-1 text-lg font-semibold tabular-nums">{value}</p></div>)}
            </div>
            {data.budget && <BudgetBar budget={data.budget} tx={tx} />}
            {[data.certNotice, data.availNotice].filter(Boolean).map((notice) => <p key={notice} className="rounded-lg bg-warning/10 px-3 py-2 text-sm text-warning">{notice}</p>)}
            <div className="space-y-2">
              <div className="flex items-center gap-2">
                <p className="text-sm font-medium">{tx("响应时间", "Response time")}</p>
                <div className="ml-auto inline-flex gap-0.5 rounded-lg bg-muted p-0.5">{(["24h", "7d", "30d"] as const).map((value) => <PlainButton key={value} type="button" onClick={() => setRange(value)} className={cn("h-7 rounded-md px-2.5 text-xs", range === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{value}</PlainButton>)}</div>
              </div>
              <LatencyChart series={series} names={names} />
              {range !== "24h" && <p className="text-xs text-muted-foreground">{tx("7 天和 30 天按小时汇总，显示每小时平均值。", "7 and 30 days show hourly averages.")}</p>}
            </div>
            {(data.maintenance || []).length > 0 && <p className="rounded-lg bg-muted px-3 py-2 text-xs text-muted-foreground"><Wrench className="mr-1 inline h-3.5 w-3.5" />{tx("维护窗口：", "Maintenance: ")}{(data.maintenance || []).map((window) => windowText(window, tx)).join(tx("；", "; "))}{data.inMaintenance ? tx("（现在处于维护中）", " (in maintenance now)") : ""}</p>}
            <div className="space-y-2"><p className="text-sm font-medium">{tx("各节点响应时间分布（近 24 小时）", "Response times per node (last 24 hours)")}</p><NodeStatsTable stats={data.nodeStats || []} /><p className="text-xs text-muted-foreground">{tx("P95 表示 95% 的检测都快于这个时间，比平均值更能反映偶发的慢；对比各节点可以看出是哪个地区或线路慢。", "P95 means 95% of probes were faster; it shows occasional slowness better than the average. Compare nodes to see which region or network is slow.")}</p></div>
            <div className="space-y-2"><p className="text-sm font-medium">{tx("各节点最近一次结果", "Latest result per node")}</p>{data.latest.length ? <ResultTable kind={data.spec.kind} results={data.latest} /> : <p className="text-sm text-muted-foreground">{tx("还没有运行", "Not run yet")}</p>}</div>
            <div className="space-y-2">
              <p className="text-sm font-medium">{tx("故障记录", "Incidents")}</p>
              {data.incidents.length ? <IncidentList incidents={data.incidents} /> : <p className="text-sm text-muted-foreground">{tx("没有故障", "No incidents")}</p>}
            </div>
            <div className="space-y-2">
              <p className="text-sm font-medium">{tx("告警记录", "Alerts")}</p>
              {alerts.error && !alerts.data ? <LoadFailed onRetry={alerts.reload} /> : <AlertList alerts={alerts.data || []} />}
            </div>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

function IncidentList({ incidents, names }: { incidents: Incident[]; names?: Record<string, string> }) {
  const { tx } = useI18n();
  return (
    <div className="divide-y rounded-lg border text-sm">
      {incidents.map((incident) => (
        <div key={incident.id} className="flex flex-wrap items-start gap-x-3 gap-y-1 px-3 py-2">
          <Badge variant={incident.resolvedAt ? "secondary" : incident.kind === "down" ? "danger" : "warning"}>{incidentLabel(incident.kind, tx)}{incident.resolvedAt ? tx("·已恢复", " · resolved") : ""}</Badge>
          {names && <span className="font-medium">{names[incident.checkId] || incident.checkId}</span>}
          <span className="text-xs text-muted-foreground">{formatTimestamp(incident.startedAt)} · {tx("持续 {d}", "lasted {d}", { d: durationText(incident.startedAt, incident.resolvedAt, tx) })}</span>
          <p className="w-full break-all text-xs text-muted-foreground">{incident.reason}</p>
        </div>
      ))}
    </div>
  );
}

function newDraft(spec?: ProbeSpec, nodeIds?: string[], site?: string): Draft {
  return { name: site || "", spec: spec || { kind: "http", target: "" }, nodes: nodeIds?.length ? nodeIds : ["panel"], interval: 60, rules: { failCount: 2, quorum: "majority", certDays: 14 }, enabled: true, site };
}

type View = "checks" | "map" | "test" | "domain" | "incidents" | "alerts" | "status" | "sla";

export function ProbePage() {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [view, setView] = useState<View>("checks");
  const [nodesTick, setNodesTick] = useState(0);
  const nodes = useV8Query((signal) => v8Api.getProbeNodes({ signal }).then((response) => (response.nodes || []) as ProbeNode[]), [nodesTick], { passSignal: true, dedupKey: `probe-nodes-${nodesTick}` });
  const [tick, setTick] = useState(0);
  const checks = useV8Query((signal) => v8Api.listProbeChecks({ signal }).then((response) => { if (!response.success) throw responseError(response, t); return response; }), [], { passSignal: true, refresh: tick, dedupKey: `probe-checks` });
  const alerts = useV8Query((signal) => (view === "alerts" ? v8Api.listProbeAlerts({ query: "?limit=100", signal }).then((response) => (response.alerts || []) as AlertRecord[]) : Promise.resolve([] as AlertRecord[])), [view], { passSignal: true, refresh: tick, dedupKey: `probe-alerts-${view}` });
  const [draft, setDraft] = useState<Draft | null>(null);
  const [detailId, setDetailId] = useState("");
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [busy, setBusy] = useState("");
  const [query, setQuery] = useRemembered("probes.query", "");
  const [filter, setFilter] = useRemembered("probes.filter", "");
  const [muting, setMuting] = useState("");
  const [batchOpen, setBatchOpen] = useState(false);
  const [confirm, confirmDialog] = useConfirm();
  useEffect(() => { const timer = window.setInterval(() => setTick((value) => value + 1), 30000); return () => window.clearInterval(timer); }, []);
  // The website page links here with ?add=<url>&site=<domain>, the overview's
  // host cards with ?line=<node> to start a ping probe from that host.
  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const add = params.get("add");
    const line = params.get("line");
    if (!add && !line) return;
    setDraft(add ? newDraft({ kind: "http", target: add }, ["panel"], params.get("site") || undefined) : newDraft({ kind: "ping", target: "" }, [line as string]));
    const url = new URL(window.location.href);
    url.searchParams.delete("add");
    url.searchParams.delete("site");
    url.searchParams.delete("line");
    window.history.replaceState(window.history.state, "", url.toString());
  }, []);
  const list = (checks.data?.checks || []) as ProbeCheck[];
  const incidents = (checks.data?.incidents || []) as Incident[];
  const nodeList = nodes.data || [];
  const counts: Record<string, number> = {};
  for (const check of list) counts[standing(check)] = (counts[standing(check)] || 0) + 1;
  const watched = list.filter((check) => check.enabled && !check.line && check.availability24h >= 0);
  const averageAvailability = watched.length ? watched.reduce((sum, check) => sum + check.availability24h, 0) / watched.length : -1;
  const openIncidents = incidents.filter((incident) => !incident.resolvedAt).length;
  const needle = query.trim().toLowerCase();
  const [tagFilter, setTagFilter] = useState("");
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [batchBusy, setBatchBusy] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [importJson, setImportJson] = useState("");
  const [importBusy, setImportBusy] = useState(false);

  const allTags = useMemo(() => {
    const s = new Set<string>();
    for (const c of list) for (const tg of c.tags || []) s.add(tg);
    return [...s].sort();
  }, [list]);
  const shown = list
    .filter((check) =>
      (!filter || standing(check) === filter) &&
      (!tagFilter || (check.tags || []).includes(tagFilter)) &&
      (!needle || `${check.name} ${check.spec.target} ${(check.tags || []).join(" ")}`.toLowerCase().includes(needle))
    )
    .sort((a, b) => STANDING_ORDER[standing(a)] - STANDING_ORDER[standing(b)] || a.name.localeCompare(b.name));
  const editDraft = (check: ProbeCheck): Draft => ({ id: check.id, line: check.line, name: check.name, spec: check.spec, nodes: check.nodes, interval: check.interval, rules: check.rules, enabled: check.enabled, site: check.site, endAt: check.endAt, maintenance: check.maintenance, tags: check.tags, heartbeatToken: check.heartbeatToken });

  const toggleSelect = (id: string) => setSelectedIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  const runBatchAction = async (action: string, extra: Record<string, unknown> = {}) => {
    if (!selectedIds.length) return;
    if (action === "delete" && !await confirm(tx("确认批量删除选中的 {n} 条拨测？", "Delete {n} selected probes?", { n: selectedIds.length }), { title: tx("批量删除", "Batch delete"), confirmLabel: tx("删除", "Delete"), destructive: true })) return;
    setBatchBusy(true);
    try {
      const res = await v8Api.call<{ success: boolean; affected?: number }>("POST", "/api/v8/probe/checks/batch", { ids: selectedIds, action, ...extra });
      toast(tx("批量操作完成（影响 {n} 条）", "Batch action done ({n} affected)", { n: res.affected ?? selectedIds.length }));
      setSelectedIds([]);
      setTick((v) => v + 1);
    } catch (error) {
      toast(tx("批量操作失败", "Batch action failed"), errorMessage(error, t));
    } finally {
      setBatchBusy(false);
    }
  };
  const exportChecksJson = () => {
    const sanitized = list.map((c) => ({
      name: c.name,
      spec: {
        ...c.spec,
        headers: (c.spec.headers || []).filter((h) => !/^(authorization|cookie|x-api-key)\s*:/i.test(h.trim())),
      },
      nodes: c.nodes,
      interval: c.interval,
      rules: c.rules,
      enabled: c.enabled,
      tags: c.tags || [],
    }));
    const blob = new Blob([JSON.stringify(sanitized, null, 2)], { type: "application/json;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `probe-checks-${new Date().toISOString().slice(0, 10)}.json`;
    a.click();
    URL.revokeObjectURL(url);
    toast(tx("已导出 {n} 条拨测配置（已自动脱敏敏感请求头）", "Exported {n} probes (sensitive headers stripped)", { n: sanitized.length }));
  };
  const runImportJson = async () => {
    let arr: unknown;
    try { arr = JSON.parse(importJson); } catch { toast(tx("JSON 格式无效", "Invalid JSON")); return; }
    if (!Array.isArray(arr) || !arr.length) { toast(tx("请粘贴非空数组 JSON", "Paste a non-empty JSON array")); return; }
    setImportBusy(true);
    let ok = 0, fail = 0;
    for (const item of arr) {
      try { await v8Api.call("POST", "/api/v8/probe/checks", item); ok++; } catch { fail++; }
    }
    setImportBusy(false);
    toast(tx("导入完成：成功 {ok}，失败 {fail}", "Imported: {ok} ok, {fail} failed", { ok, fail }));
    if (ok > 0) setTick((v) => v + 1);
    if (fail === 0) { setImportOpen(false); setImportJson(""); }
  };
  const runNow = async (check: ProbeCheck) => {
    setBusy(check.id);
    try {
      const response = await v8Api.runProbeCheck(check.id);
      if (!response.success) throw responseError(response, t);
      const after = response.check as ProbeCheck | undefined;
      const failed = after?.state === "down" || /\u5931\u8d25|fail/i.test(after?.lastSummary || "");
      toast(failed ? tx("检测完成：有节点失败", "Probed: some nodes failed") : tx("检测完成：正常", "Probed: OK"), after?.lastSummary || "");
      setTick((value) => value + 1);
    } catch (error) {
      toast(tx("检测失败", "Probe failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const act = async (id: string, fn: () => Promise<{ success: boolean }>, done: string) => {
    setBusy(id);
    try {
      if (!(await fn()).success) throw new Error(t("core.operationFailed"));
      toast(done);
      setTick((value) => value + 1);
    } catch (error) {
      toast(tx("操作失败", "Action failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const update = (check: ProbeCheck, patch: Partial<Draft> & { mutedUntil?: string }) => v8Api.updateProbeCheck(check.id, { name: check.name, spec: check.spec, nodes: check.nodes, interval: check.interval, rules: check.rules, enabled: check.enabled, site: check.site, mutedUntil: check.mutedUntil, endAt: check.endAt || "", maintenance: check.maintenance || [], ...patch });
  const names = Object.fromEntries(list.map((check) => [check.id, check.name]));
  // Until the first answer arrives there is no count to show, not a zero.
  const firstLoad = !checks.data && !checks.error;
  const tabs: Array<[View, string]> = [["checks", firstLoad ? tx("定时拨测", "Scheduled") : tx("定时拨测 ({n})", "Scheduled ({n})", { n: list.length })], ["map", tx("全局地图", "Map")], ["test", tx("立即检测", "Probe now")], ["domain", tx("域名检测", "Domain check")], ["incidents", openIncidents ? tx("故障记录（{n} 进行中）", "Incidents ({n} ongoing)", { n: openIncidents }) : tx("故障记录", "Incidents")], ["alerts", tx("告警记录", "Alerts")], ["status", tx("状态页", "Status pages")], ["sla", tx("SLA 月报", "SLA report")]];
  const standingLabel: Record<string, string> = { down: tx("故障", "Down"), schedule: tx("调度异常", "Not running"), slow: tx("变慢", "Slow"), pending: tx("等待首次检测", "Pending"), up: tx("正常", "Up"), maintenance: tx("维护中", "Maintenance"), paused: tx("已停用", "Paused") };
  return (
    <div className="space-y-5">
      {confirmDialog}
      <div className="flex flex-wrap items-end gap-3">
        <div className="min-w-0">
          <p className="text-2xl font-semibold tracking-tight">{tx("拨测", "Probes")}</p>
          <p className="mt-1 text-sm text-muted-foreground">{tx("从面板、你的主机和全国 / 全球公共节点检测网站、端口、解析、证书与域名状态；定时拨测出现故障、变慢、证书快到期或可用率下降时告警。", "Check sites, ports, DNS, certificates and domain status from the panel, your hosts and public nodes across China and the world; scheduled probes alert on outages, slowness, expiring certificates and low availability.")}</p>
        </div>
        <PageBarActions className="ml-auto flex flex-wrap gap-2">
          <Button variant="outline" size="sm" onClick={() => setSettingsOpen(true)}><Settings2 className="h-4 w-4" />{tx("拨测设置", "Settings")}</Button>
          <Button variant="outline" size="sm" onClick={() => setTick((value) => value + 1)}><RefreshCw className={cn("h-4 w-4", checks.loading && "animate-spin")} />{t("common.refresh")}</Button>
          {list.length > 0 && <Button variant="outline" size="sm" onClick={exportChecksJson}><Download className="h-4 w-4" />{tx("导出", "Export")}</Button>}
          <Button variant="outline" size="sm" onClick={() => setImportOpen((v) => !v)}><Upload className="h-4 w-4" />{tx("导入", "Import")}</Button>
          <Button variant="outline" size="sm" onClick={() => setBatchOpen(true)}><ListPlus className="h-4 w-4" />{tx("批量添加", "Add in bulk")}</Button>
          <Button size="sm" onClick={() => setDraft(newDraft())}><Plus className="h-4 w-4" />{tx("新建定时拨测", "New probe")}</Button>
        </PageBarActions>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <div role="tablist" className="inline-flex flex-wrap gap-0.5 rounded-lg bg-muted p-0.5">
          {tabs.map(([value, label]) => <PlainButton key={value} type="button" role="tab" aria-selected={view === value} onClick={() => setView(value)} className={cn("h-8 rounded-md px-4 text-sm", view === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{label}</PlainButton>)}
        </div>
      </div>

      {view === "map" && <MapViews nodes={nodeList} tick={tick} onRefresh={() => setTick((value) => value + 1)} onSave={(spec, nodeIds) => setDraft(newDraft(spec, nodeIds))} tx={tx} />}

      {view === "test" && <QuickTest nodes={nodeList} onSave={(spec, nodeIds) => setDraft(newDraft(spec, nodeIds))} />}

      {view === "domain" && <DomainCheck />}

      {view === "status" && <StatusPages checks={list} />}
      {view === "sla" && <SLAReportView />}

      {view === "incidents" && (incidents.length ? <IncidentList incidents={[...incidents].sort((a, b) => Number(Boolean(a.resolvedAt)) - Number(Boolean(b.resolvedAt)))} names={names} /> : <p className="rounded-xl border p-8 text-center text-sm text-muted-foreground">{tx("还没有故障记录", "No incidents yet")}</p>)}

      {view === "alerts" && (alerts.loading && !alerts.data ? <RefreshCw className="mx-auto my-6 h-5 w-5 animate-spin" /> : alerts.error && !alerts.data ? <LoadFailed onRetry={alerts.reload} /> : <AlertList alerts={alerts.data || []} />)}

      {view === "checks" && (
        checks.error ? <ErrorNotice error={checks.error} onRetry={checks.reload} compact /> : firstLoad ? <ChecksSkeleton /> : !list.length ? (
          <Card><CardContent className="space-y-3 py-10 text-center">
            <Radar className="mx-auto h-8 w-8 text-muted-foreground" />
            <p className="text-sm text-muted-foreground">{tx("还没有定时拨测。可以先「立即检测」看看结果，再一键设为定时拨测。", "No scheduled probes yet. Try \"Probe now\" first, then schedule it in one click.")}</p>
            <div className="flex justify-center gap-2"><Button variant="outline" onClick={() => setView("test")}>{tx("立即检测", "Probe now")}</Button><Button onClick={() => setDraft(newDraft())}><Plus className="h-4 w-4" />{tx("新建定时拨测", "New probe")}</Button></div>
          </CardContent></Card>
        ) : (
          <div className="space-y-4">
            <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
              {(["down", "schedule", "slow", "up", "paused"] as const).map((key) => (
                <PlainButton key={key} type="button" onClick={() => setFilter(filter === key ? "" : key)} className={cn("rounded-xl border bg-card p-3 text-left transition-colors hover:bg-muted/40", filter === key && "border-primary ring-1 ring-primary/30")}>
                  <p className="text-xs text-muted-foreground">{standingLabel[key]}</p>
                  <p className={cn("mt-1 text-2xl font-semibold tabular-nums", (counts[key] || 0) > 0 && (key === "down" ? "text-destructive" : key === "schedule" || key === "slow" ? "text-warning" : key === "up" ? "text-success" : ""))}>{counts[key] || 0}</p>
                </PlainButton>
              ))}
              <div className="rounded-xl border bg-card p-3">
                <p className="text-xs text-muted-foreground">{tx("平均 24 小时可用率", "Average 24h availability")}</p>
                <p className="mt-1 text-2xl font-semibold tabular-nums">{pct(averageAvailability)}</p>
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <div className="relative min-w-[14rem] flex-1">
                <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
                <Input className={`w-auto ${cn(inputClass, "pl-9")}`} value={query} onChange={(event) => setQuery(event.target.value)} placeholder={tx("搜索名称、目标或标签", "Search name, target or tag")} aria-label={tx("搜索", "Search")} />
              </div>
              {allTags.length > 0 && (
                <Select className={`w-auto ${cn(inputClass, "w-36")}`} value={tagFilter} onChange={(event) => setTagFilter(event.target.value)} aria-label={tx("标签", "Tag")}>
                  <option value="">{tx("全部标签", "All tags")}</option>
                  {allTags.map((tg) => <option key={tg} value={tg}>#{tg}</option>)}
                </Select>
              )}
              <Select className={`w-auto ${cn(inputClass, "w-40")}`} value={filter} onChange={(event) => setFilter(event.target.value)} aria-label={tx("状态", "State")}>
                <option value="">{tx("全部状态", "All states")}</option>
                {Object.keys(STANDING_ORDER).map((key) => <option key={key} value={key}>{standingLabel[key]}{counts[key] ? ` (${counts[key]})` : ""}</option>)}
              </Select>
            </div>
            {importOpen && (
              <div className="space-y-2 rounded-xl border bg-card p-3 text-xs">
                <p className="font-medium">{tx("导入拨测配置 (JSON 数组)", "Import probe checks (JSON array)")}</p>
                <Textarea rows={5} className="font-mono text-xs" value={importJson} onChange={(e) => setImportJson(e.target.value)} placeholder={tx("粘贴导出的 JSON 配置数组…", "Paste exported JSON array...")} />
                <div className="flex justify-end gap-2">
                  <Button size="sm" variant="outline" onClick={() => setImportOpen(false)}>{t("common.cancel")}</Button>
                  <Button size="sm" loading={importBusy} onClick={() => void runImportJson()}>{tx("开始导入", "Import")}</Button>
                </div>
              </div>
            )}
            {selectedIds.length > 0 && (
              <div className="flex flex-wrap items-center gap-2 rounded-xl border border-primary/30 bg-primary/5 px-3 py-2 text-xs">
                <span className="font-medium">{tx("已选 {n} 项", "{n} selected", { n: selectedIds.length })}</span>
                <Button size="sm" variant="outline" className="h-7" disabled={batchBusy} onClick={() => void runBatchAction("enable")}>{tx("批量启用", "Enable")}</Button>
                <Button size="sm" variant="outline" className="h-7" disabled={batchBusy} onClick={() => void runBatchAction("disable")}>{tx("批量停用", "Disable")}</Button>
                <Button size="sm" variant="outline" className="h-7" disabled={batchBusy} onClick={() => void runBatchAction("mute", { muteMinutes: 60 })}>{tx("批量静默 1h", "Mute 1h")}</Button>
                <Button size="sm" variant="outline" className="h-7 text-destructive" disabled={batchBusy} onClick={() => void runBatchAction("delete")}>{tx("批量删除", "Delete")}</Button>
                <PlainButton type="button" className="ml-auto text-muted-foreground hover:text-foreground" onClick={() => setSelectedIds([])}>{tx("清空选择", "Clear")}</PlainButton>
              </div>
            )}
            {!shown.length ? <p className="rounded-xl border p-8 text-center text-sm text-muted-foreground">{tx("没有符合条件的拨测", "No matching probes")}</p> : (
          <div className="divide-y rounded-xl border bg-card">
            {shown.map((check) => {
              const muted = check.mutedUntil && new Date(check.mutedUntil).getTime() > Date.now();
              return (
                <div key={check.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
                  <Checkbox checked={selectedIds.includes(check.id)} onChange={() => toggleSelect(check.id)} aria-label={check.name} />
                  <PlainButton type="button" className="min-w-[14rem] flex-1 text-left" onClick={() => setDetailId(check.id)}>
                    <p className="flex flex-wrap items-center gap-2 text-sm font-medium">{stateBadge(check, tx)}<span className="truncate">{check.name}</span>{(check.tags || []).map((tg) => <Badge key={tg} variant="outline" className="text-micro">#{tg}</Badge>)}{check.line && <Badge variant="outline" title={tx("概览卡片上的三网线路，只记录不告警；删除后可在概览重新开启", "A carrier line on the overview cards: recorded, never alerted on. Turn it on again from the overview after deleting")}>{tx("三网", "Carrier line")}</Badge>}{muted && <span className="inline-flex items-center gap-1 text-xs font-normal text-muted-foreground" title={tx("告警静默至 {t}", "Muted until {t}", { t: formatTimestamp(check.mutedUntil) })}><BellOff className="h-3.5 w-3.5" />{tx("静默中", "Muted")}</span>}</p>
                    <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">{kindLabel(check.spec.kind, tx)} · {check.spec.kind === "heartbeat" && check.heartbeatToken ? `${panelOrigin()}/probe/heartbeat/${check.heartbeatToken}` : `${check.spec.target}${check.spec.port ? `:${check.spec.port}` : ""}`} · {tx("{n} 个节点", "{n} nodes", { n: check.nodes.length })} · {intervalLabel(check.interval, tx)}</p>
                    {check.lastSummary && <p className={cn("mt-0.5 truncate text-xs", check.state === "down" ? "text-destructive" : "text-muted-foreground")} title={check.lastSummary}>{localize(chineseErrorPhrases(check.lastSummary), englishServerMessage(check.lastSummary) || check.lastSummary)}{check.certNotice ? ` · ${check.certNotice}` : ""}{check.availNotice ? ` · ${check.availNotice}` : ""}</p>}
                  </PlainButton>
                  <div className="w-52 max-w-full overflow-hidden" title={tx("最近 48 次：高度为响应时间，红色失败，灰色未执行", "Last 48 runs: height = response time, red = failed, grey = not run")}><RunBars recent={check.recent} /></div>
                  <div className="w-24 text-right text-xs tabular-nums"><p className="font-medium">{pct(check.availability24h)}</p><p className="text-muted-foreground">{averageMs(check.avgMs24h)}</p>{check.budget && <p className={cn(budgetTone(check.budget.remaining))} title={tx("SLO {t}% 的错误预算剩余", "Error budget left under the {t}% SLO", { t: check.budget.target })}>{tx("预算 {n}%", "budget {n}%", { n: Math.round(check.budget.remaining) })}</p>}</div>
                  {muting === check.id ? (
                    <div className="flex items-center gap-1">
                      <span className="text-xs text-muted-foreground">{tx("静默", "Mute")}</span>
                      {[1, 6, 24, 168].map((hours) => <Button key={hours} size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => { setMuting(""); void act(check.id, () => update(check, { mutedUntil: new Date(Date.now() + hours * 3600000).toISOString() }), tx("{h} 内不发告警", "Muted for {h}", { h: hours < 24 ? tx("{n} 小时", "{n} h", { n: hours }) : tx("{n} 天", "{n} d", { n: hours / 24 }) })); }}>{hours < 24 ? tx("{n} 小时", "{n}h", { n: hours }) : tx("{n} 天", "{n}d", { n: hours / 24 })}</Button>)}
                      <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" onClick={() => setMuting("")}>{t("common.cancel")}</Button>
                    </div>
                  ) : (
                  <div className="flex gap-1">
                    <Button size="sm" variant="ghost" title={tx("立即检测", "Run now")} aria-label={tx("立即检测", "Run now")} disabled={busy === check.id} onClick={() => void runNow(check)}>{busy === check.id ? <RefreshCw className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}</Button>
                    <Button size="sm" variant="ghost" title={tx("编辑", "Edit")} aria-label={tx("编辑", "Edit")} onClick={() => setDraft(editDraft(check))}><Pencil className="h-3.5 w-3.5" /></Button>
                    <Button size="sm" variant="ghost" title={tx("复制为新拨测", "Duplicate")} aria-label={tx("复制为新拨测", "Duplicate")} onClick={() => setDraft({ ...editDraft(check), id: undefined, line: undefined, name: tx("{n} 副本", "{n} copy", { n: check.name }) })}><Copy className="h-3.5 w-3.5" /></Button>
                    <Button size="sm" variant="ghost" title={muted ? tx("恢复告警", "Unmute") : tx("静默告警", "Mute alerts")} aria-label={muted ? tx("恢复告警", "Unmute") : tx("静默告警", "Mute alerts")} onClick={() => muted ? void act(check.id, () => update(check, { mutedUntil: "" }), tx("已恢复告警", "Alerts on")) : setMuting(check.id)}>{muted ? <Bell className="h-3.5 w-3.5" /> : <BellOff className="h-3.5 w-3.5" />}</Button>
                    <Button size="sm" variant="ghost" title={check.enabled ? tx("停用", "Pause") : tx("启用", "Resume")} aria-label={check.enabled ? tx("停用", "Pause") : tx("启用", "Resume")} onClick={() => void act(check.id, () => update(check, { enabled: !check.enabled }), check.enabled ? tx("已停用，进行中的故障已结束", "Paused; ongoing incidents closed") : tx("已启用", "Resumed"))}>{check.enabled ? <Pause className="h-3.5 w-3.5" /> : <Play className="h-3.5 w-3.5 text-success" />}</Button>
                    <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" title={tx("删除", "Delete")} aria-label={tx("删除", "Delete")} onClick={async () => { if (await confirm(tx("删除「{n}」及其全部历史数据（结果、故障与告警记录）？此操作不可恢复。", "Delete \"{n}\" with all its history (results, incidents, alerts)? This cannot be undone.", { n: check.name }), { title: tx("删除拨测", "Delete probe"), confirmLabel: tx("删除", "Delete"), destructive: true })) void act(check.id, () => v8Api.deleteProbeCheck(check.id), tx("已删除", "Deleted")); }}><Trash2 className="h-3.5 w-3.5" /></Button>
                  </div>
                  )}
                </div>
              );
            })}
          </div>
            )}
          </div>
        )
      )}

      {draft && <CheckEditor draft={draft} setDraft={setDraft} nodes={nodeList} onClose={() => setDraft(null)} onSaved={() => { setDraft(null); setView("checks"); setTick((value) => value + 1); }} />}
      {detailId && <CheckDetail checkId={detailId} nodes={nodeList} onClose={() => setDetailId("")} onRun={runNow} onEdit={(check) => { setDetailId(""); setDraft(editDraft(check)); }} />}
      {batchOpen && <BatchAdd nodes={nodeList} onClose={() => setBatchOpen(false)} onDone={() => { setView("checks"); setTick((value) => value + 1); }} />}
      {settingsOpen && <ProbeSettings onClose={() => setSettingsOpen(false)} onSaved={() => setNodesTick((value) => value + 1)} />}
    </div>
  );
}


function budgetTone(remaining: number) {
  return remaining <= 0 ? "text-destructive" : remaining < 25 ? "text-warning" : "text-muted-foreground";
}

/** BudgetBar: the downtime the SLO allows over the window and how much of it is gone. */
function BudgetBar({ budget, tx }: { budget: ErrorBudget; tx: Tx }) {
  const left = Math.max(0, budget.allowedMinutes - budget.usedMinutes);
  const minutes = (value: number) => value >= 120 ? tx("{n} 小时", "{n} h", { n: (value / 60).toFixed(1) }) : tx("{n} 分钟", "{n} min", { n: value.toFixed(value < 10 ? 1 : 0) });
  return (
    <div className="space-y-1.5 rounded-lg border p-3">
      <div className="flex flex-wrap items-baseline justify-between gap-2 text-sm">
        <span className="font-medium">{tx("错误预算（SLO {t}%）", "Error budget (SLO {t}%)", { t: budget.target })}</span>
        <span className={cn("tabular-nums", budgetTone(budget.remaining))}>{budget.remaining <= 0 ? tx("已用完，超出 {m}", "Used up, over by {m}", { m: minutes(budget.usedMinutes - budget.allowedMinutes) }) : tx("还可故障 {m}（剩 {p}%）", "{m} of downtime left ({p}%)", { m: minutes(left), p: Math.round(budget.remaining) })}</span>
      </div>
      <div className="h-2 overflow-hidden rounded-full bg-muted"><div className={cn("h-full rounded-full", budget.remaining <= 0 ? "bg-destructive" : budget.remaining < 25 ? "bg-warning" : "bg-success")} style={{ width: `${Math.max(0, Math.min(100, budget.remaining))}%` }} /></div>
      <p className="text-xs text-muted-foreground">{tx("过去 {d} 天允许故障 {a}，已故障 {u}。", "The last {d} days allow {a} of downtime; {u} used.", { d: budget.days, a: minutes(budget.allowedMinutes), u: minutes(budget.usedMinutes) })}</p>
    </div>
  );
}

/** MapViews: the speed-test view over China, or the world map with every node and target. */
function MapViews({ nodes, tick, onRefresh, onSave, tx }: { nodes: ProbeNode[]; tick: number; onRefresh: () => void; onSave: (spec: ProbeSpec, nodeIds: string[]) => void; tx: Tx }) {
  const [scope, setScope] = useState<"china" | "world">("china");
  return (
    <div className="space-y-3">
      <div className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5 text-sm" role="tablist">
        {(["china", "world"] as const).map((value) => <PlainButton key={value} type="button" role="tab" aria-selected={scope === value} onClick={() => setScope(value)} className={cn("h-8 rounded-md px-4", scope === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{value === "china" ? tx("访问质量", "Reachability") : tx("全球地图", "World map")}</PlainButton>)}
      </div>
      {scope === "china" ? <ChinaQuality tick={tick} nodes={nodes} onRefresh={onRefresh} onSave={onSave} onPlaceNodes={() => setScope("world")} /> : <ProbeMap nodes={nodes} tick={tick} onRefresh={onRefresh} />}
    </div>
  );
}

/** ChecksSkeleton: the shape of the probe list while it loads, so an empty list is never shown by mistake. */
function ChecksSkeleton() {
  return (
    <div className="space-y-4" aria-busy="true">
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
        {Array.from({ length: 5 }, (_, index) => <div key={index} className="h-[68px] animate-pulse rounded-xl border bg-muted/40" />)}
      </div>
      <div className="divide-y rounded-xl border">
        {Array.from({ length: 3 }, (_, index) => (
          <div key={index} className="flex items-center gap-4 px-4 py-4">
            <div className="min-w-0 flex-1 space-y-2"><div className="h-4 w-40 animate-pulse rounded bg-muted" /><div className="h-3 w-64 max-w-full animate-pulse rounded bg-muted/70" /></div>
            <div className="hidden h-8 w-52 animate-pulse rounded bg-muted/60 sm:block" />
            <div className="h-8 w-16 animate-pulse rounded bg-muted/60" />
          </div>
        ))}
      </div>
    </div>
  );
}
