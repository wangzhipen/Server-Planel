import { useEffect, useMemo, useState } from "react";
import { Bell, BellOff, Pause, Pencil, Play, Plus, Radar, RefreshCw, Trash2, Zap } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";

type Tx = ReturnType<typeof useI18n>["tx"];
type Kind = "http" | "ping" | "tcp" | "dns" | "ssl" | "trace";
export type ProbeSpec = { kind: Kind; target: string; port?: number; method?: string; expectStatus?: string; keyword?: string; keywordAbsent?: boolean; recordType?: string; dnsServer?: string; expect?: string[]; count?: number; timeout?: number; allowPrivate?: boolean };
type Node = { id: string; name: string; kind: string; online: boolean; group?: string };
export type ProbeResult = { node: string; nodeName: string; at: string; ok: boolean; latencyMs: number; code?: number; error?: string; detail?: Record<string, unknown>; certDays?: number };
type Summary = { nodes: number; ok: number; failed: number; fastest?: string; slowest?: string; minMs: number; avgMs: number; maxMs: number; medianMs: number };
type Rules = { failCount: number; quorum: string; latencyMs?: number; certDays?: number };
export type ProbeCheck = { id: string; name: string; spec: ProbeSpec; nodes: string[]; interval: number; rules: Rules; enabled: boolean; mutedUntil?: string; site?: string; state: string; stateSince?: string; lastRunAt?: string; lastSummary?: string; certNotice?: string; availability24h: number; availability7d: number; availability30d: number; avgMs24h: number; recent?: number[] };
type Incident = { id: string; checkId: string; kind: string; startedAt: string; resolvedAt?: string; reason: string };
type Hourly = { node: string; hour: string; total: number; ok: number; avgMs: number; maxMs: number };
type Detail = ProbeCheck & { range: string; results?: ProbeResult[]; hourly?: Hourly[]; latest: ProbeResult[]; incidents: Incident[] };

const inputClass = "h-9 w-full rounded-lg border bg-background px-3 text-sm";
const SERIES = ["var(--chart-1, #3b82f6)", "var(--chart-2, #10b981)", "var(--chart-3, #f59e0b)", "var(--chart-4, #8b5cf6)", "var(--chart-5, #ef4444)", "#0ea5e9", "#84cc16", "#ec4899"];

export function kindLabel(kind: string, tx: Tx) {
  return ({ http: tx("网站", "Website"), ping: "PING", tcp: "TCP", dns: "DNS", ssl: tx("SSL 证书", "SSL"), trace: tx("路由追踪", "Traceroute") } as Record<string, string>)[kind] || kind;
}

function fmtMs(value?: number) {
  if (value === undefined || value === null || Number.isNaN(value)) return "—";
  return value >= 1000 ? `${(value / 1000).toFixed(2)} s` : `${value.toFixed(value < 10 ? 1 : 0)} ms`;
}

function pct(value: number) {
  return value < 0 ? "—" : `${value >= 99.995 ? "100" : value.toFixed(2)}%`;
}

function stateBadge(check: ProbeCheck, tx: Tx) {
  if (!check.enabled) return <Badge variant="secondary">{tx("已停用", "Paused")}</Badge>;
  switch (check.state) {
    case "up": return <Badge variant="success">{tx("正常", "Up")}</Badge>;
    case "down": return <Badge variant="danger">{tx("故障", "Down")}</Badge>;
    case "slow": return <Badge variant="warning">{tx("变慢", "Slow")}</Badge>;
  }
  return <Badge variant="secondary">{tx("等待首次检测", "Pending")}</Badge>;
}

