import { AskAIButton } from "@/components/ask-ai-button";
import { askPrompts } from "@/lib/ask-ai";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  FileText,
  Loader2,
  RefreshCw,
  RotateCcw,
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
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Drawer, DrawerClose, DrawerContent } from "@/components/ui/drawer";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { useI18n, localize } from "@/i18n";
import { actionLabel, statusLabel } from "@/i18n/status";
import { errorMessage, responseError } from "@/errors";
import { hasCapability } from "@/api/capabilities";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { copyText as copyToClipboard } from "@/lib/clipboard";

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

function isRunning(status?: string) {
  return status === "active" || status === "running" || status === "reloading";
}

function isFailed(status?: string) {
  return status === "failed" || status === "dead";
}

function serviceRank(status?: string) {
  return isFailed(status) ? 0 : isRunning(status) ? 1 : 2;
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
  // Logs are oldest-first; open on the newest lines.
  const logBox = useRef<HTMLPreElement>(null);
  useEffect(() => {
    if (logBox.current) logBox.current.scrollTop = logBox.current.scrollHeight;
  }, [logText]);
  function copyLogs() {
    if (logText) void copyToClipboard(logText);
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
  const [serviceQuery, setServiceQuery] = useState("");
  const [serviceFilter, setServiceFilter] = useState<"all" | "running" | "stopped" | "failed">("all");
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
      if (response.success !== true) throw responseError(response, t);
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

  // Panel job units (Agent upgrades, market installs) are transient
  // plumbing, not services the operator manages.
  const serviceList = useMemo(() => (services.data?.services || []).filter((service) => !/^(server-panel-agent-upgrade-|sp-market-)/.test(service.name)), [services.data]);
  const runningCount = serviceList.filter((service) => isRunning(service.status)).length;
  const failedCount = serviceList.filter((service) => isFailed(service.status)).length;
  const visibleServices = useMemo(() => {
    const query = serviceQuery.trim().toLowerCase();
    return serviceList
      .filter((service) => !query || service.name.toLowerCase().includes(query))
      .filter((service) => serviceFilter === "all" || (serviceFilter === "running" ? isRunning(service.status) : serviceFilter === "failed" ? isFailed(service.status) : !isRunning(service.status) && !isFailed(service.status)))
      // Failed first, then running, then the rest; alphabetical inside each group.
      .sort((left, right) => serviceRank(left.status) - serviceRank(right.status) || left.name.localeCompare(right.name));
  }, [serviceList, serviceQuery, serviceFilter]);
  const busy = !effectiveHostReady || acting;

  return (
    <div className="space-y-4">
      {!locked && (
        <select
          aria-label={t("common.selectHost")}
          value={activeHostId}
          onChange={(event) => setSelectedHostId(event.target.value)}
          className="h-9 rounded-lg border bg-background px-3 text-sm"
        >
          <option value="">{t("common.selectHost")}</option>
          {hosts.data?.hosts.map((host) => (
            <option key={host.id} value={host.id}>
              {host.name || host.address}
            </option>
          ))}
        </select>
      )}
      {!effectiveHostReady && (
        <HostAvailabilityNotice state={availabilityState} message={effectiveHostReadyMessage} />
      )}
      <Card>
        <CardContent className="space-y-3 pt-5">
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-40 flex-1 sm:max-w-xs">
              <Search className="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
              <input
                aria-label={localize("搜索服务", "Search services")}
                value={serviceQuery}
                onChange={(event) => setServiceQuery(event.target.value)}
                placeholder={localize("搜索服务名", "Search by name")}
                className="h-9 w-full rounded-lg border bg-background pl-8 pr-3 text-sm"
              />
            </div>
            <div className="flex rounded-lg border p-0.5 text-xs" role="tablist" aria-label={localize("按状态筛选", "Filter by state")}>
              {([
                ["all", localize("全部", "All"), serviceList.length],
                ["running", localize("运行中", "Running"), runningCount],
                ["stopped", localize("未运行", "Stopped"), serviceList.length - runningCount - failedCount],
                ["failed", localize("失败", "Failed"), failedCount],
              ] as const).map(([value, label, count]) => (
                <button
                  key={value}
                  type="button"
                  role="tab"
                  aria-selected={serviceFilter === value}
                  onClick={() => setServiceFilter(value)}
                  className={`rounded-md px-2.5 py-1 ${serviceFilter === value ? "bg-primary/10 font-medium text-primary" : "text-muted-foreground hover:text-foreground"}`}
                >
                  {label} <span className="num">{count}</span>
                </button>
              ))}
            </div>
            <Button className="ml-auto" size="sm" variant="outline" onClick={services.reload} disabled={!effectiveHostReady}>
              <RefreshCw className="h-4 w-4" />
              {t("common.refresh")}
            </Button>
          </div>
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
          ) : !visibleServices.length ? (
            <p className="py-10 text-center text-sm text-muted-foreground">{localize("没有匹配的服务", "No matching services")}</p>
          ) : (
            <ul className="divide-y rounded-xl border">
              {visibleServices.map((service) => {
                const name = service.name;
                const serviceStatus = service.status || "unknown";
                const running = isRunning(serviceStatus);
                const isProtected = service.managementPolicy === "protected";
                return (
                  <li key={name} className="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-3 py-2">
                    <div className="flex min-w-0 flex-1 basis-48 items-center gap-2">
                      <span className="truncate font-mono text-sm" title={name}>{name}</span>
                      <Badge variant={statusVariant(serviceStatus)}>{statusLabel(serviceStatus, t)}</Badge>
                      {isProtected && (
                        <span className="inline-flex shrink-0 items-center gap-1 text-xs text-muted-foreground" title={localize("保障主机连通与面板运行的系统服务，禁止在面板中操作", "System service that keeps the host and panel reachable; actions are blocked")}>
                          <ShieldCheck className="h-3.5 w-3.5" />{localize("受保护", "Protected")}
                        </span>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center justify-end gap-1">
                      {isProtected ? null : running ? (
                        <>
                          <Button variant="ghost" size="sm" disabled={busy || !service.canRestart} onClick={() => setPending({ service: name, action: "restart" })}>
                            <RotateCcw className="h-4 w-4" />{t("common.restart")}
                          </Button>
                          <Button variant="ghost" size="sm" disabled={busy || !service.canStop} onClick={() => setPending({ service: name, action: "stop" })}>
                            <Square className="h-4 w-4" />{t("common.stop")}
                          </Button>
                        </>
                      ) : (
                        <Button variant="ghost" size="sm" disabled={busy || !service.canStart} onClick={() => setPending({ service: name, action: "start" })}>
                          <Play className="h-4 w-4" />{t("common.start")}
                        </Button>
                      )}
                      <Button variant="ghost" size="sm" disabled={!effectiveHostReady || !service.canViewLogs} onClick={() => setLogsService(name)}>
                        <FileText className="h-4 w-4" />{t("common.logs")}
                      </Button>
                      {(service.canReload || service.canEnable || service.canDisable) && (
                        <select
                          aria-label={localize("更多操作：{name}", "More actions: {name}", { name })}
                          value=""
                          disabled={busy}
                          onChange={(event) => { const action = event.target.value as "reload" | "enable" | "disable" | ""; if (action) setPending({ service: name, action }); }}
                          className="h-8 rounded-md border bg-background px-2 text-xs text-muted-foreground"
                        >
                          <option value="">{localize("更多…", "More…")}</option>
                          {running && service.canReload && <option value="reload">{localize("重新加载配置", "Reload config")}</option>}
                          {service.canEnable && <option value="enable">{localize("开机自启", "Start on boot")}</option>}
                          {service.canDisable && <option value="disable">{localize("取消开机自启", "Don't start on boot")}</option>}
                        </select>
                      )}
                    </div>
                  </li>
                );
              })}
            </ul>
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
            {logText && (
              <AskAIButton
                hostId={activeHostId || undefined}
                prompt={() => askPrompts.log(logsService || "service", logLines.slice(-120).join(String.fromCharCode(10)))}
              />
            )}
          </div>
          <p className="mt-2 text-xs text-muted-foreground">
            {t("services.logLimit", { count: 5000 })}
          </p>
          <pre
            ref={logBox}
            className={`mt-3 max-h-[70vh] overflow-auto rounded-lg border bg-muted/40 p-4 text-xs leading-6 text-foreground ${wrapLogs ? "whitespace-pre-wrap" : "whitespace-pre"}`}
          >
            {logs.loading
              ? t("common.loading")
              : logs.error
                ? errorMessage(logs.error, t)
                : logText || t("docker.noLogs")}
          </pre>
        </DrawerContent>
      </Drawer>
    </div>
  );
}
