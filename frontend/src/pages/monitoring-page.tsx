// Monitoring: one host's live view and board, or every host at once.
import { ErrorNotice } from "@/components/error-notice";
import { ModuleTabs } from "@/components/ui/module-tabs";
import { hostDisplayName } from "@/lib/host-name";
import { DataTable } from "@/components/data-table";
import { Suspense, lazy, useState } from "react";
import { RefreshCw } from "lucide-react";

const FleetCapacityCard = lazy(() => import("@/components/fleet-capacity-card").then((m) => ({ default: m.FleetCapacityCard })));
const BlackboxCard = lazy(() => import("@/pages/monitoring/blackbox-card").then((m) => ({ default: m.BlackboxCard })));
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { LiveMonitor } from "@/pages/monitoring-live";
import { MonitoringBoard } from "@/pages/monitoring-board";
import { ResourceMonitor } from "@/pages/security-resources";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { formatPercent, formatRate, formatTimestamp } from "@/lib/formatters";
import { PageHeader } from "@/components/page-header";
import { arrayValue, HostPicker, type HostReadyProps, type JsonRecord, monitorStateText, record, requireSuccess, stringValue, useV8Hosts } from "@/pages/host-workspace/shared";
import { ReadinessNotice } from "@/pages/host-workspace/adapters";
import { connectionLabel, readinessLabel } from "@/pages/monitoring-status";
import { useFiringAlerts } from "@/components/preference-effects";
import "@/i18n/pages/monitoring-page";

export function MonitoringPage({
  hostId: preferredHostId,
  hostReady: requestedHostReady,
  hostReadyMessage: requestedHostReadyMessage,
  global = false,
  compact = false,
}: HostReadyProps & { global?: boolean; compact?: boolean } = {}) {
  if (global) return <GlobalMonitoringPage />;
  const { t, tx } = useI18n();
  const {
    hosts,
    hostId,
    setSelectedHostId,
    canUseCapability,
    readinessMessage,
    hostAvailabilityState,
  } = useV8Hosts(preferredHostId);
  const hostReady = requestedHostReady ?? canUseCapability("monitoring");
  const hostReadyMessage = requestedHostReadyMessage || readinessMessage("monitoring");
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user.role === "admin";
  const [view, setView] = useState<"board" | "realtime" | "resources">("board");
  const monitoringStatus = useV8Query(
    (signal) => v8Api.getMonitoringStatus({ signal }),
    [],
    { passSignal: true, dedupKey: "monitoring-status", cacheTtlMs: 5000 },
  );
  const prometheus = record(monitoringStatus.data?.prometheus);
  const prometheusState = String(prometheus.state || "NOT_CONFIGURED").toUpperCase();
  const prometheusVariant = prometheusState === "RUNNING" ? "success" : prometheusState === "DEGRADED" || prometheusState === "ERROR" ? "danger" : "warning";
  const hostName = hostId ? hostDisplayName(hostId, hosts.data?.hosts, t) : t("monitoringPage.none");
  const historyBadge = <Badge variant={monitoringStatus.error ? "danger" : prometheusVariant}>{monitoringStatus.loading ? t("monitoringPage.checking") : monitoringStatus.error ? t("monitoringPage.unavailable") : prometheusState === "NOT_CONFIGURED" ? t("monitoringPage.builtIn") : `Prometheus · ${monitorStateText(prometheusState, prometheusState, tx)}`}</Badge>;
  return (
    <div className="space-y-6">
      {!compact ? <PageHeader
        title={t("nav.monitor.label")}
        description={t("nav.monitor.description")}
        actions={
          !preferredHostId ? (
            <HostPicker
              hostId={hostId}
              onChange={setSelectedHostId}
              hosts={hosts.data?.hosts || []}
            />
          ) : undefined
        }
      /> : null}
      {!hostReady && (
        <ReadinessNotice
          state={hostAvailabilityState}
          message={hostReadyMessage || t("core.offlineHint")}
        />
      )}
      <div className="flex flex-wrap items-end gap-2">
        <ModuleTabs className="basis-full sm:basis-auto sm:flex-1" label={t("nav.monitor.label")} value={view} onValueChange={setView} items={[{ value: "board", label: t("monitoringPage.dashboard") }, { value: "realtime", label: t("core.monitoringRealtime") }, ...(isAdmin ? [{ value: "resources" as const, label: t("monitoringPage.resourceMonitor") }] : [])]} />
        <span className="text-xs text-muted-foreground">{t("monitoringPage.target", { name: hostName })}</span>
      </div>
      {view === "resources" ? (
        <ResourceMonitor hostId={hostId || ""} />
      ) : view === "realtime" ? (
        <LiveMonitor hostId={hostId || ""} enabled={Boolean(hostId && hostReady)} />
      ) : (
        <>
          <MonitoringBoard hostId={hostId || ""} status={historyBadge} />
          {hostId && <Suspense fallback={null}><BlackboxCard hostId={hostId} /></Suspense>}
        </>
      )}
    </div>
  );
}

