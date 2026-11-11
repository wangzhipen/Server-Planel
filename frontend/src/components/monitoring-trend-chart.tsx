import { formatRate, formatTimestamp } from "@/lib/formatters";
import { localize } from "@/i18n";
import { metricColor } from "@/lib/chart-colors";

type TrendPoint = Record<string, unknown>;

type Series = {
  key: string;
  label: string;
  color: string;
  formatter: (value: number) => string;
};

const series: Series[] = [
  { key: "cpu", label: "CPU", color: metricColor.cpu, formatter: (value) => `${value.toFixed(1)}%` },
  { key: "memory", label: "Memory", color: metricColor.memory, formatter: (value) => `${value.toFixed(1)}%` },
  { key: "disk", label: "Disk", color: metricColor.diskRead, formatter: (value) => `${value.toFixed(1)}%` },
  { key: "network_receive", label: "RX", color: metricColor.netRx, formatter: (value) => formatRate(value) },
  { key: "network_transmit", label: "TX", color: metricColor.netTx, formatter: (value) => formatRate(value) },
];

function groupedRows(points: TrendPoint[]) {
  const rows = new Map<string, Record<string, number | string>>();
  for (const point of points) {
    const timestamp = String(point.capturedAt || point.timestamp || "");
    const metric = String(point.metric || "");
    const value = Number(point.value);
    if (!timestamp || !series.some((item) => item.key === metric) || !Number.isFinite(value)) continue;
    const row = rows.get(timestamp) || { capturedAt: timestamp };
    row[metric] = value;
    rows.set(timestamp, row);
  }
  return [...rows.values()].sort((left, right) => String(left.capturedAt).localeCompare(String(right.capturedAt)));
}

function pathFor(values: Array<number | undefined>, min: number, max: number, width: number, height: number) {
  const span = max - min || 1;
  const last = Math.max(values.length - 1, 1);
  return values
    .map((value, index) => {
      if (value === undefined) return "";
      const x = (index / last) * width;
      const y = height - ((value - min) / span) * height;
      return `${index === 0 || values[index - 1] === undefined ? "M" : "L"}${x.toFixed(2)},${y.toFixed(2)}`;
    })
    .filter(Boolean)
    .join(" ");
}

export function MonitoringTrendChart({
  points,
  loading = false,
  title = "Monitoring trend",
  description = "Only confirmed samples are shown.",
}: {
  points: TrendPoint[];
  loading?: boolean;
  title?: string;
  description?: string;
}) {
  const rows = groupedRows(points);
  const visible = series.filter((item) => rows.some((row) => typeof row[item.key] === "number"));
  return (
    <section className="rounded-xl border bg-card p-4 shadow-sm">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 className="text-sm font-semibold">{title}</h3>
          <p className="mt-1 text-xs text-muted-foreground">{description}</p>
        </div>
        <div className="flex flex-wrap gap-3 text-xs text-muted-foreground">
          {visible.map((item) => <span key={item.key} className="inline-flex items-center gap-1"><i className="h-2 w-2 rounded-full" style={{ backgroundColor: item.color }} />{item.label}</span>)}
        </div>
      </div>
      {loading ? <p className="py-10 text-center text-sm text-muted-foreground">{localize("加载中…", "Loading…")}</p> : !rows.length ? <p className="py-10 text-center text-sm text-muted-foreground">{localize("暂无趋势数据", "No trend data yet")}</p> : (
        <div className="mt-4 overflow-x-auto">
          <svg viewBox="0 0 600 180" role="img" aria-label={title} className="h-44 min-w-[520px] w-full">
            {[0, 1, 2, 3].map((line) => <line key={line} x1="0" x2="600" y1={20 + line * 42} y2={20 + line * 42} stroke="currentColor" strokeOpacity=".1" />)}
            {visible.map((item) => {
              const values = rows.map((row) => typeof row[item.key] === "number" ? Number(row[item.key]) : undefined);
              const numeric = values.filter((value): value is number => value !== undefined);
              const min = Math.min(...numeric);
              const max = Math.max(...numeric);
              return <path key={item.key} d={pathFor(values, min, max, 600, 140)} fill="none" stroke={item.color} strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" />;
            })}
          </svg>
          <div className="flex justify-between text-[11px] text-muted-foreground">
            <span>{formatTimestamp(rows[0]?.capturedAt)}</span>
            <span>{formatTimestamp(rows[rows.length - 1]?.capturedAt)}</span>
          </div>
        </div>
      )}
    </section>
  );
}
