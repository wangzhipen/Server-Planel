// The host list: sorted, searched and filtered by group, tag and management
// state like every list; a row opens the host's details in a drawer. Rows can
// still be dragged onto the drop bar and right-clicked for the host menu.
import { useMemo, useState } from "react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { formatAgo, formatTimestamp } from "@/lib/formatters";
import { connectionLabel } from "@/pages/monitoring-status";
import "@/i18n/pages/usability-fixes";
import { FolderTree, KeyRound, Pencil, PlugZap, Server } from "lucide-react";
import { DataTable, type DataColumn, type DataFilter } from "@/components/data-table";
import { DetailDrawer } from "@/components/detail-drawer";
import { HostMetaChips } from "@/components/host-groups";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { openContextMenu } from "@/lib/context-menu";
import { hostMenuItems, startHostDrag } from "@/lib/entity-menus";
import { HostMaintenance } from "@/pages/alert-remedy";
import { ExpiryChip } from "@/pages/host-profile";
import { HostDetail } from "@/pages/hosts/host-detail";
import { SSHToAgentButton } from "@/pages/hosts/ssh-to-agent";
import { SSHHostKeyButton } from "@/pages/hosts/ssh-host-key";
import { statusVariant } from "@/pages/hosts/shared";
import type { HostsController } from "@/pages/hosts-page";

type HostRow = NonNullable<HostsController["hosts"]["data"]>["hosts"][number];

const hostName = (host: HostRow) => host.name || host.address;

