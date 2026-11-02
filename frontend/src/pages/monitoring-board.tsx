import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ChevronDown, ChevronRight, CircleHelp, Download, RefreshCw, RotateCcw } from "lucide-react";
import { v8Api, type V8MonitoringPanel, type V8MonitoringPanelData, type V8MonitoringPanelSection } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ErrorNotice } from "@/components/error-notice";
import { useToast } from "@/components/ui/toast";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { Sparkline, TimeSeriesChart, formatPanelValue } from "@/pages/monitoring-chart";

const RANGES = [
  { id: "5m", seconds: 300, zh: "5 分钟", en: "5m" },
  { id: "15m", seconds: 900, zh: "15 分钟", en: "15m" },
  { id: "1h", seconds: 3600, zh: "1 小时", en: "1h" },
  { id: "6h", seconds: 21600, zh: "6 小时", en: "6h" },
  { id: "24h", seconds: 86400, zh: "24 小时", en: "24h" },
  { id: "7d", seconds: 604800, zh: "7 天", en: "7d" },
  { id: "30d", seconds: 2592000, zh: "30 天", en: "30d" },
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

interface BoardPrefs { range: string; refresh: number; collapsed: string[] }
function readPrefs(): BoardPrefs {
  const fallback: BoardPrefs = { range: "1h", refresh: 30, collapsed: [] };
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

function usePanelData(panel: string, hostId: string, window: BoardWindow, onScreen: boolean) {
  const key = `${hostId}|${panel}|${window.from}|${window.to}|${window.nonce}`;
  const done = useRef("");
  const [state, setState] = useState<{ hostId: string; data?: V8MonitoringPanelData; error?: unknown; busy: boolean }>({ hostId, busy: true });
  useEffect(() => {
    if (!onScreen || done.current === key) return;
    const controller = new AbortController();
    setState((current) => ({ ...current, hostId, busy: true }));
    loadInTurn(controller.signal, () => v8Api.getMonitoringPanel({ query: { hostId, panel, from: String(window.from), to: String(window.to) }, signal: controller.signal }))
      .then((data) => { done.current = key; setState({ hostId, data, busy: false }); })
      .catch((error) => { if (!controller.signal.aborted) setState((current) => ({ ...current, error, busy: false })); });
    return () => controller.abort();
  }, [key, onScreen]); // eslint-disable-line react-hooks/exhaustive-deps
  // What is on screen never belongs to a host that is no longer selected.
  return state.hostId === hostId && state.data?.hostId === hostId ? state : { ...state, data: undefined };
}

function PanelFrame({ title, help, busy, children }: { title: string; help?: string; busy?: boolean; children: ReactNode }) {
  return <div className="min-w-0 rounded-lg border bg-card p-3 shadow-elev1">
    <div className="mb-1.5 flex min-w-0 items-center gap-1.5">
      <h3 className="min-w-0 truncate text-[13px] font-medium" title={title}>{title}</h3>
      {help ? <span title={help} className="text-muted-foreground"><CircleHelp className="h-3.5 w-3.5" aria-label={help} /></span> : null}
      {busy ? <RefreshCw className="ml-auto h-3 w-3 shrink-0 animate-spin text-muted-foreground" aria-hidden="true" /> : null}
    </div>
    {children}
  </div>;
}

function StatPanel({ panel, hostId, window }: { panel: V8MonitoringPanel; hostId: string; window: BoardWindow }) {
  const { tx } = useI18n();
  const [ref, onScreen] = useOnScreen();
  const state = usePanelData(panel.id, hostId, window, onScreen);
  const points = state.data?.series[0]?.points || [];
  const last = points.length ? points[points.length - 1][1] : null;
  const level = last === null ? "" : panel.crit && last >= panel.crit ? "crit" : panel.warn && last >= panel.warn ? "warn" : "";
  const color = level === "crit" ? "hsl(var(--destructive))" : level === "warn" ? "hsl(var(--warning))" : "var(--series-1)";
  return <div ref={ref} className="min-w-0 rounded-lg border bg-card p-3 shadow-elev1">
    <p className="truncate text-xs text-muted-foreground" title={tx(panel.titleZh, panel.title)}>{tx(panel.titleZh, panel.title)}</p>
    <p className="mt-1 flex items-baseline gap-2">
      <span className="truncate text-2xl font-semibold tabular-nums tracking-tight">{state.error && !state.data ? "—" : formatPanelValue(last, panel.unit)}</span>
      {level ? <Badge variant={level === "crit" ? "danger" : "warning"}>{level === "crit" ? tx("过高", "Critical") : tx("偏高", "High")}</Badge> : null}
    </p>
    <div className="mt-1"><Sparkline points={points} color={color} max={panel.max} /></div>
  </div>;
}

function GraphPanel({ panel, hostId, window, onZoom, onReset }: { panel: V8MonitoringPanel; hostId: string; window: BoardWindow; onZoom: (from: number, to: number) => void; onReset: () => void }) {
  const { t, tx } = useI18n();
  const [ref, onScreen] = useOnScreen();
  const state = usePanelData(panel.id, hostId, window, onScreen);
  const series = state.data?.series;
  const title = tx(panel.titleZh, panel.title);
  return <div ref={ref} className="min-w-0">
    <PanelFrame title={title} help={panel.helpZh ? tx(panel.helpZh, panel.help || "") : undefined} busy={state.busy}>
      {state.error && !series ? <p className="grid h-[220px] place-items-center text-center text-xs text-muted-foreground">{errorMessage(state.error, t)}</p>
        : !series ? <div className="h-[220px] animate-pulse rounded bg-muted/40" />
        : !series.length ? <p className="grid h-[220px] place-items-center text-xs text-muted-foreground">{tx("这段时间没有数据", "No data in this period")}</p>
        : <TimeSeriesChart title={title} series={series} unit={panel.unit} stack={panel.stack} max={panel.max} from={window.from} to={window.to} onZoom={onZoom} onReset={onReset} />}
    </PanelFrame>
  </div>;
}

const TREND_PANELS = ["cpu_usage", "memory_usage", "net_traffic"];

/** The overview's trends: the same charts as the board, with zoom and linked crosshairs. */
export function TrendPanels({ hostId, seconds }: { hostId: string; seconds: number }) {
  const { t, tx } = useI18n();
  const [zoom, setZoom] = useState<{ from: number; to: number } | null>(null);
  const [tick, setTick] = useState(() => ({ now: Math.floor(Date.now() / 1000), nonce: 0 }));
  const refresh = () => setTick((current) => ({ now: Math.floor(Date.now() / 1000), nonce: current.nonce + 1 }));
  useTaskPolling({ enabled: !zoom, intervalMs: 30_000, onPoll: refresh });
  useEffect(() => { setZoom(null); refresh(); }, [hostId, seconds]);
  const window = useMemo<BoardWindow>(() => zoom ? { ...zoom, nonce: tick.nonce } : { from: tick.now - seconds, to: tick.now, nonce: tick.nonce }, [zoom, tick, seconds]);
  const catalog = useV8Query((signal) => v8Api.getMonitoringPanels({ signal }), [], { passSignal: true, dedupKey: "monitoring-panels", cacheTtlMs: 300000 });
  const known = (catalog.data?.sections || []).flatMap((section) => section.panels);
  const panels = TREND_PANELS.flatMap((id) => known.filter((panel) => panel.id === id));
  const resetZoom = () => { setZoom(null); refresh(); };
  const zoomTo = (from: number, to: number) => { if (to - from >= MIN_ZOOM_SECONDS) setZoom({ from, to }); };
  if (catalog.error && !catalog.data) return <p role="alert" className="rounded-lg border p-3 text-sm text-muted-foreground">{tx("读取图表失败：", "Could not load the charts: ")}{errorMessage(catalog.error, t)}</p>;
  return <div className="grid gap-3 lg:grid-cols-3">
    {catalog.data ? panels.map((panel) => <GraphPanel key={panel.id} panel={panel} hostId={hostId} window={window} onZoom={zoomTo} onReset={resetZoom} />)
      : TREND_PANELS.map((id) => <div key={id} className="h-[260px] animate-pulse rounded-lg bg-muted/40" />)}
  </div>;
}

function Section({ section, hostId, window, collapsed, onToggle, onZoom, onReset, showDetail }: { section: V8MonitoringPanelSection; hostId: string; window: BoardWindow; collapsed: boolean; onToggle: () => void; onZoom: (from: number, to: number) => void; onReset: () => void; showDetail: boolean }) {
  const { tx } = useI18n();
  const panels = section.panels.filter((panel) => showDetail || !panel.detail);
  if (!panels.length) return null;
  const stats = panels.every((panel) => panel.kind === "stat");
  return <section>
    <button type="button" aria-expanded={!collapsed} onClick={onToggle} className="mb-2 flex items-center gap-1 text-sm font-semibold hover:text-primary">
      {collapsed ? <ChevronRight className="h-4 w-4" /> : <ChevronDown className="h-4 w-4" />}
      {tx(section.titleZh, section.title)}
      {collapsed ? <span className="ml-1 text-xs font-normal text-muted-foreground">{tx("{count} 个面板", "{count} panels", { count: panels.length })}</span> : null}
    </button>
    {/* Stats wrap and grow, so a short last row fills the width instead of leaving one card alone. */}
    {collapsed ? null : <div className={stats ? "flex flex-wrap gap-3 [&>*]:min-w-0 [&>*]:flex-[1_1_140px]" : "grid gap-3"} style={stats ? undefined : { gridTemplateColumns: "repeat(auto-fit, minmax(min(440px, 100%), 1fr))" }}>
      {panels.map((panel) => panel.kind === "stat"
        ? <StatPanel key={panel.id} panel={panel} hostId={hostId} window={window} />
        : <GraphPanel key={panel.id} panel={panel} hostId={hostId} window={window} onZoom={onZoom} onReset={onReset} />)}
    </div>}
  </section>;
}

export function MonitoringBoard({ hostId, status }: { hostId: string; status?: ReactNode }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [prefs, setPrefs] = useState(readPrefs);
  const update = (change: Partial<BoardPrefs>) => setPrefs((current) => { const next = { ...current, ...change }; writePrefs(next); return next; });
  const [zoom, setZoom] = useState<{ from: number; to: number } | null>(null);
  const [tick, setTick] = useState(() => ({ now: Math.floor(Date.now() / 1000), nonce: 0 }));
  const refresh = () => setTick((current) => ({ now: Math.floor(Date.now() / 1000), nonce: current.nonce + 1 }));
  useTaskPolling({ enabled: prefs.refresh > 0 && !zoom, intervalMs: prefs.refresh * 1000, onPoll: refresh });
  const seconds = RANGES.find((item) => item.id === prefs.range)?.seconds ?? 3600;
  const window = useMemo<BoardWindow>(() => zoom ? { ...zoom, nonce: tick.nonce } : { from: tick.now - seconds, to: tick.now, nonce: tick.nonce }, [zoom, tick, seconds]);
  useEffect(() => { setZoom(null); }, [hostId]);
  const catalog = useV8Query((signal) => v8Api.getMonitoringPanels({ signal }), [], { passSignal: true, dedupKey: "monitoring-panels", cacheTtlMs: 300000 });
  // One read tells the whole board whether history works and whether this host
  // sends the detail series, so thirty panels do not repeat the same message.
  const probe = useV8Query(
    (signal) => hostId ? v8Api.getMonitoringPanel({ query: { hostId, panel: "procs", from: String(window.from), to: String(window.to) }, signal }) : Promise.resolve(undefined),
    [hostId, window.from, window.to, window.nonce],
    { enabled: Boolean(hostId), passSignal: true },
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
      toast(tx("导出失败", "Export failed"), errorMessage(error, t));
    }
  };
  const bar = useRef<HTMLDivElement>(null);
  useEffect(() => {
    let parent = bar.current?.parentElement || null;
    while (parent && !/auto|scroll/.test(getComputedStyle(parent).overflowY)) parent = parent.parentElement;
    if (bar.current && parent) bar.current.style.top = `-${getComputedStyle(parent).paddingTop}`;
  }, []);
  const sections = catalog.data?.sections || [];
  const hiddenDetail = showDetail ? 0 : sections.flatMap((section) => section.panels).filter((panel) => panel.detail).length;
  return <div className="space-y-4">
    <div ref={bar} className="sticky top-0 z-20 -mx-1 flex flex-wrap items-center gap-2 bg-background/95 px-1 py-1.5 backdrop-blur">
      <div className="inline-flex flex-wrap rounded-md border bg-card p-0.5" role="group" aria-label={tx("时间范围", "Time range")}>
        {RANGES.map(({ id, zh, en }) => <button key={id} type="button" aria-pressed={!zoom && prefs.range === id}
          className={`rounded px-2.5 py-1 text-xs font-medium transition-colors ${!zoom && prefs.range === id ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:bg-muted hover:text-foreground"}`}
          onClick={() => { setZoom(null); update({ range: id }); refresh(); }}>{tx(zh, en)}</button>)}
      </div>
      {zoom ? <Button size="sm" variant="outline" onClick={resetZoom}><RotateCcw className="h-3.5 w-3.5" />{tx("退出缩放", "Reset zoom")}</Button> : null}
      <div className="ml-auto flex flex-wrap items-center gap-2">
        {status}
        <label className="flex items-center gap-1.5 text-xs text-muted-foreground">{tx("自动刷新", "Auto refresh")}
          <select className="h-8 rounded-md border bg-card px-2 text-xs text-foreground" value={prefs.refresh} onChange={(event) => update({ refresh: Number(event.target.value) })}>
            {REFRESH.map(({ seconds, zh, en }) => <option key={seconds} value={seconds}>{tx(zh, en)}</option>)}
          </select>
        </label>
        <Button size="sm" variant="outline" onClick={refresh} aria-label={tx("刷新", "Refresh")} title={tx("刷新", "Refresh")}><RefreshCw className="h-3.5 w-3.5" /></Button>
        <Button size="sm" variant="outline" onClick={() => void exportGrafana()} title={tx("下载后可导入 Grafana，数据源选面板的 Prometheus", "Import into Grafana with the panel's Prometheus as the data source")}><Download className="h-3.5 w-3.5" />{tx("导出 Grafana", "Export for Grafana")}</Button>
      </div>
    </div>
    {!hostId ? <p className="py-10 text-center text-sm text-muted-foreground">{tx("请先选择主机", "Choose a host")}</p>
      : catalog.error ? <ErrorNotice error={catalog.error} onRetry={catalog.reload} />
      : probe.error && !probed ? <ErrorNotice error={probe.error} onRetry={probe.reload} />
      : <>
        {hiddenDetail ? <p className="rounded-lg border bg-card px-3 py-2 text-xs text-muted-foreground">{tx(
          "这段时间没有详细指标，已隐藏 {count} 个面板（CPU 时间分布、磁盘 IO、网络错误等）。这些指标由新版 Linux Agent 上报：升级 Agent 后开始积累，SSH 和 Windows 主机不提供。",
          "No detailed metrics in this period, so {count} panels are hidden (CPU by mode, disk I/O, network errors and more). New Linux Agents send them: they build up after the Agent is upgraded, and SSH and Windows hosts do not have them.",
          { count: hiddenDetail },
        )}</p> : null}
        {sections.map((section) => <Section key={section.id} section={section} hostId={hostId} window={window} showDetail={showDetail}
          collapsed={prefs.collapsed.includes(section.id)}
          onToggle={() => update({ collapsed: prefs.collapsed.includes(section.id) ? prefs.collapsed.filter((id) => id !== section.id) : [...prefs.collapsed, section.id] })}
          onZoom={zoomTo} onReset={resetZoom} />)}
      </>}
  </div>;
}
