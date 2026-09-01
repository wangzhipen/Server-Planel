import { useEffect } from "react";
import { Box, Loader2, RefreshCw, Server, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { hasCapabilityMatrix } from "@/api/capabilities";
import {
  hostAvailabilityMessage,
  readHostStatus,
  resolveHostAvailability,
} from "@/lib/host-availability";

export function SoftwarePage({
  hostId: preferredHostId,
  locked = false,
  hostReady: requestedHostReady,
  hostReadyMessage: requestedHostReadyMessage,
}: {
  hostId?: string;
  locked?: boolean;
  hostReady?: boolean;
  hostReadyMessage?: string;
} = {}) {
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const activeHostId = preferredHostId || selectedHostId;
  const hosts = useAsync(v8Api.listHosts, []);
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  const selectedHost = hosts.data?.hosts.find(
    (host) => host.id === activeHostId,
  );
  const capabilities = useAsync(
    () =>
      activeHostId && selectedHost
        ? v8Api.getHostCapabilities(activeHostId)
        : Promise.resolve(undefined),
    [activeHostId, Boolean(selectedHost), t],
    { enabled: Boolean(activeHostId && hosts.data && selectedHost) },
  );
  const connectionMode = String(
    selectedHost?.connectionMode || "agent",
  ).toLowerCase();
  const agent = capabilities.data?.agent;
  const capabilityReady = Boolean(
    activeHostId &&
    capabilities.data &&
    !capabilities.error &&
    hasCapabilityMatrix(capabilities.data.capabilityMatrix, "software"),
  );
  const effectiveHostReady = requestedHostReady ?? capabilityReady;
  const availabilityState = resolveHostAvailability({
    hostsLoaded: hosts.data !== undefined,
    hostsCount: hosts.data?.hosts.length ?? 0,
    selectedHostId: activeHostId,
    selectedHostExists: activeHostId ? Boolean(selectedHost) : undefined,
    connectionMode,
    hostStatus: readHostStatus(selectedHost),
    agentStatus: agent?.status,
    capabilityReady: effectiveHostReady,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const effectiveHostReadyMessage =
    requestedHostReadyMessage ||
    (capabilities.loading
      ? t("core.loading")
      : capabilities.error
        ? errorMessage(capabilities.error, t)
        : hostAvailabilityMessage(availabilityState, t, {
            isAdmin: true,
            capability: "software",
          }));

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("software.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("software.description")}
          </p>
        </div>
        <div className="flex gap-2">
          {!locked && (
            <select
              aria-label={t("common.selectHost")}
              value={activeHostId}
              onChange={(event) => setSelectedHostId(event.target.value)}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("common.selectHost")}</option>
              {hosts.data?.hosts.map((host) => (
                <option key={host.id} value={host.id}>
                  {host.name || host.address}
                </option>
              ))}
            </select>
          )}
          <Button
            variant="outline"
            onClick={capabilities.reload}
            disabled={!effectiveHostReady}
          >
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </div>
      </div>
      {!effectiveHostReady && (
        <HostAvailabilityNotice
          state={availabilityState}
          message={effectiveHostReadyMessage}
        />
      )}
      <section className="grid gap-4 sm:grid-cols-3">
        <Summary
          icon={Server}
          label={t("common.host")}
          value={selectedHost?.name || "—"}
        />
        <Summary
          icon={ShieldCheck}
          label={t("common.agent")}
          value={statusLabel(capabilities.data?.agent.status, t)}
        />
        <Summary
          icon={Box}
          label={t("software.discovered")}
          value={
            capabilities.data ? String(capabilities.data.software.length) : "—"
          }
        />
      </section>
      <Card>
        <CardHeader>
          <CardTitle>{t("software.listTitle")}</CardTitle>
          <CardDescription>{t("software.descriptionDetail")}</CardDescription>
        </CardHeader>
        <CardContent>
          {capabilities.loading ? (
            <div className="flex justify-center py-12">
              <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
            </div>
          ) : capabilities.error ? (
            <p className="py-10 text-sm text-muted-foreground">
              {t("software.dataUnavailable", {
                message: errorMessage(capabilities.error, t),
              })}
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("common.software")}</TableHead>
                  <TableHead>{t("common.version")}</TableHead>
                  <TableHead>{t("common.sourceColumn")}</TableHead>
                  <TableHead>{t("hosts.install")}</TableHead>
                  <TableHead>{t("common.status")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {capabilities.data?.software.map((software) => (
                  <TableRow key={software.name}>
                    <TableCell className="font-medium">
                      {software.name}
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      {software.version || "—"}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {software.source || t("software.agentInventory")}
                    </TableCell>
                    <TableCell>
                      <Badge
                        variant={software.installed ? "success" : "secondary"}
                      >
                        {software.installed
                          ? t("common.installed")
                          : t("common.notFound")}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-sm text-muted-foreground">
                      {statusLabel(software.status, t)}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

function Summary({
  icon: Icon,
  label,
  value,
}: {
  icon: typeof Box;
  label: string;
  value: string;
}) {
  return (
    <Card>
      <CardContent className="flex items-center gap-4 pt-5">
        <div className="rounded-lg bg-accent p-2.5 text-primary">
          <Icon className="h-5 w-5" />
        </div>
        <div className="min-w-0">
          <p className="text-sm text-muted-foreground">{label}</p>
          <p className="mt-1 truncate text-lg font-semibold">{value}</p>
        </div>
      </CardContent>
    </Card>
  );
}
