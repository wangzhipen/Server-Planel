import { CalendarClock } from "lucide-react";
import { useI18n } from "@/i18n";
import "@/i18n/pages/backup-polish";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

type PolicyForecast = { policyId: string; name: string; storageId: string; enabled: boolean; nextRunAt?: string; runsPerDay: number; expectedBytes: number; growthPercent: number; currentBytes: number; steadyBytes: number; bounded: boolean; lastSuccessAt?: string; lastFailureAt?: string; failedInRow: number; status: string };
type StorageForecast = { storageId: string; name: string; freeBytes: number; neededBytes: number; dailyBytes: number; runwayDays: number; nextRunBytes: number; status: string };
export type BackupForecast = { generatedAt: string; policies: PolicyForecast[]; storage: StorageForecast[] };

export function readForecast(value: unknown): BackupForecast | undefined {
  const data = value as BackupForecast | undefined;
  return data && Array.isArray(data.policies) && Array.isArray(data.storage) ? data : undefined;
}

const tone: Record<string, string> = { ok: "text-success", low: "text-warning", missed: "text-warning", never: "text-muted-foreground", failing: "text-destructive", full: "text-destructive", unknown: "text-muted-foreground", manual: "text-muted-foreground", disabled: "text-muted-foreground" };

/** Backup forecast: what runs next, how big it will be, which policies are
 * failing or have missed their schedule, and how long storage lasts. */
export function BackupForecastCard({ forecast }: { forecast?: BackupForecast }) {
  const { t, tx } = useI18n();
  if (!forecast || (!forecast.policies.length && !forecast.storage.length)) return null;
  const policyStatus: Record<string, string> = { ok: tx("正常", "On schedule"), missed: tx("错过计划", "Missed"), failing: tx("连续失败", "Failing"), never: tx("尚未运行", "Not run yet"), manual: tx("手动", "Manual"), disabled: tx("已停用", "Disabled") };
  // Nothing has run yet: "next round about 0 B" would read as a real estimate.
  const noData = (item: StorageForecast) => !forecast.policies.some((policy) => policy.storageId === item.storageId && policy.lastSuccessAt) && !item.nextRunBytes && !item.neededBytes;
  const runway = (item: StorageForecast) => !forecast.policies.some((policy) => policy.storageId === item.storageId) ? t("backupPolish.forecastNoPolicy")
    : item.status === "unknown" ? tx("可用空间未知", "Free space unknown")
    : item.status === "full" ? tx("空间不足：下次备份或保留份数放不下", "Not enough space for the next runs or the retained copies")
    : item.runwayDays < 0 ? tx("保留策略内空间充足", "Enough space within retention")
    : tx("约 {n} 天后写满", "Full in about {n} days", { n: Math.max(0, Math.floor(item.runwayDays)) });
  const upcoming = forecast.policies.filter((item) => item.nextRunAt).sort((a, b) => String(a.nextRunAt).localeCompare(String(b.nextRunAt)));
  const problems = forecast.policies.filter((item) => item.status === "missed" || item.status === "failing");
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><CalendarClock className="h-4 w-4 text-primary" />{tx("备份预测", "Backup forecast")}</CardTitle>
        <CardDescription>{tx("按最近成功归档的大小和增长估算下次备份、保留上限下的占用和存储可用天数。", "Estimated from recent successful archives: next runs, footprint under retention and storage runway.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {forecast.storage.map((item) => (
          <div key={item.storageId} className="rounded-lg border p-3">
            <div className="flex flex-wrap items-baseline justify-between gap-2"><p className="text-sm font-medium">{item.name}</p><p className={`text-sm font-medium ${tone[item.status] || ""}`}>{runway(item)}</p></div>
            <p className="mt-1 text-xs text-muted-foreground">
              {noData(item) ? t("backupPolish.forecastNoData", { free: item.freeBytes < 0 ? "—" : formatBytes(item.freeBytes) }) : tx("可用 {free} · 下一轮备份约 {next} · 达到保留上限还需 {need}", "{free} free · next round about {next} · {need} more to reach retention", { free: item.freeBytes < 0 ? "—" : formatBytes(item.freeBytes), next: formatBytes(item.nextRunBytes), need: formatBytes(item.neededBytes) })}
              {item.dailyBytes > 0 ? tx(" · 无上限策略每天新增 {n}", " · unbounded policies add {n}/day", { n: formatBytes(item.dailyBytes) }) : ""}
            </p>
          </div>
        ))}
        {problems.length > 0 && (
          <ul className="space-y-1.5">
            {problems.map((item) => (
              <li key={item.policyId} className="rounded-lg bg-destructive/5 px-3 py-2 text-sm">
                <span className={`font-medium ${tone[item.status]}`}>{policyStatus[item.status]}</span> · {item.name}
                <span className="text-xs text-muted-foreground"> · {item.status === "failing" ? tx("连续失败 {n} 次，最近失败 {t}", "{n} failures in a row, last {t}", { n: item.failedInRow, t: formatTimestamp(item.lastFailureAt) }) : tx("上次成功 {t}", "last success {t}", { t: item.lastSuccessAt ? formatTimestamp(item.lastSuccessAt) : tx("从未", "never") })}</span>
              </li>
            ))}
          </ul>
        )}
        {upcoming.length > 0 && (
          <div className="divide-y rounded-lg border">
            {upcoming.slice(0, 8).map((item) => (
              <div key={item.policyId} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-sm">
                <span className="min-w-0 truncate">{item.name}</span>
                <span className="text-xs text-muted-foreground">
                  {formatTimestamp(item.nextRunAt)} · {item.expectedBytes ? tx("约 {n}", "~{n}", { n: formatBytes(item.expectedBytes) }) : tx("大小待首次运行", "size after first run")}
                  {item.growthPercent >= 5 ? tx("（每次 +{p}%）", " (+{p}%/run)", { p: item.growthPercent.toFixed(0) }) : ""}
                  {item.bounded && item.steadyBytes ? tx(" · 保留上限占用 {n}", " · {n} at retention", { n: formatBytes(item.steadyBytes) }) : !item.bounded ? tx(" · 不限份数", " · unbounded") : ""}
                  {" · "}<span className={tone[item.status]}>{policyStatus[item.status] || item.status}</span>
                </span>
              </div>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
