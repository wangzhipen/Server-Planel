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

/* Network page depth: traffic and connection trends, firewall rule hits,
   DNS answers from several resolvers, and bandwidth tests with history. */

const inputClass = "h-9 rounded-md border bg-background px-3 text-sm";
const base = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/network`;

const RANGES = [{ value: 3600, zh: "1 小时", en: "1h" }, { value: 21600, zh: "6 小时", en: "6h" }, { value: 86400, zh: "24 小时", en: "24h" }, { value: 604800, zh: "7 天", en: "7d" }];

export function NetworkTrends({ hostId }: { hostId: string }) {
  const { tx } = useI18n();
  const [seconds, setSeconds] = useState(21600);
  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <CardTitle className="flex items-center gap-2"><Activity className="h-4 w-4 text-primary" />{tx("流量与连接趋势", "Traffic and connections")}</CardTitle>
            <CardDescription>{tx("按网卡的收发流量、TCP 连接数（含 TIME_WAIT）、重传率和错误丢包，来自监控数据，可框选放大。", "Traffic per interface, TCP connections (with TIME_WAIT), retransmits and errors, from monitoring; drag to zoom.")}</CardDescription>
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
  const { t, tx } = useI18n();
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
        <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4 text-primary" />{tx("防火墙规则命中", "Firewall rule hits")}</CardTitle>
        <CardDescription>{tx("每条规则自开机（或计数清零）以来匹配的包数和流量，按命中排序；从未命中的规则可以考虑清理。多主机统一下发规则在「安全 → 策略」里。", "Packets and bytes each rule matched since boot (or the last reset), busiest first; rules never hit may be cleanup candidates. Applying rules to many hosts is under Security → Policies.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {!enabled ? <Button size="sm" variant="outline" onClick={() => setEnabled(true)}>{tx("读取规则计数", "Read rule counters")}</Button> : hits.error && !hits.data ? <ErrorNotice error={hits.error} onRetry={hits.reload} compact /> : !hits.data ? <Loader2 className="h-5 w-5 animate-spin" /> : (
          <>
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <Select className={`w-auto ${inputClass}`} value={chain} onChange={(event) => setChain(event.target.value)} aria-label={tx("链", "Chain")}><option value="">{tx("全部链（{n}）", "All chains ({n})", { n: chains.length })}</option>{chains.map((item) => <option key={item} value={item}>{item}</option>)}</Select>
              <label className="flex items-center gap-1.5"><Checkbox checked={unused} onChange={(event) => setUnused(event.target.checked)} />{tx("只看从未命中（{n}）", "Never hit only ({n})", { n: zero })}</label>
              <Button size="sm" variant="outline" className="ml-auto" onClick={hits.reload}>{t("common.refresh")}</Button>
            </div>
            {hits.data.policies.length > 0 && <div className="flex flex-wrap gap-2 text-xs">{hits.data.policies.filter((item) => ["INPUT", "FORWARD", "OUTPUT"].includes(item.chain)).map((item) => <span key={`${item.source}-${item.chain}`} className="rounded-md border px-2 py-1"><span className="text-muted-foreground">{item.source} {item.chain}</span> {tx("默认", "default")} <Badge variant={item.policy === "ACCEPT" ? "secondary" : "warning"}>{item.policy}</Badge> {tx("落到默认 {n} 包", "{n} packets fell through", { n: formatNumber(item.packets) })}</span>)}</div>}
            {rows.length ? (
              <div className="max-h-[28rem] overflow-auto rounded-lg border">
                <Table wrapper={{ className: "overflow-visible rounded-none border-0" }} dense>
                  <TableHeader className="sticky top-0 bg-muted"><TableRow><TableHead>{tx("链", "Chain")}</TableHead><TableHead>{tx("动作", "Action")}</TableHead><TableHead>{tx("规则", "Rule")}</TableHead><TableHead className="text-right">{tx("包", "Packets")}</TableHead><TableHead className="text-right">{tx("流量", "Bytes")}</TableHead></TableRow></TableHeader>
                  <TableBody>
                    {rows.slice(0, 400).map((hit, index) => (
                      <TableRow key={index} className={cn(hit.packets === 0 && "text-muted-foreground")}>
                        <TableCell className="whitespace-nowrap font-mono">{hit.chain}{hit.source !== "iptables" && <span className="ml-1 text-muted-foreground">{hit.source}</span>}</TableCell>
                        <TableCell><Badge variant={/^(accept|ACCEPT)$/.test(hit.target) ? "success" : /^(drop|DROP|reject|REJECT)$/.test(hit.target) ? "danger" : "outline"}>{hit.target || "—"}</Badge></TableCell>
                        <TableCell className="max-w-[28rem] break-all font-mono">{[hit.proto, hit.from && hit.from !== "0.0.0.0/0" && hit.from !== "::/0" ? `from ${hit.from}` : "", hit.to && hit.to !== "0.0.0.0/0" && hit.to !== "::/0" ? `to ${hit.to}` : "", hit.match].filter(Boolean).join(" ") || tx("全部流量", "all traffic")}</TableCell>
                        <TableCell className="text-right tabular-nums">{hit.packets ? formatNumber(hit.packets) : tx("从未命中", "never")}</TableCell>
                        <TableCell className="text-right tabular-nums">{hit.bytes ? formatBytes(hit.bytes) : ""}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            ) : <p className="text-sm text-muted-foreground">{hits.data.hits.length ? tx("没有符合条件的规则", "No matching rules") : tx("没有读到带计数的规则（未启用防火墙，或 nftables 规则没有 counter）", "No rules with counters (no firewall, or nftables rules without a counter)")}</p>}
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
  const { t, tx } = useI18n();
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
        <CardTitle className="flex items-center gap-2"><Globe2 className="h-4 w-4 text-primary" />{tx("多 DNS 解析对比", "Compare DNS resolvers")}</CardTitle>
        <CardDescription>{tx("同一个域名分别问国内外公共 DNS（从面板服务器发出）和这台主机自己的解析，找出解析不一致、被劫持或还没生效的记录。", "Resolve one name with domestic and global public resolvers (from the panel server) and with this host's own resolver, to spot answers that differ, are hijacked or have not propagated.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <form className="flex flex-wrap gap-2" onSubmit={(event) => { event.preventDefault(); if (name.trim()) void run(); }}>
          <Input className={`w-auto ${cn(inputClass, "w-64")}`} value={name} onChange={(event) => setName(event.target.value)} placeholder="example.com" aria-label={tx("域名", "Name")} />
          <Select className={`w-auto ${inputClass}`} value={type} onChange={(event) => setType(event.target.value)} aria-label={tx("记录类型", "Record type")}>{["A", "AAAA", "CNAME", "MX", "TXT", "NS"].map((item) => <option key={item}>{item}</option>)}</Select>
          <Button size="sm" type="submit" disabled={busy || !name.trim()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("对比", "Compare")}</Button>
        </form>
        {error && <p className="text-sm text-destructive">{error}</p>}
        {result && (
          <>
            <p className={cn("text-sm", groups.count > 1 ? "text-warning" : "text-success")}>{groups.count === 0 ? tx("所有公共 DNS 都没有返回 {t} 记录", "No public resolver returned a {t} record", { t: result.type }) : groups.count === 1 ? tx("各公共 DNS 返回一致", "The public resolvers agree") : tx("公共 DNS 返回了 {n} 种不同结果（可能是按地区解析、CDN，或记录还在生效中）", "The public resolvers returned {n} different answers (geo DNS, a CDN, or a change still propagating)", { n: groups.count })}</p>
            <div className="overflow-auto">
              <Table>
                <TableHeader><TableRow><TableHead>{tx("解析服务器", "Resolver")}</TableHead><TableHead>{tx("结果", "Answer")}</TableHead><TableHead className="text-right">{tx("耗时", "Time")}</TableHead></TableRow></TableHeader>
                <TableBody>
                  {(result.type === "A" || result.type === "AAAA") && (
                    <TableRow className="bg-primary/5">
                      <TableCell>{tx("这台主机", "This host")}<span className="block text-xs text-muted-foreground">getent · /etc/hosts</span></TableCell>
                      <TableCell className="break-all font-mono text-xs">{result.hostError ? <span className="text-destructive">{result.hostError}</span> : result.host.length ? <span className={cn(groups.common && hostKey !== groups.common && "text-warning")}>{result.host.join("  ")}</span> : <span className="text-muted-foreground">{tx("无法解析", "Not resolved")}</span>}</TableCell>
                      <TableCell />
                    </TableRow>
                  )}
                  {result.answers.map((answer) => (
                    <TableRow key={answer.resolver.id}>
                      <TableCell>{answer.resolver.name}<span className="block font-mono text-xs text-muted-foreground">{answer.resolver.address}</span></TableCell>
                      <TableCell className="break-all font-mono text-xs">{answer.error ? <span className="text-destructive">{/no such host/i.test(answer.error) ? tx("不存在该记录", "No such record") : /timeout|i\/o/i.test(answer.error) ? tx("超时", "Timed out") : answer.error}</span> : <span className={cn(groups.count > 1 && answer.records.join(",") !== groups.common && "text-warning")}>{answer.records.join("  ") || "—"}</span>}</TableCell>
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
      if (result.error && !result.bytes) toast(tx("测速失败", "Speed test failed"), result.error);
      else toast(tx("下载速度 {n} Mbps", "Download {n} Mbps", { n: mbps(result.bytesPerSecond).toFixed(1) }), `${formatBytes(result.bytes)} · ${result.seconds.toFixed(1)}s`);
      history.reload();
    } catch (reason) {
      toast(tx("测速失败", "Speed test failed"), errorMessage(reason, t));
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
        <CardTitle className="flex items-center gap-2"><Gauge className="h-4 w-4 text-primary" />{tx("带宽测速", "Bandwidth test")}</CardTitle>
        <CardDescription>{tx("在这台主机上下载最多 100 MB（最长 20 秒）测下行速度，结果保存在主机上，便于对比不同时间段和不同线路。", "Downloads up to 100 MB (20 seconds at most) on this host to measure download speed; results are kept on the host to compare times of day and routes.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap gap-2">
          <Select className={`w-auto ${inputClass}`} value={source} onChange={(event) => setSource(event.target.value)} aria-label={tx("测速源", "Source")}>
            {SPEED_SOURCES.map((item) => <option key={item.url} value={item.url}>{tx(item.zh, item.en)}</option>)}
            <option value="custom">{tx("自定义网址…", "Custom URL…")}</option>
          </Select>
          {source === "custom" && <Input className={`w-auto ${cn(inputClass, "w-80 font-mono")}`} value={custom} onChange={(event) => setCustom(event.target.value)} placeholder="https://example.com/100mb.bin" aria-label={tx("测速网址", "Test URL")} />}
          <Button size="sm" onClick={() => void run()} disabled={busy || !/^https?:\/\/\S+$/.test(url)}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{busy ? tx("测速中（约 20 秒）", "Testing (about 20s)") : tx("开始测速", "Run test")}</Button>
        </div>
        {history.error && !history.data ? <ErrorNotice error={history.error} onRetry={history.reload} compact /> : !results.length ? <p className="text-sm text-muted-foreground">{history.data ? tx("还没有测速记录", "No tests yet") : t("common.loading")}</p> : (
          <>
            {/* A single test would be one bar filling the box: it is only listed. */}
            {recent.length > 1 && <div className="flex h-28 items-end gap-1 rounded-lg border bg-muted/20 p-2" role="img" aria-label={tx("历次测速的下载速度", "Download speed of past tests")}>
              {recent.map((item, index) => <div key={index} className={cn("min-w-[6px] max-w-8 flex-1 rounded-t-sm", item.error && !item.bytes ? "bg-destructive" : "bg-primary")} style={{ height: `${Math.max(4, (mbps(item.bytesPerSecond) / top) * 100)}%` }} title={`${formatTimestamp(new Date(item.at * 1000).toISOString())} · ${label(item.url)} · ${mbps(item.bytesPerSecond).toFixed(1)} Mbps`} />)}
            </div>}
            <div className="max-h-56 overflow-auto rounded-lg border text-xs">
              {[...results].reverse().slice(0, 30).map((item, index) => (
                <div key={index} className="flex flex-wrap items-center gap-x-3 border-b px-2 py-1">
                  <span className="w-36 tabular-nums">{formatTimestamp(new Date(item.at * 1000).toISOString())}</span>
                  <span className="min-w-0 flex-1 truncate" title={item.url}>{label(item.url)}</span>
                  {item.status >= 400 || (item.error && !item.bytes) ? <span className="text-destructive" title={item.error}>{tx("失败", "Failed")}{item.status ? ` · HTTP ${item.status}` : ""}</span> : <><span className="w-24 text-right font-medium tabular-nums">{mbps(item.bytesPerSecond).toFixed(1)} Mbps</span><span className="w-28 text-right tabular-nums text-muted-foreground">{formatBytes(item.bytes)} · {item.seconds.toFixed(1)}s</span></>}
                </div>
              ))}
            </div>
          </>
        )}
      </CardContent>
    </Card>
  );
}
