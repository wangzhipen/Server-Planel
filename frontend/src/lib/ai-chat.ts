/** Pure helpers for the AI chat page (kept here so they can be unit tested). */

export type ChatMode = "fast" | "standard" | "deep";
export type ThinkingStyle = "none" | "toggle" | "effort" | "always";

export interface ModelTraits {
  thinking: ThinkingStyle;
  modes: ChatMode[];
}

const ALL_MODES: ChatMode[] = ["fast", "standard", "deep"];

/** Traits from the model list response; unknown models allow every mode. */
export function traitsFor(model: string, traits: Record<string, unknown> | undefined): ModelTraits {
  const raw = traits?.[model] as { thinking?: string; modes?: string[] } | undefined;
  const thinking = (["none", "toggle", "effort", "always"] as const).find((value) => value === raw?.thinking) || "none";
  const modes = Array.isArray(raw?.modes) ? ALL_MODES.filter((mode) => raw.modes!.includes(mode)) : ALL_MODES;
  return { thinking, modes: modes.length ? modes : ALL_MODES };
}

/** Keeps the chosen mode when the model supports it, otherwise "standard". */
export function effectiveMode(mode: ChatMode, traits: ModelTraits): ChatMode {
  return traits.modes.includes(mode) ? mode : traits.modes.includes("standard") ? "standard" : traits.modes[0];
}

/** "0.8s", "12s", "1m 05s". */
export function formatElapsed(ms: number) {
  if (!Number.isFinite(ms) || ms < 0) return "0s";
  if (ms < 10_000) return `${(ms / 1000).toFixed(1)}s`;
  const seconds = Math.round(ms / 1000);
  if (seconds < 60) return `${seconds}s`;
  return `${Math.floor(seconds / 60)}m ${String(seconds % 60).padStart(2, "0")}s`;
}

/** How long the first token has been taking: quiet → slow → very slow. */
export function waitLevel(ms: number): "normal" | "slow" | "stalled" {
  if (ms >= 25_000) return "stalled";
  if (ms >= 8_000) return "slow";
  return "normal";
}

/** A long tool batch must not make a freshly started model round look stalled. */
export function modelWaitState(status: string | undefined, now: number, statusAt?: number, startedAt?: number) {
  const waitingModel = ["provider_request", "provider_connect", "provider_first_byte"].includes(status || "");
  const phaseWait = Math.max(0, now - (statusAt ?? startedAt ?? now));
  return { waitingModel, level: waitingModel ? waitLevel(phaseWait) : "normal" as const };
}

export type DateBucket = "today" | "yesterday" | "week" | "month" | "older";

export function dateBucket(value: unknown, now = new Date()): DateBucket {
  const date = new Date(String(value || ""));
  if (Number.isNaN(date.getTime())) return "older";
  const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const day = 86_400_000;
  const time = date.getTime();
  if (time >= startOfToday) return "today";
  if (time >= startOfToday - day) return "yesterday";
  if (time >= startOfToday - 7 * day) return "week";
  if (time >= startOfToday - 30 * day) return "month";
  return "older";
}

/** Groups rows (newest first) under date buckets, keeping bucket order. */
export function groupByDate<T extends { updatedAt?: unknown; createdAt?: unknown }>(rows: T[], now = new Date()) {
  const order: DateBucket[] = ["today", "yesterday", "week", "month", "older"];
  const groups = new Map<DateBucket, T[]>();
  for (const row of rows) {
    const bucket = dateBucket(row.updatedAt || row.createdAt, now);
    groups.set(bucket, [...(groups.get(bucket) || []), row]);
  }
  return order.filter((bucket) => groups.has(bucket)).map((bucket) => ({ bucket, rows: groups.get(bucket)! }));
}

/** Morning / afternoon / evening greeting key. */
export function greetingPart(now = new Date()): "night" | "morning" | "noon" | "afternoon" | "evening" {
  const hour = now.getHours();
  if (hour < 5) return "night";
  if (hour < 11) return "morning";
  if (hour < 13) return "noon";
  if (hour < 18) return "afternoon";
  return "evening";
}
