import { Database, RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { ErrorNotice } from "@/components/error-notice";
import { LoadingState } from "@/components/ui/states";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatBytes, formatNumber } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import "@/i18n/pages/data-usage";

export type DataUsage = {
  databaseBytes: number;
  tables: { name: string; bytes: number; rows: number }[];
  archiveBytes: number;
  archiveFiles: number;
  diskFree: number;
  diskTotal: number;
  growthPerDay: number;
  sampleDays: number;
  daysLeft: number;
};

/** How soon the data disk fills: the words and how worrying it is. */
export function runway(usage: Pick<DataUsage, "growthPerDay" | "sampleDays" | "daysLeft">): { key: string; n?: number; tone: "ok" | "warn" | "bad" | "muted" } {
  if (usage.sampleDays < 1) return { key: "dataUsage.growthUnknown", tone: "muted" };
  if (usage.growthPerDay <= 0 || usage.daysLeft < 0) return { key: "dataUsage.growthNone", tone: "ok" };
  if (usage.daysLeft > 365) return { key: "dataUsage.daysLeftLong", tone: "ok" };
  return { key: "dataUsage.daysLeft", n: usage.daysLeft, tone: usage.daysLeft < 30 ? "bad" : usage.daysLeft < 90 ? "warn" : "ok" };
}

export function DataUsageCard() {
  const { t } = useI18n();
  const query = useV8Query("panel-data-usage", () => v8Api.call<{ usage: DataUsage }>("GET", "/api/v8/settings/panel-data-usage").then((response) => response.usage), [], { retry: 0 });
  const data = query.data;
  const left = data ? runway(data) : null;
  const largest = data?.tables[0]?.bytes || 1;
  return (
    <Card data-testid="data-usage">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Database className="h-4 w-4" />{t("dataUsage.title")}</CardTitle>
        <CardDescription>{t("dataUsage.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4 text-sm">
        <div>
          <Button size="sm" variant="outline" onClick={() => query.reload()} disabled={query.loading}><RefreshCw className="h-3.5 w-3.5" />{t("dataUsage.refresh")}</Button>
        </div>
        {query.error ? <ErrorNotice error={query.error} onRetry={() => query.reload()} compact /> : null}
        {query.loading && !data ? <LoadingState /> : null}
        {data && left ? (
          <>
            <dl className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              <div className="rounded-md border px-3 py-2">
                <dt className="text-xs text-muted-foreground">{t("dataUsage.database")}</dt>
                <dd className="text-base font-semibold tabular-nums">{data.databaseBytes > 0 ? formatBytes(data.databaseBytes) : t("dataUsage.unknown")}</dd>
              </div>
              <div className="rounded-md border px-3 py-2">
                <dt className="text-xs text-muted-foreground">{t("dataUsage.archive")}</dt>
                <dd className="text-base font-semibold tabular-nums">{formatBytes(data.archiveBytes)}</dd>
                <dd className="text-xs text-muted-foreground">{t("dataUsage.archiveFiles", { n: data.archiveFiles })}</dd>
              </div>
              <div className="rounded-md border px-3 py-2">
                <dt className="text-xs text-muted-foreground">{t("dataUsage.disk")}</dt>
                <dd className="text-base font-semibold tabular-nums">{data.diskTotal > 0 ? formatBytes(data.diskFree) : t("dataUsage.unknown")}</dd>
                {data.diskTotal > 0 ? <dd className="text-xs text-muted-foreground">{t("dataUsage.diskOf", { total: formatBytes(data.diskTotal) })}</dd> : null}
              </div>
              <div className="rounded-md border px-3 py-2">
                <dt className="text-xs text-muted-foreground">{t("dataUsage.growth")}</dt>
                <dd className="text-base font-semibold tabular-nums">{data.sampleDays > 0 ? formatBytes(Math.max(data.growthPerDay, 0)) : "—"}</dd>
                <dd className={cn("text-xs", left.tone === "bad" ? "text-destructive" : left.tone === "warn" ? "text-warning" : "text-muted-foreground")}>{t(left.key, { n: left.n ?? 0 })}</dd>
                {data.sampleDays > 0 ? <dd className="text-xs text-muted-foreground">{t("dataUsage.sampleDays", { n: data.sampleDays })}</dd> : null}
              </div>
            </dl>
            {data.tables.length > 0 ? (
              <div className="space-y-1.5">
                <p className="text-xs font-medium text-muted-foreground">{t("dataUsage.tables")}</p>
                <ul className="space-y-1" data-testid="data-usage-tables">
                  {data.tables.map((table) => (
                    <li key={table.name} className="grid grid-cols-[minmax(0,12rem)_1fr_auto] items-center gap-3">
                      <span className="truncate font-mono text-xs" title={table.name}>{table.name}</span>
                      <span className="h-1.5 rounded-full bg-muted"><span className="block h-1.5 rounded-full bg-primary/70" style={{ width: `${Math.max(2, (table.bytes / largest) * 100)}%` }} /></span>
                      <span className="text-right text-xs tabular-nums text-muted-foreground">{formatBytes(table.bytes)} · {t("dataUsage.rows", { n: formatNumber(table.rows) })}</span>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}
          </>
        ) : null}
      </CardContent>
    </Card>
  );
}
