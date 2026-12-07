import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { uiLocale } from "@/lib/formatters";
import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent } from "react";
import { AlertTriangle, CheckCircle2, Cpu, HardDrive, Network, Pause, Play, ShieldAlert } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatBytes, formatDuration, formatPercent, formatRate } from "@/lib/formatters";
import { metricColor, toneColor } from "@/lib/chart-colors";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/monitoring-live";

type JsonRecord = Record<string, unknown>;
type Tone = "ok" | "warn" | "danger" | undefined;

/** One point of the in-browser rolling window built from successive live samples. */
export interface LivePoint {
  at: number;
  cpu?: number;
  memory?: number;
  load?: number;
  rx?: number;
  tx?: number;
  read?: number;
  write?: number;
  iowait?: number;
}
type SeriesKey = Exclude<keyof LivePoint, "at">;

const WINDOW = 120;
const INTERVALS = [2, 5, 10, 30] as const;
const TONE_COLOR = toneColor;

function record(value: unknown): JsonRecord {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as JsonRecord) : {};
}
function list(value: unknown): JsonRecord[] {
  return Array.isArray(value) ? (value.filter((item) => item && typeof item === "object") as JsonRecord[]) : [];
}
function num(value: unknown): number | undefined {
  const number = typeof value === "number" ? value : typeof value === "string" && value.trim() !== "" ? Number(value) : NaN;
  return Number.isFinite(number) ? number : undefined;
}
function sum(items: JsonRecord[], key: string) {
  const values = items.map((item) => num(item[key])).filter((value): value is number => value !== undefined);
  return values.length ? values.reduce((total, value) => total + value, 0) : undefined;
}
/** Loopback and container bridges inflate totals without reflecting host traffic. */
function physicalInterface(name: string) {
  return name !== "lo" && !/^(veth|docker|br-|virbr|spv|cni|flannel|cali)/.test(name);
}

export function livePointFromSample(sample: unknown): LivePoint {
  const current = record(sample);
  const networks = list(current.network).filter((item) => physicalInterface(String(item.interface || "")));
  const disks = list(current.diskIO);
  const capturedAt = Date.parse(String(current.capturedAt || ""));
  return {
    at: Number.isFinite(capturedAt) ? capturedAt : Date.now(),
    cpu: num(record(current.cpu).usage),
    memory: num(record(current.memory).usage),
    load: num(record(current.load).one),
    rx: sum(networks, "receiveRateBytes"),
    tx: sum(networks, "transmitRateBytes"),
    read: sum(disks, "readRateBytes"),
    write: sum(disks, "writeRateBytes"),
    iowait: num(record(current.cpu).iowait),
  };
}

/** Appends a point unless it repeats the last sample time, keeping at most WINDOW points. */
export function appendLivePoint(points: LivePoint[], point: LivePoint, limit = WINDOW) {
  if (points.length && points[points.length - 1].at === point.at) return points;
  const next = [...points, point];
  return next.length > limit ? next.slice(next.length - limit) : next;
}

/** Which points start a new line segment: those that come over three usual
 * sample intervals after the one before, so a stretch without samples (an
 * Agent that was away) shows as a gap and not a straight join (B6-02). */
export function liveGaps(points: LivePoint[]) {
  const steps = points.slice(1).map((point, i) => point.at - points[i].at).filter((step) => step > 0).sort((a, b) => a - b);
  const usual = steps.length ? steps[Math.floor(steps.length / 2)] : 0;
  return points.map((point, i) => i > 0 && usual > 0 && point.at - points[i - 1].at > usual * 3);
}