/** Headline numbers of one node's answer, by kind. */
export function resultFacts(kind: string, result: ProbeResult, tx: Tx): string[] {
  const d = result.detail || {};
  const n = (key: string) => (typeof d[key] === "number" ? (d[key] as number) : undefined);
  switch (kind) {
    case "http": return [result.code ? `HTTP ${result.code}` : "", n("dnsMs") !== undefined ? `DNS ${fmtMs(n("dnsMs"))}` : "", n("connectMs") !== undefined ? tx("连接 {v}", "connect {v}", { v: fmtMs(n("connectMs")) }) : "", n("tlsMs") ? `TLS ${fmtMs(n("tlsMs"))}` : "", n("ttfbMs") !== undefined ? tx("首字节 {v}", "TTFB {v}", { v: fmtMs(n("ttfbMs")) }) : "", n("bytes") !== undefined ? `${Math.round((n("bytes") || 0) / 1024)} KB` : "", n("speedKBs") ? `${n("speedKBs")} KB/s` : "", d.remote ? String(d.remote) : ""].filter(Boolean);
    case "ping": return [d.lossPercent !== undefined ? tx("丢包 {v}%", "loss {v}%", { v: String(d.lossPercent) }) : "", n("minMs") !== undefined ? tx("最小 {a} / 平均 {b} / 最大 {c}", "min {a} / avg {b} / max {c}", { a: fmtMs(n("minMs")), b: fmtMs(n("avgMs")), c: fmtMs(n("maxMs")) }) : "", d.address ? String(d.address) : ""].filter(Boolean);
    case "tcp": return [tx("连接 {v}", "connect {v}", { v: fmtMs(result.latencyMs) }), d.remote ? String(d.remote) : ""].filter(Boolean);
    case "dns": return [Array.isArray(d.answers) ? (d.answers as string[]).join(", ") : "", d.server ? tx("服务器 {v}", "server {v}", { v: String(d.server) }) : ""].filter(Boolean);
    case "ssl": return [d.issuer ? tx("颁发者 {v}", "issuer {v}", { v: String(d.issuer) }) : "", result.certDays !== undefined ? tx("剩余 {n} 天", "{n} days left", { n: result.certDays }) : "", d.notAfter ? String(d.notAfter).slice(0, 10) : "", d.tls ? String(d.tls) : ""].filter(Boolean);
    case "trace": return [tx("{n} 跳", "{n} hops", { n: Array.isArray(d.hops) ? (d.hops as unknown[]).length : 0 })];
  }
  return [];
}

function NodePicker({ nodes, value, onChange }: { nodes: Node[]; value: string[]; onChange: (value: string[]) => void }) {
  const { tx } = useI18n();
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {nodes.map((node) => {
        const on = value.includes(node.id);
        return (
          <button key={node.id} type="button" onClick={() => onChange(on ? value.filter((id) => id !== node.id) : [...value, node.id])} className={cn("h-8 rounded-full border px-3 text-xs transition-colors", on ? "border-primary bg-primary/10 text-primary" : "text-muted-foreground hover:text-foreground")}>
            {node.name}{node.kind === "panel" ? "" : node.group ? ` · ${node.group}` : ""}
          </button>
        );
      })}
      <button type="button" className="text-xs text-primary hover:underline" onClick={() => onChange(value.length === nodes.length ? ["panel"] : nodes.map((node) => node.id))}>{value.length === nodes.length ? tx("只用面板", "Panel only") : tx("全选", "All")}</button>
    </div>
  );
}

