import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ErrorNotice } from "@/components/error-notice";
import { useMemo, useState } from "react";
import { Activity, Gauge, Globe2, Loader2, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { formatBytes, formatNumber, formatTimestamp } from "@/lib/formatters";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { cn } from "@/lib/utils";
import { TrendPanels } from "@/pages/monitoring-board";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/network-depth";

/* Network page depth: traffic and connection trends, firewall rule hits,
   DNS answers from several resolvers, and bandwidth tests with history. */

const inputClass = "h-9 rounded-md border bg-background px-3 text-sm";
const base = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/network`;

const RANGES = [{ value: 3600, zh: "1 小时", en: "1h" }, { value: 21600, zh: "6 小时", en: "6h" }, { value: 86400, zh: "24 小时", en: "24h" }, { value: 604800, zh: "7 天", en: "7d" }];

export function NetworkTrends({ hostId }: { hostId: string }) {
  const { t, tx } = useI18n();
  const [seconds, setSeconds] = useState(21600);
  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <CardTitle className="flex items-center gap-2"><Activity className="h-4 w-4 text-primary" />{t("networkDepth.trafficAndConnections")}</CardTitle>
            <CardDescription>{t("networkDepth.trafficPerInterfaceTcp")}</CardDescription>
          </div>
          <div className="inline-flex rounded-lg border p-0.5 text-sm">
            {RANGES.map(({ value, zh, en }) => <PlainButton key={value} type="button" onClick={() => setSeconds(value)} className={cn("rounded-md px-2.5 py-1", seconds === value ? "bg-primary/15 font-medium" : "text-muted-foreground")}>{tx(zh, en)}</PlainButton>)}
          </div>
        </div>
      </CardHeader>
      <CardContent><TrendPanels hostId={hostId} seconds={seconds} ids={["net_traffic", "tcp", "tcp_retrans", "net_errors"]} /></CardContent>
    </Card>
  );
}

type Hit = { source: string; chain: string; target: string; proto?: string; from?: string; to?: string; match?: string; packets: number; bytes: number };
type Policy = { source: string; chain: string; policy: string; packets: number; bytes: number };

export function FirewallHits({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const [enabled, setEnabled] = useState(false);
  const [unused, setUnused] = useState(false);
  const [chain, setChain] = useState("");
  const hits = useV8Query((signal) => v8Api.call<{ hits: Hit[]; policies: Policy[] }>("GET", `${base(hostId)}/firewall-hits`, undefined, { signal }), [hostId], { passSignal: true, enabled, timeoutMs: 40000, dedupKey: `fw-hits-${hostId}` });
  const chains = useMemo(() => [...new Set((hits.data?.hits || []).map((hit) => `${hit.source}:${hit.chain}`))], [hits.data]);
  const rows = (hits.data?.hits || []).filter((hit) => (!chain || `${hit.source}:${hit.chain}` === chain) && (!unused || hit.packets === 0));
  const zero = (hits.data?.hits || []).filter((hit) => hit.packets === 0).length;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4 text-primary" />{t("networkDepth.firewallRuleHits")}</CardTitle>
        <CardDescription>{t("networkDepth.packetsAndBytesEach")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {!enabled ? <Button size="sm" variant="outline" onClick={() => setEnabled(true)}>{t("networkDepth.readRuleCounters")}</Button> : hits.error && !hits.data ? <ErrorNotice error={hits.error} onRetry={hits.reload} compact /> : !hits.data ? <Loader2 className="h-5 w-5 animate-spin" /> : (
          <>
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <Select className={`w-auto ${inputClass}`} value={chain} onChange={(event) => setChain(event.target.value)} aria-label={t("networkDepth.chain")}><option value="">{t("networkDepth.allChains", { n: chains.length })}</option>{chains.map((item) => <option key={item} value={item}>{item}</option>)}</Select>
              <label className="flex items-center gap-1.5"><Checkbox checked={unused} onChange={(event) => setUnused(event.target.checked)} />{t("networkDepth.neverHitOnly", { n: zero })}</label>
              <Button size="sm" variant="outline" className="ml-auto" onClick={hits.reload}>{t("common.refresh")}</Button>
            </div>
            {hits.data.policies.length > 0 && <div className="flex flex-wrap gap-2 text-xs">{hits.data.policies.filter((item) => ["INPUT", "FORWARD", "OUTPUT"].includes(item.chain)).map((item) => <span key={`${item.source}-${item.chain}`} className="rounded-md border px-2 py-1"><span className="text-muted-foreground">{item.source} {item.chain}</span> {t("networkDepth.default")} <Badge variant={item.policy === "ACCEPT" ? "secondary" : "warning"}>{item.policy}</Badge> {t("networkDepth.packetsFellThrough", { n: formatNumber(item.packets) })}</span>)}</div>}
            {rows.length ? (
              <div className="max-h-[28rem] overflow-auto rounded-lg border">
                <Table wrapper={{ className: "overflow-visible rounded-none border-0" }} dense>
                  <TableHeader className="sticky top-0 bg-muted"><TableRow><TableHead>{t("networkDepth.chain")}</TableHead><TableHead>{t("networkDepth.action")}</TableHead><TableHead>{t("networkDepth.rule")}</TableHead><TableHead className="text-right">{t("networkDepth.packets")}</TableHead><TableHead className="text-right">{t("networkDepth.bytes")}</TableHead></TableRow></TableHeader>
                  <TableBody>
                    {rows.slice(0, 400).map((hit, index) => (
                      <TableRow key={index} className={cn(hit.packets === 0 && "text-muted-foreground")}>
                        <TableCell className="whitespace-nowrap font-mono">{hit.chain}{hit.source !== "iptables" && <span className="ml-1 text-muted-foreground">{hit.source}</span>}</TableCell>
                        <TableCell><Badge variant={/^(accept|ACCEPT)$/.test(hit.target) ? "success" : /^(drop|DROP|reject|REJECT)$/.test(hit.target) ? "danger" : "outline"}>{hit.target || "—"}</Badge></TableCell>
                        <TableCell className="max-w-[28rem] break-all font-mono">{[hit.proto, hit.from && hit.from !== "0.0.0.0/0" && hit.from !== "::/0" ? `from ${hit.from}` : "", hit.to && hit.to !== "0.0.0.0/0" && hit.to !== "::/0" ? `to ${hit.to}` : "", hit.match].filter(Boolean).join(" ") || t("networkDepth.allTraffic")}</TableCell>
                        <TableCell className="text-right tabular-nums">{hit.packets ? formatNumber(hit.packets) : t("networkDepth.never")}</TableCell>
                        <TableCell className="text-right tabular-nums">{hit.bytes ? formatBytes(hit.bytes) : ""}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            ) : <p className="text-sm text-muted-foreground">{hits.data.hits.length ? t("networkDepth.noMatchingRules") : t("networkDepth.noRulesWithCounters")}</p>}
          </>
        )}
      </CardContent>
    </Card>
  );
}

type Answer = { resolver: { id: string; name: string; address: string }; records: string[]; ms: number; error?: string };

/** Groups answers by their record set; the largest group is the common answer. */
export function answerGroups(answers: Answer[]) {
  const groups = new Map<string, Answer[]>();
  for (const answer of answers) {
    if (answer.error || !answer.records.length) continue;
    const key = answer.records.join(",");
    groups.set(key, [...(groups.get(key) || []), answer]);
  }
  const ordered = [...groups.entries()].sort((a, b) => b[1].length - a[1].length);
  return { common: ordered[0]?.[0] || "", count: ordered.length };
}

export function DnsCompare({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const [name, setName] = useState("");
  const [type, setType] = useState("A");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ answers: Answer[]; host: string[]; hostError?: string; name: string; type: string } | null>(null);
  const [error, setError] = useState("");
  async function run() {
    setBusy(true);
    setError("");
    try {
      const response = await v8Api.call<{ answers: Answer[]; host: string[]; hostError?: string }>("POST", `${base(hostId)}/dns-compare`, { name: name.trim(), type });
      setResult({ ...response, name: name.trim(), type });
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  }
  const groups = result ? answerGroups(result.answers) : { common: "", count: 0 };
  const hostKey = result ? [...result.host].sort().join(",") : "";
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Globe2 className="h-4 w-4 text-primary" />{t("networkDepth.compareDnsResolvers")}</CardTitle>
        <CardDescription>{t("networkDepth.resolveOneNameWith")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <form className="flex flex-wrap gap-2" onSubmit={(event) => { event.preventDefault(); if (name.trim()) void run(); }}>
          <Input className={`w-auto ${cn(inputClass, "w-64")}`} value={name} onChange={(event) => setName(event.target.value)} placeholder="example.com" aria-label={t("networkDepth.name")} />
          <Select className={`w-auto ${inputClass}`} value={type} onChange={(event) => setType(event.target.value)} aria-label={t("networkDepth.recordType")}>{["A", "AAAA", "CNAME", "MX", "TXT", "NS"].map((item) => <option key={item}>{item}</option>)}</Select>
          <Button size="sm" type="submit" disabled={busy || !name.trim()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("networkDepth.compare")}</Button>
        </form>
        {error && <p className="text-sm text-destructive">{error}</p>}
        {result && (
          <>
            <p className={cn("text-sm", groups.count > 1 ? "text-warning" : "text-success")}>{groups.count === 0 ? t("networkDepth.noPublicResolverReturned", { t: result.type }) : groups.count === 1 ? t("networkDepth.thePublicResolversAgree") : t("networkDepth.thePublicResolversReturned", { n: groups.count })}</p>
            <div className="overflow-auto">
              <Table>
                <TableHeader><TableRow><TableHead>{t("networkDepth.resolver")}</TableHead><TableHead>{t("networkDepth.answer")}</TableHead><TableHead className="text-right">{t("networkDepth.time")}</TableHead></TableRow></TableHeader>
                <TableBody>
                  {(result.type === "A" || result.type === "AAAA") && (
                    <TableRow className="bg-primary/5">
                      <TableCell>{t("networkDepth.thisHost")}<span className="block text-xs text-muted-foreground">getent · /etc/hosts</span></TableCell>
                      <TableCell className="break-all font-mono text-xs">{result.hostError ? <span className="text-destructive">{result.hostError}</span> : result.host.length ? <span className={cn(groups.common && hostKey !== groups.common && "text-warning")}>{result.host.join("  ")}</span> : <span className="text-muted-foreground">{t("networkDepth.notResolved")}</span>}</TableCell>
                      <TableCell />
                    </TableRow>
                  )}
                  {result.answers.map((answer) => (
                    <TableRow key={answer.resolver.id}>
                      <TableCell>{answer.resolver.name}<span className="block font-mono text-xs text-muted-foreground">{answer.resolver.address}</span></TableCell>
                      <TableCell className="break-all font-mono text-xs">{answer.error ? <span className="text-destructive">{/no such host/i.test(answer.error) ? t("networkDepth.noSuchRecord") : /timeout|i\/o/i.test(answer.error) ? t("networkDepth.timedOut") : answer.error}</span> : <span className={cn(groups.count > 1 && answer.records.join(",") !== groups.common && "text-warning")}>{answer.records.join("  ") || "—"}</span>}</TableCell>
                      <TableCell className="text-right text-xs tabular-nums">{answer.ms} ms</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          </>
        )}
      </CardContent>
    </Card>
  );
}

type Speed = { at: number; url: string; bytes: number; seconds: number; bytesPerSecond: number; status: number; error?: string };

// Stable large files (the CentOS 7 ISO in the vault does not move).
const SPEED_SOURCES = [
  { url: "https://mirrors.cloud.tencent.com/centos-vault/7.9.2009/isos/x86_64/CentOS-7-x86_64-Minimal-2009.iso", zh: "腾讯云镜像站", en: "Tencent Cloud mirror" },
  { url: "https://mirrors.huaweicloud.com/centos-vault/7.9.2009/isos/x86_64/CentOS-7-x86_64-Minimal-2009.iso", zh: "华为云镜像站", en: "Huawei Cloud mirror" },
  { url: "https://speed.cloudflare.com/__down?bytes=26214400", zh: "Cloudflare（海外）", en: "Cloudflare (global)" },
];

export const mbps = (bytesPerSecond: number) => (bytesPerSecond * 8) / 1_000_000;

export function SpeedTest({ hostId }: { hostId: string }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [source, setSource] = useState(SPEED_SOURCES[0].url);
  const [custom, setCustom] = useState("");
  const [busy, setBusy] = useState(false);
  const history = useV8Query((signal) => v8Api.call<{ results: Speed[] }>("GET", `${base(hostId)}/speedtest`, undefined, { signal }).then((response) => response.results || []), [hostId], { passSignal: true, timeoutMs: 30000, dedupKey: `speed-${hostId}` });
  const url = source === "custom" ? custom.trim() : source;
  async function run() {
    setBusy(true);
    try {
      const response = await v8Api.call<{ result: Speed }>("POST", `${base(hostId)}/speedtest`, { url });
      const result = response.result;
      if (result.error && !result.bytes) toast(t("networkDepth.speedTestFailed"), result.error);
      else toast(t("networkDepth.downloadMbps", { n: mbps(result.bytesPerSecond).toFixed(1) }), `${formatBytes(result.bytes)} · ${result.seconds.toFixed(1)}s`);
      history.reload();
    } catch (reason) {
      toast(t("networkDepth.speedTestFailed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  }
  const results = history.data || [];
  const recent = results.slice(-40);
  const top = Math.max(1, ...recent.map((item) => mbps(item.bytesPerSecond)));
  const label = (value: string) => { const known = SPEED_SOURCES.find((item) => item.url === value); return known ? tx(known.zh, known.en) : value.replace(/^https?:\/\//, "").slice(0, 48); };
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Gauge className="h-4 w-4 text-primary" />{t("networkDepth.bandwidthTest")}</CardTitle>
        <CardDescription>{t("networkDepth.downloadsUpTo100")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap gap-2">
          <Select className={`w-auto ${inputClass}`} value={source} onChange={(event) => setSource(event.target.value)} aria-label={t("networkDepth.source")}>
            {SPEED_SOURCES.map((item) => <option key={item.url} value={item.url}>{tx(item.zh, item.en)}</option>)}
            <option value="custom">{t("networkDepth.customUrl")}</option>
          </Select>
          {source === "custom" && <Input className={`w-auto ${cn(inputClass, "w-80 font-mono")}`} value={custom} onChange={(event) => setCustom(event.target.value)} placeholder="https://example.com/100mb.bin" aria-label={t("networkDepth.testUrl")} />}
          <Button size="sm" onClick={() => void run()} disabled={busy || !/^https?:\/\/\S+$/.test(url)}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{busy ? t("networkDepth.testingAbout20s") : t("networkDepth.runTest")}</Button>
        </div>
        {history.error && !history.data ? <ErrorNotice error={history.error} onRetry={history.reload} compact /> : !results.length ? <p className="text-sm text-muted-foreground">{history.data ? t("networkDepth.noTestsYet") : t("common.loading")}</p> : (
          <>
            {/* A single test would be one bar filling the box: it is only listed. */}
            {recent.length > 1 && <div className="flex h-28 items-end gap-1 rounded-lg border bg-muted/20 p-2" role="img" aria-label={t("networkDepth.downloadSpeedOfPast")}>
              {recent.map((item, index) => <div key={index} className={cn("min-w-[6px] max-w-8 flex-1 rounded-t-sm", item.error && !item.bytes ? "bg-destructive" : "bg-primary")} style={{ height: `${Math.max(4, (mbps(item.bytesPerSecond) / top) * 100)}%` }} title={`${formatTimestamp(new Date(item.at * 1000).toISOString())} · ${label(item.url)} · ${mbps(item.bytesPerSecond).toFixed(1)} Mbps`} />)}
            </div>}
            <div className="max-h-56 overflow-auto rounded-lg border text-xs">
              {[...results].reverse().slice(0, 30).map((item, index) => (
                <div key={index} className="flex flex-wrap items-center gap-x-3 border-b px-2 py-1">
                  <span className="w-36 tabular-nums">{formatTimestamp(new Date(item.at * 1000).toISOString())}</span>
                  <span className="min-w-0 flex-1 truncate" title={item.url}>{label(item.url)}</span>
                  {item.status >= 400 || (item.error && !item.bytes) ? <span className="text-destructive" title={item.error}>{t("networkDepth.failed")}{item.status ? ` · HTTP ${item.status}` : ""}</span> : <><span className="w-24 text-right font-medium tabular-nums">{mbps(item.bytesPerSecond).toFixed(1)} Mbps</span><span className="w-28 text-right tabular-nums text-muted-foreground">{formatBytes(item.bytes)} · {item.seconds.toFixed(1)}s</span></>}
                </div>
              ))}
            </div>
          </>
        )}
      </CardContent>
    </Card>
  );
}
