import "@/i18n/pages/monitoring-status";
import { GpuCards, useGpus } from "@/pages/monitoring-gpu";
import { EmptyState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { hostDisplayName } from "@/lib/host-name";
import { cn } from "@/lib/utils";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ChevronDown, ChevronRight, CircleHelp, Columns3, Download, RefreshCw, RotateCcw, Star, X } from "lucide-react";
import { v8Api, type V8MonitoringCompare, type V8MonitoringPanel, type V8MonitoringPanelBaselines, type V8MonitoringPanelData, type V8MonitoringLongTerm, type V8MonitoringPanelSection, type V8MonitoringTop } from "@/api/v8";
import { formatTimestamp } from "@/lib/formatters";
import { onPanelNavigate } from "@/lib/panel-links";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ErrorNotice } from "@/components/error-notice";
import { useToast } from "@/components/ui/toast";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { Sparkline, TimeSeriesChart, formatPanelValue, type ChartBaseline } from "@/pages/monitoring-chart";
import { Checkbox } from "@/components/ui/checkbox";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/monitoring-board";

const RANGES = [
  { id: "5m", seconds: 300, zh: "5 分钟", en: "5m" },
  { id: "15m", seconds: 900, zh: "15 分钟", en: "15m" },
  { id: "1h", seconds: 3600, zh: "1 小时", en: "1h" },
  { id: "6h", seconds: 21600, zh: "6 小时", en: "6h" },
  { id: "24h", seconds: 86400, zh: "24 小时", en: "24h" },
  { id: "7d", seconds: 604800, zh: "7 天", en: "7d" },
  { id: "30d", seconds: 2592000, zh: "30 天", en: "30d" },
  // Longer than Prometheus keeps: the panel's hourly averages and peaks.
  { id: "90d", seconds: 7776000, zh: "90 天", en: "90d", long: true },
  { id: "1y", seconds: 31536000, zh: "1 年", en: "1y", long: true },
];
const REFRESH = [
  { seconds: 0, zh: "不刷新", en: "Off" },
  { seconds: 15, zh: "15 秒", en: "15s" },
  { seconds: 30, zh: "30 秒", en: "30s" },
  { seconds: 60, zh: "1 分钟", en: "1m" },
  { seconds: 300, zh: "5 分钟", en: "5m" },
];
const PREFS = "monitoring-board";
const MIN_ZOOM_SECONDS = 60;

interface BoardPrefs { range: string; refresh: number; collapsed: string[]; favorites: string[]; baseline: boolean }
function readPrefs(): BoardPrefs {
  const fallback: BoardPrefs = { range: "1h", refresh: 30, collapsed: [], favorites: [], baseline: false };
  try { return { ...fallback, ...JSON.parse(localStorage.getItem(PREFS) || "{}") }; } catch { return fallback; }
}
function writePrefs(prefs: BoardPrefs) {
  try { localStorage.setItem(PREFS, JSON.stringify(prefs)); } catch { /* the choice just lasts until reload */ }
}

// Only panels on screen load, and at most four at a time: the panel host is small
// and a full board would otherwise send dozens of range queries at once.
const MAX_LOADING = 4;
let loading = 0;
const waiting: Array<() => void> = [];
async function loadInTurn<T>(signal: AbortSignal, work: () => Promise<T>) {
  if (loading >= MAX_LOADING) await new Promise<void>((resolve) => waiting.push(resolve));
  else loading += 1;
  try {
    signal.throwIfAborted();
    return await work();
  } finally {
    const next = waiting.shift();
    if (next) next();
    else loading -= 1;
  }
}

interface BoardWindow { from: number; to: number; nonce: number }

