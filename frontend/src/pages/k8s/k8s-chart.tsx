import { uiLocale } from "@/lib/formatters";
import { useMemo, useRef, useState } from "react";

import { localize } from "@/i18n";
import { formatBytes, formatCores } from "./k8s-format";

export type Series = { name: string; points: Array<[number, number]> };

const palette = ["#2563eb", "#16a34a", "#d97706", "#dc2626", "#7c3aed", "#0891b2", "#db2777", "#65a30d", "#ea580c", "#4f46e5"];

export function formatValue(value: number, unit: string) {
  if (!Number.isFinite(value)) return "—";
  switch (unit) {
    case "percent": return `${value.toFixed(1)}%`;
    case "bytes": return formatBytes(value);
    case "bytesPerSecond": return `${formatBytes(value)}/s`;
    case "cores": return formatCores(value);
    default: return Number.isInteger(value) ? String(value) : value.toFixed(2);
  }
}

function timeLabel(seconds: number, span: number) {
  const date = new Date(seconds * 1000);
  return span > 2 * 86400
    ? `${date.getMonth() + 1}/${date.getDate()} ${String(date.getHours()).padStart(2, "0")}:00`
    : `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}`;
}

/** A line chart; hovering shows every series at that moment. */
export function K8sChart({ title, unit, series, error }: { title: string; unit: string; series: Series[]; error?: string }) {
  const width = 600;
  const height = 180;
  const pad = { left: 56, right: 8, top: 8, bottom: 22 };
  const box = useRef<SVGSVGElement>(null);
  const [hover, setHover] = useState<number | null>(null);
  const shown = series.slice(0, 10);
  const { minX, maxX, maxY, times } = useMemo(() => {
    let minX = Infinity, maxX = -Infinity, maxY = 0;
    const set = new Set<number>();
    for (const item of shown) for (const [x, y] of item.points) {
      minX = Math.min(minX, x); maxX = Math.max(maxX, x); maxY = Math.max(maxY, y); set.add(x);
    }
    if (unit === "percent") maxY = Math.max(maxY, 100);
    return { minX, maxX, maxY: maxY || 1, times: [...set].sort((a, b) => a - b) };
  }, [shown, unit]);
  const empty = !Number.isFinite(minX);
  const sx = (x: number) => pad.left + ((x - minX) / Math.max(1, maxX - minX)) * (width - pad.left - pad.right);
  const sy = (y: number) => height - pad.bottom - (y / (maxY * 1.05)) * (height - pad.top - pad.bottom);
  const onMove = (event: React.MouseEvent<SVGSVGElement>) => {
    if (empty || !box.current) return;
    const rect = box.current.getBoundingClientRect();
    const x = ((event.clientX - rect.left) / rect.width) * width;
    const t = minX + ((x - pad.left) / (width - pad.left - pad.right)) * (maxX - minX);
    let best = times[0];
    for (const candidate of times) if (Math.abs(candidate - t) < Math.abs(best - t)) best = candidate;
    setHover(best);
  };
  const at = (item: Series, t: number) => item.points.find(([x]) => x === t)?.[1];
  return (
    <div className="rounded-lg border p-3">
      <p className="mb-1 text-sm font-medium">{title}</p>
      {error && <p className="text-xs text-destructive">{error}</p>}
      {empty ? <p className="py-10 text-center text-xs text-muted-foreground">{localize("暂无数据：刚部署的监控需要几分钟；持续为空请看上方「数据采集状态」", "No data yet: a new stack needs a few minutes; if it stays empty see Collection status above")}</p> : (
        <div className="relative">
          <svg ref={box} viewBox={`0 0 ${width} ${height}`} className="h-auto w-full" onMouseMove={onMove} onMouseLeave={() => setHover(null)}>
            {[0, 0.5, 1].map((f) => (
              <g key={f}>
                <line x1={pad.left} x2={width - pad.right} y1={sy(maxY * f)} y2={sy(maxY * f)} stroke="currentColor" className="text-border" strokeDasharray="3 3" />
                <text x={pad.left - 4} y={sy(maxY * f) + 4} textAnchor="end" className="fill-muted-foreground text-[10px]">{formatValue(maxY * f, unit)}</text>
              </g>
            ))}
            <text x={pad.left} y={height - 6} className="fill-muted-foreground text-[10px]">{timeLabel(minX, maxX - minX)}</text>
            <text x={width - pad.right} y={height - 6} textAnchor="end" className="fill-muted-foreground text-[10px]">{timeLabel(maxX, maxX - minX)}</text>
            {shown.map((item, index) => (
              <polyline key={item.name} fill="none" stroke={palette[index % palette.length]} strokeWidth={1.5}
                points={item.points.map(([x, y]) => `${sx(x).toFixed(1)},${sy(y).toFixed(1)}`).join(" ")} />
            ))}
            {hover !== null && <line x1={sx(hover)} x2={sx(hover)} y1={pad.top} y2={height - pad.bottom} stroke="currentColor" className="text-muted-foreground" />}
          </svg>
          {hover !== null && (
            <div className="pointer-events-none absolute top-1 z-10 min-w-[10rem] rounded-md border bg-card p-2 text-xs shadow-elev2" style={sx(hover) > width / 2 ? { left: 60 } : { right: 8 }}>
              <p className="mb-1 font-medium">{new Date(hover * 1000).toLocaleString(uiLocale())}</p>
              {shown.map((item, index) => {
                const value = at(item, hover);
                return value === undefined ? null : (
                  <p key={item.name} className="flex items-center gap-1.5">
                    <span className="h-2 w-2 shrink-0 rounded-full" style={{ background: palette[index % palette.length] }} />
                    <span className="max-w-[12rem] truncate">{item.name}</span>
                    <span className="ml-auto pl-2 tabular-nums">{formatValue(value, unit)}</span>
                  </p>
                );
              })}
            </div>
          )}
          <div className="mt-1 flex flex-wrap gap-x-3 gap-y-0.5 text-[11px] text-muted-foreground">
            {shown.map((item, index) => <span key={item.name} className="flex items-center gap-1"><span className="h-2 w-2 rounded-full" style={{ background: palette[index % palette.length] }} />{item.name}</span>)}
            {series.length > 10 && <span>{localize("另有 {n} 条未显示", "+{n} more", { n: series.length - 10 })}</span>}
          </div>
        </div>
      )}
    </div>
  );
}
