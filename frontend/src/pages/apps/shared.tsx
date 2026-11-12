// Helpers and small views shared by the application center.
import { AlertTriangle, Loader2, PackageCheck } from "lucide-react";
import { useI18n, localize } from "@/i18n";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";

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
    install: localize("安装", "Install"),
    update_config: localize("修改配置", "Change configuration"),
    upgrade: localize("升级", "Upgrade"),
    rollback: localize("回滚", "Roll back"),
    start: localize("启动", "Start"),
    stop: localize("停止", "Stop"),
    restart: localize("重启", "Restart"),
    uninstall: localize("卸载", "Uninstall"),
    uninstall_delete_data: localize("卸载并删除数据", "Uninstall and delete data"),
  };
  return labels[value] || value;
}

export function appActionText(action: string, name: string) {
  switch (action) {
    case "start": return localize("启动 {name}。", "Start {name}.", { name });
    case "stop": return localize("停止 {name}，它提供的服务会中断，直到再次启动。数据会保留。", "Stop {name}. What it serves is down until it starts again. Its data is kept.", { name });
    case "restart": return localize("重启 {name}，它提供的服务会短暂中断。", "Restart {name}. What it serves is briefly down.", { name });
    case "upgrade": return localize("把 {name} 升级到最新版本，它提供的服务会短暂中断。", "Upgrade {name} to the latest version. What it serves is briefly down.", { name });
    case "rollback": return localize("把 {name} 回滚到上一个版本，它提供的服务会短暂中断。", "Roll {name} back to the previous version. What it serves is briefly down.", { name });
    default: return "";
  }
}

export function statusLabel(value: string, t: (key: string) => string) {
  const plain: Record<string, string> = {
    removed: localize("已卸载", "Removed"),
    uninstalling: localize("卸载中", "Uninstalling"),
    success: localize("成功", "Succeeded"),
    completed: localize("成功", "Succeeded"),
    queued: localize("排队中", "Queued"),
    pending: localize("排队中", "Queued"),
    cancelled: localize("已取消", "Cancelled"),
    checking: localize("检查中", "Checking"),
    paused: localize("已暂停", "Paused"),
    rollback: localize("回滚中", "Rolling back"),
    cancelling: localize("取消中", "Cancelling"),
    rolling_back: localize("回滚中", "Rolling back"),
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
