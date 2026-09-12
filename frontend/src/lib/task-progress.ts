/**
 * Return a task progress value only when the backend supplied a real number.
 * A running task without a reported checkpoint is indeterminate; displaying
 * 100% in that case is a false success signal.
 */
export function normalizeTaskProgress(value: unknown): number | undefined {
  if (typeof value !== "number" || !Number.isFinite(value)) return undefined;
  return Math.max(0, Math.min(100, Math.round(value)));
}
