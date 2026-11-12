// SMART report of each physical disk, from the host's latest monitoring
// sample (internal/agentclient/disk_health.go).
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { DataTable, type DataColumn } from "@/components/data-table";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

export type DiskHealth = {
  device: string;
  model?: string;
  serial?: string;
  protocol?: string;
  passed: boolean;
  temperature?: number;
  powerOnHours?: number;
  reallocated?: number;
  pending?: number;
  uncorrectable?: number;
  mediaErrors?: number;
  criticalWarning?: number;
  percentUsed?: number;
};

/** The same signs the panel alerts on (monitoring.DiskHealth.Problems). */
export function diskProblems(disk: DiskHealth): string[] {
  const problems: string[] = [];
  if (!disk.passed) problems.push("failed");
  if ((disk.reallocated || 0) > 0) problems.push("reallocated");
  if ((disk.pending || 0) > 0) problems.push("pending");
  if ((disk.uncorrectable || 0) > 0) problems.push("uncorrectable");
  if ((disk.mediaErrors || 0) > 0) problems.push("mediaErrors");
  if ((disk.criticalWarning || 0) !== 0) problems.push("criticalWarning");
  if ((disk.percentUsed || 0) >= 100) problems.push("wornOut");
  return problems;
}

/** A column whose cell is just its text. */
function textColumn(key: string, header: string, value: (row: DiskHealth) => string): DataColumn<DiskHealth> {
  return { key, header, value, cell: (row) => value(row) };
}

export function DiskHealthCard({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const query = useV8Query(
    `storage-smart:${hostId}`,
    (signal) => v8Api.getMonitoringCurrent({ query: { hostId }, signal }).then((response) => {
      const sample = (response as { sample?: { diskHealth?: DiskHealth[] } }).sample;
      return sample?.diskHealth || [];
    }),
    [hostId],
    { enabled: Boolean(hostId), passSignal: true },
  );
  const columns: DataColumn<DiskHealth>[] = [
    { key: "device", header: t("storage.health.device"), required: true, value: (row) => row.device, cell: (row) => <span className="font-mono text-xs">{row.device}</span> },
    textColumn("model", t("storage.health.model"), (row) => [row.model, row.protocol].filter(Boolean).join(" · ")),
    {
      key: "status", header: t("storage.health.status"), value: (row) => diskProblems(row).length ? "problem" : "ok",
      cell: (row) => {
        const problems = diskProblems(row);
        if (!problems.length) return <Badge variant="success">{t("storage.health.ok")}</Badge>;
        return (
          <span className="flex flex-wrap gap-1">
            {problems.map((problem) => <Badge key={problem} variant="danger">{t(`storage.health.problems.${problem}`)}</Badge>)}
          </span>
        );
      },
    },
    textColumn("temperature", t("storage.health.temperature"), (row) => row.temperature ? `${row.temperature} °C` : "—"),
    textColumn("hours", t("storage.health.powerOn"), (row) => row.powerOnHours ? t("storage.health.hours", { days: Math.round(row.powerOnHours / 24) }) : "—"),
    textColumn("counters", t("storage.health.counters"), (row) => row.protocol === "NVMe"
      ? t("storage.health.nvmeCounters", { media: row.mediaErrors || 0, used: row.percentUsed || 0 })
      : t("storage.health.ataCounters", { reallocated: row.reallocated || 0, pending: row.pending || 0, uncorrectable: row.uncorrectable || 0 })),
  ];
  return (
    <Card>
      <CardHeader><CardTitle>{t("storage.health.title")}</CardTitle><CardDescription>{t("storage.health.description")}</CardDescription></CardHeader>
      <CardContent>
        <DataTable id="storage-smart" columns={columns} rows={query.data} rowKey={(row) => row.device} loading={query.loading && !query.data} error={query.error} onRetry={query.reload} emptyTitle={t("storage.health.empty")} emptyHint={t("storage.health.emptyHint")} paged={false} />
      </CardContent>
    </Card>
  );
}