export function HostList({ fm }: { fm: HostsController }) {
  const { t, hosts, hostMeta, hostProfiles, isAdmin, selectedHost, selectedHostId, setSelectedHostId, capabilities, onNavigate, testing, testHost, hostActionBusy, beginEdit, setMetaHost, setPendingState, setStateError, setAgentEnrollment, setAgentEnrollmentError, setPendingAgentEnrollmentHostId, setPendingDelete, refreshHosts } = fm;
  // /hosts?hostId=…&detail=assets (the duty card) opens the drawer on its assets.
  const [open, setOpen] = useState(() => typeof window !== "undefined" && new URLSearchParams(window.location.search).get("detail") === "assets");
  const show = (host: HostRow) => { setSelectedHostId(host.id, { syncUrl: false }); setOpen(true); };
  // What opens a dialog leaves the drawer first, so only one layer is open.
  const leave = (run: () => void) => () => { setOpen(false); run(); };
  const workspace = (host: HostRow) => onNavigate(`/hosts/${encodeURIComponent(host.id)}/overview`);
  // Whether each host is up and how loaded it is, from the same overview the
  // monitoring page reads: the list alone showed only static facts.
  const { t: tr } = useI18n();
  const overview = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, dedupKey: "monitoring-overview", cacheTtlMs: 5000 });
  useTaskPolling({ enabled: true, intervalMs: 30000, onPoll: overview.reload });
  const live = useMemo(() => {
    const out = new Map<string, { status: string; cpu?: number; memory?: number; disk?: number; lastSampleAt?: string; reason?: string }>();
    const items = (overview.data as { overview?: { hosts?: { items?: Array<Record<string, unknown>> } } } | undefined)?.overview?.hosts?.items || [];
    const metric = (item: Record<string, unknown>, key: string) => {
      const value = ((item.metrics as Record<string, { value?: unknown }> | undefined)?.[key])?.value;
      return typeof value === "number" && Number.isFinite(value) ? value : undefined;
    };
    for (const item of items) out.set(String(item.hostId || ""), { status: String(item.status || ""), cpu: metric(item, "cpu"), memory: metric(item, "memory"), disk: metric(item, "disk"), lastSampleAt: typeof item.lastSampleAt === "string" ? item.lastSampleAt : undefined, reason: typeof item.reason === "string" ? item.reason : undefined });
    return out;
  }, [overview.data]);
  const percent = (value?: number) => (value === undefined ? "—" : `${Math.round(value)}%`);
  const disabledReason = localize("主机已停用，请在主机管理重新启用", "Host is disabled; re-enable it in Hosts");
  const columns: DataColumn<HostRow>[] = [
    {
      key: "name", header: t("core.host"), required: true, value: hostName, cell: (host) => (
        <span className="flex min-w-0 items-center gap-3">
          <span className="grid h-9 w-9 shrink-0 place-items-center rounded-lg bg-muted"><Server className="h-4 w-4" /></span>
          <span className="min-w-0">
            <span className="block truncate font-medium">{hostName(host)}</span>
            <HostMetaChips meta={hostMeta.byHost.get(host.id)} />
            <ExpiryChip profile={hostProfiles.byHost.get(host.id)} />
          </span>
        </span>
      ),
    },
    {
      key: "online", header: tr("usabilityFixes.online"), value: (host) => live.get(host.id)?.status || "", cell: (host) => {
        const row = live.get(host.id);
        const status = row?.status || "";
        const offline = status.toLowerCase() === "offline";
        const tone = status.toLowerCase() === "online" ? "bg-emerald-500" : offline ? "bg-destructive" : "bg-muted-foreground/50";
        // An offline host says since when, so a host that went away hours
        // ago does not look like one that blinked a minute ago.
        const since = offline && row?.lastSampleAt ? formatAgo(row.lastSampleAt) : "";
        const title = offline ? [row?.lastSampleAt ? tr("usabilityFixes.offlineLastData", { time: formatTimestamp(row.lastSampleAt) }) : tr("usabilityFixes.offlineNoData"), row?.reason].filter(Boolean).join(" · ") : undefined;
        return <span className="flex items-center gap-1.5 text-xs" title={title}><span className={cn("h-2 w-2 rounded-full", tone)} />{status ? connectionLabel(status, tr) : "—"}{since && since !== "—" ? <span className="text-muted-foreground">· {since}</span> : null}</span>;
      },
    },
    {
      key: "load", header: tr("usabilityFixes.load"), value: (host) => live.get(host.id)?.cpu ?? -1, csv: (host) => { const row = live.get(host.id); return row ? `CPU ${percent(row.cpu)} / ${percent(row.memory)} / ${percent(row.disk)}` : ""; }, cell: (host) => {
        const row = live.get(host.id);
        if (!row) return <span className="text-muted-foreground">—</span>;
        const tone = (value?: number) => (value !== undefined && value >= 85 ? "text-amber-600 dark:text-amber-400" : "");
        return <span className="font-mono text-xs tabular-nums" title={tr("usabilityFixes.loadHint")}><span className={tone(row.cpu)}>{percent(row.cpu)}</span> · <span className={tone(row.memory)}>{percent(row.memory)}</span> · <span className={tone(row.disk)}>{percent(row.disk)}</span></span>;
      },
    },
    { key: "address", header: t("core.address"), value: (host) => host.address, cell: (host) => <span className="font-mono text-xs text-muted-foreground">{host.address}</span> },
    { key: "os", header: localize("系统", "System"), value: (host) => (host.os && host.os.toLowerCase() !== "unknown" ? host.os : ""), cell: (host) => <span className="text-muted-foreground">{host.os && host.os.toLowerCase() !== "unknown" ? host.os : t("hosts.systemUnknown")}</span> },
    { key: "mode", header: localize("连接方式", "Connection"), value: (host) => String(host.connectionMode || ""), cell: (host) => (host.connectionMode === "direct" ? t("hosts.directMode") : t("hosts.agentMode")) },
    { key: "state", header: localize("管理状态", "Management state"), value: (host) => (host.enabled ? 1 : 0), csv: (host) => (host.enabled ? t("hosts.enabled") : t("hosts.disabled")), cell: (host) => <Badge variant="secondary" title={localize("管理启用状态，不代表在线或会话就绪", "Management state; not an online or session-ready indicator")}>{host.enabled ? t("hosts.enabled") : t("hosts.disabled")}</Badge> },
    {
      key: "actions", header: t("common.operation"), align: "right", required: true, cell: (host) => (
        <span className="flex justify-end gap-1">
          <Button size="sm" variant="ghost" disabled={testing !== null || !host.enabled} disabledReason={!host.enabled ? localize("主机已停用，请先重新启用后测试连接", "Host is disabled; re-enable it before testing the connection") : undefined} onClick={() => void testHost(host.id)}><PlugZap className="h-4 w-4" />{testing === host.id ? t("core.loading") : t("hosts.test")}</Button>
          <Button size="sm" variant="outline" disabled={!host.enabled} disabledReason={disabledReason} onClick={() => workspace(host)}>{t("core.workspace")}</Button>
        </span>
      ),
    },
  ];
  const groupOptions = [
    { value: "none", label: localize("未分组", "Ungrouped") },
    ...hostMeta.groups.map((group) => ({ value: `g:${group.id}`, label: group.name })),
    ...hostMeta.tags.map((tag) => ({ value: `t:${tag.id}`, label: `#${tag.name}` })),
  ];
  const filters: DataFilter<HostRow>[] = [
    { key: "state", label: localize("管理状态", "Management state"), options: [{ value: "enabled", label: t("hosts.enabled") }, { value: "disabled", label: t("hosts.disabled") }], value: (host) => (host.enabled ? "enabled" : "disabled") },
    ...(hostMeta.groups.length || hostMeta.tags.length ? [{
      key: "group", label: localize("分组/标签", "Group / tag"), options: groupOptions, value: (host: HostRow) => {
        const meta = hostMeta.byHost.get(host.id);
        return [meta?.group ? `g:${meta.group.id}` : "none", ...(meta?.tags || []).map((tag) => `t:${tag.id}`)];
      },
    }] : []),
  ];
  const host = open ? selectedHost : undefined;
  return (
    <>
      <DataTable
        id="hosts"
        aiBatch
        columns={columns}
        rows={hosts.data?.hosts}
        rowKey={(row) => row.id}
        loading={hosts.loading}
        error={hosts.error}
        onRetry={hosts.reload}
        emptyTitle={localize("还没有主机", "No hosts yet")}
        searchable
        searchPlaceholder={localize("搜索名称、地址或系统", "Search names, addresses or systems")}
        searchText={(row) => [row.name, row.address, row.os, ...(hostMeta.byHost.get(row.id)?.tags || []).map((tag) => tag.name), hostMeta.byHost.get(row.id)?.group?.name].filter(Boolean).join(" ")}
        filters={filters}
        exportName="hosts"
        onRowClick={show}
        onRowContextMenu={(event, row) => openContextMenu(event, hostMenuItems(row.id, row.name, row.address), hostName(row))}
        rowProps={(row) => ({ draggable: true, onDragStart: (event) => startHostDrag(event, row.id, hostName(row)), "data-host-record": row.id })}
        activeKey={open ? selectedHostId || undefined : undefined}
      />
      {host && (
        <DetailDrawer
          open
          size="xl"
          onClose={() => setOpen(false)}
          title={hostName(host)}
          context={{ type: "host", id: host.id, name: hostName(host) }}
          subtitle={`${host.address} · ${host.os || t("hosts.systemUnknown")}`}
          status={
            <>
              <Badge variant="secondary">{host.enabled ? t("hosts.enabled") : t("hosts.disabled")}</Badge>
              {capabilities.data && <Badge variant={statusVariant(capabilities.data.agent.status)}>{statusLabel(capabilities.data.agent.status, t)}</Badge>}
            </>
          }
          actions={
            <>
              <Button size="sm" disabled={!host.enabled} disabledReason={disabledReason} onClick={() => workspace(host)}>{t("core.workspace")}</Button>
              <Button size="sm" variant="outline" disabled={testing !== null || !host.enabled} onClick={() => void testHost(host.id)}><PlugZap className="h-4 w-4" />{testing === host.id ? t("core.loading") : t("hosts.test")}</Button>
              <Button size="sm" variant="outline" disabled={!isAdmin || hostActionBusy !== null} disabledReason={!isAdmin ? localize("仅管理员可以修改主机配置", "Only admins can change host settings") : undefined} onClick={leave(() => beginEdit(host))}><Pencil className="h-4 w-4" />{t("core.edit")}</Button>
              {isAdmin && <Button size="sm" variant="outline" onClick={leave(() => setMetaHost({ id: host.id, name: hostName(host) }))}><FolderTree className="h-4 w-4" />{localize("分组", "Group")}</Button>}
              {isAdmin && host.connectionMode === "agent" && <Button size="sm" variant="outline" disabled={hostActionBusy !== null || !host.enabled} onClick={leave(() => { setAgentEnrollment(null); setAgentEnrollmentError(null); setPendingAgentEnrollmentHostId(host.id); })}><KeyRound className="h-4 w-4" />{t("hosts.reenrollAgent")}</Button>}
              {isAdmin && host.connectionMode === "direct" && <SSHHostKeyButton hostId={host.id} isAdmin={isAdmin} disabled={hostActionBusy !== null} onTrusted={(id) => void testHost(id)} />}
              {isAdmin && host.connectionMode === "direct" && !/windows/i.test(host.os || "") && <SSHToAgentButton hostId={host.id} disabled={hostActionBusy !== null || !host.enabled} onDone={refreshHosts} />}
              {host.enabled !== false && <HostMaintenance hostId={host.id} />}
              <span className="mx-1 h-5 w-px bg-border" aria-hidden />
              {isAdmin && <Button size="sm" variant="outline" disabled={hostActionBusy !== null} onClick={leave(() => { setPendingState({ id: host.id, enabled: !host.enabled }); setStateError(null); })}>{host.enabled ? localize("停用", "Disable") : localize("重新启用", "Re-enable")}</Button>}
              <Button size="sm" variant="destructive" disabled={!isAdmin || hostActionBusy !== null} disabledReason={!isAdmin ? localize("仅管理员可以删除主机", "Only admins can delete hosts") : undefined} onClick={leave(() => setPendingDelete(host.id))}>{t("core.delete")}</Button>
            </>
          }
        >
          <div className="px-6 py-4">
            <HostDetail fm={fm} />
          </div>
        </DetailDrawer>
      )}
    </>
  );
}
