import { ErrorNotice } from "@/components/error-notice";
import { PageBarActions } from "@/components/page-bar-actions";
import { useEffect, useMemo, useRef, useState } from "react";
import { useRemembered } from "@/lib/remembered";
import {
  Box,
  CheckCircle2,
  Loader2,
  Package,
  RefreshCw,
  ShieldCheck,
  Trash2,
  Store,
} from "lucide-react";

import { v8Api, type V8Host } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useAppStore } from "@/stores/app-store";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { SoftwareMarket } from "@/pages/software-market";
import { ConfigFiles, PackageUpdates, RuntimeVersions } from "@/pages/software-host-tools";
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage, responseError } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { useWorkbenchFocused } from "@/layouts/workbench-context";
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  hostAvailabilityMessage,
  readHostStatus,
  resolveHostAvailability,
} from "@/lib/host-availability";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";

type Row = Record<string, any>;
function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}
function rows(value: unknown, key: string): Row[] {
  const data =
    value && typeof value === "object"
      ? (value as Record<string, unknown>)
      : {};
  return Array.isArray(data[key]) ? (data[key] as Row[]) : [];
}
function display(value: unknown) {
  return value === undefined || value === null || value === ""
    ? "—"
    : typeof value === "object"
      ? JSON.stringify(value)
      : String(value);
}

function taskIsActive(value: unknown) {
  const status = String(value || "").toLowerCase();
  return ["pending", "queued", "running", "installing", "uninstalling"].some(
    (item) => status.includes(item),
  );
}

