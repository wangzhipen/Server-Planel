import { useId } from "react";
import { localize as tx } from "@/i18n";
import { cn } from "@/lib/utils";
import { usePageTimeRange } from "@/lib/page-context";

export interface DateRange {
  /** Local date and time, as a datetime-local input gives it (YYYY-MM-DDTHH:mm). */
  from: string;
  to: string;
}

export type RangePreset = "1h" | "24h" | "7d" | "30d";

const presetMinutes: Record<RangePreset, number> = { "1h": 60, "24h": 1440, "7d": 10080, "30d": 43200 };

/** A Date as a datetime-local value in local time. */
export function toLocalInput(date: Date): string {
  const pad = (value: number) => String(value).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/** The range that ends now and reaches back by the preset. */
export function presetRange(preset: RangePreset, now = new Date()): DateRange {
  return { from: toLocalInput(new Date(now.getTime() - presetMinutes[preset] * 60_000)), to: toLocalInput(now) };
}

/** Why a range cannot be used, or "" when it can. */
export function rangeProblem(range: DateRange, maxDays?: number): "" | "missing" | "order" | "too-long" {
  if (!range.from || !range.to) return "missing";
  const from = new Date(range.from).getTime();
  const to = new Date(range.to).getTime();
  if (Number.isNaN(from) || Number.isNaN(to)) return "missing";
  if (from >= to) return "order";
  if (maxDays && to - from > maxDays * 86_400_000) return "too-long";
  return "";
}

/** A start and end time with quick presets. The native date-time inputs
 * keep keyboard entry and the system's calendar. */
export function DateRangePicker({ value, onChange, presets = ["1h", "24h", "7d", "30d"], maxDays, className, disabled }: {
  value: DateRange;
  onChange: (range: DateRange) => void;
  presets?: RangePreset[];
  maxDays?: number;
  className?: string;
  disabled?: boolean;
}) {
  const id = useId();
  const problem = rangeProblem(value, maxDays);
  usePageTimeRange(value.from && value.to ? `${value.from.replace("T", " ")} – ${value.to.replace("T", " ")}` : undefined);
  const names: Record<RangePreset, string> = { "1h": tx("1 小时", "1 hour"), "24h": tx("24 小时", "24 hours"), "7d": tx("7 天", "7 days"), "30d": tx("30 天", "30 days") };
  const message = problem === "order" ? tx("开始时间要早于结束时间。", "The start must be before the end.")
    : problem === "too-long" ? tx("时间范围最多 {days} 天。", "The range can be at most {days} days.", { days: maxDays ?? 0 })
      : "";
  const input = "h-9 rounded-md border bg-background px-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50";
  return (
    <div role="group" aria-label={tx("时间范围", "Time range")} className={cn("grid gap-1.5", className)}>
      <div className="flex flex-wrap items-center gap-2">
        {presets.map((preset) => (
          <button key={preset} type="button" disabled={disabled} onClick={() => onChange(presetRange(preset))} className="h-8 min-h-0 rounded-full border px-3 text-xs transition-colors hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50">
            {tx("最近 {range}", "Last {range}", { range: names[preset] })}
          </button>
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <label className="sr-only" htmlFor={`${id}-from`}>{tx("开始时间", "Start")}</label>
        <input id={`${id}-from`} type="datetime-local" className={input} disabled={disabled} value={value.from} max={value.to || undefined} aria-invalid={problem === "order" || undefined} aria-describedby={message ? `${id}-problem` : undefined} onChange={(event) => onChange({ ...value, from: event.target.value })} />
        <span aria-hidden className="text-muted-foreground">–</span>
        <label className="sr-only" htmlFor={`${id}-to`}>{tx("结束时间", "End")}</label>
        <input id={`${id}-to`} type="datetime-local" className={input} disabled={disabled} value={value.to} min={value.from || undefined} aria-invalid={problem === "order" || undefined} aria-describedby={message ? `${id}-problem` : undefined} onChange={(event) => onChange({ ...value, to: event.target.value })} />
      </div>
      {message && <p id={`${id}-problem`} className="text-xs text-destructive">{message}</p>}
    </div>
  );
}
