import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useEffect, useMemo, useState } from "react";
import { Gauge, Loader2, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Radio } from "@/components/ui/radio-group";
import "@/i18n/pages/security-site";

type JsonRecord = Record<string, unknown>;

export interface SiteRef { domain: string; port: number; root: string; proxy: string }

interface SpeedRun { status: number; dnsMs: number; connectMs: number; tlsMs: number; ttfbMs: number; totalMs: number; bytes: number; protocol: string; remoteIp?: string; error?: string }
interface SpeedProbe { probe: string; name: string; runs: SpeedRun[]; median: SpeedRun; headers?: Record<string, string>; certDays?: number; error?: string }
interface SpeedReport { url: string; testedAt: string; probes: SpeedProbe[]; grade: string; advice: Array<{ key: string; level: string; title: string; detail: string; optimize?: string }>; staticUrl?: string }

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

const fmtMs = (value: number) => value >= 1000 ? `${(value / 1000).toFixed(2)} s` : `${value.toFixed(0)} ms`;
const fmtBytes = (value: number) => value >= 1048576 ? `${(value / 1048576).toFixed(1)} MB` : value >= 1024 ? `${(value / 1024).toFixed(1)} KB` : `${value} B`;

/** Speed test from several probes, recommendations and one-click nginx optimisation. */
export function SiteSpeedDialog({ hostId, site, open, onOpenChange }: { hostId: string; site: SiteRef; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const hostList = hosts.data?.hosts || [];
  const siteHost = hostList.find((item) => item.id === hostId);
  const [url, setUrl] = useState(`http://${site.domain}${site.port && site.port !== 80 ? `:${site.port}` : ""}/`);
  const [resolve, setResolve] = useState("");
  const [probes, setProbes] = useState<Set<string>>(new Set([hostId]));
  const [running, setRunning] = useState(false);
  const [report, setReport] = useState<SpeedReport | null>(null);
  const [before, setBefore] = useState<SpeedReport | null>(null);
  const [options, setOptions] = useState<Set<string>>(new Set());
  const [applying, setApplying] = useState(false);
  const slug = site.domain.toLowerCase().replace(/\./g, "-");
  const last = useV8Query((signal) => v8Api.getSecurityReport(hostId, `speed:${slug}`, { signal }).then((value) => record(value)).catch(() => null), [hostId, slug, open], { passSignal: true, dedupKey: `speed:${hostId}:${slug}:${open}` });
  useEffect(() => { if (siteHost && !resolve) setResolve(siteHost.address); }, [siteHost]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (!report && last.data?.report) setReport(last.data.report as SpeedReport); }, [last.data]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { setOptions(new Set((report?.advice || []).map((item) => item.optimize).filter((value): value is string => Boolean(value)))); }, [report]);
  const test = async () => {
    setRunning(true);
    try {
      const result = record(await v8Api.runSecuritySpeedTest({ url, resolve: resolve || undefined, hostIds: [...probes], siteHostId: hostId, domain: site.domain }));
      setReport(result.report as SpeedReport);
      return result.report as SpeedReport;
    } catch (error) {
      toast(t("securitySite.speedTestFailed"), errorMessage(error, t));
      return null;
    } finally { setRunning(false); }
  };
  const optimize = async () => {
    const chosen = [...options];
    const labels: Record<string, string> = { gzip: t("securitySite.enableGzip"), headers: t("securitySite.addSecurityHeaders"), server_tokens: t("securitySite.hideTheNginxVersion"), static_cache: t("securitySite.cacheStaticFilesFor"), http2: t("securitySite.enableHttp2"), brotli: t("securitySite.enableBrotliCompression") };
    if (!await confirm(`${chosen.map((key) => `• ${labels[key] || key}`).join("\n")}\n\n${t("securitySite.writtenToEtcNginx", { slug })}`, { title: t("securitySite.applyOptimisation"), confirmLabel: t("securitySite.apply") })) return;
    setApplying(true);
    try {
      const result = record(await v8Api.optimizeSecuritySite({ hostId, domain: site.domain, options: chosen, proxy: Boolean(site.proxy) }));
      toast(t("securitySite.applied"), String(result.message || ""));
      setBefore(report);
      await test();
    } catch (error) {
      toast(t("securitySite.notApplied"), errorMessage(error, t));
    } finally { setApplying(false); }
  };
  const levelVariant = (level: string): "success" | "warning" | "danger" | "outline" => level === "good" ? "success" : level === "warn" ? "warning" : level === "bad" ? "danger" : "outline";
  const compare = useMemo(() => {
    if (!before || !report) return null;
    const pick = (value: SpeedReport) => value.probes.find((probe) => !probe.error) || value.probes[0];
    const a = pick(before), b = pick(report);
    return { name: b.name, ttfb: [a.median.ttfbMs, b.median.ttfbMs], total: [a.median.totalMs, b.median.totalMs], bytes: [a.median.bytes, b.median.bytes], encoding: [a.headers?.["content-encoding"] || "—", b.headers?.["content-encoding"] || "—"] };
  }, [before, report]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-4xl">
        {confirmDialog}
        <DialogHeader><DialogTitle>{t("securitySite.siteCheckSpeedAnd")} — {site.domain}</DialogTitle><DialogDescription>{t("securitySite.measuredFromThePanel")}</DialogDescription></DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          <div className="grid gap-2 sm:grid-cols-[1fr_12rem]">
            <Input className="w-auto h-9 rounded-lg border bg-background px-3 font-mono text-sm" value={url} onChange={(event) => setUrl(event.target.value)} aria-label={t("securitySite.url")} />
            <Input className="w-auto h-9 rounded-lg border bg-background px-3 font-mono text-sm" value={resolve} onChange={(event) => setResolve(event.target.value.trim())} placeholder={t("securitySite.resolveToOptionalIp")} aria-label={t("securitySite.resolveTo")} />
          </div>
          <div className="flex flex-wrap items-center gap-3 text-xs">
            <span className="text-muted-foreground">{t("securitySite.probes")}</span>
            <label className="flex items-center gap-1"><Checkbox checked disabled />{t("securitySite.panelServer")}</label>
            {hostList.filter((item) => item.enabled).map((item) => <label key={item.id} className="flex items-center gap-1"><Checkbox checked={probes.has(item.id)} onChange={() => setProbes((current) => { const next = new Set(current); if (next.has(item.id)) next.delete(item.id); else next.add(item.id); return next; })} />{item.name}{item.id === hostId ? t("securitySite.localVia1270") : ""}</label>)}
            <Button size="sm" className="ml-auto" onClick={() => void test()} disabled={running || applying}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Gauge className="h-4 w-4" />}{t("securitySite.runTest")}</Button>
          </div>
          {report ? <>
            <div className="flex flex-wrap items-baseline gap-3"><span className="text-3xl font-semibold">{report.grade}</span><span className="text-xs text-muted-foreground">{t("securitySite.gradeFromTheSlowest")} · {formatTimestamp(report.testedAt)}</span></div>
            <div className="overflow-x-auto">
              <Table className="min-w-[42rem]">
                <TableHeader><TableRow><TableHead>{t("securitySite.probe")}</TableHead><TableHead>{t("securitySite.status")}</TableHead><TableHead>DNS</TableHead><TableHead>{t("securitySite.connect")}</TableHead><TableHead>TLS</TableHead><TableHead>{t("securitySite.ttfb")}</TableHead><TableHead>{t("securitySite.total")}</TableHead><TableHead>{t("securitySite.size")}</TableHead><TableHead>{t("securitySite.protocol")}</TableHead></TableRow></TableHeader>
                <TableBody>{report.probes.map((probe) => <TableRow key={probe.probe}>
                  <TableCell>{probe.name}{probe.median.remoteIp ? <span className="block font-mono text-micro text-muted-foreground">{probe.median.remoteIp}</span> : null}</TableCell>
                  {probe.error ? <TableCell colSpan={8} className="text-xs text-destructive">{probe.error}</TableCell> : <>
                    <TableCell><Badge variant={probe.median.status < 400 ? "outline" : "danger"}>{probe.median.status}</Badge></TableCell>
                    <TableCell className="text-xs">{fmtMs(probe.median.dnsMs)}</TableCell><TableCell className="text-xs">{fmtMs(probe.median.connectMs)}</TableCell><TableCell className="text-xs">{probe.median.tlsMs ? fmtMs(probe.median.tlsMs) : "—"}</TableCell>
                    <TableCell className="font-medium">{fmtMs(probe.median.ttfbMs)}</TableCell><TableCell>{fmtMs(probe.median.totalMs)}</TableCell><TableCell className="text-xs">{fmtBytes(probe.median.bytes)}</TableCell><TableCell className="text-xs">{probe.median.protocol}</TableCell>
                  </>}
                </TableRow>)}</TableBody>
              </Table>
            </div>
            {compare ? <div className="rounded-lg border border-primary/30 bg-primary/5 p-3 text-xs"><p className="mb-1 font-medium">{t("securitySite.beforeAndAfter", { n: compare.name })}</p><p>{t("securitySite.ttfb")} {fmtMs(compare.ttfb[0])} → {fmtMs(compare.ttfb[1])} · {t("securitySite.total")} {fmtMs(compare.total[0])} → {fmtMs(compare.total[1])} · {t("securitySite.transferred")} {fmtBytes(compare.bytes[0])} → {fmtBytes(compare.bytes[1])} · {t("securitySite.compression")} {compare.encoding[0]} → {compare.encoding[1]}</p></div> : null}
            <div className="space-y-1.5">
              <p className="text-xs font-medium text-muted-foreground">{t("securitySite.findings")}</p>
              {report.advice.map((item) => <div key={item.key} className="flex items-start gap-2 rounded-lg border p-2 text-xs">
                <Badge variant={levelVariant(item.level)}>{{ good: t("securitySite.good"), warn: t("securitySite.advice"), bad: t("securitySite.problem"), info: t("securitySite.info") }[item.level] || item.level}</Badge>
                <span className="min-w-0 flex-1"><span className="block font-medium">{item.title}</span>{item.detail ? <span className="block break-all text-muted-foreground">{item.detail}</span> : null}</span>
                {item.optimize ? <label className="flex shrink-0 items-center gap-1"><Checkbox checked={options.has(item.optimize)} onChange={() => setOptions((current) => { const next = new Set(current); if (next.has(item.optimize!)) next.delete(item.optimize!); else next.add(item.optimize!); return next; })} />{t("securitySite.fix")}</label> : null}
              </div>)}
            </div>
          </> : <p className="text-muted-foreground">{t("securitySite.noResultsYet")}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>{t("securitySite.close")}</Button>
          <Button onClick={() => void optimize()} disabled={!options.size || applying || running}>{applying ? <Loader2 className="h-4 w-4 animate-spin" /> : null}{t("securitySite.applySelected", { n: options.size })}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

interface TamperSite { slug: string; domain: string; root: string; mode: string; excludes: string[]; files: number; status: string; message?: string; lastCheck?: string; unlockUntil?: string; snapshotKb?: number; timer?: string; updatedAt: string }

/** Web tamper protection for one site. */
export function SiteTamperDialog({ hostId, site, open, onOpenChange }: { hostId: string; site: SiteRef; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [tick, setTick] = useState(0);
  const status = useV8Query((signal) => open ? v8Api.listSecurityTamper(hostId, { signal }).then((value) => record(value)) : Promise.resolve(null), [hostId, open], { passSignal: true, refresh: tick, dedupKey: `tamper:${hostId}:${open}` });
  const slug = site.domain.toLowerCase().replace(/\./g, "-");
  const current = ((status.data?.sites || []) as TamperSite[]).find((item) => item.slug === slug);
  const defaults = (status.data?.defaults || []) as string[];
  const [mode, setMode] = useState("watch");
  const [root, setRoot] = useState(site.root);
  const [excludes, setExcludes] = useState("");
  const [minutes, setMinutes] = useState(30);
  const [busy, setBusy] = useState("");
  useEffect(() => {
    if (current) { setMode(current.mode); setRoot(current.root); setExcludes(current.excludes.join("\n")); }
    else if (status.data) setExcludes(defaults.join("\n"));
  }, [status.data]); // eslint-disable-line react-hooks/exhaustive-deps
  const act = async (action: string, extra: JsonRecord, question: string, title: string) => {
    if (!await confirm(question, { title, confirmLabel: t("securitySite.confirm"), destructive: action === "disable" })) return;
    setBusy(action);
    try {
      record(await v8Api.runSecurityTamperAction(hostId, { action, domain: site.domain, ...extra }));
      toast(t("securitySite.done"), title);
      setTick((value) => value + 1);
    } catch (error) {
      toast(t("securitySite.failed"), errorMessage(error, t));
    } finally { setBusy(""); }
  };
  const modes: Array<[string, string, string]> = [
    ["watch", t("securitySite.watch"), t("securitySite.comparesEveryMinuteAnd")],
    ["restore", t("securitySite.autoRestore"), t("securitySite.changedOrDeletedFiles")],
    ["lock", t("securitySite.lock"), t("securitySite.marksFilesImmutableChattr")],
  ];
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl">
        {confirmDialog}
        <DialogHeader><DialogTitle>{t("securitySite.webTamperProtection")} — {site.domain}</DialogTitle><DialogDescription>{t("securitySite.theHostChecksThe")}</DialogDescription></DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          {status.loading && !status.data ? <LoadingState className="py-4" /> : current ? (
            <div className="space-y-1 rounded-lg border p-3 text-xs">
              <div className="flex flex-wrap items-center gap-2"><Badge variant={current.status === "active" ? "success" : current.status === "pending" ? "outline" : "danger"}>{current.status === "active" ? t("securitySite.protected") : current.status === "pending" ? t("securitySite.enabling") : t("securitySite.problem2")}</Badge><Badge variant="outline">{modes.find((item) => item[0] === current.mode)?.[1] || current.mode}</Badge><span>{t("securitySite.files", { n: current.files })}</span>{current.snapshotKb ? <span>{t("securitySite.snapshot")} {(current.snapshotKb / 1024).toFixed(1)} MB</span> : null}<span className="text-muted-foreground">{t("securitySite.timer")}: {current.timer || "—"}</span></div>
              <p className="text-muted-foreground">{t("securitySite.lastCheck")} {current.lastCheck ? formatTimestamp(current.lastCheck) : "—"}{current.unlockUntil ? ` · ${t("securitySite.unlockedUntil")} ${formatTimestamp(current.unlockUntil)}` : ""}</p>
              {current.message ? <p className="text-destructive">{current.message}</p> : null}
            </div>
          ) : <p className="text-muted-foreground">{t("securitySite.tamperProtectionIsOff")}</p>}
          <div className="space-y-2">
            {modes.map(([key, label, detail]) => <label key={key} className="flex items-start gap-2 rounded-lg border p-2"><Radio name="tamper-mode" className="mt-1" checked={mode === key} onChange={() => setMode(key)} /><span><span className="block font-medium">{label}</span><span className="text-xs text-muted-foreground">{detail}</span></span></label>)}
          </div>
          <label className="block text-xs"><span className="text-muted-foreground">{t("securitySite.protectedDirectory")}</span><Input className="mt-1 h-9 w-full rounded-lg border bg-background px-3 font-mono text-sm" value={root} onChange={(event) => setRoot(event.target.value.trim())} /></label>
          <label className="block text-xs"><span className="text-muted-foreground">{t("securitySite.excludeOneDirectoryName")}</span><Textarea className="mt-1 h-24 w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" value={excludes} onChange={(event) => setExcludes(event.target.value)} /></label>
        </DialogBody>
        <DialogFooter>
          {current ? <>
            <Button variant="ghost" className="text-destructive" disabled={Boolean(busy)} onClick={() => void act("disable", {}, t("securitySite.stopsProtectingTheDirectory"), t("securitySite.turnOff"))}>{t("securitySite.turnOff2")}</Button>
            {current.mode === "lock" ? <span className="flex items-center gap-1"><Input type="number" min={1} max={1440} className="h-9 w-20 rounded-lg border bg-background px-2 text-sm" value={minutes} onChange={(event) => setMinutes(Number(event.target.value))} aria-label={t("securitySite.minutes")} /><Button variant="outline" disabled={Boolean(busy)} onClick={() => void act("unlock", { minutes }, t("securitySite.unlockForMinutesTo", { m: minutes }), t("securitySite.unlock"))}>{t("securitySite.unlock")}</Button></span> : null}
            <Button variant="outline" disabled={Boolean(busy)} onClick={() => void act("accept", {}, t("securitySite.takesTheCurrentFiles"), t("securitySite.updateBaseline"))}>{t("securitySite.updateBaseline")}</Button>
          </> : null}
          <Button disabled={Boolean(busy) || !root} onClick={() => void act("enable", { root, mode, excludes: excludes.split("\n").map((item) => item.trim()).filter(Boolean) }, t("securitySite.startsProtectionWithThe", { mode: modes.find((item) => item[0] === mode)?.[1] || mode }), current ? t("securitySite.updateProtection") : t("securitySite.turnOn"))}>{busy === "enable" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ShieldCheck className="h-4 w-4" />}{current ? t("securitySite.saveAndRebuildBaseline") : t("securitySite.turnOn2")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Protected sites of a host, for the Security Center host view. */
export function TamperOverviewCard({ hostId, tick }: { hostId: string; tick: number }) {
  const { t } = useI18n();
  const status = useV8Query((signal) => v8Api.listSecurityTamper(hostId, { signal }).then((value) => record(value)), [hostId], { passSignal: true, refresh: tick, dedupKey: `tamper-overview:${hostId}` });
  const sites = (status.data?.sites || []) as TamperSite[];
  const modeLabel = (mode: string) => ({ watch: t("securitySite.watch"), restore: t("securitySite.autoRestore"), lock: t("securitySite.lock") } as Record<string, string>)[mode] || mode;
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{t("securitySite.webTamperProtection")}</CardTitle><CardDescription>{t("securitySite.turnItOnPer")}</CardDescription></CardHeader>
      <CardContent className="text-sm">
      {status.loading && !status.data ? <LoadingState className="py-4" /> : sites.length ? <div className="divide-y">{sites.map((site) => <div key={site.slug} className="flex flex-wrap items-center gap-2 py-1.5 text-xs"><Badge variant={site.status === "active" ? "success" : "danger"}>{modeLabel(site.mode)}</Badge><span className="font-medium">{site.domain}</span><span className="font-mono text-muted-foreground">{site.root}</span><span className="ml-auto text-muted-foreground">{t("securitySite.files", { n: site.files })} · {site.lastCheck ? formatTimestamp(site.lastCheck) : "—"}</span>{site.message ? <span className="w-full text-destructive">{site.message}</span> : null}</div>)}</div> : <p className="text-xs text-muted-foreground">{t("securitySite.noProtectedSitesOn")}</p>}
      </CardContent>
    </Card>
  );
}
