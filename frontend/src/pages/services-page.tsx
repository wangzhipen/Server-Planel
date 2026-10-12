import { useEffect, useMemo, useState } from "react";
import {
  FileText,
  Loader2,
  RefreshCw,
  RotateCcw,
  Server,
  ShieldCheck,
  Square,
  Play,
  Clipboard,
  Download,
  Search,
} from "lucide-react";
import { v8Api, type V8ServiceActionRequest } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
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
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Drawer, DrawerClose, DrawerContent } from "@/components/ui/drawer";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { useI18n, localize } from "@/i18n";
import { actionLabel, statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { hasCapability } from "@/api/capabilities";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";

function statusVariant(status?: string) {
  if (status === "active" || status === "running") return "success" as const;
  if (status === "failed" || status === "dead") return "danger" as const;
  return "warning" as const;
}

function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function serviceActionAllowed(
  service: { canReload: boolean; canEnable: boolean; canDisable: boolean } | undefined,
  action: string,
) {
  if (!service) return false;
  if (action === "reload") return service.canReload;
  if (action === "enable") return service.canEnable;
  return action === "disable" && service.canDisable;
}

export function ServicesPage({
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
  const { toast } = useToast();
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    {
      passSignal: true,
      dedupKey: "hosts-list",
    },
  );
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  const selectedHost = hosts.data?.hosts.find(
    (host) => host.id === activeHostId,
  );
  const services = useV8Query(
    (signal) =>
      activeHostId
        ? v8Api
            .listHostServices(activeHostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [activeHostId],
    {
      enabled: Boolean(activeHostId && hosts.data && selectedHost),
      passSignal: true,
      dedupKey: activeHostId ? `services-list:${activeHostId}` : undefined,
    },
  );
  const capabilities = useV8Query(
    (signal) =>
      activeHostId
        ? v8Api
            .getHostCapabilities(activeHostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [activeHostId],
    {
      enabled: Boolean(activeHostId && hosts.data && selectedHost),
      passSignal: true,
      dedupKey: activeHostId
        ? `host-capabilities:${activeHostId}`
        : undefined,
      cacheTtlMs: 5000,
    },
  );
  const connectionMode = String(
    selectedHost?.connectionMode || "agent",
  ).toLowerCase();
  const agent = capabilities.data?.agent;
  const capabilityReady = Boolean(
    activeHostId &&
    capabilities.data &&
    !capabilities.error &&
    (connectionMode === "direct" || agent?.status === "online") &&
    (connectionMode === "direct" ||
      hasCapability(agent?.capabilities, "services")),
  );
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId: activeHostId,
    selectedHostExists: Boolean(selectedHost),
    connectionMode,
    hostStatus: readHostStatus(selectedHost),
    agentStatus: agent?.status,
    capabilityReady,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const effectiveHostReady = requestedHostReady ?? capabilityReady;
  const effectiveHostReadyMessage =
    requestedHostReadyMessage ||
    (capabilities.loading
      ? t("core.loading")
      : capabilities.error
      ? hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "services", connectionMode }) || errorMessage(capabilities.error, t)
        : hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "services", connectionMode }));
  const [logsService, setLogsService] = useState<string | null>(null);
  const logs = useV8Query(
    (signal) =>
      logsService && activeHostId
        ? v8Api
            .getServiceLogs(activeHostId, logsService, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [logsService, activeHostId],
    {
      enabled: Boolean(logsService && activeHostId && effectiveHostReady),
      passSignal: true,
      dedupKey:
        logsService && activeHostId
          ? `service-logs:${activeHostId}:${logsService}`
          : undefined,
    },
  );
  const [logQuery, setLogQuery] = useState("");
  const [wrapLogs, setWrapLogs] = useState(true);
  const logLines = useMemo(() => {
    const lines = logs.data?.lines || [];
    const query = logQuery.trim().toLowerCase();
    const filtered = query
      ? lines.filter((line) => line.toLowerCase().includes(query))
      : lines;
    return filtered.slice(-5000);
  }, [logQuery, logs.data]);
  const logText = logLines.join("\n");
  function copyLogs() {
    if (logText) void navigator.clipboard?.writeText(logText);
  }
  function downloadLogs() {
    if (!logText) return;
    const blob = new Blob([logText], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `${logsService || "service"}-logs.txt`;
    link.click();
    URL.revokeObjectURL(url);
  }
  const [pending, setPending] = useState<{
    service: string;
    action: V8ServiceActionRequest["action"] | "reload" | "enable" | "disable";
  } | null>(null);
  const [advancedService, setAdvancedService] = useState("");
  const [acting, setActing] = useState(false);

  async function confirmAction() {
    if (!pending || !activeHostId || !effectiveHostReady) return;
    setActing(true);
    try {
      const response = await v8Api.serviceAction(
        activeHostId,
        pending.service,
        { hostId: activeHostId, serviceName: pending.service, action: pending.action, confirm: true },
      );
      if (response.success !== true) throw new Error(t("core.operationFailed"));
      toast(
        t("services.operationSubmitted"),
        t("services.operationSubmittedDescription", {
          service: pending.service,
          action: actionLabel(pending.action, t),
        }),
      );
      setPending(null);
      services.reload();
    } catch (error) {
      toast(t("services.operationFailed"), errorMessage(error, t));
    } finally {
      setActing(false);
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("services.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("services.description")}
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
            onClick={services.reload}
            disabled={!effectiveHostReady}
          >
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </div>
      </div>
      {!effectiveHostReady && (
        <HostAvailabilityNotice state={availabilityState} message={effectiveHostReadyMessage} />
      )}
      <Card>
        <CardHeader>
          <CardTitle>{t("services.advancedTitle")}</CardTitle>
          <CardDescription>
            {t("services.advancedDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          <select
            aria-label={t("services.selectService")}
            value={advancedService}
            onChange={(event) => setAdvancedService(event.target.value)}
            className="h-10 rounded-md border bg-background px-3 text-sm"
          >
            <option value="">{t("services.selectService")}</option>
            {services.data?.services.map((service) => (
              <option key={service.name} value={service.name}>
                {service.name}
              </option>
            ))}
          </select>
          {["reload", "enable", "disable"].map((action) => (
            <Button
              key={action}
              size="sm"
              variant="outline"
              disabled={
                !effectiveHostReady ||
                !advancedService ||
                acting ||
                !serviceActionAllowed(
                  services.data?.services.find((service) => service.name === advancedService),
                  action,
                )
              }
              onClick={() =>
                setPending({
                  service: advancedService,
                  action: action as "reload" | "enable" | "disable",
                })
              }
            >
              {actionLabel(action, t)}
            </Button>
          ))}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <div className="flex items-center justify-between">
            <div>
              <CardTitle>{t("services.directory")}</CardTitle>
              <CardDescription>
                {t("services.capabilityCount", {
                  count: services.data?.services.length ?? 0,
                })}
              </CardDescription>
            </div>
            <Badge variant="outline">
              <ShieldCheck className="mr-1 h-3.5 w-3.5" />
              {t("common.permission")} + {t("common.audit")}
            </Badge>
          </div>
        </CardHeader>
        <CardContent>
          {services.loading ? (
            <div className="flex justify-center py-12">
              <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
            </div>
          ) : services.error ? (
            <div className="flex flex-col items-start gap-3 py-10 text-sm text-muted-foreground">
              <p>
                {t("services.dataUnavailable", {
                  message: errorMessage(services.error, t),
                })}
              </p>
              <Button variant="outline" onClick={services.reload}>
                <RefreshCw className="h-4 w-4" />
                {t("common.retry")}
              </Button>
            </div>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("common.service")}</TableHead>
                  <TableHead>{t("common.status")}</TableHead>
                  <TableHead>{t("common.permission")}</TableHead>
                  <TableHead className="text-right">
                    {t("common.operation")}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {services.data?.services.map((service) => {
                  const name = service.name;
                  const serviceStatus = service.status || "unknown";
                  return (
                    <TableRow key={name}>
                      <TableCell className="font-medium">{name}</TableCell>
                      <TableCell>
                        <Badge variant={statusVariant(serviceStatus)}>
                          {statusLabel(serviceStatus, t)}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-xs text-muted-foreground">
                        {service.canViewLogs
                          ? t("common.readLog")
                          : t("common.noLogPermission")}
                        {service.canRestart
                          ? " · " + t("common.canChange")
                          : service.managementPolicy === "protected"
                            ? localize(" · 受保护（保障主机连通，禁止操作）", " · protected (keeps the host reachable; actions blocked)")
                            : service.managementPolicy === "view-only"
                              ? localize(" · 仅查看（可通过 PANEL_V8_MANAGED_SERVICES 开放）", " · view only (allow via PANEL_V8_MANAGED_SERVICES)")
                              : " · " + t("common.readOnlyPermission")}
                      </TableCell>
                      <TableCell>
                        <div className="flex justify-end gap-1">
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={
                              !effectiveHostReady || !service.canViewLogs
                            }
                            onClick={() => setLogsService(name)}
                          >
                            <FileText className="h-4 w-4" />
                            {t("common.logs")}
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={!effectiveHostReady || !service.canStart}
                            onClick={() =>
                              setPending({ service: name, action: "start" })
                            }
                          >
                            <Play className="h-4 w-4" />
                            {t("common.start")}
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={!effectiveHostReady || !service.canStop}
                            onClick={() =>
                              setPending({ service: name, action: "stop" })
                            }
                          >
                            <Square className="h-4 w-4" />
                            {t("common.stop")}
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={
                              !effectiveHostReady || !service.canRestart
                            }
                            onClick={() =>
                              setPending({ service: name, action: "restart" })
                            }
                          >
                            <RotateCcw className="h-4 w-4" />
                            {t("common.restart")}
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      <Dialog
        open={Boolean(pending)}
        onOpenChange={(open) => !open && setPending(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("services.confirmTitle")}</DialogTitle>
            <DialogDescription>
              {t("services.confirmDescription", {
                service: pending?.service || t("common.service"),
                action: actionLabel(pending?.action, t),
              })}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPending(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant={pending?.action === "stop" ? "destructive" : "default"}
              disabled={acting}
              onClick={confirmAction}
            >
              {acting && <Loader2 className="h-4 w-4 animate-spin" />}
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      <Drawer
        open={Boolean(logsService)}
        onOpenChange={(open) => !open && setLogsService(null)}
      >
        <DrawerContent>
          <div className="flex items-start justify-between">
            <div>
              <p className="text-lg font-semibold">{t("services.logsTitle")}</p>
              <p className="mt-1 text-sm text-muted-foreground">
                {t("services.logsDescription", { service: logsService || "—" })}
              </p>
            </div>
            <DrawerClose asChild>
              <Button
                variant="ghost"
                size="icon"
                aria-label={t("common.close")}
              >
                ×
              </Button>
            </DrawerClose>
          </div>
          <div className="mt-5 flex flex-wrap items-center gap-2">
            <div className="relative min-w-48 flex-1">
              <Search className="absolute left-2 top-2.5 h-4 w-4 text-muted-foreground" />
              <input
                aria-label={t("common.search")}
                value={logQuery}
                onChange={(event) => setLogQuery(event.target.value)}
                placeholder={t("common.search")}
                className="h-9 w-full rounded-md border bg-background pl-8 pr-3 text-sm"
              />
            </div>
            <Button
              size="sm"
              variant="outline"
              onClick={() => setWrapLogs((value) => !value)}
            >
              {t("services.wrapLogs")}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={copyLogs}
              disabled={!logText}
            >
              <Clipboard className="h-4 w-4" />
              {t("common.copy")}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={downloadLogs}
              disabled={!logText}
            >
              <Download className="h-4 w-4" />
              {t("common.download")}
            </Button>
          </div>
          <p className="mt-2 text-xs text-muted-foreground">
            {t("services.logLimit", { count: 5000 })}
          </p>
          <pre
            className={`mt-3 max-h-[70vh] overflow-auto rounded-lg bg-slate-950 p-4 text-xs leading-6 text-slate-200 ${wrapLogs ? "whitespace-pre-wrap" : "whitespace-pre"}`}
          >
            {logs.loading
              ? t("common.loading")
              : logs.error
                ? errorMessage(logs.error, t)
                : logText || t("docker.noLogs")}
          </pre>
        </DrawerContent>
      </Drawer>
      <Card className="bg-muted/30">
        <CardContent className="flex items-center gap-3 pt-5 text-sm text-muted-foreground">
          <Server className="h-4 w-4 text-primary" />
          {t("services.stateAndLogs")}
        </CardContent>
      </Card>
    </div>
  );
}
