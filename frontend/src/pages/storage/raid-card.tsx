// Software RAID arrays and ZFS pools from the host's latest sample
// (internal/monitoring/raid.go). Not shown on hosts without any.
import { v8Api } from "@/api/v8";
import { DataTable, type DataColumn } from "@/components/data-table";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import "@/i18n/pages/batch465";

type RAIDArray = { name: string; kind: string; level?: string; state: string; disks?: number; missing?: number; faulty?: string[]; sync?: string; syncPercent?: number };

export function RaidCard({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const query = useV8Query(
    `storage-raid:${hostId}`,
    (signal) => v8Api.getMonitoringCurrent({ query: { hostId }, signal }).then((response) => (response as { sample?: { raids?: RAIDArray[] } }).sample?.raids || []),
    [hostId],
    { enabled: Boolean(hostId), passSignal: true },
  );
  if (!query.data?.length) return null;
  const columns: DataColumn<RAIDArray>[] = [
    { key: "name", header: t("raid.name"), required: true, value: (row) => row.name, cell: (row) => <span className="font-mono text-xs">{row.name}</span> },
    { key: "level", header: t("raid.level"), value: (row) => row.level || row.kind, cell: (row) => (row.level || row.kind).toUpperCase() },
    {
      key: "state", header: t("raid.state"), value: (row) => row.state,
      cell: (row) => {
        const problems = [
          row.kind === "zfs" && row.state !== "ONLINE" ? row.state : "",
          row.kind !== "zfs" && row.state === "broken" ? row.state : "",
          row.missing ? t("raid.degraded", { count: row.missing }) : "",
          row.faulty?.length ? t("raid.faulty", { disks: row.faulty.join(", ") }) : "",
        ].filter(Boolean);
        if (!problems.length) return <Badge variant="success">{t("raid.healthy")}</Badge>;
        return <span className="flex flex-wrap gap-1">{problems.map((problem) => <Badge key={problem} variant="danger">{problem}</Badge>)}</span>;
      },
    },
    { key: "disks", header: t("raid.disks"), value: (row) => row.disks || 0, cell: (row) => row.disks ? t("raid.total", { count: row.disks }) : t("raid.none") },
    { key: "sync", header: t("raid.sync"), value: (row) => row.sync || "", cell: (row) => row.sync ? `${row.sync}${row.syncPercent ? ` ${row.syncPercent.toFixed(1)}%` : ""}` : t("raid.none") },
  ];
  return (
    <Card>
      <CardHeader><CardTitle>{t("raid.title")}</CardTitle><CardDescription>{t("raid.description")}</CardDescription></CardHeader>
      <CardContent><DataTable id="storage-raid" columns={columns} rows={query.data} rowKey={(row) => row.name} paged={false} /></CardContent>
    </Card>
  );
}