function tone(value: number | undefined, warn: number, danger: number): Tone {
  if (value === undefined) return undefined;
  return value >= danger ? "danger" : value >= warn ? "warn" : "ok";
}
function clock(at: number) {
  return new Date(at).toLocaleTimeString(uiLocale(), { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

/** Ring gauge for a 0–100 utilisation value. */
function Gauge({ label, value, detail, state }: { label: string; value?: number; detail?: string; state: Tone }) {
  const radius = 34;
  const circumference = 2 * Math.PI * radius;
  const filled = (Math.min(100, Math.max(0, value ?? 0)) / 100) * circumference;
  return (
    <div className="flex flex-col items-center gap-1 text-center">
      <div className="relative h-24 w-24">
        <svg viewBox="0 0 80 80" className="h-full w-full -rotate-90">
          <circle cx={40} cy={40} r={radius} fill="none" stroke="currentColor" strokeOpacity={0.1} strokeWidth={7} />
          {value !== undefined ? <circle cx={40} cy={40} r={radius} fill="none" stroke={TONE_COLOR[state ?? "ok"]} strokeWidth={7} strokeLinecap="round" strokeDasharray={`${filled} ${circumference}`} style={{ transition: "stroke-dasharray .6s ease" }} /> : null}
        </svg>
        <div className="absolute inset-0 flex flex-col items-center justify-center">
          <span className="text-lg font-semibold tabular-nums">{value === undefined ? "—" : formatPercent(value)}</span>
        </div>
      </div>
      <span className="text-sm font-medium">{label}</span>
      {detail ? <span className="max-w-[9rem] truncate text-xs text-muted-foreground" title={detail}>{detail}</span> : null}
    </div>
  );
}

/** Thin horizontal meter used inside resource panels. */
function Meter({ value, state }: { value?: number; state?: Tone }) {
  return (
    <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
      <div className="h-full rounded-full transition-[width] duration-500" style={{ width: `${Math.min(100, Math.max(0, value ?? 0))}%`, backgroundColor: TONE_COLOR[state ?? "ok"] }} />
    </div>
  );
}

function Row({ label, value, hint }: { label: string; value: string; hint?: string }) {
  return (
    <div className="flex items-baseline justify-between gap-3 py-1.5 text-sm">
      <span className="text-muted-foreground">{label}</span>
      <span className="text-right font-medium tabular-nums">{value}{hint ? <span className="ml-1 text-xs font-normal text-muted-foreground">{hint}</span> : null}</span>
    </div>
  );
}

interface SeriesSpec { key: SeriesKey; label: string; color: string }
interface ChartView { id: string; label: string; series: SeriesSpec[]; max?: number; format: (value?: number) => string }

/** Large rolling chart with a hover crosshair and per-series min/avg/max. */
function FocusChart({ points, view }: { points: LivePoint[]; view: ChartView }) {
  const { t } = useI18n();
  const [hover, setHover] = useState<number | null>(null);
  const width = 800;
  const height = 240;
  const step = width / (WINDOW - 1);
  const offset = (WINDOW - points.length) * step;
  const values = points.flatMap((point) => view.series.map((serie) => point[serie.key])).filter((value): value is number => value !== undefined);
  const top = view.max ?? Math.max(1, ...values) * 1.15;
  const x = (index: number) => (points.length <= 1 ? width : offset + index * step);
  const y = (value: number) => height - Math.min(1, value / top) * (height - 8) - 4;
  const index = hover ?? points.length - 1;
  const focus = points[index];
  const gaps = liveGaps(points);

  const onMove = (event: MouseEvent<HTMLDivElement>) => {
    if (!points.length) return;
    const rect = event.currentTarget.getBoundingClientRect();
    const position = ((event.clientX - rect.left) / rect.width) * width;
    setHover(Math.max(0, Math.min(points.length - 1, Math.round((position - offset) / step))));
  };

  const stats = view.series.map((serie) => {
    const series = points.map((point) => point[serie.key]).filter((value): value is number => value !== undefined);
    return { ...serie, min: series.length ? Math.min(...series) : undefined, max: series.length ? Math.max(...series) : undefined, avg: series.length ? series.reduce((a, b) => a + b, 0) / series.length : undefined };
  });

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-1">
        {view.series.map((serie) => (
          <div key={serie.key} className="flex items-baseline gap-2">
            <span className="h-2.5 w-2.5 self-center rounded-full" style={{ backgroundColor: serie.color }} />
            <span className="text-xs text-muted-foreground">{serie.label}</span>
            <span className="text-xl font-semibold tabular-nums">{view.format(focus?.[serie.key])}</span>
          </div>
        ))}
        <span className="ml-auto text-xs text-muted-foreground tabular-nums">{focus ? (hover === null ? t("monitoringLive.latest", { t: clock(focus.at) }) : clock(focus.at)) : "—"}</span>
      </div>
      <div className="relative cursor-crosshair select-none" onMouseMove={onMove} onMouseLeave={() => setHover(null)}>
        <svg viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" className="h-56 w-full sm:h-64" role="img" aria-label={view.label}>
          {[0.25, 0.5, 0.75].map((ratio) => <line key={ratio} x1={0} x2={width} y1={height * ratio} y2={height * ratio} stroke="currentColor" strokeOpacity={0.07} />)}
          {view.series.map((serie, position) => {
            let pen = false;
            const path = points.map((point, i) => {
              const value = point[serie.key];
              if (value === undefined) { pen = false; return ""; }
              if (gaps[i]) pen = false;
              const command = pen ? "L" : "M";
              pen = true;
              return `${command}${x(i).toFixed(1)},${y(value).toFixed(1)}`;
            }).join(" ");
            const area = path && position === 0 ? `${path} L${width},${height} L${points.length <= 1 ? width : offset},${height} Z` : "";
            return (
              <g key={serie.key}>
                {area ? <path d={area} fill={serie.color} fillOpacity={0.1} /> : null}
                <path d={path} fill="none" stroke={serie.color} strokeWidth={2} vectorEffect="non-scaling-stroke" strokeLinejoin="round" />
              </g>
            );
          })}
          {hover !== null && focus ? <line x1={x(index)} x2={x(index)} y1={0} y2={height} stroke="currentColor" strokeOpacity={0.35} strokeDasharray="4 4" vectorEffect="non-scaling-stroke" /> : null}
        </svg>
        {hover !== null && focus ? view.series.map((serie) => {
          const value = focus[serie.key];
          return value === undefined ? null : <span key={serie.key} className="pointer-events-none absolute h-2.5 w-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-background" style={{ left: `${(x(index) / width) * 100}%`, top: `${(y(value) / height) * 100}%`, backgroundColor: serie.color }} />;
        }) : null}
        {!points.length ? <div className="absolute inset-0 flex items-center justify-center text-sm text-muted-foreground">{t("monitoringLive.waitingForSamples")}</div> : null}
      </div>
      <div className="flex justify-between text-micro text-muted-foreground tabular-nums">
        <span>{points.length ? clock(points[0].at) : ""}</span>
        <span>{t("monitoringLive.lastSamples", { n: points.length })}</span>
        <span>{points.length ? clock(points[points.length - 1].at) : ""}</span>
      </div>
      <div className="overflow-x-auto">
        <Table dense>
          <TableHeader><TableRow><TableHead>{t("monitoringLive.metric")}</TableHead><TableHead className="text-right">{t("monitoringLive.min")}</TableHead><TableHead className="text-right">{t("monitoringLive.avg")}</TableHead><TableHead className="text-right">{t("monitoringLive.max")}</TableHead></TableRow></TableHeader>
          <TableBody>{stats.map((item) => <TableRow key={item.key}><TableCell><span className="mr-2 inline-block h-2 w-2 rounded-full" style={{ backgroundColor: item.color }} />{item.label}</TableCell><TableCell className="text-right tabular-nums">{view.format(item.min)}</TableCell><TableCell className="text-right tabular-nums">{view.format(item.avg)}</TableCell><TableCell className="text-right tabular-nums">{view.format(item.max)}</TableCell></TableRow>)}</TableBody>
        </Table>
      </div>
    </div>
  );
}

/** Tiny inline trend line for a single series. */
function Trend({ points, keyName, color, max }: { points: LivePoint[]; keyName: SeriesKey; color: string; max?: number }) {
  const values = points.map((point) => point[keyName]);
  const defined = values.filter((value): value is number => value !== undefined);
  if (defined.length < 2) return <div className="h-8" />;
  const top = max ?? Math.max(1, ...defined) * 1.1;
  const gaps = liveGaps(points);
  const path = values.map((value, i) => value === undefined ? "" : `${i === 0 || values[i - 1] === undefined || gaps[i] ? "M" : "L"}${((i / (values.length - 1)) * 120).toFixed(1)},${(30 - Math.min(1, value / top) * 28 - 1).toFixed(1)}`).join(" ");
  return <svg viewBox="0 0 120 30" preserveAspectRatio="none" className="h-8 w-full"><path d={path} fill="none" stroke={color} strokeWidth={1.5} vectorEffect="non-scaling-stroke" /></svg>;
}

/**
 * LiveMonitor polls the live sampling endpoint (`live=1`) on a fixed cadence
 * and keeps a rolling window in the browser, so the real-time view reflects
 * fresh host data for Direct SSH and Linux Agent hosts alike.
 */
export function LiveMonitor({ hostId, enabled }: { hostId: string; enabled: boolean }) {
  const { t, tx } = useI18n();
  const [intervalSeconds, setIntervalSeconds] = useState<number>(() => {
    try { const stored = Number(window.localStorage.getItem("server-panel-monitor-interval")); return INTERVALS.includes(stored as (typeof INTERVALS)[number]) ? stored : 5; } catch { return 5; }
  });
  const [view, setView] = useState<string>(() => {
    try { return window.localStorage.getItem("server-panel-monitor-view") || "compute"; } catch { return "compute"; }
  });
  const [paused, setPaused] = useState(false);
  const [points, setPoints] = useState<LivePoint[]>([]);
  const [sample, setSample] = useState<JsonRecord | undefined>();
  const [envelope, setEnvelope] = useState<JsonRecord>({});
  const [error, setError] = useState<string>("");
  const [fetching, setFetching] = useState(false);
  const inflight = useRef<AbortController | null>(null);

  useEffect(() => { setPoints([]); setSample(undefined); setEnvelope({}); setError(""); }, [hostId]);
  useEffect(() => { try { window.localStorage.setItem("server-panel-monitor-interval", String(intervalSeconds)); } catch { /* storage unavailable */ } }, [intervalSeconds]);
  useEffect(() => { try { window.localStorage.setItem("server-panel-monitor-view", view); } catch { /* storage unavailable */ } }, [view]);

  const poll = useCallback(async () => {
    if (!hostId || !enabled || inflight.current) return;
    const controller = new AbortController();
    inflight.current = controller;
    setFetching(true);
    try {
      const response = record(await v8Api.getMonitoringCurrent({ query: { hostId, live: "1" }, signal: controller.signal }));
      if (response.success === false) throw new Error(String(response.message || response.error || "monitoring failed"));
      const next = record(response.sample);
      setEnvelope(response);
      if (Object.keys(next).length) {
        setSample(next);
        setPoints((previous) => appendLivePoint(previous, livePointFromSample(next)));
      }
      setError("");
    } catch (failure) {
      if (!controller.signal.aborted) setError(errorMessage(failure, t));
    } finally {
      if (inflight.current === controller) inflight.current = null;
      setFetching(false);
    }
  }, [enabled, hostId, t]);

  useEffect(() => {
    if (!enabled || paused || !hostId) return;
    void poll();
    const timer = window.setInterval(() => { if (document.visibilityState === "visible") void poll(); }, intervalSeconds * 1000);
    return () => { window.clearInterval(timer); inflight.current?.abort(); inflight.current = null; };
  }, [enabled, hostId, intervalSeconds, paused, poll]);

  const views = useMemo<ChartView[]>(() => [
    { id: "compute", label: t("monitoringLive.cpuMemory"), max: 100, format: (value) => formatPercent(value), series: [{ key: "cpu", label: "CPU", color: metricColor.cpu }, { key: "memory", label: t("monitoringLive.memory"), color: metricColor.memory }, { key: "iowait", label: "IOWait", color: metricColor.iowait }] },
    { id: "network", label: t("monitoringLive.network"), format: formatRate, series: [{ key: "rx", label: t("monitoringLive.in"), color: metricColor.netRx }, { key: "tx", label: t("monitoringLive.out"), color: metricColor.netTx }] },
    { id: "disk", label: t("monitoringLive.diskIo"), format: formatRate, series: [{ key: "read", label: t("monitoringLive.read"), color: metricColor.diskRead }, { key: "write", label: t("monitoringLive.write"), color: metricColor.diskWrite }] },
    { id: "load", label: t("monitoringLive.load"), format: (value) => value === undefined ? "—" : value.toFixed(2), series: [{ key: "load", label: t("monitoringLive.n1MinLoad"), color: metricColor.load }] },
  ], [tx]);
  // Windows has no load average or iowait; it reports a page file instead of swap.
  const windowsHost = /windows/i.test(String(sample?.os ?? "") + String(sample?.kernel ?? ""));
  const shownViews = windowsHost ? views.filter((item) => item.id !== "load").map((item) => item.id === "compute" ? { ...item, series: item.series.filter((series) => series.key !== "iowait") } : item) : views;
  const activeView = shownViews.find((item) => item.id === view) ?? shownViews[0];

  const cpu = record(sample?.cpu);
  const memory = record(sample?.memory);
  const swap = record(sample?.swap);
  const load = record(sample?.load);
  const latest = points[points.length - 1];
  const disks = list(sample?.disk);
  const diskIO = list(sample?.diskIO);
  const networks = list(sample?.network);
  const processes = list(sample?.processTop);
  const fullest = disks.reduce<JsonRecord | undefined>((top, item) => (num(item.usage) ?? 0) > (num(top?.usage) ?? -1) ? item : top, undefined);
  const cores = num(cpu.cores);
  const loadPerCore = latest?.load !== undefined && cores ? latest.load / cores : undefined;
  const swapUsage = num(swap.totalBytes) ? ((num(swap.usedBytes) ?? 0) / (num(swap.totalBytes) ?? 1)) * 100 : undefined;
  const source = String(sample?.source || envelope.source || "");
  const ageSeconds = latest ? Math.max(0, Math.round((Date.now() - latest.at) / 1000)) : undefined;
  const stale = ageSeconds !== undefined && ageSeconds > Math.max(60, intervalSeconds * 4);
  const netFaults = networks.reduce((total, item) => total + (num(item.receiveErrors) ?? 0) + (num(item.transmitErrors) ?? 0) + (num(item.receiveDrops) ?? 0) + (num(item.transmitDrops) ?? 0), 0);

  const cpuTone = tone(num(cpu.usage), 75, 90);
  const memoryTone = tone(num(memory.usage), 80, 92);
  const diskTone = tone(num(fullest?.usage), 80, 90);
  const swapTone = tone(swapUsage, 50, 80);
  const loadTone = tone(loadPerCore, 1, 2);
  const issues = [
    cpuTone && cpuTone !== "ok" ? { level: cpuTone, text: t("monitoringLive.cpuAt", { v: formatPercent(cpu.usage) }) } : null,
    memoryTone && memoryTone !== "ok" ? { level: memoryTone, text: t("monitoringLive.memoryAt", { v: formatPercent(memory.usage) }) } : null,
    diskTone && diskTone !== "ok" ? { level: diskTone, text: t("monitoringLive.isFull", { m: String(fullest?.mount ?? "/"), v: formatPercent(fullest?.usage) }) } : null,
    loadTone && loadTone !== "ok" ? { level: loadTone, text: t("monitoringLive.loadPerCore", { v: loadPerCore?.toFixed(2) ?? "—" }) } : null,
    swapTone && swapTone !== "ok" ? { level: swapTone, text: t("monitoringLive.swapAt", { v: formatPercent(swapUsage) }) } : null,
    netFaults ? { level: "warn" as const, text: t("monitoringLive.nicErrorsDrops", { n: netFaults }) } : null,
  ].filter((item): item is { level: "warn" | "danger"; text: string } => Boolean(item));
  const verdict: "ok" | "warn" | "danger" = issues.some((item) => item.level === "danger") ? "danger" : issues.length ? "warn" : "ok";
  const VerdictIcon = verdict === "danger" ? ShieldAlert : verdict === "warn" ? AlertTriangle : CheckCircle2;

  return (
    <div className="space-y-4">
      <Card>
        <CardContent className="flex flex-wrap items-center gap-3 py-3 text-sm">
          <span className={`h-2.5 w-2.5 rounded-full ${paused ? "bg-muted-foreground" : error ? "bg-red-500" : stale ? "bg-amber-500" : "animate-pulse bg-emerald-500"}`} />
          <span className="font-medium">{paused ? t("monitoringLive.paused") : error ? t("monitoringLive.collectionFailed") : stale ? t("monitoringLive.delayed") : t("monitoringLive.live")}</span>
          <span className="text-xs text-muted-foreground">
            {t("monitoringLive.source")}：{source === "agent" ? "Agent" : source === "direct_ssh" ? "SSH" : source || "—"}
            {ageSeconds !== undefined ? ` · ${t("monitoringLive.sAgo", { n: ageSeconds })}` : ""}
            {` · ${t("monitoringLive.points", { n: points.length })}`}
          </span>
          <div className="ml-auto flex flex-wrap items-center gap-1">
            <span className="text-xs text-muted-foreground">{t("monitoringLive.interval")}</span>
            {INTERVALS.map((value) => <Button key={value} size="sm" variant={intervalSeconds === value ? "default" : "outline"} onClick={() => setIntervalSeconds(value)}>{value}s</Button>)}
            <Button size="sm" variant="outline" onClick={() => setPaused((value) => !value)} aria-label={paused ? t("monitoringLive.resume") : t("monitoringLive.pause")}>{paused ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}</Button>
            <Button size="sm" variant="outline" onClick={() => void poll()} loading={fetching}>{t("monitoringLive.sampleNow")}</Button>
          </div>
        </CardContent>
      </Card>
      {error ? <Card className="border-red-300 dark:border-red-900"><CardContent className="py-3 text-sm text-red-600 dark:text-red-400">{error}</CardContent></Card> : null}
      {!sample ? (
        <Card><CardContent className="py-12 text-center text-sm text-muted-foreground">{fetching ? t("monitoringLive.collectingTheFirstSample") : t("monitoringLive.noMonitoringDataYet")}</CardContent></Card>
      ) : (
        <>
          <section className="grid gap-4 lg:grid-cols-[minmax(280px,340px)_1fr]">
            <Card className="flex flex-col">
              <CardHeader className="pb-2">
                <div className={`flex items-center gap-3 rounded-lg px-3 py-2.5 ${verdict === "danger" ? "bg-red-500/10 text-red-700 dark:text-red-300" : verdict === "warn" ? "bg-amber-500/10 text-amber-700 dark:text-amber-300" : "bg-emerald-500/10 text-emerald-700 dark:text-emerald-300"}`}>
                  <VerdictIcon className="h-5 w-5 shrink-0" />
                  <div className="min-w-0">
                    <p className="font-semibold">{verdict === "danger" ? t("monitoringLive.atRisk") : verdict === "warn" ? t("monitoringLive.needsAttention") : t("monitoringLive.healthy")}</p>
                    <p className="truncate text-xs opacity-80">{issues.length ? issues.map((item) => item.text).join(" · ") : t("monitoringLive.allResourcesWithinNormal")}</p>
                  </div>
                </div>
              </CardHeader>
              <CardContent className="grid flex-1 grid-cols-2 place-items-center gap-y-4 pt-2">
                <Gauge label="CPU" value={num(cpu.usage)} state={cpuTone} detail={t("monitoringLive.cores", { n: cores ?? "—" })} />
                <Gauge label={t("monitoringLive.memory")} value={num(memory.usage)} state={memoryTone} detail={`${formatBytes(memory.usedBytes)} / ${formatBytes(memory.totalBytes)}`} />
                <Gauge label={t("monitoringLive.disk")} value={num(fullest?.usage)} state={diskTone} detail={fullest ? `${String(fullest.mount)} · ${formatBytes(fullest.freeBytes)} ${t("monitoringLive.free")}` : undefined} />
                <Gauge label={windowsHost ? t("monitoringLive.pageFile") : "Swap"} value={swapUsage} state={swapTone} detail={num(swap.totalBytes) ? `${formatBytes(swap.usedBytes)} / ${formatBytes(swap.totalBytes)}` : t("monitoringLive.disabled")} />
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 space-y-0 pb-2">
                <CardTitle className="text-base">{t("monitoringLive.liveTrend")}</CardTitle>
                <div className="inline-flex rounded-lg border bg-muted/40 p-0.5">
                  {shownViews.map((item) => (
                    <PlainButton key={item.id} type="button" onClick={() => setView(item.id)} className={`rounded-md px-3 py-1 text-xs font-medium transition-colors ${item.id === activeView.id ? "bg-background text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground"}`}>{item.label}</PlainButton>
                  ))}
                </div>
              </CardHeader>
              <CardContent><FocusChart points={points} view={activeView} /></CardContent>
            </Card>
          </section>

          <section className="grid gap-4 xl:grid-cols-3">
            <Card>
              <CardHeader className="pb-1"><CardTitle className="flex items-center gap-2 text-sm"><Cpu className="h-4 w-4 text-primary" />{t("monitoringLive.compute")}</CardTitle><CardDescription>{t("monitoringLive.loadProcessesAndUptime")}</CardDescription></CardHeader>
              <CardContent className="space-y-3">
                <div className="divide-y">
                  {windowsHost ? <>
                    <Row label={t("monitoringLive.cpuUserSystem")} value={`${formatPercent(cpu.user)} / ${formatPercent(cpu.system)}`} />
                    <Row label={t("monitoringLive.tcpConnections")} value={String(sample.tcpConnections ?? "—")} />
                  </> : <>
                    <Row label={t("monitoringLive.load1515")} value={`${num(load.one)?.toFixed(2) ?? "—"} / ${num(load.five)?.toFixed(2) ?? "—"} / ${num(load.fifteen)?.toFixed(2) ?? "—"}`} />
                    <Row label={t("monitoringLive.loadPerCore2")} value={loadPerCore !== undefined ? loadPerCore.toFixed(2) : "—"} hint={loadTone === "danger" ? t("monitoringLive.overloaded") : loadTone === "warn" ? t("monitoringLive.high") : undefined} />
                    <Row label="IOWait" value={formatPercent(cpu.iowait)} />
                  </>}
                  <Row label={t("monitoringLive.uptime")} value={formatDuration(sample.uptimeSeconds)} />
                  <Row label={t("monitoringLive.processes")} value={String(sample.processCount ?? "—")} />
                </div>
                {!windowsHost && <Trend points={points} keyName="load" color={metricColor.load} />}
                <div>
                  <p className="mb-2 text-xs font-medium text-muted-foreground">{t("monitoringLive.topProcessesByCpu")}</p>
                  <div className="space-y-2">
                    {processes.length ? processes.slice(0, 8).map((item, index) => (
                      <div key={`${String(item.pid)}-${index}`} className="space-y-1">
                        <div className="flex items-baseline justify-between gap-2 text-xs">
                          <span className="min-w-0 truncate font-mono" title={String(item.name ?? "")}>{String(item.name ?? "—")}<span className="ml-1.5 text-muted-foreground">#{String(item.pid ?? "—")} · {String(item.user ?? "—")}</span></span>
                          <span className="shrink-0 tabular-nums">{formatPercent(item.cpu)} <span className="text-muted-foreground">/ {formatPercent(item.memory)}</span></span>
                        </div>
                        <Meter value={Math.min(100, (num(item.cpu) ?? 0) / Math.max(1, cores ?? 1))} state="ok" />
                      </div>
                    )) : <p className="text-xs text-muted-foreground">{t("monitoringLive.noProcessData")}</p>}
                  </div>
                </div>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-1"><CardTitle className="flex items-center gap-2 text-sm"><HardDrive className="h-4 w-4 text-orange-500" />{t("monitoringLive.storage")}</CardTitle><CardDescription>{t("monitoringLive.mountCapacityAndBlock")}</CardDescription></CardHeader>
              <CardContent className="space-y-4">
                <div className="grid grid-cols-2 gap-3 rounded-lg bg-muted/40 p-3">
                  <div><p className="text-xs text-muted-foreground">{t("monitoringLive.read")}</p><p className="text-lg font-semibold tabular-nums">{formatRate(latest?.read)}</p><Trend points={points} keyName="read" color={metricColor.diskRead} /></div>
                  <div><p className="text-xs text-muted-foreground">{t("monitoringLive.write")}</p><p className="text-lg font-semibold tabular-nums">{formatRate(latest?.write)}</p><Trend points={points} keyName="write" color={metricColor.diskWrite} /></div>
                </div>
                <div className="space-y-3">
                  {disks.length ? disks.map((item, index) => {
                    const usage = num(item.usage);
                    return (
                      <div key={`${String(item.mount)}-${index}`} className="space-y-1">
                        <div className="flex items-baseline justify-between gap-2 text-xs">
                          <span className="min-w-0 truncate"><span className="font-mono font-medium">{String(item.mount ?? "—")}</span>{String(item.filesystem ?? "") !== String(item.mount ?? "") && <span className="ml-1.5 text-muted-foreground">{String(item.filesystem ?? "")}</span>}</span>
                          <span className="shrink-0 tabular-nums">{formatBytes(item.usedBytes)} / {formatBytes(item.totalBytes)} · {formatPercent(usage)}</span>
                        </div>
                        <Meter value={usage} state={tone(usage, 80, 90)} />
                      </div>
                    );
                  }) : <p className="text-xs text-muted-foreground">{t("monitoringLive.noMounts")}</p>}
                </div>
                {diskIO.length ? (
                  <div className="space-y-1.5 border-t pt-3">
                    {/* Same type as the mount rows above: device in mono, figures in tabular digits. */}
                    {diskIO.map((item) => (
                      <div key={String(item.device)} className="flex items-baseline justify-between gap-2 text-xs">
                        <span className="min-w-0 truncate font-mono font-medium">{String(item.device)}</span>
                        <span className="shrink-0 tabular-nums"><span className="text-muted-foreground">{t("monitoringLive.r")}</span> {formatRate(item.readRateBytes)}<span className="mx-1.5 text-muted-foreground">·</span><span className="text-muted-foreground">{t("monitoringLive.w")}</span> {formatRate(item.writeRateBytes)}</span>
                      </div>
                    ))}
                  </div>
                ) : null}
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-1"><CardTitle className="flex items-center gap-2 text-sm"><Network className="h-4 w-4 text-emerald-500" />{t("monitoringLive.network")}</CardTitle><CardDescription>{t("monitoringLive.ratesAreComputedFrom")}</CardDescription></CardHeader>
              <CardContent className="space-y-4">
                <div className="grid grid-cols-2 gap-3 rounded-lg bg-muted/40 p-3">
                  <div><p className="text-xs text-muted-foreground">{t("monitoringLive.in")}</p><p className="text-lg font-semibold tabular-nums">{formatRate(latest?.rx)}</p><Trend points={points} keyName="rx" color={metricColor.netRx} /></div>
                  <div><p className="text-xs text-muted-foreground">{t("monitoringLive.out")}</p><p className="text-lg font-semibold tabular-nums">{formatRate(latest?.tx)}</p><Trend points={points} keyName="tx" color={metricColor.netTx} /></div>
                </div>
                <Row label={t("monitoringLive.tcpConnections")} value={String(sample.tcpConnections ?? "—")} />
                <div className="space-y-2">
                  {networks.length ? networks.map((item) => {
                    const faults = (num(item.receiveErrors) ?? 0) + (num(item.transmitErrors) ?? 0) + (num(item.receiveDrops) ?? 0) + (num(item.transmitDrops) ?? 0);
                    const virtual = !physicalInterface(String(item.interface || ""));
                    return (
                      <div key={String(item.interface)} className={`rounded-md border px-3 py-2 ${virtual ? "opacity-60" : ""}`}>
                        <div className="flex items-center justify-between gap-2">
                          <span className="font-mono text-xs font-medium">{String(item.interface)}</span>
                          {faults ? <Badge variant="warning">{t("monitoringLive.errorsDrops", { n: faults })}</Badge> : virtual ? <span className="text-micro text-muted-foreground">{t("monitoringLive.virtual")}</span> : null}
                        </div>
                        <p className="mt-0.5 truncate text-micro text-muted-foreground" title={Array.isArray(item.addresses) ? item.addresses.join(", ") : ""}>{Array.isArray(item.addresses) && item.addresses.length ? item.addresses.join(", ") : "—"}</p>
                        <p className="mt-1 text-xs tabular-nums">↓ {formatRate(item.receiveRateBytes)} <span className="mx-1 text-muted-foreground">·</span> ↑ {formatRate(item.transmitRateBytes)}</p>
                      </div>
                    );
                  }) : <p className="text-xs text-muted-foreground">{t("monitoringLive.noInterfaces")}</p>}
                </div>
              </CardContent>
            </Card>
          </section>
        </>
      )}
    </div>
  );
}