function useOnScreen() {
  const ref = useRef<HTMLDivElement>(null);
  const [onScreen, setOnScreen] = useState(false);
  useEffect(() => {
    const element = ref.current;
    if (!element) return;
    const observer = new IntersectionObserver(([entry]) => setOnScreen(entry.isIntersecting), { rootMargin: "200px" });
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  return [ref, onScreen] as const;
}

// When one ask finds history off, every chart and the board's probe take that
// answer for the next minute instead of asking the server again. Until one ask
// has come back, the others wait for it, so a page that opens several charts at
// once (the overview, the board, a retry) asks once, not once per chart.
let historyOffUntil = 0;
let historyOffError: unknown;
let historyWorks = false;
let historyFirstAsk: Promise<unknown> | null = null;

async function askHistory<T>(work: () => Promise<T>): Promise<T> {
  if (Date.now() < historyOffUntil) throw historyOffError;
  if (!historyWorks && historyFirstAsk) {
    await historyFirstAsk.catch(() => undefined);
    if (Date.now() < historyOffUntil) throw historyOffError;
  }
  const ask = work();
  if (!historyWorks && !historyFirstAsk) {
    historyFirstAsk = ask;
    ask.then(() => undefined, () => undefined).finally(() => { if (historyFirstAsk === ask) historyFirstAsk = null; });
  }
  try {
    const data = await ask;
    historyWorks = true;
    historyOffUntil = 0;
    return data;
  } catch (error) {
    if (historyOff(error)) { historyWorks = false; historyOffUntil = Date.now() + 60_000; historyOffError = error; }
    throw error;
  }
}

/** A press of Reload asks the server again, whatever the last answer was. */
function forgetHistoryOff() { historyOffUntil = 0; }

function usePanelData(panel: string, hostId: string, window: BoardWindow, onScreen: boolean) {
  const key = `${hostId}|${panel}|${window.from}|${window.to}|${window.nonce}`;
  const done = useRef("");
  const [state, setState] = useState<{ hostId: string; data?: V8MonitoringPanelData; error?: unknown; busy: boolean }>({ hostId, busy: true });
  useEffect(() => {
    if (!onScreen || done.current === key) return;
    const controller = new AbortController();
    setState((current) => ({ ...current, hostId, busy: true }));
    loadInTurn(controller.signal, () => askHistory(() => v8Api.getMonitoringPanel({ query: { hostId, panel, from: String(window.from), to: String(window.to) }, signal: controller.signal })))
      .then((data) => { done.current = key; setState({ hostId, data, busy: false }); })
      .catch((error) => {
        if (!controller.signal.aborted) setState((current) => ({ ...current, error, busy: false }));
      });
    return () => controller.abort();
  }, [key, onScreen]); // eslint-disable-line react-hooks/exhaustive-deps
  // What is on screen never belongs to a host that is no longer selected.
  return state.hostId === hostId && state.data?.hostId === hostId ? state : { ...state, data: undefined };
}

/** What every panel on the board shares: favourites and the usual-range marks. */
interface BoardOptions { favorites: string[]; onFavorite: (panel: string) => void; baseline: boolean }

function FavoriteButton({ panel, options }: { panel: string; options?: BoardOptions }) {
  const { t } = useI18n();
  if (!options) return null;
  const on = options.favorites.includes(panel);
  const label = on ? t("monitoringBoard.removeFromMyBoard") : t("monitoringBoard.addToMyBoard");
  return <PlainButton type="button" aria-pressed={on} aria-label={label} title={label} onClick={() => options.onFavorite(panel)}
    className={`shrink-0 rounded p-0.5 ${on ? "text-amber-500" : "text-muted-foreground/50 hover:text-foreground"}`}>
    <Star className="h-3.5 w-3.5" fill={on ? "currentColor" : "none"} />
  </PlainButton>;
}

function PanelFrame({ title, help, busy, actions, children }: { title: string; help?: string; busy?: boolean; actions?: ReactNode; children: ReactNode }) {
  return <div className="min-w-0 rounded-lg border bg-card p-3 shadow-elev1">
    <div className="mb-1.5 flex min-w-0 items-center gap-1.5">
      <h3 className="min-w-0 truncate text-body-sm font-medium" title={title}>{title}</h3>
      {help ? <span title={help} className="text-muted-foreground"><CircleHelp className="h-3.5 w-3.5" aria-label={help} /></span> : null}
      <span className="ml-auto flex shrink-0 items-center gap-1">
        {busy ? <RefreshCw className="h-3 w-3 animate-spin text-muted-foreground" aria-hidden="true" /> : null}
        {actions}
      </span>
    </div>
    {children}
  </div>;
}

// The week before the window: what the series usually look like. It changes
// slowly, so it is read once per host, panel and hour.
function useBaselines(panel: string, hostId: string, at: number, enabled: boolean) {
  const hour = Math.floor(at / 3600) * 3600;
  const query = useV8Query(
    (signal) => enabled ? v8Api.call<V8MonitoringPanelBaselines>("GET", `/api/v8/monitoring/panel/baseline?hostId=${encodeURIComponent(hostId)}&panel=${encodeURIComponent(panel)}&at=${hour}`, undefined, { signal }) : Promise.resolve(undefined),
    [panel, hostId, hour, enabled],
    { enabled, passSignal: true, dedupKey: enabled ? `baseline|${hostId}|${panel}|${hour}` : undefined, cacheTtlMs: 600000 },
  );
  return enabled && query.data?.hostId === hostId ? query.data.baselines as ChartBaseline[] : undefined;
}

function StatPanel({ panel, hostId, window, options }: { panel: V8MonitoringPanel; hostId: string; window: BoardWindow; options?: BoardOptions }) {
  const { t, tx } = useI18n();
  const [ref, onScreen] = useOnScreen();
  const state = usePanelData(panel.id, hostId, window, onScreen);
  const points = state.data?.series[0]?.points || [];
  const last = points.length ? points[points.length - 1][1] : null;
  const level = last === null ? "" : panel.crit && last >= panel.crit ? "crit" : panel.warn && last >= panel.warn ? "warn" : "";
  const color = level === "crit" ? "hsl(var(--destructive))" : level === "warn" ? "hsl(var(--warning))" : "var(--series-1)";
  return <div ref={ref} className="min-w-0 rounded-lg border bg-card p-3 shadow-elev1">
    <div className="flex min-w-0 items-center gap-1"><p className="min-w-0 truncate text-xs text-muted-foreground" title={tx(panel.titleZh, panel.title)}>{tx(panel.titleZh, panel.title)}</p><span className="ml-auto"><FavoriteButton panel={panel.id} options={options} /></span></div>
    <p className="mt-1 flex items-baseline gap-2">
      <span className="truncate text-2xl font-semibold tabular-nums tracking-tight">{state.error && !state.data ? "—" : formatPanelValue(last, panel.unit)}</span>
      {level ? <Badge variant={level === "crit" ? "danger" : "warning"}>{level === "crit" ? t("monitoringBoard.critical") : t("monitoringBoard.high")}</Badge> : null}
    </p>
    <div className="mt-1"><Sparkline points={points} color={color} max={panel.max} /></div>
  </div>;
}

function GraphPanel({ panel, hostId, window, onZoom, onReset, options, hostName }: { panel: V8MonitoringPanel; hostId: string; window: BoardWindow; onZoom: (from: number, to: number) => void; onReset: () => void; options?: BoardOptions; hostName?: string }) {
  const { t, tx } = useI18n();
  const [ref, onScreen] = useOnScreen();
  const state = usePanelData(panel.id, hostId, window, onScreen);
  const baselines = useBaselines(panel.id, hostId, window.from, Boolean(options?.baseline) && onScreen && !panel.stack);
  const series = state.data?.series;
  const title = tx(panel.titleZh, panel.title);
  return <div ref={ref} className="min-w-0">
    <PanelFrame title={title} help={panel.helpZh ? tx(panel.helpZh, panel.help || "") : undefined} busy={state.busy} actions={<FavoriteButton panel={panel.id} options={options} />}>
      {state.error && !series ? <p className="grid h-[220px] place-items-center text-center text-xs text-muted-foreground">{historyOff(state.error) ? t("monitoringStatus.historyOffTitle") : errorMessage(state.error, t)}</p>
        : !series ? <div className="h-[220px] animate-pulse rounded bg-muted/40" />
        : !series.length ? <p className="grid h-[220px] place-items-center text-xs text-muted-foreground">{t("monitoringBoard.noDataInThis")}</p>
        : <TimeSeriesChart title={title} series={series} unit={panel.unit} stack={panel.stack} max={panel.max} from={window.from} to={window.to} onZoom={onZoom} onReset={onReset}
          baselines={baselines} exportName={`${title} ${hostName || hostId}`} />}
    </PanelFrame>
  </div>;
}

/** What kept the host busy in the window: processes each minute, containers every five. */
function TopHistoryPanel({ hostId, window }: { hostId: string; window: BoardWindow }) {
  const { t } = useI18n();
  const [kind, setKind] = useState<"process" | "container">("process");
  const [by, setBy] = useState<"cpu" | "memory">("cpu");
  const [ref, onScreen] = useOnScreen();
  const result = useV8Query(
    (signal) => onScreen ? v8Api.call<V8MonitoringTop>("GET", `/api/v8/monitoring/top?hostId=${encodeURIComponent(hostId)}&kind=${kind}&by=${by}&from=${window.from}&to=${window.to}&limit=15`, undefined, { signal }) : Promise.resolve(undefined),
    [hostId, kind, by, window.from, window.to, window.nonce, onScreen],
    { enabled: onScreen, passSignal: true },
  );
  const data = result.data?.hostId === hostId ? result.data : undefined;
  const tab = (active: boolean) => `rounded px-2.5 py-1 text-xs font-medium ${active ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:bg-muted hover:text-foreground"}`;
  const percent = (value: number) => `${value.toFixed(1)}%`;
  return <section ref={ref} className="rounded-lg border bg-card p-3 shadow-elev1">
    <div className="mb-2 flex flex-wrap items-center gap-2">
      <h3 className="text-sm font-semibold">{t("monitoringBoard.busiestOverThisPeriod")}</h3>
      <div className="inline-flex rounded-md border p-0.5" role="group" aria-label={t("monitoringBoard.kind")}>
        <PlainButton type="button" aria-pressed={kind === "process"} className={tab(kind === "process")} onClick={() => setKind("process")}>{t("monitoringBoard.processes")}</PlainButton>
        <PlainButton type="button" aria-pressed={kind === "container"} className={tab(kind === "container")} onClick={() => setKind("container")}>{t("monitoringBoard.containers")}</PlainButton>
      </div>
      <div className="inline-flex rounded-md border p-0.5" role="group" aria-label={t("monitoringBoard.sortBy")}>
        <PlainButton type="button" aria-pressed={by === "cpu"} className={tab(by === "cpu")} onClick={() => setBy("cpu")}>CPU</PlainButton>
        <PlainButton type="button" aria-pressed={by === "memory"} className={tab(by === "memory")} onClick={() => setBy("memory")}>{t("monitoringBoard.memory")}</PlainButton>
      </div>
      <span className="ml-auto text-xs text-muted-foreground">{kind === "process"
        ? t("monitoringBoard.recordedEveryMinuteKept")
        : t("monitoringBoard.recordedEvery5Minutes")}</span>
    </div>
    {result.error && !data ? <ErrorNotice error={result.error} onRetry={result.reload} />
      : !data ? <div className="h-32 animate-pulse rounded bg-muted/40" />
      : !data.items.length ? <p className="py-6 text-center text-xs text-muted-foreground">{kind === "process"
        ? t("monitoringBoard.nothingRecordedInThis")
        : t("monitoringBoard.nothingRecordedInThis2")}</p>
      : <div className="overflow-x-auto">
        <Table dense className="min-w-[560px]">
          <TableHeader>
            <TableRow>
              <TableHead>{kind === "process" ? t("monitoringBoard.process") : t("monitoringBoard.container")}</TableHead>
              <TableHead className="text-right">{t("monitoringBoard.avgCpu")}</TableHead>
              <TableHead className="text-right">{t("monitoringBoard.peakCpu")}</TableHead>
              <TableHead>{t("monitoringBoard.peakAt")}</TableHead>
              <TableHead className="text-right">{t("monitoringBoard.avgMemory")}</TableHead>
              <TableHead className="text-right">{t("monitoringBoard.peakMemory")}</TableHead>
              <TableHead className="text-right" title={t("monitoringBoard.shareOfRecordsIt")}>{t("monitoringBoard.present")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {data.items.map((item) => <TableRow key={item.name}>
              <TableCell className="max-w-[16rem] truncate font-mono" title={item.user ? `${item.name} (${item.user})` : item.name}>{item.name}{item.user ? <span className="ml-1 text-muted-foreground">{item.user}</span> : null}</TableCell>
              <TableCell className="text-right tabular-nums">{percent(item.avgCpu)}</TableCell>
              <TableCell className="text-right tabular-nums">{percent(item.maxCpu)}</TableCell>
              <TableCell className="text-muted-foreground">{item.peakAt ? formatTimestamp(new Date(item.peakAt * 1000).toISOString()) : "—"}</TableCell>
              <TableCell className="text-right tabular-nums">{percent(item.avgMemory)}</TableCell>
              <TableCell className="text-right tabular-nums">{percent(item.maxMemory)}</TableCell>
              <TableCell className="text-right tabular-nums">{Math.round(item.seen * 100)}%</TableCell>
            </TableRow>)}
          </TableBody>
        </Table>
        <p className="mt-1 text-micro text-muted-foreground">{t("monitoringBoard.fromRecordsProcessesWith", { count: data.samples })}{result.error ? ` · ${errorMessage(result.error, t)}` : ""}</p>
      </div>}
  </section>;
}

/** Months of history from the hourly rollup: an average and a peak line per series. */
function LongTermBoard({ hostId, window, onZoom, onReset }: { hostId: string; window: BoardWindow; onZoom: (from: number, to: number) => void; onReset: () => void }) {
  const { t, tx } = useI18n();
  const result = useV8Query(
    (signal) => v8Api.call<V8MonitoringLongTerm>("GET", `/api/v8/monitoring/longterm?hostId=${encodeURIComponent(hostId)}&from=${window.from}&to=${window.to}`, undefined, { signal }),
    [hostId, window.from, window.to, window.nonce],
    { passSignal: true },
  );
  const data = result.data?.hostId === hostId ? result.data : undefined;
  if (result.error && !data) return <ErrorNotice error={result.error} onRetry={result.reload} />;
  if (!data) return <div className="h-[260px] animate-pulse rounded-lg bg-muted/40" />;
  const first = data.series.find((item) => item.points.length)?.points[0]?.[0];
  return <div className="space-y-3">
    <p className="rounded-lg border bg-card px-3 py-2 text-xs text-muted-foreground">{t("monitoringBoard.longTermTrendsCome", { step: data.step >= 86400 ? t("monitoringBoard.d", { n: Math.round(data.step / 86400) }) : t("monitoringBoard.h", { n: Math.round(data.step / 3600) }) })}{first ? t("monitoringBoard.earliest", { time: formatTimestamp(new Date(first * 1000).toISOString()) }) : t("monitoringBoard.recordsBuildUpAfter")}</p>
    <div className="grid gap-3" style={{ gridTemplateColumns: "repeat(auto-fit, minmax(min(440px, 100%), 1fr))" }}>
      {data.series.map((item) => {
        const title = tx(item.titleZh, item.title);
        const series = [
          { name: t("monitoringBoard.average"), nameZh: t("monitoringBoard.average"), points: item.points.map((point) => [point[0], point[1]]) },
          { name: t("monitoringBoard.peak"), nameZh: t("monitoringBoard.peak"), points: item.points.map((point) => [point[0], point[2]]) },
        ];
        return <PanelFrame key={item.metric} title={title}>
          {!item.points.length ? <p className="grid h-[220px] place-items-center text-xs text-muted-foreground">{t("monitoringBoard.noDataInThis")}</p>
            : <TimeSeriesChart title={title} series={series} unit={item.unit} max={item.unit === "percent" ? 100 : undefined} from={window.from} to={window.to} onZoom={onZoom} onReset={onReset} exportName={`${title} ${hostId}`} />}
        </PanelFrame>;
      })}
    </div>
  </div>;
}

const COMPARE_LIMIT = 8;

/** One panel, several hosts, one chart. */
function ComparePanel({ panels, hostId, window, onZoom, onReset, onClose }: { panels: V8MonitoringPanel[]; hostId: string; window: BoardWindow; onZoom: (from: number, to: number) => void; onReset: () => void; onClose: () => void }) {
  const { t, tx } = useI18n();
  const [panelId, setPanelId] = useState(() => panels.find((panel) => panel.id === "cpu_usage")?.id || panels[0]?.id || "");
  const [chosen, setChosen] = useState<string[]>(() => hostId ? [hostId] : []);
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const list = hosts.data?.hosts || [];
  const panel = panels.find((item) => item.id === panelId);
  const result = useV8Query(
    (signal) => panelId && chosen.length ? v8Api.call<V8MonitoringCompare>("GET", `/api/v8/monitoring/compare?panel=${encodeURIComponent(panelId)}&hosts=${chosen.map(encodeURIComponent).join(",")}&from=${window.from}&to=${window.to}`, undefined, { signal }) : Promise.resolve(undefined),
    [panelId, chosen.join(","), window.from, window.to, window.nonce],
    { enabled: Boolean(panelId && chosen.length), passSignal: true },
  );
  const nameOf = (id: string) => hostDisplayName(id, list.length ? list : undefined, t);
  const series = (result.data?.series || []).map((item) => {
    const own = panel && panel.stack ? "" : item.nameZh || item.name;
    const multi = (result.data?.series || []).filter((other) => other.hostId === item.hostId).length > 1;
    const label = multi && own ? `${nameOf(item.hostId)} · ${own}` : nameOf(item.hostId);
    const english = multi && item.name ? `${nameOf(item.hostId)} · ${item.name}` : nameOf(item.hostId);
    return { name: english, nameZh: label, negate: item.negate, points: item.points };
  });
  const toggle = (id: string) => setChosen((current) => current.includes(id) ? current.filter((item) => item !== id) : current.length >= COMPARE_LIMIT ? current : [...current, id]);
  const title = panel ? tx(panel.titleZh, panel.title) : "";
  return <section className="rounded-lg border bg-card p-3 shadow-elev1">
    <div className="mb-2 flex flex-wrap items-center gap-2">
      <h3 className="text-sm font-semibold">{t("monitoringBoard.compareHosts")}</h3>
      <Select className="h-8 max-w-[16rem] rounded-md border bg-card px-2 text-xs" aria-label={t("monitoringBoard.panel")} value={panelId} onChange={(event) => setPanelId(event.target.value)}>
        {panels.map((item) => <option key={item.id} value={item.id}>{tx(item.titleZh, item.title)}</option>)}
      </Select>
      <span className="text-xs text-muted-foreground">{t("monitoringBoard.ofHosts", { count: chosen.length, limit: COMPARE_LIMIT })}</span>
      <Button size="sm" variant="ghost" className="ml-auto" onClick={onClose} aria-label={t("monitoringBoard.closeComparison")}><X className="h-3.5 w-3.5" /></Button>
    </div>
    <div className="mb-2 flex max-h-24 flex-wrap gap-1.5 overflow-y-auto">
      {hosts.error && !hosts.data ? <span className="text-xs text-destructive">{errorMessage(hosts.error, t)}</span> : null}
      {list.map((host) => {
        const on = chosen.includes(host.id);
        return <PlainButton key={host.id} type="button" aria-pressed={on} disabled={!on && chosen.length >= COMPARE_LIMIT} onClick={() => toggle(host.id)}
          className={`rounded-full border px-2.5 py-0.5 text-xs transition-colors disabled:opacity-40 ${on ? "border-primary bg-primary/10 text-primary" : "text-muted-foreground hover:text-foreground"}`}>{host.name || host.id}</PlainButton>;
      })}
    </div>
    {!chosen.length ? <p className="grid h-[200px] place-items-center text-xs text-muted-foreground">{t("monitoringBoard.chooseHostsToCompare")}</p>
      : result.error && !result.data ? <ErrorNotice error={result.error} onRetry={result.reload} />
      : !result.data ? <div className="h-[220px] animate-pulse rounded bg-muted/40" />
      : !series.length ? <p className="grid h-[200px] place-items-center text-xs text-muted-foreground">{t("monitoringBoard.noDataInThis")}</p>
      : <TimeSeriesChart title={title} series={series} unit={panel?.unit || ""} max={panel?.max} from={window.from} to={window.to} onZoom={onZoom} onReset={onReset} exportName={`${title} ${t("monitoringBoard.compare")}`} />}
  </section>;
}

const TREND_PANELS = ["cpu_usage", "memory_usage", "net_traffic"];

/** The overview's trends: the same charts as the board, with zoom and linked crosshairs. */
export function TrendPanels({ hostId, seconds, ids = TREND_PANELS }: { hostId: string; seconds: number; ids?: string[] }) {
  const { t } = useI18n();
  const [zoom, setZoom] = useState<{ from: number; to: number } | null>(null);
  const [tick, setTick] = useState(() => ({ now: Math.floor(Date.now() / 1000), nonce: 0 }));
  const refresh = () => setTick((current) => ({ now: Math.floor(Date.now() / 1000), nonce: current.nonce + 1 }));
  useTaskPolling({ enabled: !zoom, intervalMs: 30_000, onPoll: refresh });
  useEffect(() => { setZoom(null); refresh(); }, [hostId, seconds]);
  const window = useMemo<BoardWindow>(() => zoom ? { ...zoom, nonce: tick.nonce } : { from: tick.now - seconds, to: tick.now, nonce: tick.nonce }, [zoom, tick, seconds]);
  const catalog = useV8Query((signal) => v8Api.getMonitoringPanels({ signal }), [], { passSignal: true, dedupKey: "monitoring-panels", cacheTtlMs: 300000 });
  const known = (catalog.data?.sections || []).flatMap((section) => section.panels);
  const panels = ids.flatMap((id) => known.filter((panel) => panel.id === id));
  const resetZoom = () => { setZoom(null); refresh(); };
  const zoomTo = (from: number, to: number) => { if (to - from >= MIN_ZOOM_SECONDS) setZoom({ from, to }); };
  if (catalog.error && !catalog.data) return <p role="alert" className="rounded-lg border p-3 text-sm text-muted-foreground">{t("monitoringBoard.couldNotLoadThe")}{errorMessage(catalog.error, t)}</p>;
  return <div className={`grid gap-3 ${ids.length % 2 === 0 ? "lg:grid-cols-2" : "lg:grid-cols-3"}`}>
    {catalog.data ? panels.map((panel) => <GraphPanel key={panel.id} panel={panel} hostId={hostId} window={window} onZoom={zoomTo} onReset={resetZoom} />)
      : ids.map((id) => <div key={id} className="h-[260px] animate-pulse rounded-lg bg-muted/40" />)}
  </div>;
}

function Section({ section, hostId, window, collapsed, onToggle, onZoom, onReset, showDetail, options }: { section: V8MonitoringPanelSection; hostId: string; window: BoardWindow; collapsed: boolean; onToggle: () => void; onZoom: (from: number, to: number) => void; onReset: () => void; showDetail: boolean; options: BoardOptions }) {
  const { t, tx } = useI18n();
  const panels = section.panels.filter((panel) => showDetail || !panel.detail);
  if (!panels.length) return null;
  const stats = panels.every((panel) => panel.kind === "stat");
  return <section>
    <PlainButton type="button" aria-expanded={!collapsed} onClick={onToggle} className="mb-2 flex items-center gap-1 text-sm font-semibold hover:text-primary">
      {collapsed ? <ChevronRight className="h-4 w-4" /> : <ChevronDown className="h-4 w-4" />}
      {tx(section.titleZh, section.title)}
      {collapsed ? <span className="ml-1 text-xs font-normal text-muted-foreground">{t("monitoringBoard.panels", { count: panels.length })}</span> : null}
    </PlainButton>
    {/* Stats wrap and grow, so a short last row fills the width instead of leaving one card alone. */}
    {collapsed ? null : <div className={stats ? "flex flex-wrap gap-3 [&>*]:min-w-0 [&>*]:flex-[1_1_140px]" : "grid gap-3"} style={stats ? undefined : { gridTemplateColumns: "repeat(auto-fit, minmax(min(440px, 100%), 1fr))" }}>
      {panels.map((panel) => panel.kind === "stat"
        ? <StatPanel key={panel.id} panel={panel} hostId={hostId} window={window} options={options} />
        : <GraphPanel key={panel.id} panel={panel} hostId={hostId} window={window} onZoom={onZoom} onReset={onReset} options={options} />)}
    </div>}
  </section>;
}

export function MonitoringBoard({ hostId, status }: { hostId: string; status?: ReactNode }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [prefs, setPrefs] = useState(readPrefs);
  const update = (change: Partial<BoardPrefs>) => setPrefs((current) => { const next = { ...current, ...change }; writePrefs(next); return next; });
  const [zoom, setZoom] = useState<{ from: number; to: number } | null>(null);
  // A link from the assistant (plan I2) picks the range, or an exact
  // window with from/to in Unix seconds, without changing the saved choice.
  useEffect(() => {
    const apply = (search: string) => {
      const params = new URLSearchParams(search);
      const range = params.get("range");
      const from = Number(params.get("from")), to = Number(params.get("to"));
      if (range && RANGES.some((item) => item.id === range)) {
        setPrefs((current) => ({ ...current, range }));
        setZoom(null);
      } else if (from > 0 && to > from) setZoom({ from, to });
    };
    apply(globalThis.location.search);
    return onPanelNavigate(apply);
  }, []);
  const [tick, setTick] = useState(() => ({ now: Math.floor(Date.now() / 1000), nonce: 0 }));
  const refresh = () => setTick((current) => ({ now: Math.floor(Date.now() / 1000), nonce: current.nonce + 1 }));
  useTaskPolling({ enabled: prefs.refresh > 0 && !zoom, intervalMs: prefs.refresh * 1000, onPoll: refresh });
  const range = RANGES.find((item) => item.id === prefs.range);
  const seconds = range?.seconds ?? 3600;
  const long = Boolean(range && "long" in range && range.long);
  const window = useMemo<BoardWindow>(() => zoom ? { ...zoom, nonce: tick.nonce } : { from: tick.now - seconds, to: tick.now, nonce: tick.nonce }, [zoom, tick, seconds]);
  useEffect(() => { setZoom(null); }, [hostId]);
  const catalog = useV8Query((signal) => v8Api.getMonitoringPanels({ signal }), [], { passSignal: true, dedupKey: "monitoring-panels", cacheTtlMs: 300000 });
  // One read tells the whole board whether history works and whether this host
  // sends the detail series, so thirty panels do not repeat the same message.
  const probe = useV8Query(
    (signal) => hostId ? askHistory(() => v8Api.getMonitoringPanel({ query: { hostId, panel: "procs", from: String(window.from), to: String(window.to) }, signal })) : Promise.resolve(undefined),
    [hostId, window.from, window.to, window.nonce],
    { enabled: Boolean(hostId) && !long, passSignal: true },
  );
  const probed = probe.data?.hostId === hostId ? probe.data : undefined;
  const showDetail = !probed || probed.series.length > 0;
  const zoomTo = (from: number, to: number) => { if (to - from >= MIN_ZOOM_SECONDS) setZoom({ from, to }); };
  const resetZoom = () => { setZoom(null); refresh(); };
  const exportGrafana = async () => {
    try {
      const response = await v8Api.getMonitoringGrafana();
      const link = document.createElement("a");
      link.href = URL.createObjectURL(new Blob([JSON.stringify(response.dashboard, null, 2)], { type: "application/json" }));
      link.download = "server-panel-hosts.grafana.json";
      link.click();
      URL.revokeObjectURL(link.href);
    } catch (error) {
      toast(t("monitoringBoard.exportFailed"), errorMessage(error, t));
    }
  };
  const bar = useRef<HTMLDivElement>(null);
  const [stuck, setStuck] = useState(false);
  useEffect(() => {
    let parent = bar.current?.parentElement || null;
    while (parent && !/auto|scroll/.test(getComputedStyle(parent).overflowY)) parent = parent.parentElement;
    const node = bar.current;
    if (!node || !parent) return;
    node.style.top = `-${getComputedStyle(parent).paddingTop}`;
    // The bar takes a background only while it floats over the panels; in
    // place it sits on the page like any other row of controls.
    const scroller = parent;
    const check = () => setStuck(scroller.scrollTop > 0 && node.getBoundingClientRect().top - scroller.getBoundingClientRect().top < 2);
    scroller.addEventListener("scroll", check, { passive: true });
    check();
    return () => scroller.removeEventListener("scroll", check);
  }, []);
  const [comparing, setComparing] = useState(false);
  const options: BoardOptions = {
    favorites: prefs.favorites,
    baseline: prefs.baseline,
    onFavorite: (panel) => update({ favorites: prefs.favorites.includes(panel) ? prefs.favorites.filter((id) => id !== panel) : [...prefs.favorites, panel] }),
  };
  // Hosts without a GPU have no GPU section.
  const gpus = useGpus(hostId, tick.nonce);
  const catalogSections = (catalog.data?.sections || []).filter((section) => section.id !== "gpu" || gpus.length > 0);
  const allPanels = catalogSections.flatMap((section) => section.panels);
  // "My board" first: the panels starred on any host, in the order they were starred.
  const mine: V8MonitoringPanelSection | null = prefs.favorites.length ? {
    id: "favorites", title: t("monitoringBoard.myBoard"), titleZh: t("monitoringBoard.myBoard"),
    panels: prefs.favorites.flatMap((id) => allPanels.filter((panel) => panel.id === id)),
  } as V8MonitoringPanelSection : null;
  const sections = mine && mine.panels.length ? [mine, ...catalogSections] : catalogSections;
  const hiddenDetail = showDetail ? 0 : sections.flatMap((section) => section.panels).filter((panel) => panel.detail).length;
  return <div className="space-y-4">
    <GpuCards gpus={gpus} />
    <div ref={bar} className={cn("sticky top-0 z-20 -mx-1 flex flex-wrap items-center gap-2 px-1 py-1.5", stuck && "rounded-b-lg border-b bg-card/95 shadow-elev1 backdrop-blur")}>
      <div className="inline-flex max-w-full gap-0.5 overflow-x-auto rounded-lg bg-muted p-0.5" role="group" aria-label={t("monitoringBoard.timeRange")}>
        {RANGES.map(({ id, zh, en }) => <PlainButton key={id} type="button" aria-pressed={!zoom && prefs.range === id}
          className={`h-7 shrink-0 whitespace-nowrap rounded-md px-2.5 text-xs transition-colors ${!zoom && prefs.range === id ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}
          onClick={() => { setZoom(null); update({ range: id }); refresh(); }}>{tx(zh, en)}</PlainButton>)}
      </div>
      {zoom ? <Button size="sm" variant="outline" onClick={resetZoom}><RotateCcw className="h-3.5 w-3.5" />{t("monitoringBoard.resetZoom")}</Button> : null}
      <label className="flex items-center gap-1.5 text-xs text-muted-foreground" title={t("monitoringBoard.compareWithTheWeek")}>
        <Checkbox className="h-3.5 w-3.5" checked={prefs.baseline} onChange={(event) => update({ baseline: event.target.checked })} />{t("monitoringBoard.markUnusual")}
      </label>
      <Button size="sm" variant={comparing ? "secondary" : "outline"} onClick={() => setComparing((current) => !current)} aria-pressed={comparing}><Columns3 className="h-3.5 w-3.5" />{t("monitoringBoard.compareHosts2")}</Button>
      <div className="ml-auto flex flex-wrap items-center gap-2">
        {status}
        <label className="flex items-center gap-1.5 text-xs text-muted-foreground">{t("monitoringBoard.autoRefresh")}
          <Select className="w-auto h-8 rounded-md border bg-card px-2 text-xs text-foreground" value={prefs.refresh} onChange={(event) => update({ refresh: Number(event.target.value) })}>
            {REFRESH.map(({ seconds, zh, en }) => <option key={seconds} value={seconds}>{tx(zh, en)}</option>)}
          </Select>
        </label>
        <Button size="sm" variant="outline" onClick={refresh} aria-label={t("monitoringBoard.refresh")} title={t("monitoringBoard.refresh")}><RefreshCw className="h-3.5 w-3.5" /></Button>
        <Button size="sm" variant="outline" onClick={() => void exportGrafana()} title={t("monitoringBoard.importIntoGrafanaWith")}><Download className="h-3.5 w-3.5" />{t("monitoringBoard.exportForGrafana")}</Button>
      </div>
    </div>
    {!hostId ? <EmptyState title={t("monitoringBoard.chooseAHost")} />
      : long ? <LongTermBoard hostId={hostId} window={window} onZoom={zoomTo} onReset={resetZoom} />
      : catalog.error ? <ErrorNotice error={catalog.error} onRetry={catalog.reload} />
      // Panels wait for the one read: when history is off, thirty panels
      // would otherwise each ask and each get the same refusal.
      : probe.loading && !probed && !probe.error ? <div className="grid gap-3 md:grid-cols-2" aria-busy="true">{[0, 1, 2, 3].map((n) => <div key={n} className="h-[260px] animate-pulse rounded-lg border bg-muted/40" />)}</div>
      : probe.error && !probed ? (historyOff(probe.error) ? <EmptyState className="rounded-lg border border-dashed" title={t("monitoringStatus.historyOffTitle")} hint={t("monitoringStatus.historyOffHint")} action={<Button size="sm" variant="outline" onClick={() => { forgetHistoryOff(); probe.reload(); }}><RefreshCw className="h-3.5 w-3.5" />{t("actions.reload")}</Button>} /> : <ErrorNotice error={probe.error} onRetry={probe.reload} />)
      : <>
        {comparing && catalog.data ? <ComparePanel panels={allPanels.filter((panel) => panel.kind !== "stat")} hostId={hostId} window={window} onZoom={zoomTo} onReset={resetZoom} onClose={() => setComparing(false)} /> : null}
        {hiddenDetail ? <p className="rounded-lg border bg-card px-3 py-2 text-xs text-muted-foreground">{t("monitoringBoard.noDetailedMetricsIn", { count: hiddenDetail })}</p> : null}
        {sections.map((section) => <Section key={section.id} section={section} hostId={hostId} window={window} showDetail={showDetail || section.id === "favorites"} options={options}
          collapsed={prefs.collapsed.includes(section.id)}
          onToggle={() => update({ collapsed: prefs.collapsed.includes(section.id) ? prefs.collapsed.filter((id) => id !== section.id) : [...prefs.collapsed, section.id] })}
          onZoom={zoomTo} onReset={resetZoom} />)}
        <TopHistoryPanel hostId={hostId} window={window} />
      </>}
  </div>;
}

/** The panel's history store is not running: a state to explain, not a failure to diagnose. */
function historyOff(error: unknown) {
  const value = error as { status?: unknown; message?: unknown } | null;
  return Number(value?.status) === 503 && /history is unavailable/i.test(String(value?.message || ""));
}
