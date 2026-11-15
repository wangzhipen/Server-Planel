import type { Translator } from "./index";

const statusKeys = {
  online: "status.online", offline: "status.offline", active: "status.active", inactive: "status.inactive", activating: "status.activating", deactivating: "status.deactivating", running: "status.running", stopped: "status.stopped", failed: "status.failed", dead: "status.dead", pending: "status.pending", success: "status.success", error: "status.error", unknown: "status.unknown", absent: "status.absent", collecting: "status.collecting", analyzing: "status.analyzing", completed: "status.completed", enabled: "status.enabled", disabled: "status.disabled", available: "status.available", waiting: "status.waiting",
  high: "status.high", medium: "status.medium", low: "status.low", critical: "status.critical", warning: "status.warning", info: "status.info", installed: "status.installed", checking: "status.checking", installing: "status.installing", deploying: "status.deploying", health_check: "status.health_check", rollback: "status.rollback", cancelled: "status.cancelled", applied: "status.applied", succeeded: "status.succeeded", skipped: "status.skipped", queued: "status.queued", paused: "status.paused", interrupted: "status.interrupted", healthy: "status.healthy", degraded: "status.degraded", ready: "status.ready", unconfigured: "status.unconfigured", unavailable: "status.unavailable", created: "status.created", restarting: "status.restarting", unhealthy: "status.unhealthy", expired: "status.expired",
} as const;

export type StatusKey = keyof typeof statusKeys;

function statusKeyOf(value: string | undefined | null) {
  const normalized = String(value || "unknown").toLowerCase();
  if (normalized === "health_check") return normalized;
  return ((normalized === "up" || normalized.startsWith("up ") || normalized === "ready") ? "running" : normalized.startsWith("restart") ? "restarting" : normalized.includes("exit") || normalized.includes("stop") ? "stopped" : normalized.includes("fail") ? "failed" : normalized.includes("pend") || normalized === "queue" ? "pending" : normalized.includes("interrupt") ? "interrupted" : normalized.includes("pause") ? "paused" : normalized.includes("unhealthy") ? "unhealthy" : normalized.includes("health") ? "healthy" : normalized.includes("degrad") ? "degraded" : normalized) as StatusKey;
}

export function statusLabel(value: string | undefined | null, t: Translator) {
  return t(statusKeys[statusKeyOf(value)] || "status.unknown");
}

// A status value the panel has words for, in the reader's language; any other
// value is shown as it is rather than as "unknown" (raw values such as
// "cancelled" or "critical" reached the Chinese interface, r390).
export function statusText(value: string | undefined | null, t: Translator) {
  if (!value) return "";
  const key = statusKeys[statusKeyOf(value)];
  return key ? t(key) : String(value || "");
}

export function actionLabel(value: string | undefined | null, t: Translator) {
  const key = String(value || "").toLowerCase();
  if (key === "start") return t("common.start");
  if (key === "stop") return t("common.stop");
  if (key === "restart") return t("common.restart");
  if (key === "reload") return t("actions.reload");
  if (key === "enable") return t("actions.enable");
  if (key === "disable") return t("actions.disable");
  return value || t("common.operation");
}
