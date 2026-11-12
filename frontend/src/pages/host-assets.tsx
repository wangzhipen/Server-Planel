import { useMemo, useState } from "react";
import { v8Api } from "@/api/v8";
import { DataTable, type DataColumn } from "@/components/data-table";
import { Badge } from "@/components/ui/badge";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { Select } from "@/components/ui/select";

export type AssetChange = {
  id: string;
  category: string;
  key: string;
  kind: "added" | "removed" | "changed";
  before?: string;
  after?: string;
  changedAt: string;
};

const CATEGORIES = ["system", "cpu", "memory", "disk", "network", "software", "package", "docker"] as const;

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
 * What changed on a host's system, hardware, disks, network configuration
 * and installed software, as the Agent saw it. Changes that come and go all
 * day (load, free space, container interfaces) are not recorded.
 */
export function HostAssetChanges({ hostId }: { hostId: string }) {
  const { tx } = useI18n();
  const [category, setCategory] = useState("");
  const result = useV8Query<{ changes?: AssetChange[] }>(
    (signal) => v8Api.call("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/asset-changes?limit=1000`, undefined, { signal }),
    [hostId],
    { passSignal: true, staleWhileRevalidate: true, dedupKey: `asset-changes:${hostId}` },
  );
  const all = useMemo(() => result.data?.changes || [], [result.data]);
  const rows = useMemo(() => (category ? all.filter((change) => change.category === category) : all), [all, category]);
  const present = useMemo(() => new Set(all.map((change) => change.category)), [all]);
  const kindLabel = (kind: string) => (kind === "added" ? tx("新增", "Added") : kind === "removed" ? tx("移除", "Removed") : tx("变更", "Changed"));
  const columns = useMemo<DataColumn<AssetChange>[]>(() => [
    { key: "changedAt", header: tx("时间", "When"), width: 170, value: (row) => row.changedAt, csv: (row) => row.changedAt, cell: (row) => <span className="num whitespace-nowrap text-muted-foreground">{formatTimestamp(row.changedAt)}</span> },
    { key: "kind", header: tx("类型", "Kind"), width: 90, value: (row) => row.kind, csv: (row) => kindLabel(row.kind), cell: (row) => <Badge variant={row.kind === "removed" ? "danger" : row.kind === "added" ? "success" : "warning"}>{kindLabel(row.kind)}</Badge> },
    { key: "category", header: tx("分类", "Category"), width: 90, value: (row) => categoryLabel(row.category, tx), cell: (row) => categoryLabel(row.category, tx) },
    { key: "subject", header: tx("项目", "Item"), required: true, value: (row) => assetSubject(row, tx), cell: (row) => <span className="font-medium">{assetSubject(row, tx)}</span> },
    { key: "before", header: tx("变更前", "Before"), value: (row) => row.before, cell: (row) => <span className={cn("break-all text-muted-foreground", row.kind === "changed" && "line-through decoration-muted-foreground/40")}>{row.before || "—"}</span> },
    { key: "after", header: tx("变更后", "After"), value: (row) => row.after, cell: (row) => <span className="break-all">{row.after || "—"}</span> },
  ], [tx]);
  return (
    <div className="space-y-2">
      <p className="text-xs text-muted-foreground">{tx("由 Agent 定时上报比对：系统版本、内核、CPU、内存容量、磁盘、网卡与路由、DNS、软件版本的变化。负载、剩余空间、容器临时网卡等不记录。", "Compared on each Agent report: OS version, kernel, CPU, memory size, disks, interfaces and routes, DNS and software versions. Load, free space and container interfaces are not recorded.")}</p>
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
        emptyTitle={tx("还没有检测到变更", "No changes detected yet")}
        emptyHint={tx("Agent 首次上报作为基线；之后系统、硬件、网络或软件有变化会出现在这里。", "The Agent's first report is the baseline; later changes to the system, hardware, network or software appear here.")}
        toolbar={
          <Select aria-label={tx("分类", "Category")} value={category} onChange={(event) => setCategory(event.target.value)} className="w-auto h-9 rounded-md border border-input bg-card px-2 text-sm">
            <option value="">{tx("全部分类", "All categories")}</option>
            {CATEGORIES.filter((item) => present.has(item)).map((item) => <option key={item} value={item}>{categoryLabel(item, tx)}</option>)}
          </Select>
        }
      />
    </div>
  );
}
