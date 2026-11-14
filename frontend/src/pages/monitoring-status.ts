import "@/i18n/pages/monitoring-status";
import type { Translator } from "@/i18n";

/** The connection a host reports (online, offline, stale), in words. */
export function connectionLabel(status: string, t: Translator) {
  const value = status.toLowerCase();
  if (value === "online" || value === "offline" || value === "stale") return t(`monitoringStatus.${value}`);
  return status ? status : t("monitoringStatus.unknown");
}

/** Monitoring readiness (READY, DEGRADED, anything else is still preparing). */
export function readinessLabel(readiness: string, t: Translator) {
  const value = readiness.toUpperCase();
  if (value === "READY") return t("monitoringStatus.ready");
  if (value === "DEGRADED") return t("monitoringStatus.degraded");
  return readiness ? t("monitoringStatus.pending") : t("monitoringStatus.unknown");
}
