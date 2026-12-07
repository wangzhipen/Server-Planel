import { CalendarClock } from "lucide-react";
import { useI18n } from "@/i18n";
import "@/i18n/pages/backup-polish";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import "@/i18n/pages/backup-forecast";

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
  const { t } = useI18n();
  if (!forecast || (!forecast.policies.length && !forecast.storage.length)) return null;
  const policyStatus: Record<string, string> = { ok: t("backupForecast.onSchedule"), missed: t("backupForecast.missed"), failing: t("backupForecast.failing"), never: t("backupForecast.notRunYet"), manual: t("backupForecast.manual"), disabled: t("backupForecast.disabled") };
  // Nothing has run yet: "next round about 0 B" would read as a real estimate.
  const noData = (item: StorageForecast) => !forecast.policies.some((policy) => policy.storageId === item.storageId && policy.lastSuccessAt) && !item.nextRunBytes && !item.neededBytes;
  const runway = (item: StorageForecast) => !forecast.policies.some((policy) => policy.storageId === item.storageId) ? t("backupPolish.forecastNoPolicy")
    : item.status === "unknown" ? t("backupForecast.freeSpaceUnknown")
    : item.status === "full" ? t("backupForecast.notEnoughSpaceFor")
    : item.runwayDays < 0 ? t("backupForecast.enoughSpaceWithinRetention")
    : t("backupForecast.fullInAboutDays", { n: Math.max(0, Math.floor(item.runwayDays)) });
  const upcoming = forecast.policies.filter((item) => item.nextRunAt).sort((a, b) => String(a.nextRunAt).localeCompare(String(b.nextRunAt)));
  const problems = forecast.policies.filter((item) => item.status === "missed" || item.status === "failing");
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><CalendarClock className="h-4 w-4 text-primary" />{t("backupForecast.backupForecast")}</CardTitle>
        <CardDescription>{t("backupForecast.estimatedFromRecentSuccessful")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {forecast.storage.map((item) => (
          <div key={item.storageId} className="rounded-lg border p-3">
            <div className="flex flex-wrap items-baseline justify-between gap-2"><p className="text-sm font-medium">{item.name}</p><p className={`text-sm font-medium ${tone[item.status] || ""}`}>{runway(item)}</p></div>
            <p className="mt-1 text-xs text-muted-foreground">
              {noData(item) ? t("backupPolish.forecastNoData", { free: item.freeBytes < 0 ? "—" : formatBytes(item.freeBytes) }) : t("backupForecast.freeNextRoundAbout", { free: item.freeBytes < 0 ? "—" : formatBytes(item.freeBytes), next: formatBytes(item.nextRunBytes), need: formatBytes(item.neededBytes) })}
              {item.dailyBytes > 0 ? t("backupForecast.unboundedPoliciesAddDay", { n: formatBytes(item.dailyBytes) }) : ""}
            </p>
          </div>
        ))}
        {problems.length > 0 && (
          <ul className="space-y-1.5">
            {problems.map((item) => (
              <li key={item.policyId} className="rounded-lg bg-destructive/5 px-3 py-2 text-sm">
                <span className={`font-medium ${tone[item.status]}`}>{policyStatus[item.status]}</span> · {item.name}
                <span className="text-xs text-muted-foreground"> · {item.status === "failing" ? t("backupForecast.failuresInARow", { n: item.failedInRow, t: formatTimestamp(item.lastFailureAt) }) : t("backupForecast.lastSuccess", { t: item.lastSuccessAt ? formatTimestamp(item.lastSuccessAt) : t("backupForecast.never") })}</span>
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
                  {formatTimestamp(item.nextRunAt)} · {item.expectedBytes ? t("backupForecast.text", { n: formatBytes(item.expectedBytes) }) : t("backupForecast.sizeAfterFirstRun")}
                  {item.growthPercent >= 5 ? t("backupForecast.run", { p: item.growthPercent.toFixed(0) }) : ""}
                  {item.bounded && item.steadyBytes ? t("backupForecast.atRetention", { n: formatBytes(item.steadyBytes) }) : !item.bounded ? t("backupForecast.unbounded") : ""}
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
