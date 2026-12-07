import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { useEffect, useState } from "react";
import { ExternalLink, Globe2, Radar, RefreshCw, Settings2, ShieldAlert, Zap } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n, translate } from "@/i18n";
import "@/i18n/pages/probe-parts";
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
import "@/i18n/pages/pages-probe-parts";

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
  return ({ http: tx("网站", "Website"), ping: "PING", tcp: "TCP", udp: "UDP", ws: "WebSocket", grpc: "gRPC", dns: "DNS", ssl: tx("SSL 证书", "SSL"), domain: translate("probe-parts.domainRdap"), heartbeat: translate("probe-parts.heartbeat"), trace: tx("路由追踪", "Traceroute"), pollution: tx("DNS 污染", "DNS poisoning"), icp: tx("ICP 备案", "ICP filing"), ip: tx("IP 归属", "IP location") } as Record<string, string>)[kind] || kind;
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
    case "ws": return [translate("probe-parts.handshake", { v: fmtMs(result.latencyMs) }), d.remote ? String(d.remote) : "", d.reply ? translate("probe-parts.reply", { v: String(d.reply) }) : ""].filter(Boolean);
    case "udp": return [translate("probe-parts.rtt", { v: fmtMs(result.latencyMs) }), d.remote ? String(d.remote) : "", d.note ? String(d.note) : ""].filter(Boolean);
    case "grpc": return [d.protocol ? String(d.protocol) : "", d.grpcStatus !== undefined ? `grpc-status=${String(d.grpcStatus)}` : "", fmtMs(result.latencyMs)].filter(Boolean);
    case "domain": return [result.certDays !== undefined ? tx("剩余 {n} 天", "{n} days left", { n: result.certDays }) : "", d.domainExpires ? String(d.domainExpires).slice(0, 10) : ""].filter(Boolean);
    case "heartbeat": return [d.ageSec !== undefined ? translate("probe-parts.lastBeatSAgo", { n: String(d.ageSec) }) : "", d.sourceIp ? String(d.sourceIp) : "", d.status ? String(d.status) : ""].filter(Boolean);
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
  const { t } = useI18n();
  if (kind && PANEL_ONLY.includes(kind)) return <p className="text-xs text-muted-foreground">{t("pagesProbeParts.thisLookupRunsFrom")}</p>;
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
        <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => onChange(allOwn ? ["panel"] : [...new Set([...value, ...own.map((node) => node.id)])])}>{allOwn ? t("pagesProbeParts.panelOnly") : t("pagesProbeParts.allMyNodes")}</PlainButton>
      </div>
      {shared.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-xs text-muted-foreground">{t("pagesProbeParts.public")}</span>
          {shared.map(chip)}
        </div>
      )}
    </div>
  );
}