function SpecFields({ spec, setSpec, scheduled }: { spec: ProbeSpec; setSpec: (spec: ProbeSpec) => void; scheduled?: boolean }) {
  const { tx } = useI18n();
  const kinds: Kind[] = scheduled ? ["http", "ping", "tcp", "dns", "ssl"] : ["http", "ping", "tcp", "dns", "ssl", "trace"];
  const placeholder = { http: "https://www.example.com/", ping: tx("域名或 IP", "Domain or IP"), tcp: tx("主机，例如 db.example.com", "Host, e.g. db.example.com"), dns: "example.com", ssl: "www.example.com", trace: tx("域名或 IP", "Domain or IP") }[spec.kind];
  return (
    <div className="space-y-3">
      <div role="tablist" className="inline-flex flex-wrap gap-0.5 rounded-lg bg-muted p-0.5">
        {kinds.map((kind) => (
          <button key={kind} type="button" role="tab" aria-selected={spec.kind === kind} onClick={() => setSpec({ ...spec, kind, port: kind === "tcp" ? spec.port || 443 : kind === "ssl" ? 443 : undefined })} className={cn("h-8 rounded-md px-3 text-sm", spec.kind === kind ? "bg-card font-medium shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{kindLabel(kind, tx)}</button>
        ))}
      </div>
      <div className="flex flex-wrap gap-2">
        <input className={cn(inputClass, "min-w-[240px] flex-1 font-mono")} value={spec.target} placeholder={placeholder} onChange={(event) => setSpec({ ...spec, target: event.target.value.trim() })} />
        {(spec.kind === "tcp" || spec.kind === "ssl") && <input className={cn(inputClass, "w-24")} inputMode="numeric" value={spec.port || ""} placeholder={tx("端口", "Port")} onChange={(event) => setSpec({ ...spec, port: Number(event.target.value) || undefined })} />}
        {spec.kind === "dns" && (
          <>
            <select className={cn(inputClass, "w-24")} value={spec.recordType || "A"} onChange={(event) => setSpec({ ...spec, recordType: event.target.value })}>{["A", "AAAA", "CNAME", "MX", "TXT", "NS"].map((type) => <option key={type}>{type}</option>)}</select>
            <input className={cn(inputClass, "w-40 font-mono")} value={spec.dnsServer || ""} placeholder={tx("DNS 服务器（可选）", "DNS server (optional)")} onChange={(event) => setSpec({ ...spec, dnsServer: event.target.value.trim() })} />
          </>
        )}
      </div>
      {spec.kind === "http" && (
        <div className="grid gap-2 sm:grid-cols-3">
          <select className={inputClass} value={spec.method || "GET"} onChange={(event) => setSpec({ ...spec, method: event.target.value })}><option value="GET">GET</option><option value="HEAD">HEAD</option></select>
          <input className={inputClass} value={spec.expectStatus || ""} placeholder={tx("预期状态码，默认 2xx,3xx", "Expected status, default 2xx,3xx")} onChange={(event) => setSpec({ ...spec, expectStatus: event.target.value })} />
          <input className={inputClass} value={spec.keyword || ""} placeholder={tx("页面关键字（可选）", "Page keyword (optional)")} onChange={(event) => setSpec({ ...spec, keyword: event.target.value })} />
          {spec.keyword ? <label className="flex items-center gap-2 text-xs text-muted-foreground sm:col-span-3"><input type="checkbox" checked={Boolean(spec.keywordAbsent)} onChange={(event) => setSpec({ ...spec, keywordAbsent: event.target.checked })} />{tx("出现该关键字视为异常（用于检测挂马、错误页）", "Fail when the keyword appears (defacement, error pages)")}</label> : null}
        </div>
      )}
      {spec.kind === "dns" && <input className={inputClass} value={(spec.expect || []).join(", ")} placeholder={tx("预期解析值（可选，逗号分隔；不一致视为异常，可发现劫持或解析未生效）", "Expected answers (optional, comma separated; a mismatch reveals hijacking or stale records)")} onChange={(event) => setSpec({ ...spec, expect: event.target.value.split(",").map((value) => value.trim()).filter(Boolean) })} />}
      <label className="flex items-center gap-2 text-xs text-muted-foreground"><input type="checkbox" checked={Boolean(spec.allowPrivate)} onChange={(event) => setSpec({ ...spec, allowPrivate: event.target.checked })} />{tx("允许面板访问内网 / 本机地址（默认禁止，防止被用来探测内网）", "Let the panel reach private / loopback addresses (off by default)")}</label>
    </div>
  );
}

function ResultTable({ kind, results }: { kind: string; results: ProbeResult[] }) {
  const { tx } = useI18n();
  const [open, setOpen] = useState<string>("");
  return (
    <div className="divide-y rounded-lg border text-sm">
      {results.map((result) => {
        const hops = Array.isArray(result.detail?.hops) ? (result.detail?.hops as Array<{ hop: number; address: string; ms?: number }>) : [];
        return (
          <div key={result.node} className="px-3 py-2">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <span className={cn("h-2 w-2 shrink-0 rounded-full", result.ok ? "bg-success" : "bg-destructive")} />
              <span className="w-32 truncate font-medium">{result.nodeName}</span>
              <span className="w-20 tabular-nums">{kind === "trace" ? "" : result.ok || result.latencyMs ? fmtMs(result.latencyMs) : "—"}</span>
              <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground" title={resultFacts(kind, result, tx).join(" · ")}>{resultFacts(kind, result, tx).join(" · ")}</span>
              {kind === "trace" && hops.length > 0 && <button type="button" className="text-xs text-primary hover:underline" onClick={() => setOpen(open === result.node ? "" : result.node)}>{open === result.node ? tx("收起", "Hide") : tx("查看路由", "Hops")}</button>}
            </div>
            {result.error ? <p className="mt-1 pl-5 text-xs text-destructive">{result.error}</p> : null}
            {open === result.node && (
              <ol className="mt-2 space-y-0.5 pl-5 font-mono text-xs">
                {hops.map((hop) => <li key={hop.hop} className="flex gap-3"><span className="w-6 text-right text-muted-foreground">{hop.hop}</span><span className="w-40">{hop.address}</span><span className="text-muted-foreground">{hop.ms !== undefined ? fmtMs(hop.ms) : "*"}</span></li>)}
              </ol>
            )}
          </div>
        );
      })}
    </div>
  );
}

function QuickTest({ nodes, onSave }: { nodes: Node[]; onSave: (spec: ProbeSpec, nodeIds: string[]) => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [spec, setSpec] = useState<ProbeSpec>({ kind: "http", target: "" });
  const [selected, setSelected] = useState<string[]>(["panel"]);
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<{ kind: string; results: ProbeResult[]; summary: Summary } | null>(null);
  const run = async () => {
    if (!spec.target) return;
    setBusy(true);
    try {
      const response = await v8Api.runProbeTest({ spec, nodes: selected });
      if (!response.success) throw new Error(t("core.operationFailed"));
      setOutcome({ kind: spec.kind, results: response.results as ProbeResult[], summary: response.summary as Summary });
    } catch (error) {
      toast(tx("检测失败", "Probe failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Zap className="h-4 w-4 text-primary" />{tx("立即检测", "Probe now")}</CardTitle>
        <CardDescription>{tx("从面板服务器和选中的主机同时检测一次，比较不同节点看到的结果。", "Probe once from the panel and the chosen hosts at the same time and compare what each sees.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <form className="space-y-3" onSubmit={(event) => { event.preventDefault(); void run(); }}>
          <SpecFields spec={spec} setSpec={setSpec} />
          <NodePicker nodes={nodes} value={selected} onChange={setSelected} />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={busy || !spec.target || !selected.length}>{busy ? <RefreshCw className="h-4 w-4 animate-spin" /> : <Radar className="h-4 w-4" />}{busy ? tx("检测中…", "Probing…") : tx("开始检测", "Probe")}</Button>
            {outcome && spec.kind !== "trace" && <Button type="button" variant="outline" onClick={() => onSave(spec, selected)}><Plus className="h-4 w-4" />{tx("设为定时拨测", "Schedule it")}</Button>}
          </div>
        </form>
        {outcome && (
          <div className="space-y-2">
            {outcome.kind !== "trace" && (
              <p className="text-sm">
                <span className={outcome.summary.failed ? "font-medium text-destructive" : "font-medium text-success"}>{tx("{ok}/{n} 个节点正常", "{ok}/{n} nodes OK", { ok: outcome.summary.ok, n: outcome.summary.nodes })}</span>
                {outcome.summary.ok > 0 && <span className="text-muted-foreground"> · {tx("最快 {a}（{fa}）· 最慢 {b}（{fb}）· 平均 {c}", "fastest {a} ({fa}) · slowest {b} ({fb}) · average {c}", { a: fmtMs(outcome.summary.minMs), fa: outcome.summary.fastest || "", b: fmtMs(outcome.summary.maxMs), fb: outcome.summary.slowest || "", c: fmtMs(outcome.summary.avgMs) })}</span>}
              </p>
            )}
            <ResultTable kind={outcome.kind} results={outcome.results} />
          </div>
        )}
      </CardContent>
    </Card>
  );
}

const INTERVALS = [30, 60, 300, 600, 1800, 3600];

function intervalLabel(seconds: number, tx: Tx) {
  return seconds < 60 ? tx("{n} 秒", "{n}s", { n: seconds }) : seconds < 3600 ? tx("{n} 分钟", "{n} min", { n: seconds / 60 }) : tx("{n} 小时", "{n} h", { n: seconds / 3600 });
}

type Draft = { id?: string; name: string; spec: ProbeSpec; nodes: string[]; interval: number; rules: Rules; enabled: boolean; site?: string };

function CheckEditor({ draft, setDraft, nodes, onClose, onSaved }: { draft: Draft; setDraft: (draft: Draft) => void; nodes: Node[]; onClose: () => void; onSaved: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const hostNodes = draft.nodes.some((id) => id !== "panel");
  const save = async () => {
    setBusy(true);
    try {
      const payload = { name: draft.name, spec: draft.spec, nodes: draft.nodes, interval: draft.interval, rules: draft.rules, enabled: draft.enabled, site: draft.site };
      const response = draft.id ? await v8Api.updateProbeCheck(draft.id, payload) : await v8Api.createProbeCheck(payload);
      if (!response.success) throw new Error(t("core.operationFailed"));
      toast(draft.id ? tx("已保存", "Saved") : tx("已创建，马上开始第一次检测", "Created; the first probe runs shortly"));
      onSaved();
    } catch (error) {
      toast(tx("保存失败", "Could not save"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const rule = (patch: Partial<Rules>) => setDraft({ ...draft, rules: { ...draft.rules, ...patch } });
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-h-[90vh] max-w-2xl grid-cols-[minmax(0,1fr)] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{draft.id ? tx("编辑定时拨测", "Edit probe") : tx("新建定时拨测", "New scheduled probe")}</DialogTitle>
          <DialogDescription>{tx("按频率从选中的节点检测，连续失败、变慢或证书快到期时通过「设置 → 通知」里订阅了「拨测告警」的渠道通知你。", "Probes from the chosen nodes on a schedule; failures, slowness and expiring certificates are sent to the channels subscribed to probe alerts in Settings → Notifications.")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <input className={inputClass} value={draft.name} placeholder={tx("名称，例如 官网首页", "Name, e.g. Home page")} onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
          <SpecFields scheduled spec={draft.spec} setSpec={(spec) => setDraft({ ...draft, spec })} />
          <div className="space-y-1.5"><p className="text-xs text-muted-foreground">{tx("检测节点", "Nodes")}</p><NodePicker nodes={nodes} value={draft.nodes} onChange={(value) => setDraft({ ...draft, nodes: value.length ? value : ["panel"] })} /></div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs text-muted-foreground">{tx("检测频率", "Every")}
              <select className={inputClass} value={draft.interval} onChange={(event) => setDraft({ ...draft, interval: Number(event.target.value) })}>
                {INTERVALS.filter((value) => !hostNodes || value >= 60).map((value) => <option key={value} value={value}>{intervalLabel(value, tx)}</option>)}
              </select>
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{tx("连续失败几次告警", "Alert after failures")}
              <select className={inputClass} value={draft.rules.failCount} onChange={(event) => rule({ failCount: Number(event.target.value) })}>{[1, 2, 3, 5].map((value) => <option key={value} value={value}>{tx("{n} 次", "{n}", { n: value })}</option>)}</select>
            </label>
            {draft.nodes.length > 1 && (
              <label className="space-y-1 text-xs text-muted-foreground">{tx("几个节点失败算一次失败", "A run fails when")}
                <select className={inputClass} value={draft.rules.quorum} onChange={(event) => rule({ quorum: event.target.value })}>
                  <option value="majority">{tx("多数节点失败（推荐，避免单点误报）", "Most nodes fail (recommended)")}</option>
                  <option value="any">{tx("任一节点失败", "Any node fails")}</option>
                  <option value="all">{tx("全部节点失败", "All nodes fail")}</option>
                </select>
              </label>
            )}
            {draft.spec.kind !== "dns" && (
              <label className="space-y-1 text-xs text-muted-foreground">{tx("响应超过（毫秒）视为变慢，留空不检查", "Slow above (ms), empty = off")}
                <input className={inputClass} inputMode="numeric" value={draft.rules.latencyMs || ""} onChange={(event) => rule({ latencyMs: Number(event.target.value) || 0 })} />
              </label>
            )}
            {(draft.spec.kind === "ssl" || draft.spec.kind === "http" && draft.spec.target.startsWith("https://")) && (
              <label className="space-y-1 text-xs text-muted-foreground">{tx("证书剩余天数少于时提醒", "Warn when the certificate expires within (days)")}
                <input className={inputClass} inputMode="numeric" value={draft.rules.certDays || ""} onChange={(event) => rule({ certDays: Number(event.target.value) || 0 })} />
              </label>
            )}
          </div>
          {hostNodes && <p className="text-xs text-muted-foreground">{tx("主机节点通过主机连接执行 curl / ping / dig / openssl 等命令，频率最快 1 分钟一次；主机上缺少命令时该节点会报告原因。", "Host nodes run curl / ping / dig / openssl over the host connection, at most once a minute; a missing command is reported by the node.")}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={onClose} disabled={busy}>{t("common.cancel")}</Button>
            <Button onClick={() => void save()} disabled={busy || !draft.spec.target}>{busy && <RefreshCw className="h-4 w-4 animate-spin" />}{tx("保存", "Save")}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

/** 48 most recent runs: bar height = response time, red = failed. */
function RunBars({ recent }: { recent?: number[] }) {
  const values = recent || [];
  const maximum = Math.max(1, ...values.filter((value) => value > 0));
  return (
    <div className="flex h-6 items-end gap-px" aria-hidden>
      {values.map((value, index) => <span key={index} className={cn("w-1 rounded-sm", value < 0 ? "h-full bg-destructive/80" : "bg-success/70")} style={value < 0 ? undefined : { height: `${Math.max(15, (value / maximum) * 100)}%` }} />)}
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
        {[0, 0.5, 1].map((f) => <g key={f}><line x1={pad} x2={width - 8} y1={y(vmax * f)} y2={y(vmax * f)} stroke="currentColor" className="text-border" strokeDasharray="3 3" /><text x={pad - 4} y={y(vmax * f) + 4} textAnchor="end" className="fill-muted-foreground text-[10px]">{fmtMs(vmax * f)}</text></g>)}
        {keys.map((key, index) => {
          const line = series[key].filter((p) => p.ok).map((p, i) => `${i ? "L" : "M"}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join(" ");
          return <g key={key}><path d={line} fill="none" stroke={SERIES[index % SERIES.length]} strokeWidth={1.5} />{series[key].filter((p) => !p.ok).map((p, i) => <line key={i} x1={x(p.t)} x2={x(p.t)} y1={y(vmax)} y2={y(0)} stroke="var(--destructive, #ef4444)" strokeOpacity={0.35} />)}</g>;
        })}
        <text x={pad} y={height - 4} className="fill-muted-foreground text-[10px]">{new Date(t0).toLocaleString()}</text>
        <text x={width - 8} y={height - 4} textAnchor="end" className="fill-muted-foreground text-[10px]">{new Date(t1).toLocaleString()}</text>
      </svg>
      <div className="flex flex-wrap gap-3 text-xs text-muted-foreground">
        {keys.map((key, index) => <span key={key} className="flex items-center gap-1.5"><span className="h-2 w-3 rounded-sm" style={{ background: SERIES[index % SERIES.length] }} />{names[key] || key}</span>)}
        <span className="flex items-center gap-1.5"><span className="h-3 w-0.5 bg-destructive/50" />{tx("失败", "Failed")}</span>
      </div>
    </div>
  );
}

function incidentLabel(kind: string, tx: Tx) {
  return ({ down: tx("无法访问", "Down"), slow: tx("响应变慢", "Slow"), cert: tx("证书将到期", "Certificate expiring") } as Record<string, string>)[kind] || kind;
}

function durationText(from: string, to: string | undefined, tx: Tx) {
  const seconds = Math.max(0, Math.round(((to ? new Date(to).getTime() : Date.now()) - new Date(from).getTime()) / 1000));
  if (seconds < 60) return tx("{n} 秒", "{n}s", { n: seconds });
  if (seconds < 3600) return tx("{n} 分钟", "{n} min", { n: Math.round(seconds / 60) });
  if (seconds < 86400) return tx("{n} 小时", "{n} h", { n: (seconds / 3600).toFixed(1) });
  return tx("{n} 天", "{n} d", { n: (seconds / 86400).toFixed(1) });
}

function CheckDetail({ checkId, nodes, onClose }: { checkId: string; nodes: Node[]; onClose: () => void }) {
  const { t, tx } = useI18n();
  const [range, setRange] = useState<"24h" | "7d" | "30d">("24h");
  const detail = useV8Query((signal) => v8Api.getProbeCheck(checkId, { query: `?range=${range}`, signal }).then((response) => { if (!response.success) throw new Error(t("core.operationFailed")); return response.detail as Detail; }), [checkId, range], { passSignal: true, dedupKey: `probe-detail-${checkId}-${range}` });
  const names = useMemo(() => Object.fromEntries(nodes.map((node) => [node.id, node.name])), [nodes]);
  const series = useMemo(() => {
    const data = detail.data;
    const out: Record<string, Array<{ t: number; v: number; ok: boolean }>> = {};
    if (!data) return out;
    if (data.results) for (const result of data.results) { if (result.node === "*") continue; (out[result.node] ||= []).push({ t: new Date(result.at).getTime(), v: result.latencyMs, ok: result.ok }); }
    if (data.hourly) for (const bucket of data.hourly) { if (bucket.node === "*") continue; (out[bucket.node] ||= []).push({ t: new Date(bucket.hour).getTime(), v: bucket.avgMs, ok: bucket.ok > 0 }); }
    return out;
  }, [detail.data]);
  const data = detail.data;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[92vh] max-w-4xl grid-cols-[minmax(0,1fr)] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex flex-wrap items-center gap-2">{data?.name || "…"}{data && stateBadge(data, tx)}</DialogTitle>
          <DialogDescription className="break-all font-mono">{data ? `${kindLabel(data.spec.kind, tx)} · ${data.spec.target}${data.spec.port ? `:${data.spec.port}` : ""} · ${intervalLabel(data.interval, tx)}` : ""}</DialogDescription>
        </DialogHeader>
        {data && (
          <div className="space-y-5">
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              {[[tx("24 小时可用率", "24h availability"), pct(data.availability24h)], [tx("7 天", "7 days"), pct(data.availability7d)], [tx("30 天", "30 days"), pct(data.availability30d)], [tx("24 小时平均响应", "24h average"), fmtMs(data.avgMs24h)]].map(([label, value]) => <div key={label} className="rounded-lg border p-3"><p className="text-xs text-muted-foreground">{label}</p><p className="mt-1 text-lg font-semibold tabular-nums">{value}</p></div>)}
            </div>
            {data.certNotice && <p className="rounded-lg bg-warning/10 px-3 py-2 text-sm text-warning">{data.certNotice}</p>}
            <div className="space-y-2">
              <div className="flex items-center gap-2">
                <p className="text-sm font-medium">{tx("响应时间", "Response time")}</p>
                <div className="ml-auto inline-flex gap-0.5 rounded-lg bg-muted p-0.5">{(["24h", "7d", "30d"] as const).map((value) => <button key={value} type="button" onClick={() => setRange(value)} className={cn("h-7 rounded-md px-2.5 text-xs", range === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{value}</button>)}</div>
              </div>
              <LatencyChart series={series} names={names} />
              {range !== "24h" && <p className="text-xs text-muted-foreground">{tx("7 天和 30 天按小时汇总，显示每小时平均值。", "7 and 30 days show hourly averages.")}</p>}
            </div>
            <div className="space-y-2"><p className="text-sm font-medium">{tx("各节点最近一次结果", "Latest result per node")}</p>{data.latest.length ? <ResultTable kind={data.spec.kind} results={data.latest} /> : <p className="text-sm text-muted-foreground">{tx("还没有运行", "Not run yet")}</p>}</div>
            <div className="space-y-2">
              <p className="text-sm font-medium">{tx("故障记录", "Incidents")}</p>
              {data.incidents.length ? <IncidentList incidents={data.incidents} /> : <p className="text-sm text-muted-foreground">{tx("没有故障", "No incidents")}</p>}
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

export function ProbePage() {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [view, setView] = useState<"checks" | "test" | "incidents">("checks");
  const nodes = useV8Query((signal) => v8Api.getProbeNodes({ signal }).then((response) => (response.nodes || []) as Node[]), [], { passSignal: true, dedupKey: "probe-nodes" });
  const [tick, setTick] = useState(0);
  const checks = useV8Query((signal) => v8Api.listProbeChecks({ signal }).then((response) => { if (!response.success) throw new Error(t("core.operationFailed")); return response; }), [tick], { passSignal: true, dedupKey: `probe-checks-${tick}` });
  const [draft, setDraft] = useState<Draft | null>(null);
  const [detailId, setDetailId] = useState("");
  const [busy, setBusy] = useState("");
  useEffect(() => { const timer = window.setInterval(() => setTick((value) => value + 1), 30000); return () => window.clearInterval(timer); }, []);
  // The website page links here with ?add=<url>&site=<domain>.
  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const add = params.get("add");
    if (!add) return;
    setDraft(newDraft({ kind: "http", target: add }, ["panel"], params.get("site") || undefined));
    const url = new URL(window.location.href);
    url.searchParams.delete("add");
    url.searchParams.delete("site");
    window.history.replaceState(window.history.state, "", url.toString());
  }, []);
  const list = (checks.data?.checks || []) as ProbeCheck[];
  const incidents = (checks.data?.incidents || []) as Incident[];
  const nodeList = nodes.data || [];
  const counts = { up: list.filter((c) => c.enabled && c.state === "up").length, down: list.filter((c) => c.enabled && c.state === "down").length, slow: list.filter((c) => c.enabled && c.state === "slow").length };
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
  const update = (check: ProbeCheck, patch: Partial<Draft> & { mutedUntil?: string }) => v8Api.updateProbeCheck(check.id, { name: check.name, spec: check.spec, nodes: check.nodes, interval: check.interval, rules: check.rules, enabled: check.enabled, site: check.site, mutedUntil: check.mutedUntil, ...patch });
  const names = Object.fromEntries(list.map((check) => [check.id, check.name]));
  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end gap-3">
        <div className="min-w-0">
          <h2 className="text-xl font-semibold tracking-tight">{tx("拨测", "Probes")}</h2>
          <p className="mt-1 text-sm text-muted-foreground">{tx("从面板服务器和你的主机检测网站、端口、解析和证书；定时拨测出现故障、变慢或证书快到期时告警。", "Check sites, ports, DNS and certificates from the panel and your hosts; scheduled probes alert on outages, slowness and expiring certificates.")}</p>
        </div>
        <div className="ml-auto flex gap-2">
          <Button variant="outline" size="sm" onClick={() => setTick((value) => value + 1)}><RefreshCw className={cn("h-4 w-4", checks.loading && "animate-spin")} />{t("common.refresh")}</Button>
          <Button size="sm" onClick={() => setDraft(newDraft())}><Plus className="h-4 w-4" />{tx("新建定时拨测", "New probe")}</Button>
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <div role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">
          {([["checks", tx("定时拨测 ({n})", "Scheduled ({n})", { n: list.length })], ["test", tx("立即检测", "Probe now")], ["incidents", tx("故障记录", "Incidents")]] as const).map(([value, label]) => <button key={value} type="button" role="tab" aria-selected={view === value} onClick={() => setView(value)} className={cn("h-8 rounded-md px-4 text-sm", view === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{label}</button>)}
        </div>
        {list.length > 0 && <p className="text-xs text-muted-foreground"><span className="text-success">{tx("正常 {n}", "{n} up", { n: counts.up })}</span> · <span className={counts.down ? "text-destructive" : ""}>{tx("故障 {n}", "{n} down", { n: counts.down })}</span> · <span className={counts.slow ? "text-warning" : ""}>{tx("变慢 {n}", "{n} slow", { n: counts.slow })}</span></p>}
      </div>

      {view === "test" && <QuickTest nodes={nodeList} onSave={(spec, nodeIds) => setDraft(newDraft(spec, nodeIds))} />}

      {view === "incidents" && (incidents.length ? <IncidentList incidents={incidents} names={names} /> : <p className="rounded-xl border p-8 text-center text-sm text-muted-foreground">{tx("还没有故障记录", "No incidents yet")}</p>)}

      {view === "checks" && (
        checks.error ? <p className="text-sm text-destructive">{errorMessage(checks.error, t)}</p> : !list.length ? (
          <Card><CardContent className="space-y-3 py-10 text-center">
            <Radar className="mx-auto h-8 w-8 text-muted-foreground" />
            <p className="text-sm text-muted-foreground">{tx("还没有定时拨测。可以先「立即检测」看看结果，再一键设为定时拨测。", "No scheduled probes yet. Try \"Probe now\" first, then schedule it in one click.")}</p>
            <div className="flex justify-center gap-2"><Button variant="outline" onClick={() => setView("test")}>{tx("立即检测", "Probe now")}</Button><Button onClick={() => setDraft(newDraft())}><Plus className="h-4 w-4" />{tx("新建定时拨测", "New probe")}</Button></div>
          </CardContent></Card>
        ) : (
          <div className="divide-y rounded-xl border bg-card">
            {list.map((check) => {
              const muted = check.mutedUntil && new Date(check.mutedUntil).getTime() > Date.now();
              return (
                <div key={check.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
                  <button type="button" className="min-w-[14rem] flex-1 text-left" onClick={() => setDetailId(check.id)}>
                    <p className="flex flex-wrap items-center gap-2 text-sm font-medium">{stateBadge(check, tx)}<span className="truncate">{check.name}</span>{muted && <BellOff className="h-3.5 w-3.5 text-muted-foreground" />}</p>
                    <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">{kindLabel(check.spec.kind, tx)} · {check.spec.target}{check.spec.port ? `:${check.spec.port}` : ""} · {tx("{n} 个节点", "{n} nodes", { n: check.nodes.length })} · {intervalLabel(check.interval, tx)}</p>
                    {check.lastSummary && <p className={cn("mt-0.5 truncate text-xs", check.state === "down" ? "text-destructive" : "text-muted-foreground")} title={check.lastSummary}>{check.lastSummary}{check.certNotice ? ` · ${check.certNotice}` : ""}</p>}
                  </button>
                  <div className="w-52 max-w-full overflow-hidden"><RunBars recent={check.recent} /></div>
                  <div className="w-28 text-right text-xs tabular-nums"><p className="font-medium">{pct(check.availability24h)}</p><p className="text-muted-foreground">{fmtMs(check.avgMs24h)}</p></div>
                  <div className="flex gap-1">
                    <Button size="sm" variant="ghost" title={tx("立即检测", "Run now")} disabled={busy === check.id} onClick={() => void act(check.id, () => v8Api.runProbeCheck(check.id), tx("已完成检测", "Probed"))}><Play className="h-3.5 w-3.5" /></Button>
                    <Button size="sm" variant="ghost" title={tx("编辑", "Edit")} onClick={() => setDraft({ id: check.id, name: check.name, spec: check.spec, nodes: check.nodes, interval: check.interval, rules: check.rules, enabled: check.enabled, site: check.site })}><Pencil className="h-3.5 w-3.5" /></Button>
                    <Button size="sm" variant="ghost" title={muted ? tx("恢复告警", "Unmute") : tx("静默 24 小时", "Mute 24h")} onClick={() => void act(check.id, () => update(check, { mutedUntil: muted ? "" : new Date(Date.now() + 86400000).toISOString() }), muted ? tx("已恢复告警", "Alerts on") : tx("24 小时内不发告警", "Muted for 24 hours"))}>{muted ? <Bell className="h-3.5 w-3.5" /> : <BellOff className="h-3.5 w-3.5" />}</Button>
                    <Button size="sm" variant="ghost" title={check.enabled ? tx("停用", "Pause") : tx("启用", "Resume")} onClick={() => void act(check.id, () => update(check, { enabled: !check.enabled }), check.enabled ? tx("已停用", "Paused") : tx("已启用", "Resumed"))}>{check.enabled ? <Pause className="h-3.5 w-3.5" /> : <Play className="h-3.5 w-3.5 text-success" />}</Button>
                    <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" title={tx("删除", "Delete")} onClick={() => { if (window.confirm(tx("删除「{n}」及其全部历史数据？", "Delete \"{n}\" and its history?", { n: check.name }))) void act(check.id, () => v8Api.deleteProbeCheck(check.id), tx("已删除", "Deleted")); }}><Trash2 className="h-3.5 w-3.5" /></Button>
                  </div>
                </div>
              );
            })}
          </div>
        )
      )}

      {draft && <CheckEditor draft={draft} setDraft={setDraft} nodes={nodeList} onClose={() => setDraft(null)} onSaved={() => { setDraft(null); setView("checks"); setTick((value) => value + 1); }} />}
      {detailId && <CheckDetail checkId={detailId} nodes={nodeList} onClose={() => setDetailId("")} />}
    </div>
  );
}
