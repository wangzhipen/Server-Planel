import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useEffect, useMemo, useRef, useState, useSyncExternalStore, type PointerEvent as ReactPointerEvent } from "react";
import { formatBytes, formatRate, formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import { downloadCsv, downloadPng, unusualStretches } from "@/lib/chart-export";
import { seriesColor } from "@/lib/chart-colors";
import { PlainButton } from "@/components/ui/plain-button";

export type PanelUnit = "percent" | "bytes" | "bytesPerSecond" | "perSecond" | "count" | "ms";
export interface ChartSeries { name: string; nameZh: string; negate?: boolean; points: number[][] }
/** How a series usually behaves: the week before the window. */
export interface ChartBaseline { name: string; mean: number; stddev: number }
type Cell = number | null;

const compact = (value: number) => {
  const size = Math.abs(value);
  if (size >= 1e9) return `${trim(value / 1e9)}G`;
  if (size >= 1e6) return `${trim(value / 1e6)}M`;
  if (size >= 1e3) return `${trim(value / 1e3)}k`;
  return trim(value);
};
const trim = (value: number) => {
  const size = Math.abs(value);
  return String(Number(value.toFixed(size >= 100 ? 0 : size >= 10 ? 1 : 2)));
};

export function formatPanelValue(raw: number | null | undefined, unit: string) {
  if (raw === null || raw === undefined || !Number.isFinite(raw)) return "—";
  // A series drawn below the axis is still a positive amount.
  const value = Math.abs(raw);
  switch (unit) {
    case "percent": return `${trim(value)}%`;
    case "bytes": return formatBytes(value);
    case "bytesPerSecond": return formatRate(value);
    case "perSecond": return `${compact(value)}/s`;
    case "ms": return value >= 1000 ? `${trim(value / 1000)} s` : `${trim(value)} ms`;
    default: return compact(value);
  }
}

/** Round gridlines: powers of 1024 for bytes so they read 1 GB, not 1.07 GB. */
export function niceTicks(low: number, high: number, unit: string, count = 4) {
  const top = high > low ? high : low + 1;
  const range = top - low;
  const binary = unit === "bytes" || unit === "bytesPerSecond";
  const base = binary ? Math.pow(1024, Math.max(0, Math.floor(Math.log(range / count) / Math.log(1024)))) : Math.pow(10, Math.floor(Math.log10(range / count)));
  const factors = binary ? [1, 2, 5, 10, 20, 50, 100, 200, 500, 1024] : [1, 2, 2.5, 5, 10];
  const step = factors.map((factor) => factor * base).find((candidate) => range / candidate <= count) ?? range / count;
  const ticks: number[] = [];
  const first = Math.floor(low / step + 1e-9);
  const last = Math.ceil(top / step - 1e-9);
  for (let index = first; index <= last; index += 1) ticks.push(index * step);
  return ticks;
}

export function seriesStats(points: number[][]) {
  if (!points.length) return { last: null, avg: null, max: null };
  let total = 0;
  let max = -Infinity;
  for (const [, value] of points) { total += value; if (value > max) max = value; }
  return { last: points[points.length - 1][1], avg: total / points.length, max };
}

/**
 * Lines the series up on one timeline. A time a series has no sample for stays
 * empty and breaks its line, so an outage shows as a gap and not as a slope.
 * Stacked series add up from the first one; each row keeps its own band.
 */
export function layoutSeries(series: ChartSeries[], hidden: ReadonlySet<number>, stack: boolean) {
  const times = [...new Set(series.flatMap((item, index) => hidden.has(index) ? [] : item.points.map((point) => point[0])))].sort((a, b) => a - b);
  const position = new Map(times.map((time, index) => [time, index]));
  const running: number[] = times.map(() => 0);
  const rows = series.map((item, index) => {
    const values: Cell[] = times.map(() => null);
    if (hidden.has(index)) return { index, values, lower: null as Cell[] | null };
    const sign = item.negate ? -1 : 1;
    for (const [time, value] of item.points) values[position.get(time)!] = value * sign;
    if (!stack) return { index, values, lower: null as Cell[] | null };
    const lower: Cell[] = values.map((value, at) => value === null ? null : running[at]);
    const upper = values.map((value, at) => {
      if (value === null) return null;
      running[at] += value;
      return running[at];
    });
    return { index, values: upper, lower };
  });
  return { times, rows };
}

/** Round moments in the viewer's time zone for the x axis. */
export function timeTicks(from: number, to: number, width: number) {
  const span = to - from;
  const wanted = Math.max(2, Math.floor(width / 96));
  const step = [60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600, 43200, 86400, 172800, 604800].find((candidate) => span / candidate <= wanted) ?? span / wanted;
  const offset = new Date(from * 1000).getTimezoneOffset() * 60;
  const ticks: number[] = [];
  for (let time = Math.ceil((from - offset) / step) * step + offset; time <= to; time += step) ticks.push(time);
  return { ticks, step };
}

function tickLabel(time: number, step: number, span: number) {
  const date = new Date(time * 1000);
  const pad = (part: number) => String(part).padStart(2, "0");
  const clock = `${pad(date.getHours())}:${pad(date.getMinutes())}`;
  const day = `${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
  if (step >= 86400) return day;
  return span > 86400 ? `${day} ${clock}` : clock;
}

function linePath(values: Cell[], x: (at: number) => number, y: (value: number) => number) {
  let path = "";
  values.forEach((value, at) => {
    if (value === null) return;
    const px = x(at).toFixed(1);
    const py = y(value).toFixed(1);
    if (at === 0 || values[at - 1] === null) {
      // A lone sample draws as a dot through the round line cap.
      path += `M${px} ${py}${at + 1 === values.length || values[at + 1] === null ? "h0" : ""}`;
    } else path += `L${px} ${py}`;
  });
  return path;
}

function areaPath(values: Cell[], lower: Cell[] | null, x: (at: number) => number, y: (value: number) => number) {
  let path = "";
  let at = 0;
  while (at < values.length) {
    if (values[at] === null) { at += 1; continue; }
    let end = at;
    while (end + 1 < values.length && values[end + 1] !== null) end += 1;
    if (end > at) {
      for (let index = at; index <= end; index += 1) path += `${index === at ? "M" : "L"}${x(index).toFixed(1)} ${y(values[index] as number).toFixed(1)}`;
      for (let index = end; index >= at; index -= 1) path += `L${x(index).toFixed(1)} ${y(lower?.[index] ?? 0).toFixed(1)}`;
      path += "Z";
    }
    at = end + 1;
  }
  return path;
}

// Past the eight hues a color repeats with a dashed line, never a made-up hue.

const seriesDash = (index: number) => index >= 8 ? "5 3" : undefined;

// The hovered moment is shared by every chart on the board, outside React state
// so moving the mouse redraws only the crosshairs.
let hoverTime: number | null = null;
const hoverListeners = new Set<() => void>();
function setHoverTime(next: number | null) {
  if (next === hoverTime) return;
  hoverTime = next;
  hoverListeners.forEach((listener) => listener());
}
const subscribeHover = (listener: () => void) => { hoverListeners.add(listener); return () => { hoverListeners.delete(listener); }; };
const useHoverTime = () => useSyncExternalStore(subscribeHover, () => hoverTime);

const MARGIN = { left: 58, right: 10, top: 8, bottom: 22 };
const PLOT_HEIGHT = 190;

export function TimeSeriesChart({ title, series, unit, stack, max, from, to, onZoom, onReset, baselines, exportName }: {
  title: string;
  series: ChartSeries[];
  unit: string;
  stack?: boolean;
  max?: number;
  from: number;
  to: number;
  onZoom: (from: number, to: number) => void;
  onReset: () => void;
  /** Marks where series left their usual range. */
  baselines?: ChartBaseline[];
  /** Offers CSV and PNG downloads under this name. */
  exportName?: string;
}) {
  const { tx, language } = useI18n();
  const zh = language !== "en-US";
  const box = useRef<HTMLDivElement>(null);
  const svgRef = useRef<SVGSVGElement>(null);
  const [width, setWidth] = useState(0);
  const [hidden, setHidden] = useState<ReadonlySet<number>>(new Set());
  const [active, setActive] = useState(false);
  const [drag, setDrag] = useState<{ start: number; end: number } | null>(null);
  useEffect(() => {
    const element = box.current;
    if (!element) return;
    const observer = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  const plotWidth = Math.max(10, width - MARGIN.left - MARGIN.right);
  const layout = useMemo(() => layoutSeries(series, hidden, Boolean(stack)), [series, hidden, stack]);
  const scale = useMemo(() => {
    let low = 0;
    let high = max && max > 0 ? max : 0;
    for (const row of layout.rows) for (const value of row.values) if (value !== null) { if (value < low) low = value; if (value > high) high = value; }
    const ticks = niceTicks(low, high, unit);
    return { ticks, low: ticks[0], high: ticks[ticks.length - 1] };
  }, [layout, max, unit]);
  const xTime = (time: number) => MARGIN.left + ((time - from) / Math.max(1, to - from)) * plotWidth;
  const y = (value: number) => MARGIN.top + (1 - (value - scale.low) / (scale.high - scale.low || 1)) * PLOT_HEIGHT;
  const x = (at: number) => xTime(layout.times[at]);
  const time = useMemo(() => timeTicks(from, to, plotWidth), [from, to, plotWidth]);
  const stats = useMemo(() => series.map((item) => seriesStats(item.points)), [series]);
  // Each series with a baseline: its usual band and the stretches outside it.
  const usual = useMemo(() => (baselines || []).flatMap((baseline) => {
    const index = series.findIndex((item) => item.name === baseline.name);
    if (index < 0 || hidden.has(index) || stack) return [];
    const sign = series[index].negate ? -1 : 1;
    return [{ index, sign, baseline, stretches: unusualStretches(series[index].points, baseline.mean, baseline.stddev) }];
  }), [baselines, series, hidden, stack]);
  const shown = layout.rows.filter((row) => !hidden.has(row.index));
  const pointerX = (event: ReactPointerEvent) => event.clientX - event.currentTarget.getBoundingClientRect().left;
  const nearest = (px: number) => {
    const at = from + ((px - MARGIN.left) / plotWidth) * (to - from);
    let best: number | null = null;
    for (const candidate of layout.times) if (best === null || Math.abs(candidate - at) < Math.abs(best - at)) best = candidate;
    return best;
  };
  const inPlot = (px: number) => Math.min(MARGIN.left + plotWidth, Math.max(MARGIN.left, px));
  const finishDrag = () => {
    if (drag && Math.abs(drag.end - drag.start) > 6) {
      const toTime = (px: number) => Math.round(from + ((px - MARGIN.left) / plotWidth) * (to - from));
      onZoom(toTime(Math.min(drag.start, drag.end)), toTime(Math.max(drag.start, drag.end)));
    }
    setDrag(null);
  };
  const seriesName = (item: ChartSeries) => zh ? item.nameZh : item.name;
  const summary = series.map((item, index) => `${seriesName(item)} ${formatPanelValue(stats[index].last, unit)}`).join(", ");

  return <div>
    <div ref={box} className="group/chart relative select-none" style={{ height: MARGIN.top + PLOT_HEIGHT + MARGIN.bottom, touchAction: "pan-y" }}
      onPointerMove={(event) => { const px = pointerX(event); setActive(true); setHoverTime(nearest(px)); if (drag) setDrag({ ...drag, end: inPlot(px) }); }}
      onPointerLeave={() => { setActive(false); setHoverTime(null); }}
      onPointerDown={(event) => { if (event.button !== 0) return; const px = inPlot(pointerX(event)); setDrag({ start: px, end: px }); }}
      onPointerUp={finishDrag}
      onDoubleClick={onReset}
    >
      {width > 0 ? <svg ref={svgRef} width={width} height={MARGIN.top + PLOT_HEIGHT + MARGIN.bottom} role="img" aria-label={`${title}: ${summary}`} className="block overflow-visible">
        {scale.ticks.map((tick) => <g key={tick}>
          <line x1={MARGIN.left} x2={MARGIN.left + plotWidth} y1={y(tick)} y2={y(tick)} stroke="hsl(var(--border))" strokeWidth={1} />
          <text x={MARGIN.left - 7} y={y(tick) + 3.5} textAnchor="end" fontSize={10.5} fill="hsl(var(--muted-foreground))" className="tabular-nums">{formatPanelValue(tick, unit)}</text>
        </g>)}
        {scale.low < 0 ? <line x1={MARGIN.left} x2={MARGIN.left + plotWidth} y1={y(0)} y2={y(0)} stroke="hsl(var(--muted-foreground))" strokeWidth={1} /> : null}
        {time.ticks.map((tick) => <text key={tick} x={xTime(tick)} y={MARGIN.top + PLOT_HEIGHT + 15} textAnchor="middle" fontSize={10.5} fill="hsl(var(--muted-foreground))" className="tabular-nums">{tickLabel(tick, time.step, to - from)}</text>)}
        {usual.length === 1 && usual[0].baseline.stddev > 0 ? (() => {
          const { baseline, sign } = usual[0];
          const clamp = (value: number) => Math.min(scale.high, Math.max(scale.low, value));
          const top = y(clamp(sign * (baseline.mean + (sign > 0 ? 2 : -2) * baseline.stddev)));
          const bottom = y(clamp(sign * (baseline.mean - (sign > 0 ? 2 : -2) * baseline.stddev)));
          return <g pointerEvents="none">
            <rect x={MARGIN.left} y={Math.min(top, bottom)} width={plotWidth} height={Math.abs(bottom - top)} fill="hsl(var(--muted-foreground))" fillOpacity={0.08} />
            <line x1={MARGIN.left} x2={MARGIN.left + plotWidth} y1={y(clamp(sign * baseline.mean))} y2={y(clamp(sign * baseline.mean))} stroke="hsl(var(--muted-foreground))" strokeWidth={1} strokeDasharray="4 4" />
          </g>;
        })() : null}
        {usual.flatMap(({ index, stretches }) => stretches.map((stretch) => {
          const left = xTime(Math.max(from, stretch.from - (layout.times.length > 1 ? (layout.times[1] - layout.times[0]) / 2 : 30)));
          const right = xTime(Math.min(to, stretch.to + (layout.times.length > 1 ? (layout.times[1] - layout.times[0]) / 2 : 30)));
          return <rect key={`u${index}-${stretch.from}`} x={left} y={MARGIN.top} width={Math.max(2, right - left)} height={PLOT_HEIGHT} fill="hsl(var(--destructive))" fillOpacity={0.1} pointerEvents="none"><title>{tx("偏离过去一周的常态", "Outside the usual range of the past week")}</title></rect>;
        }))}
        {shown.map((row) => <path key={`a${row.index}`} d={areaPath(row.values, row.lower, x, y)} fill={seriesColor(row.index)} fillOpacity={stack ? 0.38 : shown.length > 2 ? 0.05 : 0.12} />)}
        {shown.map((row) => <path key={`l${row.index}`} d={linePath(row.values, x, y)} fill="none" stroke={seriesColor(row.index)} strokeWidth={1.6} strokeLinejoin="round" strokeLinecap="round" strokeDasharray={seriesDash(row.index)} />)}
        {drag ? <rect x={Math.min(drag.start, drag.end)} y={MARGIN.top} width={Math.abs(drag.end - drag.start)} height={PLOT_HEIGHT} fill="hsl(var(--primary))" fillOpacity={0.14} /> : null}
        <Crosshair layout={layout} xTime={xTime} y={y} from={from} to={to} active={active} />
      </svg> : null}
      {exportName && width > 0 ? <div className="absolute right-0 top-0 z-10 flex gap-0.5 opacity-0 transition-opacity focus-within:opacity-100 group-hover/chart:opacity-100" onPointerDown={(event) => event.stopPropagation()} onDoubleClick={(event) => event.stopPropagation()}>
        <PlainButton type="button" className="rounded border bg-card/90 px-1.5 py-0.5 text-micro text-muted-foreground hover:text-foreground" title={tx("下载数据（CSV）", "Download the data (CSV)")} onClick={() => downloadCsv(series.map((item) => ({ name: seriesName(item), points: item.points })), exportName)}>CSV</PlainButton>
        <PlainButton type="button" className="rounded border bg-card/90 px-1.5 py-0.5 text-micro text-muted-foreground hover:text-foreground" title={tx("下载图片（PNG）", "Download the picture (PNG)")} onClick={() => { if (svgRef.current) void downloadPng(svgRef.current, exportName, title).catch(() => undefined); }}>PNG</PlainButton>
      </div> : null}
      {active && !drag ? <HoverCard layout={layout} series={series} unit={unit} seriesName={seriesName} xTime={xTime} width={width} /> : null}
    </div>
    {usual.some((item) => item.stretches.length) ? <p className="mt-1 text-micro text-destructive">{tx("红色区域：偏离过去一周常态（均值 ±3 倍标准差）", "Red: outside the past week's usual range (mean ± 3 standard deviations)")}</p> : null}
    <div className="mt-1 max-h-32 overflow-y-auto text-xs">
      <Table wrapper={{ className: "overflow-visible rounded-none border-0" }} className="tabular-nums">
        <TableHeader className="sticky top-0 bg-card"><TableRow>
          <TableHead title={tx("点击隐藏", "Click to hide")}>{tx("序列", "Series")}</TableHead>
          <TableHead className="w-16 whitespace-nowrap text-right">{tx("当前", "Last")}</TableHead>
          <TableHead className="w-16 whitespace-nowrap text-right">{tx("平均", "Avg")}</TableHead>
          <TableHead className="w-16 whitespace-nowrap text-right">{tx("最大", "Max")}</TableHead>
        </TableRow></TableHeader>
        <TableBody>{series.map((item, index) => <TableRow key={`${item.name}${index}`} className={`cursor-pointer ${hidden.has(index) ? "text-muted-foreground line-through" : ""}`}
          onClick={() => setHidden((current) => { const next = new Set(current); if (next.has(index)) next.delete(index); else next.add(index); return next; })}>
          <TableCell className="max-w-0 truncate" title={seriesName(item)}>
            <svg width={16} height={8} className="mr-1.5 inline-block align-middle" aria-hidden="true"><line x1={0} x2={16} y1={4} y2={4} stroke={hidden.has(index) ? "hsl(var(--muted-foreground))" : seriesColor(index)} strokeWidth={3} strokeLinecap="round" strokeDasharray={seriesDash(index)} /></svg>
            <PlainButton type="button" className="align-middle" aria-pressed={!hidden.has(index)}>{seriesName(item)}</PlainButton>
          </TableCell>
          <TableCell className="whitespace-nowrap text-right">{formatPanelValue(stats[index].last, unit)}</TableCell>
          <TableCell className="whitespace-nowrap text-right">{formatPanelValue(stats[index].avg, unit)}</TableCell>
          <TableCell className="whitespace-nowrap text-right">{formatPanelValue(stats[index].max, unit)}</TableCell>
        </TableRow>)}</TableBody>
      </Table>
    </div>
  </div>;
}

type ChartLayout = ReturnType<typeof layoutSeries>;

function Crosshair({ layout, xTime, y, from, to, active }: { layout: ChartLayout; xTime: (time: number) => number; y: (value: number) => number; from: number; to: number; active: boolean }) {
  const moment = useHoverTime();
  if (moment === null || moment < from || moment > to) return null;
  const at = active ? layout.times.indexOf(moment) : -1;
  return <g pointerEvents="none">
    <line x1={xTime(moment)} x2={xTime(moment)} y1={MARGIN.top} y2={MARGIN.top + PLOT_HEIGHT} stroke="hsl(var(--muted-foreground))" strokeWidth={1} strokeDasharray="3 3" />
    {at >= 0 ? layout.rows.map((row) => row.values[at] === null ? null : <circle key={row.index} cx={xTime(moment)} cy={y(row.values[at] as number)} r={4} fill={seriesColor(row.index)} stroke="hsl(var(--card))" strokeWidth={2} />) : null}
  </g>;
}

function HoverCard({ layout, series, unit, seriesName, xTime, width }: { layout: ChartLayout; series: ChartSeries[]; unit: string; seriesName: (item: ChartSeries) => string; xTime: (time: number) => number; width: number }) {
  const moment = useHoverTime();
  if (moment === null) return null;
  const px = xTime(moment);
  const rows = series.flatMap((item, index) => {
    const point = layout.rows[index].values[layout.times.indexOf(moment)];
    if (point === null || point === undefined) return [];
    const own = item.points.find((candidate) => candidate[0] === moment);
    return own ? [{ item, index, value: own[1] }] : [];
  }).sort((a, b) => b.value - a.value);
  if (!rows.length) return null;
  const right = px > width / 2;
  return <div className="pointer-events-none absolute top-1 z-10 w-56 max-w-[70%] rounded-lg border bg-card/95 p-2 text-xs shadow-lg backdrop-blur" style={right ? { right: width - px + 12 } : { left: px + 12 }}>
    <p className="mb-1 font-medium tabular-nums">{formatTimestamp(new Date(moment * 1000).toISOString())}</p>
    {rows.slice(0, 12).map(({ item, index, value }) => <div key={index} className="flex items-center justify-between gap-3 py-px">
      <span className="flex min-w-0 items-center gap-1.5"><i className="h-2 w-2 shrink-0 rounded-sm" style={{ backgroundColor: seriesColor(index) }} /><span className="truncate">{seriesName(item)}</span></span>
      <span className="tabular-nums">{formatPanelValue(value, unit)}</span>
    </div>)}
    {rows.length > 12 ? <p className="pt-0.5 text-muted-foreground">+{rows.length - 12}</p> : null}
  </div>;
}

/** The small area behind a stat panel's number. */
export function Sparkline({ points, color, max }: { points: number[][]; color: string; max?: number }) {
  if (points.length < 2) return <div className="h-9" />;
  const first = points[0][0];
  const span = points[points.length - 1][0] - first || 1;
  let peak = max || 0;
  let floor = max ? 0 : Infinity;
  for (const [, value] of points) { if (value > peak) peak = value; if (value < floor) floor = value; }
  // Without a fixed maximum the line shows the shape, from just under its low.
  const low = max ? 0 : floor - (peak - floor) * 0.2;
  const y = (value: number) => 28 - ((value - low) / (peak - low || 1)) * 26;
  const line = points.map(([time, value], index) => `${index ? "L" : "M"}${(((time - first) / span) * 100).toFixed(2)} ${y(value).toFixed(2)}`).join("");
  return <svg viewBox="0 0 100 30" preserveAspectRatio="none" className="block h-9 w-full" aria-hidden="true">
    <path d={`${line}L100 30L0 30Z`} fill={color} fillOpacity={0.16} />
    <path d={line} fill="none" stroke={color} strokeWidth={1.6} vectorEffect="non-scaling-stroke" />
  </svg>;
}
