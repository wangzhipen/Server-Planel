import { useEffect, useState } from "react";
import { ExternalLink, Globe2, Radar, RefreshCw, Settings2, ShieldAlert, Zap } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage, responseError } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { AssertionEditor, StepResults, StepsEditor, type Assertion, type Step } from "./probe-api";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

export type Tx = ReturnType<typeof useI18n>["tx"];
export type Kind = "http" | "ping" | "tcp" | "udp" | "ws" | "grpc" | "dns" | "ssl" | "domain" | "heartbeat" | "trace" | "pollution" | "icp" | "ip";
export type ProbeSpec = { kind: Kind; target: string; port?: number; method?: string; headers?: string[]; body?: string; noRedirect?: boolean; expectStatus?: string; keyword?: string; keywordAbsent?: boolean; insecureSkipVerify?: boolean; resolveIp?: string; graceSec?: number; recordType?: string; dnsServer?: string; expect?: string[]; count?: number; timeout?: number; allowPrivate?: boolean; assertions?: Assertion[]; steps?: Step[] };
export type ProbeNode = { id: string; name: string; kind: string; online: boolean; group?: string; limit?: number; detail?: string };
export type ProbeResult = { node: string; nodeName: string; at: string; ok: boolean; latencyMs: number; code?: number; error?: string; detail?: Record<string, unknown>; certDays?: number; skipped?: boolean };
export type Summary = { nodes: number; ok: number; failed: number; skipped?: number; fastest?: string; slowest?: string; minMs: number; avgMs: number; maxMs: number; medianMs: number; p95Ms?: number; p99Ms?: number };
export type Hop = { hop: number; address: string; sent?: number; received?: number; lossPercent?: number; minMs?: number; avgMs?: number; maxMs?: number; ms?: number; location?: string; network?: string };

export const inputClass = "h-9 w-full rounded-lg border bg-background px-3 text-sm";
/** Kinds that only make sense once, not on a schedule. */
export const ONE_OFF: Kind[] = ["trace", "icp", "ip"];
/** Kinds the panel answers alone (third-party lookups or passive heartbeats). */
export const PANEL_ONLY: Kind[] = ["icp", "ip", "domain", "heartbeat"];
const PUBLIC_UNSUPPORTED: Kind[] = ["pollution", "icp", "ip", "ws", "udp", "grpc", "domain", "heartbeat"];

export function kindLabel(kind: string, tx: Tx) {
  return ({ http: tx("网站", "Website"), ping: "PING", tcp: "TCP", udp: "UDP", ws: "WebSocket", grpc: "gRPC", dns: "DNS", ssl: tx("SSL 证书", "SSL"), domain: tx("域名到期", "Domain RDAP"), heartbeat: tx("心跳监控", "Heartbeat"), trace: tx("路由追踪", "Traceroute"), pollution: tx("DNS 污染", "DNS poisoning"), icp: tx("ICP 备案", "ICP filing"), ip: tx("IP 归属", "IP location") } as Record<string, string>)[kind] || kind;
}

export function fmtMs(value?: number) {
  if (value === undefined || value === null || Number.isNaN(value)) return "—";
  return value >= 1000 ? `${(value / 1000).toFixed(2)} s` : `${value.toFixed(value < 10 ? 1 : 0)} ms`;
}

/** An average over successful samples; 0 means there were none. */
export function averageMs(value?: number) {
  return value && value > 0 ? fmtMs(value) : "—";
}

export function pct(value: number) {
  return value < 0 ? "—" : `${value >= 99.995 ? "100" : value.toFixed(2)}%`;
}

