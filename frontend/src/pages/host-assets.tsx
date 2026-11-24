import { useMemo, useState } from "react";
import { GitCompare } from "lucide-react";
import { v8Api } from "@/api/v8";
import { DataTable, type DataColumn } from "@/components/data-table";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import "@/i18n/pages/changes";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { Select } from "@/components/ui/select";
import { ChangeAnswer } from "@/pages/host-change-answer";
import { ChangeIgnoreRules, STATE_CATEGORIES, StateCompareDialog, stateSubject, stateValue } from "@/pages/host-state-compare";

export type AssetChange = {
  id: string;
  category: string;
  key: string;
  kind: "added" | "removed" | "changed";
  before?: string;
  after?: string;
  changedAt: string;
  source?: "panel" | "system" | "outside" | "";
  actorKind?: string;
  auditId?: string;
  sensitive?: boolean;
  ackState?: "" | "mine" | "not_mine" | "ignored";
  ackNote?: string;
  hint?: string;
};

const CATEGORIES = ["system", "cpu", "memory", "disk", "network", "software", "package", "docker", ...STATE_CATEGORIES] as const;
const SOURCES = ["outside", "panel", "system"] as const;
const SOURCE_TONE: Record<string, "danger" | "warning" | "secondary" | "success"> = { outside: "warning", panel: "success", system: "secondary" };

/** The item an asset change is about, in the reader's language. */
export function assetSubject(change: Pick<AssetChange, "category" | "key">, tx: (zh: string, en: string) => string) {
  const { category, key } = change;
  const system: Record<string, [string, string]> = {
    hostname: ["主机名", "Hostname"],
    os: ["操作系统", "Operating system"],
    distribution: ["发行版", "Distribution"],
    distribution_version: ["系统版本", "OS version"],
    kernel: ["内核", "Kernel"],
    arch: ["架构", "Architecture"],
  };
  switch (category) {
    case "system":
      return system[key] ? tx(...system[key]) : key;
    case "cpu":
      return key === "cores" ? tx("CPU 核数", "CPU cores") : tx("CPU 型号", "CPU model");
    case "memory":
      return key === "swap_total_bytes" ? tx("交换分区", "Swap") : tx("内存容量", "Memory");
    case "disk":
      return tx("磁盘 {mount}", "Disk {mount}").replace("{mount}", key);
    case "network":
      if (key.startsWith("interface:")) return tx("网卡 {name}", "Interface {name}").replace("{name}", key.slice(10));
      if (key.startsWith("route:")) return tx("路由 {name}", "Route {name}").replace("{name}", key.slice(6));
      if (key.startsWith("dns:")) return tx("DNS 服务器", "DNS server");
      return key;
    case "package":
      return tx("包管理器", "Package manager");
    case "docker":
      return "Docker";
    default:
      return key;
  }
}

export function categoryLabel(category: string, tx: (zh: string, en: string) => string) {
  const labels: Record<string, [string, string]> = {
    system: ["系统", "System"],
    cpu: ["CPU", "CPU"],
    memory: ["内存", "Memory"],
    disk: ["磁盘", "Disks"],
    network: ["网络", "Network"],
    software: ["软件", "Software"],
    package: ["软件包", "Packages"],
    docker: ["Docker", "Docker"],
  };
  return labels[category] ? tx(...labels[category]) : category;
}

/**
 * What changed on a host, as the Agent saw it: system, hardware, network and
 * software, and with a current Agent its configuration files, ports,
 * services, firewall, containers, accounts and scheduled jobs. Each change
 * says who made it; changes made outside the panel can be owned or reported.
 */