function useSoftwareHost(preferredHostId?: string) {
  const { t } = useI18n();
  const focused = useWorkbenchFocused();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const hostId = preferredHostId || selectedHostId;
  useEffect(() => {
    if (!focused) return;
    if (preferredHostId && preferredHostId !== selectedHostId)
      setSelectedHostId(preferredHostId, { syncUrl: false });
    else if (!hostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [focused, hostId, hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  const workspace = useV8Query(
    `software-workspace:${hostId || "none"}`,
    (signal) =>
      hostId
        ? v8Api
            .getHostWorkspace(hostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId],
    {
      enabled: Boolean(hostId),
      cacheTtlMs: 10000,
    },
  );
  const host = hosts.data?.hosts.find((item) => item.id === hostId) || workspace.data?.host;
  const capabilities = workspace.data;
  const mode = String(host?.connectionMode || "agent").toLowerCase();
  const ready = Boolean(
    hostId &&
    capabilities &&
    !workspace.error &&
    (mode === "direct" || capabilities.agent.status === "online") &&
    (mode === "direct" ||
      hasCapability(capabilities.agent.capabilities, "software")),
  );
  const availabilityState = resolveHostAvailability({
    hostsLoaded: hosts.data !== undefined,
    hostsCount: hosts.data?.hosts.length ?? 0,
    selectedHostId: hostId,
    selectedHostExists: hostId ? Boolean(host) : undefined,
    connectionMode: mode,
    hostStatus: readHostStatus(host),
    agentStatus: capabilities?.agent.status,
    capabilityReady: ready,
    capabilityKnown: Boolean(capabilities && !workspace.error),
  });
  const message = workspace.loading
    ? t("core.loading")
    : workspace.error
      ? hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "software", connectionMode: mode }) || errorMessage(workspace.error, t)
      : hostAvailabilityMessage(availabilityState, t, {
          isAdmin: true,
          capability: "software",
          connectionMode: mode,
        });
  return {
    hosts,
    host,
    hostId,
    setSelectedHostId,
    capabilities: workspace,
    ready,
    message,
    availabilityState,
  };
}


function compatibilityLabel(status: string) {
  const names: Record<string, [string, string]> = {
    INSTALLABLE: ["当前系统可安装", "Installable here"],
    BLOCKED: ["暂不可安装", "Blocked"],
    UNSUPPORTED: ["当前系统不支持", "Not supported here"],
  };
  const name = names[status];
  return name ? localize(name[0], name[1]) : status;
}

// "CentOS 7 · amd64 · yum" instead of the raw platform record.
function platformSummary(value: unknown) {
  if (!value || typeof value !== "object") return "";
  const platform = value as Record<string, unknown>;
  const known = (key: string) => {
    const text = String(platform[key] ?? "").trim();
    return text && text !== "unknown" ? text : "";
  };
  const system = [known("distribution"), known("distributionVersion")].filter(Boolean).join(" ");
  const parts = [system, known("architecture"), known("packageManager")].filter(Boolean);
  return parts.length ? localize("目标系统：{platform}", "Target: {platform}", { platform: parts.join(" · ") }) : localize("未识别到主机系统信息", "Host platform not detected");
}

function checkName(name: string) {
  const names: Record<string, string> = { OS: localize("操作系统", "Operating system"), Architecture: localize("架构", "Architecture"), "Package manager": localize("包管理器", "Package manager") };
  return names[name] || name;
}

function checkStatus(status: string) {
  const value = status.toUpperCase();
  return value === "PASS" ? localize("满足", "OK") : value === "FAIL" ? localize("不满足", "Not met") : value === "WARN" ? localize("有提示", "Warning") : status || "—";
}

function operationLabel(operation: string) {
  const labels: Record<string, string> = { install: localize("安装", "Install"), uninstall: localize("卸载", "Uninstall"), upgrade: localize("升级", "Upgrade"), repair: localize("修复", "Repair") };
  return labels[operation] || operation;
}

export function SoftwareManagementPage({
  hostId: preferredHostId,
  hostReady: requestedReady,
  hostReadyMessage: requestedMessage,
  scope = "software",
}: { hostId?: string; hostReady?: boolean; hostReadyMessage?: string; scope?: "docker" | "stacks" | "software" } = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const host = useSoftwareHost(preferredHostId);
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user.role === "admin";
  const ready = requestedReady ?? host.ready;
  const message = requestedMessage || host.message;
  const [catalogQuery, setCatalogQuery] = useRemembered("software.query", "");
  const catalog = useV8Query(
    (signal) =>
      v8Api
        .listSoftwareCatalog({ signal, query: { q: catalogQuery, page: 1, pageSize: 100 } })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [catalogQuery],
    { passSignal: true, dedupKey: `software-catalog:${catalogQuery}` },
  );
  const installed = useV8Query(
    (signal) =>
      host.hostId
        ? v8Api
            .listInstalledSoftware(host.hostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve({ success: false, installed: [] }),
    [host.hostId, ready],
    {
      enabled: Boolean(host.hostId && ready),
      passSignal: true,
      dedupKey: host.hostId ? `software-installed:${host.hostId}` : undefined,
    },
  );
  const tasks = useV8Query(
    (signal) =>
      v8Api
        .listSoftwareTasks({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "software-tasks" },
  );
  const [selectedId, setSelectedId] = useState("");
  const [version, setVersion] = useState("");
  const [operation, setOperation] = useState<"install" | "uninstall" | "repair" | "upgrade">(
    "install",
  );
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [acting, setActing] = useState(false);
  const submitting = useRef(false);
  const [observedTaskId, setObservedTaskId] = useState("");
  const [submissionError, setSubmissionError] = useState("");
  const selected = useMemo(
    () =>
      rows(catalog.data, "software").find(
        (item) => display(item.id) === selectedId,
      ),
    [catalog.data, selectedId],
  );
  const selectedInstallable = selected?.installable === true;
  const compatibility = useV8Query(
    `software-compatibility:${host.hostId || "none"}:${selectedId || "none"}`,
    (signal) =>
      host.hostId && selectedId
        ? v8Api
            .getSoftwareCompatibility(host.hostId, selectedId, undefined, { signal })
            .then((response) => requireSuccess(response, t("core.operationFailed")))
        : Promise.resolve(undefined),
    [host.hostId, selectedId, ready],
    {
      enabled: Boolean(host.hostId && selectedId && ready),
      cacheTtlMs: 10000,
    },
  );
  const compatibilityRecord = (compatibility.data?.compatibility || {}) as Record<string, unknown>;
  const compatibilityStatus = String(compatibilityRecord.status || "").toUpperCase();
  const compatibilityAllowsAction = !compatibility.data || compatibilityStatus === "INSTALLABLE";
  const versions = Array.isArray(compatibilityRecord.versions)
    ? (compatibilityRecord.versions as unknown[])
    : Array.isArray(selected?.versions)
    ? (selected.versions as unknown[])
    : [];
  const hasActiveTask = rows(tasks.data, "tasks").some(
    (item) =>
      (!item.hostId || display(item.hostId) === host.hostId) &&
      taskIsActive(item.status),
  );
  useEffect(() => {
    if (!selectedId && rows(catalog.data, "software")[0])
      setSelectedId(display(rows(catalog.data, "software")[0].id));
  }, [catalog.data, selectedId]);
  useEffect(() => {
    if (!selected) return;
    const recommended = display(compatibilityRecord.recommended);
    const catalogDefault = display(selected.defaultVersion);
    const next = versions.map(String).includes(recommended)
      ? recommended
      : versions.map(String).includes(catalogDefault)
        ? catalogDefault
        : display(versions[0]);
    setVersion(next);
  }, [selected, versions, compatibilityRecord.recommended]);
  useTaskPolling({
    enabled: Boolean(host.hostId && ready && hasActiveTask),
    intervalMs: 3000,
    hostId: host.hostId,
    eventTypes: ["task.created", "task.progress", "task.completed", "task.failed", "task.cancelled"],
    onPoll: () => {
      tasks.reload();
      installed.reload();
    },
  });
  async function submit() {
    if (!host.hostId || !selectedId || !ready || submitting.current) return;
    submitting.current = true;
    setActing(true);
    setSubmissionError("");
    let acceptedTask = "";
    try {
      const response = await v8Api.createSoftwareTask({
        hostId: host.hostId,
        operation,
        softwareId: selectedId,
        version,
        targetDir: "/opt/server-panel/software",
      });
      if (response.success !== true) throw responseError(response, t);
      const taskId = String((response as { task?: { id?: unknown } }).task?.id || "");
      if (!taskId) throw new Error(t("core.operationFailed"));
      acceptedTask = taskId;
      setObservedTaskId(taskId);
      setConfirmOpen(false);
      tasks.reload();
      const started = await v8Api.startSoftwareTask(taskId);
      if (started.success !== true) throw new Error(t("core.operationFailed"));
      toast(localize("任务已接受", "Task accepted"), localize("任务 {id}；等待实际安装及结果核验", "Task {id}; waiting for the install and its verification", { id: taskId }));
      tasks.reload();
      installed.reload();
    } catch (error) {
      setSubmissionError(acceptedTask
        ? localize("任务 {id} 已创建，启动响应未确认。请查看原任务后继续，不要重复安装。{error}", "Task {id} was created but its start was not confirmed. Check that task before continuing; do not install again. {error}", { id: String(acceptedTask), error: errorMessage(error, t) })
        : errorMessage(error, t));
      tasks.reload();
    } finally {
      submitting.current = false;
      setActing(false);
    }
  }
  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {scope === "docker" ? localize("Docker 应用商店", "Docker app store") : scope === "stacks" ? localize("一键部署环境", "One-click stacks") : t("software.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {scope === "docker" ? localize("选择主机后，会先检查它是否满足应用要求；缺少 Docker 等依赖时可以一键补齐，再一键安装应用。", "Pick a host: it is checked against each app first, missing dependencies such as Docker can be installed in one click, then the app.") : scope === "stacks" ? localize("一次装好整套环境并自动完成组件之间的配置；缺什么、为什么不能装都会逐项说明。", "Install a whole stack and wire its parts together; anything missing or blocking is explained item by item.") : t("core.softwareDescription")}
          </p>
        </div>
        <PageBarActions>
          {!preferredHostId && (
            <Select
              aria-label={t("common.selectHost")}
              value={host.hostId}
              onChange={(event) => host.setSelectedHostId(event.target.value)}
              className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("common.selectHost")}</option>
              {host.hosts.data?.hosts.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name || item.address}
                </option>
              ))}
            </Select>
          )}
          <Button
            variant="outline"
            onClick={() => {
              catalog.reload();
              installed.reload();
              tasks.reload();
            }}
          >
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </PageBarActions>
      </div>
      {scope !== "software" ? <SoftwareMarket hostId={host.hostId} ready={Boolean(host.hostId)} isAdmin={isAdmin} scope={scope} /> : <Tabs defaultValue="market">
        <TabsList>
          <TabsTrigger value="market"><Store className="h-4 w-4" />{localize("软件市场", "Software market")}</TabsTrigger>
          <TabsTrigger value="classic"><Package className="h-4 w-4" />{localize("系统软件包", "System packages")}</TabsTrigger>
          {isAdmin && host.hostId && <>
            <TabsTrigger value="updates">{localize("更新与回滚", "Updates and rollback")}</TabsTrigger>
            <TabsTrigger value="runtimes">{localize("运行环境版本", "Runtime versions")}</TabsTrigger>
            <TabsTrigger value="configs">{localize("配置文件", "Config files")}</TabsTrigger>
          </>}
        </TabsList>
        {isAdmin && host.hostId && <>
          <TabsContent value="updates"><PackageUpdates key={host.hostId} hostId={host.hostId} /></TabsContent>
          <TabsContent value="runtimes"><RuntimeVersions key={host.hostId} hostId={host.hostId} /></TabsContent>
          <TabsContent value="configs"><ConfigFiles key={host.hostId} hostId={host.hostId} /></TabsContent>
        </>}
        <TabsContent value="market">
          {/* The market runs its own per-host compatibility check, so the
              classic package-manager capability does not gate it. */}
          <SoftwareMarket hostId={host.hostId} ready={Boolean(host.hostId)} isAdmin={isAdmin} scope="software" />
        </TabsContent>
        <TabsContent value="classic" className="space-y-6">
          {!ready && (
            <HostAvailabilityNotice state={host.availabilityState} message={message} />
          )}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Package className="h-4 w-4 text-primary" />
            {t("core.softwareCatalog")}
          </CardTitle>
          <CardDescription>
            {t("core.softwareCatalogDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {catalog.error && <ErrorNotice error={catalog.error} onRetry={catalog.reload} compact />}
          <div className="grid gap-3 md:grid-cols-[1fr_1fr_auto_auto]">
            <Input
              aria-label={localize("搜索软件", "Search software")}
              value={catalogQuery}
              onChange={(event) => setCatalogQuery(event.target.value)}
              placeholder={localize("搜索名称、ID或描述", "Search name, ID or description")}
              className="h-10 rounded-md border bg-background px-3 text-sm md:col-span-2"
            />
            <Select
              aria-label={t("core.selectSoftware")}
              value={selectedId}
              onChange={(event) => setSelectedId(event.target.value)}
              className="w-auto h-10 rounded-md border bg-background px-3"
            >
              <option value="">{t("core.selectSoftware")}</option>
              {rows(catalog.data, "software").map((item) => (
                <option key={display(item.id)} value={display(item.id)}>
                  {display(item.name || item.id)}
                </option>
              ))}
            </Select>
            <Select
              aria-label={t("core.selectVersion")}
              value={version}
              onChange={(event) => setVersion(event.target.value)}
              className="w-auto h-10 rounded-md border bg-background px-3"
            >
              <option value="">{t("core.selectVersion")}</option>
              {versions.map((item) => (
                <option key={display(item)} value={display(item)}>
                  {display(item) === "system" ? localize("系统软件源的版本", "From the system repositories") : display(item)}
                </option>
              ))}
            </Select>
            <Button
              onClick={() => {
                setOperation("install");
                setConfirmOpen(true);
              }}
              disabled={!ready || !selectedId || !selectedInstallable || !compatibilityAllowsAction}
            >
              <CheckCircle2 className="h-4 w-4" />
              {t("core.install")}
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                setOperation("uninstall");
                setConfirmOpen(true);
              }}
              disabled={!ready || !selectedId || !selectedInstallable || !compatibilityAllowsAction}
            >
              <Trash2 className="h-4 w-4" />
              {t("core.uninstall")}
            </Button>
            {selectedId === "panel-docker-broker" && <>
              <Button variant="outline" disabled={!ready || acting} onClick={() => { setOperation("repair"); setConfirmOpen(true); }}>{t("software.repairBroker")}</Button>
              <Button variant="outline" disabled={!ready || acting} onClick={() => { setOperation("upgrade"); setConfirmOpen(true); }}>{t("software.upgradeBroker")}</Button>
            </>}

          </div>
          {selected && (
            <div className="rounded-lg border bg-muted/30 p-4 text-sm">
              <p className="font-medium">
                <span>{display(selected.name || selected.id)}</span>{" "}
                <Badge variant={selectedInstallable ? "success" : "warning"}>
                  {selectedInstallable ? localize("可安装", "Installable") : localize("仅目录", "Catalog only")}
                </Badge>
              </p>
              {compatibilityStatus && (
                <p className="mt-2 text-xs">
                  <Badge variant={compatibilityStatus === "INSTALLABLE" ? "success" : compatibilityStatus === "BLOCKED" ? "warning" : "danger"}>
                    {compatibilityLabel(compatibilityStatus)}
                  </Badge>
                </p>
              )}
              <p className="mt-1 text-muted-foreground">
                {display(selected.description)}{selected.source ? ` · ${t("core.source")}: ${display(selected.source)}` : ""}
              </p>
              {compatibility.data && (
                <p className="mt-2 text-xs text-muted-foreground">
                  {platformSummary(compatibilityRecord.platform)}
                  {compatibilityRecord.recommended ? localize(" · 推荐 {version}", " · recommended {version}", { version: display(compatibilityRecord.recommended) }) : ""}
                </p>
              )}
              {Array.isArray(compatibilityRecord.checks) && compatibilityRecord.checks.length > 0 && (
                <ul className="mt-2 space-y-1 text-xs text-muted-foreground">
                  {(compatibilityRecord.checks as Array<Record<string, unknown>>).slice(0, 6).map((check) => (
                    <li key={String(check.id || check.name)}>{checkName(String(check.name || check.id))}：{checkStatus(String(check.status || ""))}{check.reason ? ` · ${String(check.reason)}` : ""}</li>
                  ))}
                </ul>
              )}
              {compatibility.error && (
                <p className="mt-2 text-xs text-amber-600" role="status">
                  {errorMessage(compatibility.error, t)}
                </p>
              )}
            </div>
          )}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("core.installedSoftware")}</CardTitle>
        </CardHeader>
        <CardContent>
          {installed.loading ? (
            <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />
          ) : installed.error ? (
            <ErrorNotice error={installed.error} onRetry={installed.reload} compact className="my-6" />
          ) : rows(installed.data, "installed").length === 0 ? (
            <p className="py-8 text-sm text-muted-foreground">
              {t("core.noData")}
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("core.software")}</TableHead>
                  <TableHead>{t("core.version")}</TableHead>
                  <TableHead>{t("common.status")}</TableHead>
                  <TableHead>{t("core.source")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows(installed.data, "installed").map((item, index) => (
                  <TableRow key={display(item.id || item.name) + index}>
                    <TableCell className="font-medium">
                      {display(item.name || item.softwareId)}
                    </TableCell>
                    <TableCell>{display(item.version)}</TableCell>
                    <TableCell>
                      <Badge variant="success">
                        {statusLabel(display(item.status ?? item.serviceStatus), t)}
                      </Badge>
                    </TableCell>
                    <TableCell>{display(item.source)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("core.installTasks")}</CardTitle>
        </CardHeader>
        <CardContent>
          {submissionError && <p role="alert" className="mb-3 text-sm text-destructive">{submissionError}</p>}
          {observedTaskId && <SoftwareTaskObservation key={observedTaskId} taskId={observedTaskId} />}
          {tasks.loading ? (
            <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />
          ) : tasks.error ? (
            <ErrorNotice error={tasks.error} onRetry={tasks.reload} compact className="my-6" />
          ) : rows(tasks.data, "tasks").length === 0 ? (
            <p className="py-8 text-sm text-muted-foreground">
              {t("core.noData")}
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("core.software")}</TableHead>
                  <TableHead>{t("core.action")}</TableHead>
                  <TableHead>{t("common.status")}</TableHead>
                  <TableHead>{t("core.updatedAt")}</TableHead>
                  <TableHead>{localize("任务详情", "Task details")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows(tasks.data, "tasks").map((item, index) => (
                  <TableRow key={display(item.id) + index}>
                    <TableCell>
                      {display(item.software || item.softwareId).replace(/^market:/, "")}
                    </TableCell>
                    <TableCell>{operationLabel(display(item.operation))}</TableCell>
                    <TableCell>
                      <Badge
                        variant={
                          display(item.status).toLowerCase().includes("fail")
                            ? "danger"
                            : "warning"
                        }
                      >
                        {statusLabel(display(item.status), t)}
                      </Badge>
                    </TableCell>
                    <TableCell>
                      {formatTimestamp(item.updatedAt || item.createdAt)}
                    </TableCell>
                    <TableCell><Button variant="outline" size="sm" onClick={() => setObservedTaskId(String(item.id))}>{localize("阶段与日志", "Stages and logs")}</Button></TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <ShieldCheck className="h-4 w-4 text-primary" />
        {t("core.softwareSecurityHint")}
      </div>
      <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {t("core.confirmInstall", {
                action:
                  operation === "repair" ? t("software.repairBroker") : operation === "upgrade" ? t("software.upgradeBroker") : operation === "install" ? t("core.install") : t("core.uninstall"),
              })}
            </DialogTitle>
            <DialogDescription>
              {display(selected?.name || selectedId)} · {version}
              {t("core.softwareConfirmDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setConfirmOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant={operation === "uninstall" ? "destructive" : "default"}
              disabled={acting}
              onClick={() => void submit()}
            >
              {acting && <Loader2 className="h-4 w-4 animate-spin" />}
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
        </TabsContent>
      </Tabs>}
    </div>
  );
}

export function SoftwareHostLabel({ host }: { host?: V8Host }) {
  return <span>{host?.name || host?.address || "—"}</span>;
}

function SoftwareTaskObservation({ taskId }: { taskId: string }) {
  const { t } = useI18n();
  const logBuffer = useRef<Row[]>([]);
  const logCursor = useRef(0);
  const task = useV8Query(
    (signal) => v8Api.getSoftwareTask(taskId, { signal }).then(response => requireSuccess(response, t("core.operationFailed"))),
    [taskId], { passSignal: true },
  );
  const logs = useV8Query(
    async (signal) => {
      let cursor = logCursor.current;
      let buffer = [...logBuffer.current];
      let more = false;
      for (let page = 0; page < 4; page++) {
        const response = requireSuccess(await v8Api.getSoftwareTaskLogs(taskId, { signal, query: { after: cursor, limit: 500 } }), t("core.operationFailed"));
        const entries = rows(response, "logs");
        buffer = [...buffer, ...entries].slice(-500);
        cursor = Math.max(cursor, ...entries.map(entry => Number(entry.sequence || 0)));
        more = entries.length === 500;
        if (!more) break;
      }
      if (signal.aborted) throw new DOMException("Aborted", "AbortError");
      logCursor.current = cursor; logBuffer.current = buffer;
      return { success: true, logs: buffer, more };
    },
    [taskId], { passSignal: true },
  );
  const value = (task.data?.task || {}) as Row;
  const active = taskIsActive(value.status);
  useTaskPolling({ enabled: active, taskId, intervalMs: 3000, onPoll: () => { task.reload(); logs.reload(); } });
  const [busy, setBusy] = useState(false);
  const actionLock = useRef(false);
  const [actionError, setActionError] = useState("");
  const logRows = rows(logs.data, "logs");
  let progress: Row | undefined;
  for (const entry of logRows) {
    if (entry.stream !== "progress") continue;
    try { progress = JSON.parse(String(entry.message)); } catch { /* Old text logs remain readable below. */ }
  }
  const stages: Record<string, string> = { queued: localize("等待启动", "Waiting to start"), preflight: localize("资源与权限预检", "Resource and permission preflight"), downloading: localize("下载", "Downloading"), verifying_artifact: localize("校验下载文件", "Verifying download"), transferring: localize("传输至目标主机", "Transferring to host"), verifying_transfer: localize("目标传输校验", "Verifying transfer"), installing: localize("安装", "Installing"), verifying_runtime: localize("核验实际版本与清单", "Verifying installed version and manifest"), completed: localize("完成", "Completed"), failed: localize("失败", "Failed"), cancelled: localize("已取消", "Cancelled"), timeout: localize("超时", "Timed out") };
  const stage = String(value.phase || "queued");
  const download = progress?.stage === "downloading" && stage === "downloading";
  const downloaded = Number(progress?.downloadedBytes || 0);
  const total = Number(progress?.totalBytes || 0);
  async function act(action: "start" | "cancel") {
    if (actionLock.current) return;
    actionLock.current = true; setBusy(true); setActionError("");
    try {
      const response = action === "start" ? await v8Api.startSoftwareTask(taskId) : await v8Api.cancelSoftwareTask(taskId);
      requireSuccess(response, t("core.operationFailed"));
    } catch (error) { setActionError(localize("{error}；请查询此任务确认状态，不要重新提交安装。", "{error}; check this task's state and do not resubmit the install.", { error: errorMessage(error, t) })); }
    finally { actionLock.current = false; setBusy(false); task.reload(); logs.reload(); }
  }
  return <section className="mb-4 space-y-3 rounded-md border p-3" aria-label={localize("软件任务详情", "Software task details")}>
    <div className="flex flex-wrap items-center justify-between gap-2">
      <div className="min-w-0"><p className="break-all text-xs text-muted-foreground">{localize("任务", "Task")} {taskId} · {String(value.hostName || value.hostId || localize("等待主机信息", "waiting for host"))}</p><p role="status" className="text-sm">{stages[stage] || stage} · {statusLabel(String(value.status || "pending"), t)}</p></div>
      <div className="flex gap-2">
        <Button size="sm" variant="outline" onClick={() => { task.reload(); logs.reload(); }}>{localize("刷新原任务", "Refresh task")}</Button>
        {value.status === "pending" && <Button size="sm" disabled={busy} onClick={() => void act("start")}>{localize("继续此任务", "Continue this task")}</Button>}
        {active && <Button size="sm" variant="outline" disabled={busy || Boolean(value.cancelRequested)} onClick={() => void act("cancel")}>{value.cancelRequested ? localize("等待安全取消", "Waiting for safe cancel") : localize("请求取消", "Request cancel")}</Button>}
      </div>
    </div>
    {download && <div className="space-y-1 text-xs" role="status">
      <p>{formatBytes(downloaded)}{total > 0 ? ` / ${formatBytes(total)}` : localize(" · 总大小未知", " · total size unknown")} · {formatBytes(progress?.bytesPerSecond || 0)}/s · {localize("网络尝试 {count}", "attempt {count}", { count: progress?.attempt || 1 })}</p>
      {total > 0 && <progress className="w-full" value={downloaded} max={total} aria-label={localize("真实下载字节进度", "Downloaded bytes")} />}
      {progress?.message && <p>{String(progress.message)}</p>}
    </div>}
    {(actionError || task.error || logs.error || value.errorMessage) && <p role="alert" className="break-words text-sm text-destructive">{actionError || value.errorMessage || errorMessage(task.error || logs.error, t)}</p>}
    <p className="text-xs text-muted-foreground">{localize("离开页面不会取消已接受任务。取消为有界安全请求；终态以服务端核验为准。失败后重新安装是新任务，不等于断点续传。", "Leaving the page does not cancel an accepted task. Cancel is a bounded, safe request; the final state is what the server verifies. Reinstalling after a failure starts a new task, not a resume.")}</p>
    <pre tabIndex={0} aria-label={localize("软件任务日志", "Software task log")} className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded bg-muted p-2 text-xs">{logRows.filter(entry => entry.stream !== "progress").map(entry => `${formatTimestamp(entry.createdAt)} ${String(entry.message || "")}`).join("\n") || localize("暂无日志", "No logs yet")}</pre>
    <p className="text-xs text-muted-foreground">{localize("仅保留最近 500 条日志；完整结果可在任务中心定位。", "Only the latest 500 log lines are kept; find the full result in the task center.")}{logs.data?.more && <Button variant="outline" size="sm" onClick={logs.reload}>{localize("继续读取后续日志", "Load more logs")}</Button>}</p>
  </section>;
}
