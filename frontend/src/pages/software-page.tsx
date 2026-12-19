import { PageBarActions } from "@/components/page-bar-actions";
import { useEffect } from "react";
import { Box, RefreshCw, Server, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { DataTable } from "@/components/data-table";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { hasCapability } from "@/api/capabilities";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { Select } from "@/components/ui/select";
import { useDefaultHost } from "@/lib/use-default-host";
import "@/i18n/pages/shared-hosts";

export function SoftwarePage({ hostId: preferredHostId, locked = false, hostReady: requestedHostReady, hostReadyMessage: requestedHostReadyMessage }: { hostId?: string; locked?: boolean; hostReady?: boolean; hostReadyMessage?: string } = {}) {
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const activeHostId = preferredHostId || selectedHostId;
  const hosts = useV8Query(v8Api.listHosts, []);
  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  useEffect(() => { if (!preferredHostId && !selectedHostId && fallbackHost) setSelectedHostId(fallbackHost.id, { syncUrl: false }); }, [fallbackHost, hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  const selectedHost = hosts.data?.hosts.find((host) => host.id === activeHostId);
  const capabilities = useV8Query((signal) => activeHostId && selectedHost ? v8Api.getHostCapabilities(activeHostId, { signal }) : Promise.resolve(undefined), [activeHostId, Boolean(selectedHost), t], { enabled: Boolean(activeHostId && hosts.data && selectedHost), passSignal: true, dedupKey: activeHostId ? `host-capabilities:${activeHostId}` : undefined, cacheTtlMs: 5000 });
  const connectionMode = String(selectedHost?.connectionMode || "agent").toLowerCase();
  const agent = capabilities.data?.agent;
  const capabilityReady = Boolean(activeHostId && capabilities.data && !capabilities.error && (connectionMode === "direct" || agent?.status === "online") && (connectionMode === "direct" || hasCapability(agent?.capabilities, "software")));
  const effectiveHostReady = requestedHostReady ?? capabilityReady;
  const availabilityState = resolveHostAvailability({ hostsLoaded: hosts.data !== undefined, hostsCount: hosts.data?.hosts.length ?? 0, selectedHostId: activeHostId, selectedHostExists: activeHostId ? Boolean(selectedHost) : undefined, connectionMode, hostStatus: readHostStatus(selectedHost), agentStatus: agent?.status, capabilityReady: effectiveHostReady, capabilityKnown: Boolean(capabilities.data && !capabilities.error) });
  const effectiveHostReadyMessage = requestedHostReadyMessage || (capabilities.loading ? t("core.loading") : capabilities.error ? errorMessage(capabilities.error, t) : hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "software" }));

  return <div className="space-y-6">
    <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end"><div><p className="text-2xl font-semibold tracking-tight">{t("software.title")}</p><p className="mt-1 text-sm text-muted-foreground">{t("software.description")}</p></div><PageBarActions>{!locked && <Select aria-label={t("common.selectHost")} value={activeHostId} onChange={(event) => setSelectedHostId(event.target.value)} className="w-auto h-10 rounded-md border bg-background px-3 text-sm"><option value="">{t("common.selectHost")}</option>{hosts.data?.hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</Select>}<Button variant="outline" onClick={capabilities.reload} disabled={!effectiveHostReady}><RefreshCw className="h-4 w-4" />{t("common.refresh")}</Button></PageBarActions></div>
    {!effectiveHostReady && <HostAvailabilityNotice state={availabilityState} message={effectiveHostReadyMessage} />}
    <section className="grid gap-4 sm:grid-cols-3"><Summary icon={Server} label={t("common.host")} value={selectedHost?.name || "—"} /><Summary icon={ShieldCheck} label={t("common.agent")} value={statusLabel(capabilities.data?.agent.status, t)} /><Summary icon={Box} label={t("software.discovered")} value={capabilities.data ? String(capabilities.data.software.length) : "—"} /></section>
    <Card><CardHeader><CardTitle>{t("software.listTitle")}</CardTitle><CardDescription>{t("software.descriptionDetail")}</CardDescription></CardHeader><CardContent><DataTable
      id="software-inventory"
      rows={capabilities.data?.software}
      rowKey={(software) => software.name}
      loading={capabilities.loading}
      error={capabilities.data ? undefined : capabilities.error}
      onRetry={capabilities.reload}
      exportName="software"
      columns={[
        { key: "name", header: t("common.software"), required: true, value: (software) => software.name, cell: (software) => <span className="font-medium">{software.name}</span> },
        { key: "version", header: t("common.version"), value: (software) => software.version || "", cell: (software) => <span className="font-mono text-xs">{software.version || "—"}</span> },
        { key: "source", header: t("common.sourceColumn"), value: (software) => software.source || "", cell: (software) => <span className="text-xs text-muted-foreground">{software.source || t("software.agentInventory")}</span> },
        { key: "installed", header: t("hosts.install"), width: 120, value: (software) => software.installed ? t("common.installed") : t("common.notFound"), cell: (software) => <Badge variant={software.installed ? "success" : "secondary"}>{software.installed ? t("common.installed") : t("common.notFound")}</Badge> },
        { key: "status", header: t("common.status"), width: 120, value: (software) => statusLabel(software.status, t), cell: (software) => <span className="text-muted-foreground">{statusLabel(software.status, t)}</span> },
      ]}
    /></CardContent></Card>
  </div>;
}

function Summary({ icon: Icon, label, value }: { icon: typeof Box; label: string; value: string }) {
  return <Card><CardContent className="flex items-center gap-4 pt-5"><div className="rounded-lg bg-accent p-2.5 text-primary"><Icon className="h-5 w-5" /></div><div className="min-w-0"><p className="text-sm text-muted-foreground">{label}</p><p className="mt-1 truncate text-lg font-semibold">{value}</p></div></CardContent></Card>;
}