/** Headline numbers of one node's answer, by kind. */
export function resultFacts(kind: string, result: ProbeResult, tx: Tx): string[] {
  const d = result.detail || {};
  const n = (key: string) => (typeof d[key] === "number" ? (d[key] as number) : undefined);
  const list = (key: string) => (Array.isArray(d[key]) ? (d[key] as string[]) : []);
  switch (kind) {
    case "http": return [result.code ? `HTTP ${result.code}` : "", n("dnsMs") !== undefined ? `DNS ${fmtMs(n("dnsMs"))}` : "", n("connectMs") !== undefined ? tx("连接 {v}", "connect {v}", { v: fmtMs(n("connectMs")) }) : "", n("tlsMs") ? `TLS ${fmtMs(n("tlsMs"))}` : "", n("ttfbMs") !== undefined ? tx("首字节 {v}", "TTFB {v}", { v: fmtMs(n("ttfbMs")) }) : "", n("bytes") !== undefined ? `${Math.round((n("bytes") || 0) / 1024)} KB` : "", n("speedKBs") ? `${n("speedKBs")} KB/s` : "", d.remote ? String(d.remote) : "", d.chainWarning ? String(d.chainWarning) : "", d.note ? String(d.note) : ""].filter(Boolean);
    case "ws": return [tx("握手 {v}", "handshake {v}", { v: fmtMs(result.latencyMs) }), d.remote ? String(d.remote) : "", d.reply ? tx("回复：{v}", "reply: {v}", { v: String(d.reply) }) : ""].filter(Boolean);
    case "udp": return [tx("延迟 {v}", "rtt {v}", { v: fmtMs(result.latencyMs) }), d.remote ? String(d.remote) : "", d.note ? String(d.note) : ""].filter(Boolean);
    case "grpc": return [d.protocol ? String(d.protocol) : "", d.grpcStatus !== undefined ? `grpc-status=${String(d.grpcStatus)}` : "", fmtMs(result.latencyMs)].filter(Boolean);
    case "domain": return [result.certDays !== undefined ? tx("剩余 {n} 天", "{n} days left", { n: result.certDays }) : "", d.domainExpires ? String(d.domainExpires).slice(0, 10) : ""].filter(Boolean);
    case "heartbeat": return [d.ageSec !== undefined ? tx("距上次上报 {n}s", "last beat {n}s ago", { n: String(d.ageSec) }) : "", d.sourceIp ? String(d.sourceIp) : "", d.status ? String(d.status) : ""].filter(Boolean);
    case "ping": return [d.lossPercent !== undefined ? tx("丢包 {v}%", "loss {v}%", { v: String(d.lossPercent) }) : "", n("minMs") !== undefined ? tx("最小 {a} / 平均 {b} / 最大 {c}", "min {a} / avg {b} / max {c}", { a: fmtMs(n("minMs")), b: fmtMs(n("avgMs")), c: fmtMs(n("maxMs")) }) : "", d.address ? String(d.address) : ""].filter(Boolean);
    case "tcp": return [tx("连接 {v}", "connect {v}", { v: fmtMs(result.latencyMs) }), d.remote ? String(d.remote) : ""].filter(Boolean);
    case "dns": return [list("answers").join(", "), d.server ? tx("服务器 {v}", "server {v}", { v: String(d.server) }) : ""].filter(Boolean);
    case "ssl": return [d.issuer ? tx("颁发者 {v}", "issuer {v}", { v: String(d.issuer) }) : "", result.certDays !== undefined ? tx("剩余 {n} 天", "{n} days left", { n: result.certDays }) : "", d.notAfter ? String(d.notAfter).slice(0, 10) : "", d.tls ? String(d.tls) : "", d.chainWarning ? String(d.chainWarning) : ""].filter(Boolean);
    case "trace": return [tx("{n} 跳", "{n} hops", { n: Array.isArray(d.hops) ? (d.hops as unknown[]).length : 0 }), d.address ? String(d.address) : "", d.reached === false ? tx("未到达目标", "target not reached") : ""].filter(Boolean);
    case "pollution": return result.ok ? [tx("未发现污染", "No forged answers"), list("real").length ? tx("解析 {v}", "resolves to {v}", { v: list("real").join(", ") }) : "", d.note ? String(d.note) : ""].filter(Boolean) : [list("forged").length ? tx("伪造地址 {v}", "forged {v}", { v: list("forged").join(", ") }) : "", list("real").length ? tx("真实地址 {v}", "real {v}", { v: list("real").join(", ") }) : ""].filter(Boolean);
    case "icp": return [d.icp ? String(d.icp) : "", d.police ? String(d.police) : "", d.url ? String(d.url) : ""].filter(Boolean);
    case "ip": return (Array.isArray(d.ips) ? (d.ips as Array<Record<string, string>>) : []).map((row) => [row.ip, row.location, row.network].filter(Boolean).join(" "));
  }
  return [];
}

export function NodePicker({ nodes, value, onChange, kind }: { nodes: ProbeNode[]; value: string[]; onChange: (value: string[]) => void; kind?: Kind }) {
  const { tx } = useI18n();
  if (kind && PANEL_ONLY.includes(kind)) return <p className="text-xs text-muted-foreground">{tx("这项查询只从面板服务器发起。", "This lookup runs from the panel only.")}</p>;
  const own = nodes.filter((node) => node.kind !== "public");
  const shared = kind && PUBLIC_UNSUPPORTED.includes(kind) ? [] : nodes.filter((node) => node.kind === "public");
  const chip = (node: ProbeNode) => {
    const on = value.includes(node.id);
    return (
      <PlainButton key={node.id} type="button" title={node.detail} onClick={() => onChange(on ? value.filter((id) => id !== node.id) : [...value, node.id])} className={cn("h-8 rounded-full border px-3 text-xs transition-colors", on ? "border-primary bg-primary/10 text-primary" : "text-muted-foreground hover:text-foreground")}>
        {node.name}{node.kind === "host" && node.group ? ` · ${node.group}` : ""}{node.kind === "public" && node.limit ? ` ×${node.limit}` : ""}
      </PlainButton>
    );
  };
  const allOwn = own.every((node) => value.includes(node.id));
  return (
    <div className="space-y-1.5">
      <div className="flex flex-wrap items-center gap-1.5">
        {own.map(chip)}
        <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => onChange(allOwn ? ["panel"] : [...new Set([...value, ...own.map((node) => node.id)])])}>{allOwn ? tx("只用面板", "Panel only") : tx("全选我的节点", "All my nodes")}</PlainButton>
      </div>
      {shared.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-xs text-muted-foreground">{tx("公共节点", "Public")}</span>
          {shared.map(chip)}
        </div>
      )}
    </div>
  );
}