// metricValue is a host's metric percent for sorting; missing values sort first.
function metricValue(host: JsonRecord, key: string) {
  const value = Number(record(record(host.metrics)[key]).value);
  return Number.isFinite(value) ? value : -1;
}

function GlobalMonitoringPage() {
  const { t, tx } = useI18n();
  const overview = useV8Query(
    (signal) => v8Api.getMonitoringOverview({ signal }).then((response) => requireSuccess(response, t("core.operationFailed"))),
    [t],
    { passSignal: true, dedupKey: "monitoring-overview", cacheTtlMs: 5000 },
  );
  useTaskPolling({ enabled: true, intervalMs: 15000, onPoll: overview.reload });
  const body = record(overview.data?.overview);
  const hostState = record(body.hosts);
  const hosts = arrayValue(hostState.items);
  const prometheus = record(body.prometheus);
  const metrics = record(body.metrics);
  const none = t("monitoringPage.nA");
  const monitorFiring = useFiringAlerts();
  const average = (key: string) => {
    const metric = record(metrics[key]);
    return metric.available === false ? none : formatPercent(metric.value, 1);
  };
  const tiles: Array<[string, string]> = [
    [t("monitoringPage.hosts"), stringValue(hostState.total)],
    [t("monitoringPage.online"), stringValue(hostState.online)],
    [t("monitoringPage.offlineDegraded"), stringValue(hostState.offline)],
    // The server's summary leaves its alert counts empty; count the
    // monitoring alerts that are firing, as the host tree does.
    [t("monitoringStatus.firingTile"), stringValue(monitorFiring?.length ?? 0)],
    [t("monitoringPage.avgCpu"), average("cpu")],
    [t("monitoringPage.avgMemory"), average("memory")],
    [t("monitoringPage.avgDisk"), average("disk")],
    [t("monitoringPage.networkIn"), formatRate(record(metrics.networkReceive).value)],
    [t("monitoringPage.networkOut"), formatRate(record(metrics.networkTransmit).value)],
  ];
  const [chosen, setChosen] = useState("");
  const firstReady = hosts.find((host) => String(host.readiness || "").toUpperCase() === "READY") || hosts[0];
  const selected = hosts.some((host) => String(host.hostId) === chosen) ? chosen : String(firstReady?.hostId || "");
  const meter = (value: unknown) => {
    const percent = Number(value);
    // No reading keeps the same columns as a reading, so the dash lines up
    // with the numbers above and below it.
    if (value === null || value === undefined || !Number.isFinite(percent)) return <div className="flex items-center gap-2 text-muted-foreground"><span className="w-12 text-right">—</span><span className="hidden h-1.5 w-16 rounded-full bg-muted/50 sm:block" aria-hidden="true" /></div>;
    return <div className="flex items-center gap-2"><span className="w-12 text-right tabular-nums">{formatPercent(percent, 1)}</span><span className="hidden h-1.5 w-16 overflow-hidden rounded-full bg-muted sm:block" aria-hidden="true"><span className={`block h-full rounded-full ${percent >= 90 ? "bg-destructive" : percent >= 75 ? "bg-warning" : "bg-primary"}`} style={{ width: `${Math.min(100, percent)}%` }} /></span></div>;
  };
  return <div className="space-y-6">
    <PageHeader title={t("monitoringPage.fleetMonitoring")} description={t("monitoringPage.theStateOfEvery")} actions={<Button variant="outline" onClick={overview.reload} loading={overview.refreshing}><RefreshCw className="h-4 w-4" />{t("core.refreshData")}</Button>} />
    {overview.error ? <ErrorNotice error={overview.error} onRetry={overview.reload} /> : null}
    <div className="grid gap-3" style={{ gridTemplateColumns: "repeat(auto-fit, minmax(min(130px, 100%), 1fr))" }}>
      {tiles.map(([label, value]) => <div key={label} className="min-w-0 rounded-lg border bg-card px-3 py-2.5 shadow-elev1"><p className="truncate text-xs text-muted-foreground" title={label}>{label}</p><p className="mt-0.5 truncate text-lg font-semibold tabular-nums" title={value}>{value}</p></div>)}
    </div>
    <Suspense fallback={null}><FleetCapacityCard /></Suspense>
    <Card><CardContent className="pt-4"><DataTable
      id="fleet-monitoring"
      columns={[
        { key: "name", header: t("monitoringPage.host"), required: true, value: (host: JsonRecord) => stringValue(host.name || host.hostId), cell: (host: JsonRecord) => <span className="block max-w-[220px] truncate font-medium">{stringValue(host.name || host.hostId)}</span> },
        { key: "status", header: t("monitoringPage.connection"), width: 110, value: (host: JsonRecord) => stringValue(host.status), cell: (host: JsonRecord) => { const status = stringValue(host.status); return <span title={status.toLowerCase() === "stale" ? t("monitoringStatus.staleHint") : undefined}>{connectionLabel(status, t)}</span>; } },
        { key: "readiness", header: t("monitoringPage.monitoring"), width: 120, value: (host: JsonRecord) => String(host.readiness || ""), cell: (host: JsonRecord) => { const readiness = String(host.readiness || ""); return <Badge variant={readiness.toUpperCase() === "READY" ? "success" : readiness.toUpperCase() === "DEGRADED" ? "danger" : "warning"}>{readinessLabel(readiness, t)}</Badge>; } },
        { key: "cpu", header: "CPU", width: 140, value: (host: JsonRecord) => metricValue(host, "cpu"), cell: (host: JsonRecord) => meter(record(record(host.metrics).cpu).value) },
        { key: "memory", header: t("monitoringPage.memory"), width: 140, value: (host: JsonRecord) => metricValue(host, "memory"), cell: (host: JsonRecord) => meter(record(record(host.metrics).memory).value) },
        { key: "disk", header: t("monitoringPage.disk"), width: 140, value: (host: JsonRecord) => metricValue(host, "disk"), cell: (host: JsonRecord) => meter(record(record(host.metrics).disk).value) },
        { key: "lastSampleAt", header: t("monitoringPage.lastSample"), width: 230, value: (host: JsonRecord) => String(host.lastSampleAt || ""), cell: (host: JsonRecord) => formatTimestamp(host.lastSampleAt) },
      ]}
      rows={hosts}
      rowKey={(host) => String(host.hostId || host.name)}
      loading={overview.loading}
      onRowClick={(host) => setChosen(String(host.hostId || ""))}
      activeKey={selected}
      searchable
      exportName="fleet-monitoring"
      emptyTitle={t("monitoringPage.noAccessibleHosts")}
    /></CardContent></Card>
    <MonitoringBoard hostId={selected} status={<Badge variant={String(prometheus.state).toLowerCase() === "available" || String(prometheus.state).toUpperCase() === "RUNNING" ? "success" : "warning"}>{t("monitoringPage.historyStore", { state: monitorStateText(prometheus.state, t("monitoringPage.notConfigured"), tx) })}</Badge>} />
    {selected && <Suspense fallback={null}><BlackboxCard hostId={selected} /></Suspense>}
  </div>;
}
