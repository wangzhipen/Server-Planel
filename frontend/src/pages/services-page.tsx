import { ErrorNotice } from "@/components/error-notice";
import { AskAIButton } from "@/components/ask-ai-button";
import { useRemembered } from "@/lib/remembered";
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
  EyeOff,
  Eye,
  Layers,
  Pause,
  Plus,
  Settings2,
  TerminalSquare,
} from "lucide-react";
import "@/i18n/pages/services-craft";
import { openAppPath } from "@/lib/app-navigate";
import { v8Api } from "@/api/v8";
import { ServiceActionDialog, type ServiceActionReport, type ServiceActionRun } from "@/pages/service-action-dialog";
import { BatchServiceDialog, NewServiceDialog, UnitDialog, logLineClass } from "@/pages/services-unit";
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
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { ManagedApps } from "@/pages/services/managed-apps";
import { useDefaultHost } from "@/lib/use-default-host";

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

function baseName(name: string) {
  return name.replace(/\.service$/, "");
}

function isFailed(status?: string) {
  return status === "failed" || status === "dead";
}

function serviceRank(status?: string) {
  return isFailed(status) ? 0 : isRunning(status) ? 1 : 2;
}

/** The search term marked inside a log line. */
function highlight(line: string, query: string) {
  const term = query.trim();
  if (!term) return line || " ";
  const lower = line.toLowerCase();
  const needle = term.toLowerCase();
  const parts: Array<string | JSX.Element> = [];
  let from = 0;
  for (let at = lower.indexOf(needle); at >= 0; at = lower.indexOf(needle, from)) {
    parts.push(line.slice(from, at), <mark key={at} className="rounded bg-warning/40 px-0.5 text-foreground">{line.slice(at, at + term.length)}</mark>);
    from = at + term.length;
  }
  parts.push(line.slice(from));
  return parts;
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
  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && fallbackHost)
      setSelectedHostId(fallbackHost.id, { syncUrl: false });
  }, [fallbackHost, hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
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
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
  // Failures that do not count: the operator's list for this host and the
  // panel's built-in harmless ones (IPMI and kdump on cloud VMs, mcelog on AMD).
  const ignored = useV8Query(
    (signal) => activeHostId
      ? v8Api.call("GET", `/api/v8/hosts/${encodeURIComponent(activeHostId)}/services/ignored-failures`, undefined, { signal }) as Promise<{ services?: string[]; builtIn?: string[] }>
      : Promise.resolve(undefined),
    [activeHostId],
    { enabled: Boolean(activeHostId), passSignal: true, dedupKey: activeHostId ? `ignored-failures:${activeHostId}` : undefined },
  );
  const ignoredNames = useMemo(() => new Set([...(ignored.data?.services || []), ...(ignored.data?.builtIn || [])]), [ignored.data]);
  const [ignoring, setIgnoring] = useState("");
  async function toggleIgnore(name: string, ignore: boolean) {
    if (!activeHostId) return;
    setIgnoring(name);
    try {
      await v8Api.call("PUT", `/api/v8/hosts/${encodeURIComponent(activeHostId)}/services/${encodeURIComponent(name)}/ignore-failure`, { ignore });
      ignored.reload();
    } catch (error) {
      toast(localize("无法保存", "Could not save"), errorMessage(error, t));
    } finally {
      setIgnoring("");
    }
  }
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
  // Follow: fetch the logs again every few seconds while the drawer is open.
  const [followLogs, setFollowLogs] = useState(false);
  const reloadLogs = logs.reload;
  useEffect(() => {
    if (!followLogs || !logsService) return;
    const timer = window.setInterval(() => reloadLogs(), 3000);
    return () => window.clearInterval(timer);
  }, [followLogs, logsService, reloadLogs]);
  const [unitService, setUnitService] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [batchService, setBatchService] = useState<string | null>(null);
  const linuxHost = !/windows/i.test(selectedHost?.os || "");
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
  // One action at a time: confirm, running, then its result in the same dialog.
  const [pending, setPending] = useState<ServiceActionRun | null>(null);
  const [serviceQuery, setServiceQuery] = useRemembered("services.query", "");
  // A link such as the software market's next steps can name a service.
  useEffect(() => {
    const named = new URLSearchParams(window.location.search).get("q");
    if (named) setServiceQuery(named);
  }, []); // eslint-disable-line react-hooks/exhaustive-deps
  const [serviceFilter, setServiceFilter] = useRemembered<"all" | "running" | "stopped" | "failed">("services.filter", "all");
  async function confirmAction() {
    if (!pending || !activeHostId || !effectiveHostReady) return;
    const { service, action } = pending;
    setPending({ service, action, phase: "running" });
    try {
      const response = await v8Api.serviceAction(activeHostId, service, { hostId: activeHostId, serviceName: service, action, confirm: true });
      if (response.success !== true) throw responseError(response, t);
      setPending({ service, action, phase: "done", report: response.report as ServiceActionReport | undefined });
    } catch (error) {
      setPending({ service, action, phase: "done", error: errorMessage(error, t) });
    } finally {
      services.reload();
    }
  }

  // Panel job units (Agent upgrades, market installs) are transient
  // plumbing, not services the operator manages.
  const serviceList = useMemo(() => (services.data?.services || []).filter((service) => !/^(server-panel-agent-upgrade-|sp-market-)/.test(service.name)), [services.data]);
  const runningCount = serviceList.filter((service) => isRunning(service.status)).length;
  const failedCount = serviceList.filter((service) => isFailed(service.status) && !ignoredNames.has(baseName(service.name))).length;
  const visibleServices = useMemo(() => {
    const query = serviceQuery.trim().toLowerCase();
    return serviceList
      .filter((service) => !query || service.name.toLowerCase().includes(query))
      .filter((service) => serviceFilter === "all" || (serviceFilter === "running" ? isRunning(service.status) : serviceFilter === "failed" ? isFailed(service.status) : !isRunning(service.status) && !isFailed(service.status)))
      // Failed first, then running, then the rest; alphabetical inside each group.
      .sort((left, right) => serviceRank(left.status) - serviceRank(right.status) || left.name.localeCompare(right.name));
  }, [serviceList, serviceQuery, serviceFilter]);
  const busy = !effectiveHostReady || pending?.phase === "running";

  return (
    <div className="flex h-full min-h-0 flex-col gap-4">
      {!locked && (
        <Select
          aria-label={t("common.selectHost")}
          value={activeHostId}
          onChange={(event) => setSelectedHostId(event.target.value)}
          className="w-auto h-9 rounded-lg border bg-background px-3 text-sm"
        >
          <option value="">{t("common.selectHost")}</option>
          {hosts.data?.hosts.map((host) => (
            <option key={host.id} value={host.id}>
              {host.name || host.address}
            </option>
          ))}
        </Select>
      )}
      {!effectiveHostReady && (
        <HostAvailabilityNotice state={availabilityState} message={effectiveHostReadyMessage} />
      )}
      <Card className="flex min-h-0 flex-1 flex-col">
        <CardContent className="flex min-h-0 flex-1 flex-col gap-3 pt-5">
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-40 flex-1 sm:max-w-xs">
              <Search className="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
              <Input
                aria-label={localize("搜索服务", "Search services")}
                value={serviceQuery}
                onChange={(event) => setServiceQuery(event.target.value)}
                placeholder={localize("搜索服务名", "Search by name")}
                className="h-9 w-full rounded-lg border bg-background pl-8 pr-3 text-sm"
              />
            </div>
            <div className="flex max-w-full overflow-x-auto rounded-lg border p-0.5 text-xs" role="tablist" aria-label={localize("按状态筛选", "Filter by state")}>
              {([
                ["all", localize("全部", "All"), serviceList.length],
                ["running", localize("运行中", "Running"), runningCount],
                ["stopped", localize("未运行", "Stopped"), serviceList.length - runningCount - failedCount],
                ["failed", localize("失败", "Failed"), failedCount],
              ] as const).map(([value, label, count]) => (
                <PlainButton
                  key={value}
                  type="button"
                  role="tab"
                  aria-selected={serviceFilter === value}
                  onClick={() => setServiceFilter(value)}
                  className={`shrink-0 whitespace-nowrap rounded-md px-2.5 py-1 ${serviceFilter === value ? "bg-primary/10 font-medium text-primary" : "text-muted-foreground hover:text-foreground"}`}
                >
                  {label} <span className="num">{count}</span>
                </PlainButton>
              ))}
            </div>
            {isAdmin && linuxHost && (
              <>
                <Button className="ml-auto" size="sm" variant="outline" onClick={() => setCreating(true)} disabled={!effectiveHostReady}><Plus className="h-4 w-4" />{localize("新建服务", "New service")}</Button>
                <Button size="sm" variant="outline" onClick={() => setBatchService("")} disabled={!effectiveHostReady}><Layers className="h-4 w-4" />{localize("多主机操作", "Many hosts")}</Button>
              </>
            )}
            <Button className={isAdmin && linuxHost ? "" : "ml-auto"} size="sm" variant="outline" onClick={services.reload} disabled={!effectiveHostReady}>
              <RefreshCw className="h-4 w-4" />
              {t("common.refresh")}
            </Button>
          </div>
          {services.loading ? (
            <div className="flex justify-center py-12">
              <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
            </div>
          ) : services.error ? (
            <div className="py-6">
              <ErrorNotice error={services.error} onRetry={services.reload} compact />
            </div>
          ) : !visibleServices.length ? (
            <p className="py-10 text-center text-sm text-muted-foreground">{localize("没有匹配的服务", "No matching services")}</p>
          ) : (
            <ul className="min-h-0 flex-1 divide-y overflow-auto rounded-xl border">
              {visibleServices.map((service) => {
                const name = service.name;
                const serviceStatus = service.status || "unknown";
                const running = isRunning(serviceStatus);
                const isProtected = service.managementPolicy === "protected";
                const failedIgnored = isFailed(serviceStatus) && ignoredNames.has(baseName(name));
                const builtInIgnored = (ignored.data?.builtIn || []).includes(baseName(name));
                return (
                  <li key={name} className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1.5 px-3 py-2 max-sm:grid-cols-1">
                    <div className="flex min-w-0 items-center gap-2">
                      <span className={`h-2 w-2 shrink-0 rounded-full ${running ? "bg-success" : isFailed(serviceStatus) ? "bg-destructive" : "bg-muted-foreground/40"}`} />
                      <span className="min-w-0 truncate font-mono text-sm" title={name}>{name}</span>
                      <Badge variant={failedIgnored ? "secondary" : statusVariant(serviceStatus)} className="shrink-0">{statusLabel(serviceStatus, t)}</Badge>
                      {failedIgnored && <span className="shrink-0 text-xs text-muted-foreground" title={builtInIgnored ? localize("这类服务在大多数主机上失败也无影响，面板默认不计入", "This service fails harmlessly on most hosts; the panel never counts it") : localize("已忽略：不计入失败服务数、告警和健康检查", "Ignored: not counted in failed services, alerts or health checks")}>{localize("已忽略", "Ignored")}</span>}
                      {isProtected && (
                        <span className="inline-flex shrink-0 items-center gap-1 text-xs text-muted-foreground" title={localize("保障主机连通与面板运行的系统服务，禁止在面板中操作", "System service that keeps the host and panel reachable; actions are blocked")}>
                          <ShieldCheck className="h-3.5 w-3.5" />{localize("受保护", "Protected")}
                        </span>
                      )}
                    </div>
                    <div className="flex items-center justify-end gap-1 max-sm:flex-wrap max-sm:justify-start max-sm:pl-3">
                      {isProtected ? null : running ? (
                        <>
                          <Button variant="ghost" size="sm" disabled={busy || !service.canRestart} onClick={() => setPending({ service: name, action: "restart", phase: "confirm" })}>
                            <RotateCcw className="h-4 w-4" />{t("common.restart")}
                          </Button>
                          <Button variant="ghost" size="sm" disabled={busy || !service.canStop} onClick={() => setPending({ service: name, action: "stop", phase: "confirm" })}>
                            <Square className="h-4 w-4" />{t("common.stop")}
                          </Button>
                        </>
                      ) : (
                        <Button variant="ghost" size="sm" disabled={busy || !service.canStart} onClick={() => setPending({ service: name, action: "start", phase: "confirm" })}>
                          <Play className="h-4 w-4" />{t("common.start")}
                        </Button>
                      )}
                      {isAdmin && isFailed(serviceStatus) && !builtInIgnored && (
                        <Button variant="ghost" size="sm" disabled={ignoring === name} title={failedIgnored ? localize("重新计入失败服务数和告警", "Count this failure again") : localize("不再计入失败服务数、告警和健康检查", "Stop counting this failure in alerts and health checks")} onClick={() => void toggleIgnore(baseName(name), !failedIgnored)}>
                          {failedIgnored ? <Eye className="h-4 w-4" /> : <EyeOff className="h-4 w-4" />}{failedIgnored ? localize("取消忽略", "Unignore") : localize("忽略失败", "Ignore")}
                        </Button>
                      )}
                      <Button variant="ghost" size="sm" disabled={!effectiveHostReady || !service.canViewLogs} onClick={() => setLogsService(name)}>
                        <FileText className="h-4 w-4" />{t("common.logs")}
                      </Button>
                      {linuxHost && activeHostId && /^[a-zA-Z0-9@._:-]+$/.test(name) && (
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={!effectiveHostReady}
                          title={t("servicesCraft.followTerminal")}
                          onClick={() => openAppPath(`/hosts/${encodeURIComponent(activeHostId)}/terminal?command=${encodeURIComponent(`journalctl -fu ${name} -n 100`)}`)}
                        >
                          <TerminalSquare className="h-4 w-4" />
                          <span className="hidden xl:inline">{t("servicesCraft.followShort")}</span>
                        </Button>
                      )}
                      {isAdmin && linuxHost && (
                        <Button variant="ghost" size="sm" disabled={!effectiveHostReady} title={localize("单元文件、自动重启、资源限制和依赖", "Unit file, restart policy, limits and dependencies")} onClick={() => setUnitService(name)}>
                          <Settings2 className="h-4 w-4" />{localize("配置", "Configure")}
                        </Button>
                      )}
                      {isAdmin && linuxHost && (
                        <Button variant="ghost" size="sm" disabled={!effectiveHostReady} title={localize("在多台主机上对这个服务执行同一操作", "Run one action on this service across hosts")} onClick={() => setBatchService(name)}>
                          <Layers className="h-4 w-4" />
                        </Button>
                      )}
                      {(service.canReload || service.canEnable || service.canDisable) && (
                        <Select
                          aria-label={localize("更多操作：{name}", "More actions: {name}", { name })}
                          value=""
                          disabled={busy}
                          onChange={(event) => { const action = event.target.value as "reload" | "enable" | "disable" | ""; if (action) setPending({ service: name, action, phase: "confirm" }); }}
                          className="h-8 w-24 shrink-0 rounded-md border bg-background px-2 text-xs text-muted-foreground"
                        >
                          <option value="">{localize("更多…", "More…")}</option>
                          {running && service.canReload && <option value="reload">{localize("重新加载配置", "Reload config")}</option>}
                          {service.canEnable && <option value="enable">{localize("开机自启", "Start on boot")}</option>}
                          {service.canDisable && <option value="disable">{localize("取消开机自启", "Don't start on boot")}</option>}
                        </Select>
                      )}
                    </div>
                  </li>
                );
              })}
            </ul>
          )}
        </CardContent>
      </Card>
      {isAdmin && linuxHost && activeHostId ? <ManagedApps hostId={activeHostId} disabled={!effectiveHostReady} /> : null}
      {unitService && activeHostId && <UnitDialog hostId={activeHostId} service={unitService} onClose={() => setUnitService(null)} onSaved={services.reload} />}
      {creating && activeHostId && <NewServiceDialog hostId={activeHostId} onClose={() => setCreating(false)} onSaved={services.reload} />}
      {batchService !== null && <BatchServiceDialog hosts={hosts.data?.hosts || []} service={batchService} onClose={() => setBatchService(null)} />}
      <ServiceActionDialog run={pending} onConfirm={() => void confirmAction()} onClose={() => setPending(null)} onViewLogs={(service) => { setPending(null); setLogsService(service); }} />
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
              <Input
                aria-label={t("common.search")}
                value={logQuery}
                onChange={(event) => setLogQuery(event.target.value)}
                placeholder={t("common.search")}
                className="h-9 w-full rounded-md border bg-background pl-8 pr-3 text-sm"
              />
            </div>
            <Button
              size="sm"
              variant={followLogs ? "default" : "outline"}
              onClick={() => setFollowLogs((value) => !value)}
              title={localize("每 3 秒刷新一次，停在最新的日志", "Refresh every 3 seconds and stay at the newest lines")}
            >
              {followLogs ? <Pause className="h-4 w-4" /> : <Play className="h-4 w-4" />}
              {followLogs ? localize("停止跟随", "Stop following") : localize("实时跟随", "Follow")}
            </Button>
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
            {logs.loading && !logs.data
              ? t("common.loading")
              : logs.error && !logs.data
                ? errorMessage(logs.error, t)
                : logLines.length
                  ? logLines.map((line, index) => <span key={index} className={`block ${logLineClass(line)}`}>{highlight(line, logQuery)}</span>)
                  : t("docker.noLogs")}
          </pre>
        </DrawerContent>
      </Drawer>
    </div>
  );
}
