/** Chart colours, all from the design tokens in styles/index.css so they
 * follow the light and dark theme (docs/ui-tokens.md). SVG strokes, fills
 * and inline styles accept these var() values directly. */

/** The categorical palette for series that have no fixed meaning (one line
 * per host, pod, model…): eight colours, then repeats. */
export function seriesColor(index: number): string {
  return `var(--series-${(((index % 8) + 8) % 8) + 1})`;
}

/** Fixed colours for host metrics: CPU is the same colour on every chart. */
export const metricColor = {
  cpu: "var(--chart-cpu)",
  memory: "var(--chart-memory)",
  iowait: "var(--chart-iowait)",
  diskRead: "var(--chart-disk-read)",
  diskWrite: "var(--chart-disk-write)",
  netRx: "var(--chart-net-rx)",
  netTx: "var(--chart-net-tx)",
  load: "var(--chart-load)",
} as const;

/** Gauge and bar tones for a healthy, warning or critical value. */
export const toneColor = {
  ok: "var(--tone-ok)",
  warn: "var(--tone-warn)",
  danger: "var(--tone-danger)",
} as const;

/** The value of a CSS custom property, for canvas drawing and exports where
 * var() is not understood. Falls back when there is no document. */
export function resolveToken(name: string, fallback = ""): string {
  if (typeof document === "undefined") return fallback;
  const value = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  return value || fallback;
}