export function SpecFields({ spec, setSpec, scheduled }: { spec: ProbeSpec; setSpec: (spec: ProbeSpec) => void; scheduled?: boolean }) {
  const { t, tx } = useI18n();
  const [advanced, setAdvanced] = useState(Boolean(spec.headers?.length || spec.body || spec.noRedirect || spec.insecureSkipVerify || spec.resolveIp));
  const [checks, setChecks] = useState(Boolean(spec.assertions?.length || spec.steps?.length));
  const kinds: Kind[] = scheduled ? ["http", "ws", "ping", "tcp", "udp", "grpc", "dns", "ssl", "domain", "heartbeat", "pollution"] : ["http", "ws", "ping", "tcp", "udp", "grpc", "dns", "ssl", "domain", "trace", "pollution", "icp", "ip"];
  const placeholder = { http: "https://www.example.com/", ws: "wss://ws.example.com/socket", ping: t("pagesProbeParts.domainOrIp"), tcp: t("pagesProbeParts.hostEGDb"), udp: translate("probe-parts.hostEGDns"), grpc: "https://api.example.com:443", dns: "example.com", ssl: "www.example.com", domain: "example.com", heartbeat: translate("probe-parts.jobLabelEG"), trace: t("pagesProbeParts.domainOrIp"), pollution: "www.example.com", icp: "www.example.com", ip: t("pagesProbeParts.ipOrDomain") }[spec.kind];
  const hint = { pollution: t("pagesProbeParts.queriesResolversAbroadTo"), icp: t("pagesProbeParts.readsTheFilingNumber"), ip: t("pagesProbeParts.countryRegionCityAnd"), domain: translate("probe-parts.queriesRdapForDomain"), heartbeat: translate("probe-parts.issuesAUniquePush") } as Partial<Record<Kind, string>>;
  return (
    <div className="space-y-3">
      <TabBar className="flex-wrap">
        {kinds.map((kind) => (
          <TabBarItem key={kind} active={spec.kind === kind} onClick={() => setSpec({ ...spec, kind, port: kind === "tcp" || kind === "udp" ? spec.port || 443 : kind === "ssl" ? 443 : kind === "grpc" ? spec.port || 443 : undefined, target: kind === "heartbeat" ? (spec.target || "heartbeat") : spec.target })}>{kindLabel(kind, tx)}</TabBarItem>
        ))}
      </TabBar>
      {hint[spec.kind] && <p className="text-xs text-muted-foreground">{hint[spec.kind]}</p>}
      <div className="flex flex-wrap gap-2">
        <Input className={cn(inputClass, "min-w-[240px] flex-1 font-mono")} value={spec.target} placeholder={placeholder} onChange={(event) => setSpec({ ...spec, target: event.target.value.trim() })} />
        {(spec.kind === "tcp" || spec.kind === "udp" || spec.kind === "ssl" || spec.kind === "grpc") && <Input className={`w-auto ${cn(inputClass, "w-24")}`} inputMode="numeric" value={spec.port || ""} placeholder={t("pagesProbeParts.port")} onChange={(event) => setSpec({ ...spec, port: Number(event.target.value) || undefined })} />}
        {spec.kind === "heartbeat" && <Input className={`w-auto ${cn(inputClass, "w-36")}`} inputMode="numeric" value={spec.graceSec || ""} placeholder={translate("probe-parts.graceSec60")} onChange={(event) => setSpec({ ...spec, graceSec: Number(event.target.value) || undefined })} />}
        {spec.kind === "dns" && (
          <>
            <Select className={`w-auto ${cn(inputClass, "w-24")}`} value={spec.recordType || "A"} onChange={(event) => setSpec({ ...spec, recordType: event.target.value })}>{["A", "AAAA", "CNAME", "MX", "TXT", "NS"].map((type) => <option key={type}>{type}</option>)}</Select>
            <Input className={`w-auto ${cn(inputClass, "w-40 font-mono")}`} value={spec.dnsServer || ""} placeholder={t("pagesProbeParts.dnsServerOptional")} onChange={(event) => setSpec({ ...spec, dnsServer: event.target.value.trim() })} />
          </>
        )}
      </div>
      {(spec.kind === "ws" || spec.kind === "udp") && (
        <div className="grid gap-2 sm:grid-cols-2">
          <Input className={`w-auto ${inputClass}`} value={spec.body || ""} placeholder={translate("probe-parts.optionalProbePayloadTo")} onChange={(event) => setSpec({ ...spec, body: event.target.value })} />
          <Input className={`w-auto ${inputClass}`} value={spec.keyword || ""} placeholder={translate("probe-parts.optionalExpectedReplyKeyword")} onChange={(event) => setSpec({ ...spec, keyword: event.target.value })} />
        </div>
      )}
      {(spec.kind === "ws" || spec.kind === "grpc") && (
        <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={Boolean(spec.insecureSkipVerify)} onChange={(event) => setSpec({ ...spec, insecureSkipVerify: event.target.checked })} />{translate("probe-parts.skipSelfSignedTls")}</label>
      )}
      {spec.kind === "http" && (
        <div className="space-y-2">
          <div className="grid gap-2 sm:grid-cols-3">
            <Select className={`w-auto ${inputClass}`} value={spec.method || "GET"} onChange={(event) => setSpec({ ...spec, method: event.target.value })}><option value="GET">GET</option><option value="HEAD">HEAD</option><option value="POST">POST</option><option value="PUT">PUT</option><option value="PATCH">PATCH</option><option value="DELETE">DELETE</option><option value="OPTIONS">OPTIONS</option></Select>
            <Input className={`w-auto ${inputClass}`} value={spec.expectStatus || ""} placeholder={t("pagesProbeParts.expectedStatusDefault2xx")} onChange={(event) => setSpec({ ...spec, expectStatus: event.target.value })} />
            <Input className={`w-auto ${inputClass}`} value={spec.keyword || ""} placeholder={t("pagesProbeParts.pageKeywordOptional")} onChange={(event) => setSpec({ ...spec, keyword: event.target.value })} />
          </div>
          {spec.keyword ? <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={Boolean(spec.keywordAbsent)} onChange={(event) => setSpec({ ...spec, keywordAbsent: event.target.checked })} />{t("pagesProbeParts.failWhenTheKeyword")}</label> : null}
          <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setAdvanced(!advanced)}>{advanced ? t("pagesProbeParts.hideAdvanced") : translate("probe-parts.advancedHeadersBodyOrigin")}</PlainButton>
          {advanced && (
            <div className="space-y-2 rounded-lg border p-3">
              <Input className={`w-auto ${inputClass} font-mono`} value={spec.resolveIp || ""} placeholder={translate("probe-parts.pinOriginIpOptional")} onChange={(event) => setSpec({ ...spec, resolveIp: event.target.value.trim() })} />
              <Textarea className="min-h-[64px] w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" value={(spec.headers || []).join("\n")} placeholder={t("pagesProbeParts.headersOnePerLine")} onChange={(event) => setSpec({ ...spec, headers: event.target.value.split("\n") })} />
              {(spec.method === "POST" || spec.method === "PUT" || spec.method === "PATCH" || spec.method === "DELETE") && <Textarea className="min-h-[64px] w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" value={spec.body || ""} placeholder={translate("probe-parts.requestBodySentAs")} onChange={(event) => setSpec({ ...spec, body: event.target.value })} />}
              <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={Boolean(spec.noRedirect)} onChange={(event) => setSpec({ ...spec, noRedirect: event.target.checked })} />{t("pagesProbeParts.doNotFollowRedirects")}</label>
              <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={Boolean(spec.insecureSkipVerify)} onChange={(event) => setSpec({ ...spec, insecureSkipVerify: event.target.checked })} />{translate("probe-parts.skipSelfSignedTls2")}</label>
            </div>
          )}
          <PlainButton type="button" className="ml-3 text-xs text-primary hover:underline" onClick={() => setChecks(!checks)}>{checks ? t("pagesProbeParts.hideApiChecks") : t("pagesProbeParts.apiChecksJsonAssertions")}{spec.assertions?.length || spec.steps?.length ? ` (${(spec.assertions?.length || 0) + (spec.steps?.length || 0)})` : ""}</PlainButton>
          {checks && (
            <div className="space-y-3 rounded-lg border p-3">
              <div className="space-y-1.5"><p className="text-xs font-medium">{t("pagesProbeParts.assertionsOnTheMain")}</p><AssertionEditor value={spec.assertions || []} onChange={(assertions) => setSpec({ ...spec, assertions })} /></div>
              <div className="space-y-1.5"><p className="text-xs font-medium">{t("pagesProbeParts.stepsBefore")}</p><StepsEditor value={spec.steps || []} onChange={(steps) => setSpec({ ...spec, steps })} /></div>
            </div>
          )}
        </div>
      )}
      {spec.kind === "dns" && <Input className={`w-auto ${inputClass}`} value={(spec.expect || []).join(", ")} placeholder={t("pagesProbeParts.expectedAnswersOptionalComma")} onChange={(event) => setSpec({ ...spec, expect: event.target.value.split(",").map((value) => value.trim()).filter(Boolean) })} />}
      {!PANEL_ONLY.includes(spec.kind) && spec.kind !== "pollution" && <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={Boolean(spec.allowPrivate)} onChange={(event) => setSpec({ ...spec, allowPrivate: event.target.checked })} />{t("pagesProbeParts.letThePanelReach")}</label>}
    </div>
  );
}