export function HostAssetChanges({ hostId, isAdmin = false }: { hostId: string; isAdmin?: boolean }) {
  const { t, tx } = useI18n();
  const [category, setCategory] = useState("");
  const [source, setSource] = useState("");
  const [compare, setCompare] = useState(false);
  const [version, setVersion] = useState(0);
  const result = useV8Query<{ changes?: AssetChange[]; fingerprint?: boolean }>(
    (signal) => v8Api.call("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/asset-changes?limit=1000`, undefined, { signal }),
    [hostId, version],
    { passSignal: true, staleWhileRevalidate: true, dedupKey: `asset-changes:${hostId}:${version}` },
  );
  const all = useMemo(() => result.data?.changes || [], [result.data]);
  const rows = useMemo(() => all.filter((change) => (!category || change.category === category) && (!source || change.source === source)), [all, category, source]);
  const present = useMemo(() => new Set(all.map((change) => change.category)), [all]);
  const categoryName = (value: string) => ((STATE_CATEGORIES as readonly string[]).includes(value) ? t(`changes.cat_${value}`) : categoryLabel(value, tx));
  const answered = () => setVersion((value) => value + 1);
  const shown = (row: AssetChange, value: string | undefined) => stateValue(row.category, row.kind, value, t);
  const subject = (row: AssetChange) => ((STATE_CATEGORIES as readonly string[]).includes(row.category) ? stateSubject(row.category, row.key, t) : assetSubject(row, tx));
  const columns = useMemo<DataColumn<AssetChange>[]>(() => [
    { key: "changedAt", header: t("changes.when"), width: 170, value: (row) => row.changedAt, csv: (row) => row.changedAt, cell: (row) => <span className="num whitespace-nowrap text-muted-foreground">{formatTimestamp(row.changedAt)}</span> },
    { key: "kind", header: t("changes.kind"), width: 90, value: (row) => row.kind, csv: (row) => t(`changes.kind_${row.kind}`), cell: (row) => <Badge variant={row.kind === "removed" ? "danger" : row.kind === "added" ? "success" : "warning"}>{t(`changes.kind_${row.kind}`)}</Badge> },
    { key: "category", header: t("changes.category"), width: 124, value: (row) => categoryName(row.category), cell: (row) => categoryName(row.category) },
    { key: "subject", header: t("changes.item"), required: true, value: (row) => subject(row), cell: (row) => <span className="block break-all font-medium max-sm:min-w-40">{subject(row)}</span> },
    { key: "before", header: t("changes.before"), value: (row) => row.before, cell: (row) => <span className={cn("block break-all text-muted-foreground max-sm:min-w-28", row.kind === "changed" && "line-through decoration-muted-foreground/40")}>{stateValue(row.category, "before", row.before, t)}</span> },
    { key: "after", header: t("changes.after"), value: (row) => row.after, cell: (row) => <span className="block break-all max-sm:min-w-28">{shown(row, row.after)}</span> },
    {
      key: "source", header: t("changes.source"), width: 220, value: (row) => row.source || "", csv: (row) => t(`changes.source_${row.source || "unknown"}`), cell: (row) => (
        <span className="flex min-w-0 flex-wrap items-center gap-1.5">
          {row.source ? <Badge variant={SOURCE_TONE[row.source] || "secondary"}>{t(`changes.source_${row.source}`)}</Badge> : <span className="text-muted-foreground">—</span>}
          {row.actorKind === "ai" && <span className="text-xs text-muted-foreground">{t("changes.actor_ai")}</span>}
          {row.sensitive && <Badge variant="danger">{t("changes.sensitive")}</Badge>}
          {row.ackState && <span className="text-xs text-muted-foreground" title={row.ackNote || undefined}>{t(`changes.ack_${row.ackState}`)}</span>}
          {row.source === "outside" && !row.ackState && <ChangeAnswer hostId={hostId} changeId={row.id} onDone={answered} />}
          {row.hint && row.source === "outside" && <span className="basis-full text-xs text-muted-foreground">{t("changes.loggedIn", { who: row.hint })}</span>}
        </span>
      ),
    },
  ], [t, tx, hostId]); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <div className="space-y-2">
      <p className="text-xs text-muted-foreground">{t("changes.intro")}</p>
      {result.data && result.data.fingerprint === false && <p role="note" className="rounded-lg bg-warning/10 px-3 py-2 text-xs text-warning">{t("changes.oldAgent")}</p>}
      <ChangeIgnoreRules hostId={hostId} version={version} categoryName={categoryName} />
      <DataTable
        id="host-asset-changes"
        columns={columns}
        rows={rows}
        rowKey={(row) => row.id}
        loading={result.loading}
        error={result.error}
        onRetry={result.reload}
        initialSort={{ key: "changedAt", direction: "desc" }}
        exportName={`asset-changes-${hostId}`}
        emptyTitle={t("changes.empty")}
        emptyHint={t("changes.emptyHint")}
        toolbar={
          <div className="flex flex-wrap items-center gap-2">
            <Select aria-label={t("changes.category")} value={category} onChange={(event) => setCategory(event.target.value)} className="w-auto h-9 rounded-md border border-input bg-card px-2 text-sm">
              <option value="">{t("changes.allCategories")}</option>
              {CATEGORIES.filter((item) => present.has(item)).map((item) => <option key={item} value={item}>{categoryName(item)}</option>)}
            </Select>
            <Select aria-label={t("changes.source")} value={source} onChange={(event) => setSource(event.target.value)} className="w-auto h-9 rounded-md border border-input bg-card px-2 text-sm">
              <option value="">{t("changes.allSources")}</option>
              {SOURCES.map((item) => <option key={item} value={item}>{t(`changes.source_${item}`)}</option>)}
            </Select>
            <Button size="sm" variant="outline" onClick={() => setCompare(true)}><GitCompare className="h-4 w-4" />{t("changes.compare")}</Button>
          </div>
        }
      />
      <StateCompareDialog hostId={hostId} open={compare} onOpenChange={setCompare} categoryName={categoryName} isAdmin={isAdmin} />
    </div>
  );
}
