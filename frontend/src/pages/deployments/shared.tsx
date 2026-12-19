// What the deployment views share: small labels, lists and badges.
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { Badge } from "@/components/ui/badge";
import { statusValue } from "@/pages/deployments/normalize";
import "@/i18n/pages/shared-deployments";

export function stepLabel(value: string, t: ReturnType<typeof useI18n>["t"]) {
  const key = value.toLowerCase();
  if (key === "package_installed") return t("deployments.packageInstalled");
  if (key === "compose_created") return t("deployments.filesCreated");
  if (key === "compose_started") return t("deployments.composeStarted");
  if (key === "service_state") return t("deployments.serviceState");
  return t("deployments.safeStep");
}

export function deploymentError(value: unknown, t: ReturnType<typeof useI18n>["t"]) {
  const safeValue = String(value || "");
  const lower = safeValue.toLowerCase();
  if (lower.includes("health check") || lower.includes("health probe"))
    return t("deployments.healthCheckFailed");
  if (lower.includes("rollback failed") || lower.includes("恢复失败"))
    return t("deployments.rollbackFailed");
  if (lower.includes("agent")) return t("errors.agent");
  return safeValue;
}

export function Info({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg border p-3">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className="mt-1 text-sm font-medium">{value || "—"}</p>
    </div>
  );
}

export function List({
  label,
  values,
  warning = false,
}: {
  label: string;
  values: string[];
  warning?: boolean;
}) {
  return (
    <div>
      <p className="mb-2 text-xs font-medium text-muted-foreground">{label}</p>
      <ul
        className={`space-y-1 text-sm ${warning ? "text-amber-700 dark:text-amber-300" : ""}`}
      >
        {values.map((value) => (
          <li key={value} className="flex gap-2">
            <span>•</span>
            <span>{value}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

export function StatusBadge({
  status,
  t,
}: {
  status: string;
  t: ReturnType<typeof useI18n>["t"];
}) {
  const value = statusValue(status);
  const variant =
    value === "completed"
      ? "success"
      : value === "failed"
        ? "danger"
        : value === "rollback" || value === "cancelled"
          ? "warning"
          : "outline";
  return <Badge variant={variant}>{statusLabel(status, t)}</Badge>;
}