export function SpecFields({ spec, setSpec, scheduled }: { spec: ProbeSpec; setSpec: (spec: ProbeSpec) => void; scheduled?: boolean }) {
  const { tx } = useI18n();
  const [advanced, setAdvanced] = useState(Boolean(spec.headers?.length || spec.body || spec.noRedirect || spec.insecureSkipVerify || spec.resolveIp));
  const [checks, setChecks] = useState(Boolean(spec.assertions?.length || spec.steps?.length));
  const kinds: Kind[] = scheduled ? ["http", "ws", "ping", "tcp", "udp", "grpc", "dns", "ssl", "domain", "heartbeat", "pollution"] : ["http", "ws", "ping", "tcp", "udp", "grpc", "dns", "ssl", "domain", "trace", "pollution", "icp", "ip"];
  const placeholder = { http: "https://www.example.com/", ws: "wss://ws.example.com/socket", ping: tx("域名或 IP", "Domain or IP"), tcp: tx("主机，例如 db.example.com", "Host, e.g. db.example.com"), udp: tx("主机，例如 dns.example.com", "Host, e.g. dns.example.com"), grpc: "https://api.example.com:443", dns: "example.com", ssl: "www.example.com", domain: "example.com", heartbeat: tx("任务标识（如 nightly-backup）", "Job label (e.g. nightly-backup)"), trace: tx("域名或 IP", "Domain or IP"), pollution: "www.example.com", icp: "www.example.com", ip: tx("IP 或域名", "IP or domain") }[spec.kind];
  const hint = { pollution: tx("向境外地址发 DNS 查询，识别被伪造的解析结果。需要从中国大陆的节点检测才有意义。", "Queries resolvers abroad to spot forged DNS answers; meaningful from nodes in mainland China."), icp: tx("读取网站首页声明的备案号，可到工信部核实。", "Reads the filing number the home page declares; verify it at MIIT."), ip: tx("查询 IP 的国家、地区、城市和运营商（数据来自 ip-api.com）。", "Country, region, city and network of an IP (data from ip-api.com)."), domain: tx("通过 RDAP 查询域名注册到期时间，到期前自动告警。", "Queries RDAP for domain registration expiry and alerts before renewal."), heartbeat: tx("保存后生成专属 Push URL，由定时任务/备份脚本定期请求；超过「频率 + 宽限期」未收到上报即告警。", "Issues a unique Push URL for cron/backup jobs to ping; alerts if missed past interval + grace.") } as Partial<Record<Kind, string>>;
  return (
    <div className="space-y-3">
      <div role="tablist" className="inline-flex flex-wrap gap-0.5 rounded-lg bg-muted p-0.5">
        {kinds.map((kind) => (
          <PlainButton key={kind} type="button" role="tab" aria-selected={spec.kind === kind} onClick={() => setSpec({ ...spec, kind, port: kind === "tcp" || kind === "udp" ? spec.port || 443 : kind === "ssl" ? 443 : kind === "grpc" ? spec.port || 443 : undefined, target: kind === "heartbeat" ? (spec.target || "heartbeat") : spec.target })} className={cn("h-8 rounded-md px-3 text-sm", spec.kind === kind ? "bg-card font-medium shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{kindLabel(kind, tx)}</PlainButton>
        ))}
      </div>
      {hint[spec.kind] && <p className="text-xs text-muted-foreground">{hint[spec.kind]}</p>}
      <div className="flex flex-wrap gap-2">
        <Input className={cn(inputClass, "min-w-[240px] flex-1 font-mono")} value={spec.target} placeholder={placeholder} onChange={(event) => setSpec({ ...spec, target: event.target.value.trim() })} />
        {(spec.kind === "tcp" || spec.kind === "udp" || spec.kind === "ssl" || spec.kind === "grpc") && <Input className={`w-auto ${cn(inputClass, "w-24")}`} inputMode="numeric" value={spec.port || ""} placeholder={tx("端口", "Port")} onChange={(event) => setSpec({ ...spec, port: Number(event.target.value) || undefined })} />}
        {spec.kind === "heartbeat" && <Input className={`w-auto ${cn(inputClass, "w-36")}`} inputMode="numeric" value={spec.graceSec || ""} placeholder={tx("宽限期(秒,默认60)", "Grace (sec, 60)")} onChange={(event) => setSpec({ ...spec, graceSec: Number(event.target.value) || undefined })} />}
        {spec.kind === "dns" && (
          <>
            <Select className={`w-auto ${cn(inputClass, "w-24")}`} value={spec.recordType || "A"} onChange={(event) => setSpec({ ...spec, recordType: event.target.value })}>{["A", "AAAA", "CNAME", "MX", "TXT", "NS"].map((type) => <option key={type}>{type}</option>)}</Select>
            <Input className={`w-auto ${cn(inputClass, "w-40 font-mono")}`} value={spec.dnsServer || ""} placeholder={tx("DNS 服务器（可选）", "DNS server (optional)")} onChange={(event) => setSpec({ ...spec, dnsServer: event.target.value.trim() })} />
          </>
        )}
      </div>
      {(spec.kind === "ws" || spec.kind === "udp") && (
        <div className="grid gap-2 sm:grid-cols-2">
          <Input className={`w-auto ${inputClass}`} value={spec.body || ""} placeholder={tx("可选：连接后发送的探针消息", "Optional probe payload to send")} onChange={(event) => setSpec({ ...spec, body: event.target.value })} />
          <Input className={`w-auto ${inputClass}`} value={spec.keyword || ""} placeholder={tx("可选：期望响应包含的关键字", "Optional expected reply keyword")} onChange={(event) => setSpec({ ...spec, keyword: event.target.value })} />
        </div>
      )}
      {(spec.kind === "ws" || spec.kind === "grpc") && (
        <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={Boolean(spec.insecureSkipVerify)} onChange={(event) => setSpec({ ...spec, insecureSkipVerify: event.target.checked })} />{tx("跳过自签名 TLS 证书校验", "Skip self-signed TLS certificate verification")}</label>
      )}
      {spec.kind === "http" && (
        <div className="space-y-2">
          <div className="grid gap-2 sm:grid-cols-3">
            <Select className={`w-auto ${inputClass}`} value={spec.method || "GET"} onChange={(event) => setSpec({ ...spec, method: event.target.value })}><option value="GET">GET</option><option value="HEAD">HEAD</option><option value="POST">POST</option><option value="PUT">PUT</option><option value="PATCH">PATCH</option><option value="DELETE">DELETE</option><option value="OPTIONS">OPTIONS</option></Select>
            <Input className={`w-auto ${inputClass}`} value={spec.expectStatus || ""} placeholder={tx("预期状态码，默认 2xx,3xx", "Expected status, default 2xx,3xx")} onChange={(event) => setSpec({ ...spec, expectStatus: event.target.value })} />
            <Input className={`w-auto ${inputClass}`} value={spec.keyword || ""} placeholder={tx("页面关键字（可选）", "Page keyword (optional)")} onChange={(event) => setSpec({ ...spec, keyword: event.target.value })} />
          </div>
          {spec.keyword ? <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={Boolean(spec.keywordAbsent)} onChange={(event) => setSpec({ ...spec, keywordAbsent: event.target.checked })} />{tx("出现该关键字视为异常（用于检测挂马、错误页）", "Fail when the keyword appears (defacement, error pages)")}</label> : null}
          <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setAdvanced(!advanced)}>{advanced ? tx("收起高级选项", "Hide advanced") : tx("高级选项：请求头、Body、回源 IP、TLS、跳转", "Advanced: headers, body, origin IP, TLS, redirects")}</PlainButton>
          {advanced && (
            <div className="space-y-2 rounded-lg border p-3">
              <Input className={`w-auto ${inputClass} font-mono`} value={spec.resolveIp || ""} placeholder={tx("指定源站 IP（可选，绕过 CDN 直连并保留原域名 Host 与 SNI）", "Pin origin IP (optional; bypasses CDN while keeping Host & SNI)")} onChange={(event) => setSpec({ ...spec, resolveIp: event.target.value.trim() })} />
              <Textarea className="min-h-[64px] w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" value={(spec.headers || []).join("\n")} placeholder={tx("请求头，每行一个，例如\nAuthorization: Bearer xxx\nHost: www.example.com", "Headers, one per line, e.g.\nAuthorization: Bearer xxx\nHost: www.example.com")} onChange={(event) => setSpec({ ...spec, headers: event.target.value.split("\n") })} />
              {(spec.method === "POST" || spec.method === "PUT" || spec.method === "PATCH" || spec.method === "DELETE") && <Textarea className="min-h-[64px] w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" value={spec.body || ""} placeholder={tx("请求体内容（默认按 JSON 发送，可在请求头里改 Content-Type）", "Request body (sent as JSON unless Content-Type header specifies otherwise)")} onChange={(event) => setSpec({ ...spec, body: event.target.value })} />}
              <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={Boolean(spec.noRedirect)} onChange={(event) => setSpec({ ...spec, noRedirect: event.target.checked })} />{tx("不跟随跳转（检查第一个响应，例如确认 301 跳转是否正确）", "Do not follow redirects (judge the first response, e.g. a 301)")}</label>
              <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={Boolean(spec.insecureSkipVerify)} onChange={(event) => setSpec({ ...spec, insecureSkipVerify: event.target.checked })} />{tx("跳过自签名 TLS 证书校验（用于内网 HTTPS 测试）", "Skip self-signed TLS certificate verification")}</label>
            </div>
          )}
          <PlainButton type="button" className="ml-3 text-xs text-primary hover:underline" onClick={() => setChecks(!checks)}>{checks ? tx("收起 API 检查", "Hide API checks") : tx("API 检查：JSON 断言、多步骤（登录→取 token→调用）", "API checks: JSON assertions, multi-step (log in → token → call)")}{spec.assertions?.length || spec.steps?.length ? ` (${(spec.assertions?.length || 0) + (spec.steps?.length || 0)})` : ""}</PlainButton>
          {checks && (
            <div className="space-y-3 rounded-lg border p-3">
              <div className="space-y-1.5"><p className="text-xs font-medium">{tx("断言（对主请求的响应）", "Assertions on the main response")}</p><AssertionEditor value={spec.assertions || []} onChange={(assertions) => setSpec({ ...spec, assertions })} /></div>
              <div className="space-y-1.5"><p className="text-xs font-medium">{tx("前置步骤", "Steps before")}</p><StepsEditor value={spec.steps || []} onChange={(steps) => setSpec({ ...spec, steps })} /></div>
            </div>
          )}
        </div>
      )}
      {spec.kind === "dns" && <Input className={`w-auto ${inputClass}`} value={(spec.expect || []).join(", ")} placeholder={tx("预期解析值（可选，逗号分隔；不一致视为异常，可发现劫持或解析未生效）", "Expected answers (optional, comma separated; a mismatch reveals hijacking or stale records)")} onChange={(event) => setSpec({ ...spec, expect: event.target.value.split(",").map((value) => value.trim()).filter(Boolean) })} />}
      {!PANEL_ONLY.includes(spec.kind) && spec.kind !== "pollution" && <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={Boolean(spec.allowPrivate)} onChange={(event) => setSpec({ ...spec, allowPrivate: event.target.checked })} />{tx("允许面板访问内网 / 本机地址（默认禁止，防止被用来探测内网）", "Let the panel reach private / loopback addresses (off by default)")}</label>}
    </div>
  );
}

const HOP_FILTERS = ["all", "ok", "loss", "timeout"] as const;

function HopTable({ hops }: { hops: Hop[] }) {
  const { tx } = useI18n();
  const [filter, setFilter] = useState<(typeof HOP_FILTERS)[number]>("all");
  const shown = hops.filter((hop) => filter === "all" || (filter === "timeout" ? hop.address === "*" : filter === "loss" ? hop.address !== "*" && (hop.lossPercent || 0) > 0 : hop.address !== "*" && !(hop.lossPercent || 0)));
  const labels = { all: tx("全部", "All"), ok: tx("正常", "OK"), loss: tx("丢包", "Loss"), timeout: tx("超时", "Timeout") };
  return (
    <div className="mt-2 space-y-2">
      <div className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">{HOP_FILTERS.map((value) => <PlainButton key={value} type="button" onClick={() => setFilter(value)} className={cn("h-6 rounded-md px-2 text-xs", filter === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{labels[value]}</PlainButton>)}</div>
      <div className="overflow-x-auto">
        <table className="w-full min-w-[560px] text-xs">
          <thead className="text-muted-foreground"><tr className="text-left"><th className="py-1 pr-2 font-normal">#</th><th className="pr-2 font-normal">IP</th><th className="pr-2 font-normal">{tx("归属", "Location")}</th><th className="pr-2 text-right font-normal">{tx("丢包", "Loss")}</th><th className="pr-2 text-right font-normal">{tx("发/收", "Sent/recv")}</th><th className="pr-2 text-right font-normal">{tx("最快", "Min")}</th><th className="pr-2 text-right font-normal">{tx("平均", "Avg")}</th><th className="text-right font-normal">{tx("最慢", "Max")}</th></tr></thead>
          <tbody className="font-mono">
            {shown.map((hop) => (
              <tr key={hop.hop} className="border-t">
                <td className="py-1 pr-2 text-muted-foreground">{hop.hop}</td>
                <td className="pr-2">{hop.address}</td>
                <td className="max-w-[16rem] truncate pr-2 font-sans text-muted-foreground" title={[hop.location, hop.network].filter(Boolean).join(" · ")}>{[hop.location, hop.network].filter(Boolean).join(" · ") || (hop.address === "*" ? tx("无响应", "no reply") : "")}</td>
                <td className={cn("pr-2 text-right", (hop.lossPercent || 0) > 0 && hop.address !== "*" && "text-warning")}>{hop.lossPercent !== undefined ? `${hop.lossPercent}%` : ""}</td>
                <td className="pr-2 text-right text-muted-foreground">{hop.sent ? `${hop.sent}/${hop.received ?? 0}` : ""}</td>
                <td className="pr-2 text-right">{hop.minMs ? fmtMs(hop.minMs) : ""}</td>
                <td className="pr-2 text-right">{hop.avgMs || hop.ms ? fmtMs(hop.avgMs || hop.ms) : "*"}</td>
                <td className="text-right">{hop.maxMs ? fmtMs(hop.maxMs) : ""}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function PollutionDetail({ detail }: { detail: Record<string, unknown> }) {
  const { tx } = useI18n();
  const probes = Array.isArray(detail.probes) ? (detail.probes as Array<{ server: string; name: string; kind: string; forged?: boolean; error?: string; replies?: Array<{ ms: number; answers: string[]; rcode: string }> }>) : [];
  const kinds: Record<string, string> = { silent: tx("境外无 DNS 地址", "Silent address abroad"), foreign: tx("境外 DNS", "DNS abroad"), domestic: tx("国内 DNS", "Domestic DNS") };
  return (
    <div className="mt-2 space-y-1 text-xs">
      {probes.map((probe) => (
        <div key={probe.server} className="flex flex-wrap gap-x-3">
          <span className="w-28 text-muted-foreground">{kinds[probe.kind] || probe.kind}</span>
          <span className="w-32 font-mono">{probe.server}</span>
          <span className={cn("min-w-0 flex-1", probe.forged && "text-destructive")}>
            {probe.replies?.length ? probe.replies.map((reply) => `${fmtMs(reply.ms)} → ${reply.answers.length ? reply.answers.join(", ") : reply.rcode}`).join("；") : probe.kind === "silent" ? tx("无回复（正常）", "no reply (expected)") : probe.error || tx("无回复", "no reply")}
            {probe.forged ? tx("（伪造）", " (forged)") : ""}
          </span>
        </div>
      ))}
    </div>
  );
}

export function ResultTable({ kind, results }: { kind: string; results: ProbeResult[] }) {
  const { tx } = useI18n();
  const [open, setOpen] = useState<string>("");
  return (
    <div className="divide-y rounded-lg border text-sm">
      {results.map((result, index) => {
        const key = `${result.node}-${index}`;
        const hops = Array.isArray(result.detail?.hops) ? (result.detail?.hops as Hop[]) : [];
        const snippet = typeof result.detail?.snippet === "string" ? result.detail.snippet : "";
        const expandable = (kind === "trace" && hops.length > 0) || (kind === "pollution" && Array.isArray(result.detail?.probes)) || Boolean(snippet);
        const facts = resultFacts(kind, result, tx).join(" · ");
        return (
          <div key={key} className="px-3 py-2">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <span className={cn("h-2 w-2 shrink-0 rounded-full", result.skipped ? "bg-muted-foreground/40" : result.ok ? "bg-success" : "bg-destructive")} />
              <span className="w-40 truncate font-medium" title={result.nodeName}>{result.nodeName}</span>
              <span className="w-20 tabular-nums">{kind === "trace" || kind === "icp" || kind === "ip" || result.skipped ? "" : result.ok || result.latencyMs ? fmtMs(result.latencyMs) : "—"}</span>
              <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground" title={facts}>{facts}</span>
              {kind === "icp" && typeof result.detail?.verifyUrl === "string" && /^https?:\/\//i.test(result.detail.verifyUrl.trim()) && <a className="inline-flex items-center gap-1 text-xs text-primary hover:underline" href={result.detail.verifyUrl.trim()} target="_blank" rel="noreferrer noopener">{tx("工信部核实", "Verify at MIIT")}<ExternalLink className="h-3 w-3" /></a>}
              {expandable && <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setOpen(open === key ? "" : key)}>{open === key ? tx("收起", "Hide") : kind === "trace" ? tx("查看路由", "Hops") : snippet ? tx("故障快照", "Snapshot") : tx("查看详情", "Details")}</PlainButton>}
            </div>
            {result.error ? <p className={cn("mt-1 pl-5 text-xs", result.skipped ? "text-muted-foreground" : "text-destructive")}>{result.skipped ? tx("未执行：", "Not run: ") : ""}{result.error}</p> : null}
            {open === key && snippet && <pre className="mt-1.5 ml-5 overflow-x-auto rounded-lg border bg-muted/40 p-2 font-mono text-micro text-muted-foreground whitespace-pre-wrap">{snippet}</pre>}
            {kind === "http" && Array.isArray(result.detail?.steps) && <div className="mt-1 pl-5"><StepResults steps={result.detail.steps as Array<{ name: string; code?: number; latencyMs: number; error?: string }>} /></div>}
            {open === key && kind === "trace" && <HopTable hops={hops} />}
            {open === key && kind === "pollution" && result.detail && <PollutionDetail detail={result.detail} />}
            {kind === "trace" && typeof result.detail?.note === "string" && open === key && <p className="mt-1 text-xs text-muted-foreground">{result.detail.note}</p>}
          </div>
        );
      })}
    </div>
  );
}

export function QuickTest({ nodes, onSave }: { nodes: ProbeNode[]; onSave: (spec: ProbeSpec, nodeIds: string[]) => void }) {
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
      const response = await v8Api.runProbeTest({ spec: { ...spec, headers: (spec.headers || []).filter((line) => line.trim()) }, nodes: PANEL_ONLY.includes(spec.kind) ? ["panel"] : selected });
      if (!response.success) throw responseError(response, t);
      setOutcome({ kind: spec.kind, results: response.results as ProbeResult[], summary: response.summary as Summary });
    } catch (error) {
      toast(tx("检测失败", "Probe failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const lookup = ONE_OFF.includes(spec.kind) && spec.kind !== "trace";
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Zap className="h-4 w-4 text-primary" />{tx("立即检测", "Probe now")}</CardTitle>
        <CardDescription>{tx("从面板、你的主机和（开启后的）公共节点同时检测一次，比较不同地区和线路看到的结果。", "Probe once from the panel, your hosts and (when enabled) public nodes, and compare what each region and network sees.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <form className="space-y-3" onSubmit={(event) => { event.preventDefault(); void run(); }}>
          <SpecFields spec={spec} setSpec={setSpec} />
          <NodePicker nodes={nodes} value={selected} onChange={setSelected} kind={spec.kind} />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={busy || !spec.target || !selected.length}>{busy ? <RefreshCw className="h-4 w-4 animate-spin" /> : <Radar className="h-4 w-4" />}{busy ? tx("检测中…", "Probing…") : tx("开始检测", "Probe")}</Button>
            {outcome && !ONE_OFF.includes(spec.kind) && <Button type="button" variant="outline" onClick={() => onSave(spec, selected)}>{tx("设为定时拨测", "Schedule it")}</Button>}
          </div>
        </form>
        {outcome && (
          <div className="space-y-2">
            {outcome.kind !== "trace" && !lookup && (
              <p className="text-sm">
                <span className={outcome.summary.failed ? "font-medium text-destructive" : "font-medium text-success"}>{tx("{ok}/{n} 个节点正常", "{ok}/{n} nodes OK", { ok: outcome.summary.ok, n: outcome.summary.nodes })}</span>
                {outcome.summary.ok > 0 && <span className="text-muted-foreground"> · {tx("最快 {a}（{fa}）· 最慢 {b}（{fb}）· 平均 {c}", "fastest {a} ({fa}) · slowest {b} ({fb}) · average {c}", { a: fmtMs(outcome.summary.minMs), fa: outcome.summary.fastest || "", b: fmtMs(outcome.summary.maxMs), fb: outcome.summary.slowest || "", c: fmtMs(outcome.summary.avgMs) })}</span>}
                {outcome.summary.skipped ? <span className="text-muted-foreground"> · {tx("{n} 个节点未执行", "{n} nodes did not run", { n: outcome.summary.skipped })}</span> : null}
              </p>
            )}
            <ResultTable kind={outcome.kind} results={outcome.results} />
          </div>
        )}
      </CardContent>
    </Card>
  );
}

type BlockReport = { target: string; level: "ok" | "warning" | "danger"; verdict: string; findings: string[]; pollution: ProbeResult; domestic: ProbeResult[]; overseas: ProbeResult[]; url: string; publicNodes: boolean; links: Array<{ name: string; url: string }> };

/** The block report with every list present: older servers sent no
 * overseas list (null) when public nodes were off, which broke the page. */
export function blockReport(raw: unknown): BlockReport {
  const report = (raw && typeof raw === "object" ? raw : {}) as Partial<BlockReport>;
  const list = <T,>(value: T[] | null | undefined) => (Array.isArray(value) ? value : []);
  return {
    target: report.target || "", level: report.level || "warning", verdict: report.verdict || "", url: report.url || "", publicNodes: Boolean(report.publicNodes),
    findings: list(report.findings), domestic: list(report.domestic), overseas: list(report.overseas), links: list(report.links),
    pollution: report.pollution || ({ node: "panel", nodeName: "", ok: false, latencyMs: 0, at: "" } as ProbeResult),
  };
}

/** 域名检测: block / poisoning check plus the declared ICP filing. */
export function DomainCheck() {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [target, setTarget] = useState("");
  const [busy, setBusy] = useState(false);
  const [report, setReport] = useState<BlockReport | null>(null);
  const [icp, setIcp] = useState<ProbeResult | null>(null);
  const run = async () => {
    const domain = target.replace(/^https?:\/\//, "").split("/")[0];
    if (!domain) return;
    setBusy(true);
    setReport(null);
    setIcp(null);
    try {
      const [block, filing] = await Promise.all([v8Api.runProbeBlock({ target: domain }), v8Api.runProbeTest({ spec: { kind: "icp", target: domain }, nodes: ["panel"] }).catch(() => null)]);
      if (!block.success) throw new Error(t("core.operationFailed"));
      setReport(blockReport(block.report));
      if (filing?.success) setIcp((filing.results as ProbeResult[])[0] || null);
    } catch (error) {
      toast(tx("检测失败", "Check failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ShieldAlert className="h-4 w-4 text-primary" />{tx("域名检测", "Domain check")}</CardTitle>
        <CardDescription>{tx("一次查看域名是否被 DNS 污染、境内外能否打开（判断是否被拦截），以及网站声明的 ICP 备案号。", "See at once whether a domain's DNS is forged, whether it opens inside and outside mainland China (blocked or not) and the ICP filing it declares.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <form className="flex flex-wrap gap-2" onSubmit={(event) => { event.preventDefault(); void run(); }}>
          <Input className={cn(inputClass, "min-w-[240px] flex-1 font-mono")} value={target} placeholder="www.example.com" onChange={(event) => setTarget(event.target.value.trim())} />
          <Button type="submit" disabled={busy || !target}>{busy ? <RefreshCw className="h-4 w-4 animate-spin" /> : <Globe2 className="h-4 w-4" />}{busy ? tx("检测中…", "Checking…") : tx("开始检测", "Check")}</Button>
        </form>
        {report && (
          <div className="space-y-4">
            <div className={cn("rounded-lg px-4 py-3", report.level === "ok" ? "bg-success/10" : report.level === "warning" ? "bg-warning/10" : "bg-destructive/10")}>
              <p className={cn("font-medium", report.level === "ok" ? "text-success" : report.level === "warning" ? "text-warning" : "text-destructive")}>{report.verdict}</p>
              <ul className="mt-1 list-disc space-y-0.5 pl-5 text-sm text-muted-foreground">{report.findings.map((finding) => <li key={finding}>{finding}</li>)}</ul>
            </div>
            <div className="space-y-2"><p className="text-sm font-medium">{tx("DNS 污染", "DNS poisoning")}</p><ResultTable kind="pollution" results={[report.pollution]} /></div>
            <div className="space-y-2"><p className="text-sm font-medium">{tx("境内访问", "From mainland China")} <span className="font-normal text-muted-foreground">{report.url}</span></p><ResultTable kind="http" results={report.domestic} /></div>
            {report.overseas.length > 0 ? <div className="space-y-2"><p className="text-sm font-medium">{tx("境外访问", "From abroad")}</p><ResultTable kind="http" results={report.overseas} /></div> : <p className="text-xs text-muted-foreground">{tx("开启公共节点（右上角「拨测设置」）后，会同时从境内外多个网络访问做对比。", "Enable public nodes (Probe settings, top right) to compare networks inside and outside mainland China.")}</p>}
            {icp && <div className="space-y-2"><p className="text-sm font-medium">{tx("ICP 备案", "ICP filing")}</p><ResultTable kind="icp" results={[icp]} /></div>}
            <div className="flex flex-wrap gap-3 text-xs">{report.links.filter((link) => /^https?:\/\//i.test(link.url.trim())).map((link) => <a key={link.url} href={link.url.trim()} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 text-primary hover:underline">{link.name}<ExternalLink className="h-3 w-3" /></a>)}</div>
            <p className="text-xs text-muted-foreground">{tx("QQ、微信内的链接拦截由腾讯判定，只能在腾讯的页面查询（需要验证码），所以这里提供入口而不自动查询。", "QQ and WeChat link blocks are decided by Tencent and can only be queried on Tencent's page (with a captcha), so it is linked instead of queried.")}</p>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

export type AlertRecord = { id: string; checkId: string; checkName: string; kind: string; level: string; title: string; text: string; at: string; status: string; deliveries: Array<{ channel: string; name: string; ok: boolean; error?: string; at: string }> };

export function alertKindLabel(kind: string, tx: Tx) {
  return ({ down: tx("故障", "Down"), recover: tx("恢复", "Recovered"), slow: tx("变慢", "Slow"), cert: tx("证书", "Certificate"), availability: tx("可用率", "Availability"), schedule: tx("调度异常", "Scheduling") } as Record<string, string>)[kind] || kind;
}

export function AlertList({ alerts }: { alerts: AlertRecord[] }) {
  const { t, tx } = useI18n();
  const status: Record<string, [string, "success" | "warning" | "danger" | "secondary"]> = { sent: [tx("已送达", "Delivered"), "success"], partial: [tx("部分失败", "Partly failed"), "warning"], failed: [tx("发送失败", "Failed"), "danger"], sending: [tx("发送中", "Sending"), "secondary"], muted: [tx("已静默", "Muted"), "secondary"], maintenance: [tx("维护窗口内未发送", "Not sent (maintenance)"), "secondary"], "no-channel": [tx("没有可用渠道", "No channel"), "warning"], flapping: [t("inspectionFixes.probeFlapping"), "secondary"] };
  if (!alerts.length) return <p className="rounded-xl border p-8 text-center text-sm text-muted-foreground">{tx("还没有告警记录", "No alerts yet")}</p>;
  return (
    <div className="divide-y rounded-xl border bg-card text-sm">
      {alerts.map((alert) => {
        const [label, variant] = status[alert.status] || [alert.status, "secondary"];
        return (
          <div key={alert.id} className="space-y-1 px-4 py-3">
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant={alert.level === "critical" ? "danger" : alert.level === "warning" ? "warning" : "secondary"}>{alertKindLabel(alert.kind, tx)}</Badge>
              <span className="font-medium">{alert.title}</span>
              <span className="text-xs text-muted-foreground">{formatTimestamp(alert.at)}</span>
              <Badge className="ml-auto" variant={variant}>{label}</Badge>
            </div>
            <p className="whitespace-pre-wrap break-all text-xs text-muted-foreground">{alert.text}</p>
            {alert.deliveries.length > 0 && <div className="flex flex-wrap gap-2 text-xs">{alert.deliveries.map((delivery) => <span key={delivery.channel + delivery.at} className={delivery.ok ? "text-success" : "text-destructive"} title={delivery.error}>{delivery.ok ? "✓" : "✗"} {delivery.name}{delivery.error ? `：${delivery.error}` : ""}</span>)}</div>}
          </div>
        );
      })}
    </div>
  );
}

type Settings = { publicNodes: boolean; tokenConfigured: boolean };
type Quota = { type: string; limit: number; remaining: number; resetSeconds: number };

export function ProbeSettings({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [settings, setSettings] = useState<Settings | null>(null);
  const [quota, setQuota] = useState<Quota | null>(null);
  const [quotaUnknown, setQuotaUnknown] = useState(false);
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    v8Api.getProbeSettings().then((response) => setSettings(response.settings as Settings)).catch((error) => toast(tx("读取失败", "Load failed"), errorMessage(error, t)));
  }, [t, toast, tx]);
  useEffect(() => {
    if (!settings?.publicNodes) return;
    v8Api.getProbeQuota().then((response) => { setQuota((response.quota || null) as Quota | null); setQuotaUnknown(!response.quota); }).catch(() => { setQuota(null); setQuotaUnknown(true); });
  }, [settings?.publicNodes]);
  const save = async (patch: { publicNodes?: boolean; token?: string }) => {
    setBusy(true);
    try {
      const response = await v8Api.updateProbeSettings(patch);
      setSettings(response.settings as Settings);
      setToken("");
      toast(tx("已保存", "Saved"));
      onSaved();
    } catch (error) {
      toast(tx("保存失败", "Could not save"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-lg grid-cols-[minmax(0,1fr)]">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Settings2 className="h-4 w-4" />{tx("拨测设置", "Probe settings")}</DialogTitle>
          <DialogDescription>{tx("公共节点由 Globalping（globalping.io）提供：全球和中国大陆多个地区、多家运营商的免费探针，用来查看其他地区用户的访问情况。", "Public nodes come from Globalping (globalping.io): free probes in many countries and networks, including mainland China, to see what users elsewhere see.")}</DialogDescription>
        </DialogHeader>
        {!settings ? <RefreshCw className="mx-auto my-6 h-5 w-5 animate-spin" /> : (
          <div className="space-y-4 text-sm">
            <label className="flex items-start gap-3">
              <Checkbox className="mt-1" checked={settings.publicNodes} disabled={busy} onChange={(event) => void save({ publicNodes: event.target.checked })} />
              <span><span className="font-medium">{tx("使用公共节点", "Use public nodes")}</span><span className="block text-xs text-muted-foreground">{tx("开启后，选中公共节点的检测会把目标地址发送给 Globalping。不需要账号；匿名每小时 250 次检测（每个探针算一次）。", "When on, probes that use public nodes send the target to Globalping. No account needed; 250 probe results an hour anonymously.")}</span></span>
            </label>
            {settings.publicNodes && quotaUnknown && <p className="rounded-lg bg-muted px-3 py-2 text-xs">{tx("公共节点服务暂时无法访问，读不到剩余额度；使用公共节点的检测会显示未执行。", "The public probe service cannot be reached, so the quota is unknown; checks using public nodes show as not run.")}</p>}
            {settings.publicNodes && quota && <p className="rounded-lg bg-muted px-3 py-2 text-xs">{tx("本小时剩余 {r}/{l} 次，{m} 分钟后重置", "{r}/{l} left this hour, resets in {m} min", { r: quota.remaining, l: quota.limit, m: Math.ceil(quota.resetSeconds / 60) })}{quota.type === "user" ? tx("（使用 Token 额度）", " (token quota)") : ""}</p>}
            <div className="space-y-1.5">
              <p className="font-medium">{tx("Globalping Token（可选）", "Globalping token (optional)")}</p>
              <p className="text-xs text-muted-foreground">{tx("在 globalping.io 免费注册后创建 Token，可提高每小时额度。Token 加密保存，不会显示出来。", "Create a free token at globalping.io for a higher hourly quota. It is stored encrypted and never shown.")} {settings.tokenConfigured ? tx("当前已配置。", "A token is set.") : ""}</p>
              <div className="flex gap-2">
                <Input type="password" autoComplete="off" className={`w-auto ${inputClass}`} value={token} placeholder={settings.tokenConfigured ? tx("输入新 Token 以替换", "Enter a new token to replace it") : tx("粘贴 Token", "Paste the token")} onChange={(event) => setToken(event.target.value.trim())} />
                <Button disabled={busy || !token} onClick={() => void save({ token })}>{tx("保存", "Save")}</Button>
                {settings.tokenConfigured && <Button variant="outline" disabled={busy} onClick={() => void save({ token: "" })}>{tx("清除", "Clear")}</Button>}
              </div>
            </div>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