const HOP_FILTERS = ["all", "ok", "loss", "timeout"] as const;

function HopTable({ hops }: { hops: Hop[] }) {
  const { t } = useI18n();
  const [filter, setFilter] = useState<(typeof HOP_FILTERS)[number]>("all");
  const shown = hops.filter((hop) => filter === "all" || (filter === "timeout" ? hop.address === "*" : filter === "loss" ? hop.address !== "*" && (hop.lossPercent || 0) > 0 : hop.address !== "*" && !(hop.lossPercent || 0)));
  const labels = { all: t("pagesProbeParts.all"), ok: t("pagesProbeParts.ok"), loss: t("pagesProbeParts.loss"), timeout: t("pagesProbeParts.timeout") };
  return (
    <div className="mt-2 space-y-2">
      <div className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">{HOP_FILTERS.map((value) => <PlainButton key={value} type="button" onClick={() => setFilter(value)} className={cn("h-6 rounded-md px-2 text-xs", filter === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{labels[value]}</PlainButton>)}</div>
      <div className="overflow-x-auto">
        <Table dense className="min-w-[560px]">
          <TableHeader><TableRow><TableHead>#</TableHead><TableHead>IP</TableHead><TableHead>{t("pagesProbeParts.location")}</TableHead><TableHead className="text-right">{t("pagesProbeParts.loss")}</TableHead><TableHead className="text-right">{t("pagesProbeParts.sentRecv")}</TableHead><TableHead className="text-right">{t("pagesProbeParts.min")}</TableHead><TableHead className="text-right">{t("pagesProbeParts.avg")}</TableHead><TableHead className="text-right">{t("pagesProbeParts.max")}</TableHead></TableRow></TableHeader>
          <TableBody className="font-mono">
            {shown.map((hop) => (
              <TableRow key={hop.hop}>
                <TableCell className="text-muted-foreground">{hop.hop}</TableCell>
                <TableCell>{hop.address}</TableCell>
                <TableCell className="max-w-[16rem] truncate font-sans text-muted-foreground" title={[hop.location, hop.network].filter(Boolean).join(" · ")}>{[hop.location, hop.network].filter(Boolean).join(" · ") || (hop.address === "*" ? t("pagesProbeParts.noReply") : "")}</TableCell>
                <TableCell className={cn("text-right", (hop.lossPercent || 0) > 0 && hop.address !== "*" && "text-warning")}>{hop.lossPercent !== undefined ? `${hop.lossPercent}%` : ""}</TableCell>
                <TableCell className="text-right text-muted-foreground">{hop.sent ? `${hop.sent}/${hop.received ?? 0}` : ""}</TableCell>
                <TableCell className="text-right">{hop.minMs ? fmtMs(hop.minMs) : ""}</TableCell>
                <TableCell className="text-right">{hop.avgMs || hop.ms ? fmtMs(hop.avgMs || hop.ms) : "*"}</TableCell>
                <TableCell className="text-right">{hop.maxMs ? fmtMs(hop.maxMs) : ""}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    </div>
  );
}

function PollutionDetail({ detail }: { detail: Record<string, unknown> }) {
  const { t } = useI18n();
  const probes = Array.isArray(detail.probes) ? (detail.probes as Array<{ server: string; name: string; kind: string; forged?: boolean; error?: string; replies?: Array<{ ms: number; answers: string[]; rcode: string }> }>) : [];
  const kinds: Record<string, string> = { silent: t("pagesProbeParts.silentAddressAbroad"), foreign: t("pagesProbeParts.dnsAbroad"), domestic: t("pagesProbeParts.domesticDns") };
  return (
    <div className="mt-2 space-y-1 text-xs">
      {probes.map((probe) => (
        <div key={probe.server} className="flex flex-wrap gap-x-3">
          <span className="w-28 text-muted-foreground">{kinds[probe.kind] || probe.kind}</span>
          <span className="w-32 font-mono">{probe.server}</span>
          <span className={cn("min-w-0 flex-1", probe.forged && "text-destructive")}>
            {probe.replies?.length ? probe.replies.map((reply) => `${fmtMs(reply.ms)} → ${reply.answers.length ? reply.answers.join(", ") : reply.rcode}`).join("；") : probe.kind === "silent" ? t("pagesProbeParts.noReplyExpected") : probe.error || t("pagesProbeParts.noReply2")}
            {probe.forged ? t("pagesProbeParts.forged") : ""}
          </span>
        </div>
      ))}
    </div>
  );
}

export function ResultTable({ kind, results }: { kind: string; results: ProbeResult[] }) {
  const { t, tx } = useI18n();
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
              {kind === "icp" && typeof result.detail?.verifyUrl === "string" && /^https?:\/\//i.test(result.detail.verifyUrl.trim()) && <a className="inline-flex items-center gap-1 text-xs text-primary hover:underline" href={result.detail.verifyUrl.trim()} target="_blank" rel="noreferrer noopener">{t("pagesProbeParts.verifyAtMiit")}<ExternalLink className="h-3 w-3" /></a>}
              {expandable && <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setOpen(open === key ? "" : key)}>{open === key ? t("pagesProbeParts.hide") : kind === "trace" ? t("pagesProbeParts.hops") : snippet ? translate("probe-parts.snapshot") : t("pagesProbeParts.details")}</PlainButton>}
            </div>
            {result.error ? <p className={cn("mt-1 pl-5 text-xs", result.skipped ? "text-muted-foreground" : "text-destructive")}>{result.skipped ? t("pagesProbeParts.notRun") : ""}{result.error}</p> : null}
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
  const { t } = useI18n();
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
      toast(t("pagesProbeParts.probeFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const lookup = ONE_OFF.includes(spec.kind) && spec.kind !== "trace";
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Zap className="h-4 w-4 text-primary" />{t("pagesProbeParts.probeNow")}</CardTitle>
        <CardDescription>{t("pagesProbeParts.probeOnceFromThe")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <form className="space-y-3" onSubmit={(event) => { event.preventDefault(); void run(); }}>
          <SpecFields spec={spec} setSpec={setSpec} />
          <NodePicker nodes={nodes} value={selected} onChange={setSelected} kind={spec.kind} />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={busy || !spec.target || !selected.length}>{busy ? <RefreshCw className="h-4 w-4 animate-spin" /> : <Radar className="h-4 w-4" />}{busy ? t("pagesProbeParts.probing") : t("pagesProbeParts.probe")}</Button>
            {outcome && !ONE_OFF.includes(spec.kind) && <Button type="button" variant="outline" onClick={() => onSave(spec, selected)}>{t("pagesProbeParts.scheduleIt")}</Button>}
          </div>
        </form>
        {outcome && (
          <div className="space-y-2">
            {outcome.kind !== "trace" && !lookup && (
              <p className="text-sm">
                <span className={outcome.summary.failed ? "font-medium text-destructive" : "font-medium text-success"}>{t("pagesProbeParts.nodesOk", { ok: outcome.summary.ok, n: outcome.summary.nodes })}</span>
                {outcome.summary.ok > 0 && <span className="text-muted-foreground"> · {t("pagesProbeParts.fastestSlowestAverage", { a: fmtMs(outcome.summary.minMs), fa: outcome.summary.fastest || "", b: fmtMs(outcome.summary.maxMs), fb: outcome.summary.slowest || "", c: fmtMs(outcome.summary.avgMs) })}</span>}
                {outcome.summary.skipped ? <span className="text-muted-foreground"> · {t("pagesProbeParts.nodesDidNotRun", { n: outcome.summary.skipped })}</span> : null}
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
  const { t } = useI18n();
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
      toast(t("pagesProbeParts.checkFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ShieldAlert className="h-4 w-4 text-primary" />{t("pagesProbeParts.domainCheck")}</CardTitle>
        <CardDescription>{t("pagesProbeParts.seeAtOnceWhether")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <form className="flex flex-wrap gap-2" onSubmit={(event) => { event.preventDefault(); void run(); }}>
          <Input className={cn(inputClass, "min-w-[240px] flex-1 font-mono")} value={target} placeholder="www.example.com" onChange={(event) => setTarget(event.target.value.trim())} />
          <Button type="submit" disabled={busy || !target}>{busy ? <RefreshCw className="h-4 w-4 animate-spin" /> : <Globe2 className="h-4 w-4" />}{busy ? t("pagesProbeParts.checking") : t("pagesProbeParts.check")}</Button>
        </form>
        {report && (
          <div className="space-y-4">
            <div className={cn("rounded-lg px-4 py-3", report.level === "ok" ? "bg-success/10" : report.level === "warning" ? "bg-warning/10" : "bg-destructive/10")}>
              <p className={cn("font-medium", report.level === "ok" ? "text-success" : report.level === "warning" ? "text-warning" : "text-destructive")}>{report.verdict}</p>
              <ul className="mt-1 list-disc space-y-0.5 pl-5 text-sm text-muted-foreground">{report.findings.map((finding) => <li key={finding}>{finding}</li>)}</ul>
            </div>
            <div className="space-y-2"><p className="text-sm font-medium">{t("pagesProbeParts.dnsPoisoning")}</p><ResultTable kind="pollution" results={[report.pollution]} /></div>
            <div className="space-y-2"><p className="text-sm font-medium">{t("pagesProbeParts.fromMainlandChina")} <span className="font-normal text-muted-foreground">{report.url}</span></p><ResultTable kind="http" results={report.domestic} /></div>
            {report.overseas.length > 0 ? <div className="space-y-2"><p className="text-sm font-medium">{t("pagesProbeParts.fromAbroad")}</p><ResultTable kind="http" results={report.overseas} /></div> : <p className="text-xs text-muted-foreground">{t("pagesProbeParts.enablePublicNodesProbe")}</p>}
            {icp && <div className="space-y-2"><p className="text-sm font-medium">{t("pagesProbeParts.icpFiling")}</p><ResultTable kind="icp" results={[icp]} /></div>}
            <div className="flex flex-wrap gap-3 text-xs">{report.links.filter((link) => /^https?:\/\//i.test(link.url.trim())).map((link) => <a key={link.url} href={link.url.trim()} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 text-primary hover:underline">{link.name}<ExternalLink className="h-3 w-3" /></a>)}</div>
            <p className="text-xs text-muted-foreground">{t("pagesProbeParts.qqAndWechatLink")}</p>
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
  const status: Record<string, [string, "success" | "warning" | "danger" | "secondary"]> = { sent: [t("pagesProbeParts.delivered"), "success"], partial: [t("pagesProbeParts.partlyFailed"), "warning"], failed: [t("pagesProbeParts.failed"), "danger"], sending: [t("pagesProbeParts.sending"), "secondary"], muted: [t("pagesProbeParts.muted"), "secondary"], maintenance: [t("pagesProbeParts.notSentMaintenance"), "secondary"], "no-channel": [t("pagesProbeParts.noChannel"), "warning"], flapping: [t("inspectionFixes.probeFlapping"), "secondary"] };
  if (!alerts.length) return <p className="rounded-xl border p-8 text-center text-sm text-muted-foreground">{t("pagesProbeParts.noAlertsYet")}</p>;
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
    v8Api.getProbeSettings().then((response) => setSettings(response.settings as Settings)).catch((error) => toast(t("pagesProbeParts.loadFailed"), errorMessage(error, t)));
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
      toast(t("pagesProbeParts.saved"));
      onSaved();
    } catch (error) {
      toast(t("pagesProbeParts.couldNotSave"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-lg grid-cols-[minmax(0,1fr)]">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Settings2 className="h-4 w-4" />{t("pagesProbeParts.probeSettings")}</DialogTitle>
          <DialogDescription>{t("pagesProbeParts.publicNodesComeFrom")}</DialogDescription>
        </DialogHeader>
        {!settings ? <RefreshCw className="mx-auto my-6 h-5 w-5 animate-spin" /> : (
          <div className="space-y-4 text-sm">
            <label className="flex items-start gap-3">
              <Checkbox className="mt-1" checked={settings.publicNodes} disabled={busy} onChange={(event) => void save({ publicNodes: event.target.checked })} />
              <span><span className="font-medium">{t("pagesProbeParts.usePublicNodes")}</span><span className="block text-xs text-muted-foreground">{t("pagesProbeParts.whenOnProbesThat")}</span></span>
            </label>
            {settings.publicNodes && quotaUnknown && <p className="rounded-lg bg-muted px-3 py-2 text-xs">{t("pagesProbeParts.thePublicProbeService")}</p>}
            {settings.publicNodes && quota && <p className="rounded-lg bg-muted px-3 py-2 text-xs">{t("pagesProbeParts.leftThisHourResets", { r: quota.remaining, l: quota.limit, m: Math.ceil(quota.resetSeconds / 60) })}{quota.type === "user" ? t("pagesProbeParts.tokenQuota") : ""}</p>}
            <div className="space-y-1.5">
              <p className="font-medium">{t("pagesProbeParts.globalpingTokenOptional")}</p>
              <p className="text-xs text-muted-foreground">{t("pagesProbeParts.createAFreeToken")} {settings.tokenConfigured ? t("pagesProbeParts.aTokenIsSet") : ""}</p>
              <div className="flex gap-2">
                <Input type="password" autoComplete="off" className={`w-auto ${inputClass}`} value={token} placeholder={settings.tokenConfigured ? t("pagesProbeParts.enterANewToken") : t("pagesProbeParts.pasteTheToken")} onChange={(event) => setToken(event.target.value.trim())} />
                <Button disabled={busy || !token} onClick={() => void save({ token })}>{t("pagesProbeParts.save")}</Button>
                {settings.tokenConfigured && <Button variant="outline" disabled={busy} onClick={() => void save({ token: "" })}>{t("pagesProbeParts.clear")}</Button>}
              </div>
            </div>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
