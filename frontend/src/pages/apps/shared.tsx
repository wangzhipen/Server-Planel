// Helpers and small views shared by the application center.
import { AlertTriangle, Loader2, PackageCheck } from "lucide-react";
import { useI18n, localize } from "@/i18n";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import "@/i18n/pages/shared";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-apps";

export type RecordValue = Record<string, unknown>;

export const categories = ["", "web", "database", "cache", "storage", "tools"];

export function record(value: unknown): RecordValue {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as RecordValue)
    : {};
}

export function text(value: unknown, fallback = "") {
  return value === undefined || value === null ? fallback : String(value);
}

export function list(value: unknown) {
  return Array.isArray(value) ? value.map((item) => text(item)) : [];
}

export function categoryLabel(category: string, t: (key: string) => string) {
  return category ? t(`apps.${category}`) : t("apps.allCategories");
}

export function statusVariant(
  value: string,
): "success" | "warning" | "danger" | "secondary" {
  if (["running", "healthy"].includes(value)) return "success";
  if (
    ["degraded", "installing", "updating", "rolling_back", "unknown"].includes(
      value,
    )
  )
    return "warning";
  if (["failed", "unhealthy"].includes(value)) return "danger";
  return "secondary";
}

export function operationLabel(value: string) {
  const labels: Record<string, string> = {
    install: translate("shared.install"),
    update_config: translate("shared.changeConfiguration"),
    upgrade: translate("shared.upgrade"),
    rollback: translate("shared.rollBack"),
    start: translate("shared.start"),
    stop: translate("shared.stop"),
    restart: translate("shared.restart"),
    uninstall: translate("shared.uninstall"),
    uninstall_delete_data: translate("shared.uninstallAndDeleteData"),
  };
  return labels[value] || value;
}

export function appActionText(action: string, name: string) {
  switch (action) {
    case "start": return translate("shared.start2", { name });
    case "stop": return translate("shared.stopWhatItServes", { name });
    case "restart": return translate("shared.restartWhatItServes", { name });
    case "upgrade": return translate("shared.upgradeToTheLatest", { name });
    case "rollback": return translate("shared.rollBackToThe", { name });
    default: return "";
  }
}

export function statusLabel(value: string, t: (key: string) => string) {
  const plain: Record<string, string> = {
    removed: translate("shared.removed"),
    uninstalling: translate("shared.uninstalling"),
    success: translate("shared.succeeded"),
    completed: translate("shared.succeeded"),
    queued: translate("shared.queued"),
    pending: translate("shared.queued"),
    cancelled: translate("shared.cancelled"),
    checking: translate("shared.checking"),
    paused: translate("shared.paused"),
    rollback: translate("shared.rollingBack"),
    cancelling: translate("shared.cancelling"),
    rolling_back: translate("shared.rollingBack"),
  };
  if (plain[value]) return plain[value];
  const key = {
    running: "apps.running",
    stopped: "apps.stopped",
    failed: "apps.failed",
    installing: "common.installing",
    updating: "apps.updating",
    rolling_back: "common.rollback",
    healthy: "apps.healthy",
    degraded: "apps.degraded",
    unhealthy: "apps.unhealthy",
    unknown: "common.unknown",
  }[value];
  return key ? t(key) : value;
}

export function Info({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0">
      <div className="text-xs text-muted-foreground">{label}</div>
      <div className="truncate text-sm font-medium" title={value}>
        {value || "—"}
      </div>
    </div>
  );
}

export function Metric({
  label,
  value,
  variant,
}: {
  label: string;
  value: string;
  variant?: "success" | "warning" | "danger" | "secondary";
}) {
  return (
    <Card>
      <CardContent className="flex items-center justify-between gap-2 p-4">
        <div>
          <div className="text-xs text-muted-foreground">{label}</div>
          <div className="mt-1 truncate text-sm font-semibold">{value}</div>
        </div>
        <Badge variant={variant}>{value}</Badge>
      </CardContent>
    </Card>
  );
}

export function LoadingState() {
  const { t } = useI18n();
  return (
    <div className="flex min-h-40 items-center justify-center text-sm text-muted-foreground">
      <Loader2 className="mr-2 h-4 w-4 animate-spin" />
      {t("common.loading")}
    </div>
  );
}

export function EmptyState({ title }: { title: string }) {
  return (
    <Card>
      <CardContent className="flex min-h-40 flex-col items-center justify-center gap-2 p-6 text-center">
        <PackageCheck className="h-8 w-8 text-muted-foreground" />
        <p className="text-sm text-muted-foreground">{title}</p>
      </CardContent>
    </Card>
  );
}

export function ErrorState({
  message,
  onRetry,
}: {
  message: string;
  onRetry: () => void;
}) {
  const { t } = useI18n();
  return (
    <Card>
      <CardContent className="flex min-h-40 flex-col items-center justify-center gap-3 p-6 text-center">
        <AlertTriangle className="h-8 w-8 text-amber-500" />
        <p className="text-sm text-muted-foreground">{message}</p>
        <Button variant="outline" size="sm" onClick={onRetry}>
          {t("common.retry")}
        </Button>
      </CardContent>
    </Card>
  );
}
