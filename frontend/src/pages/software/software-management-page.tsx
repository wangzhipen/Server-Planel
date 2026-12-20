// Software on a host: install, upgrade and remove packages and runtimes.
import { ErrorNotice } from "@/components/error-notice";
import { PageBarActions } from "@/components/page-bar-actions";
import { useEffect, useMemo, useRef, useState } from "react";
import { useRemembered } from "@/lib/remembered";
import { CheckCircle2, Loader2, Package, RefreshCw, ShieldCheck, Trash2, Store } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { SoftwareMarket } from "@/pages/software-market";
import { ConfigFiles, PackageUpdates, RuntimeVersions } from "@/pages/software-host-tools";
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage, responseError } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { formatTimestamp } from "@/lib/formatters";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DataTable } from "@/components/data-table";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { checkName, checkStatus, compatibilityLabel, display, operationLabel, platformSummary, requireSuccess, rows, SoftwareTaskObservation, taskIsActive, useSoftwareHost } from "@/pages/software/parts";
import { WindowsSoftwareWorkbench } from "@/pages/software/windows-software";
import { isWindowsHost } from "@/pages/host-workspace/workspace-tabs";
import "@/i18n/pages/software-management-page";
import { translate } from "@/i18n";

export function SoftwareManagementPage({
  hostId: preferredHostId,
  hostReady: requestedReady,
  hostReadyMessage: requestedMessage,
  scope = "software",
}: { hostId?: string; hostReady?: boolean; hostReadyMessage?: string; scope?: "docker" | "stacks" | "software" } = {}) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const host = useSoftwareHost(preferredHostId);
  const windowsHost = isWindowsHost(host.host?.os);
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
      toast(translate("softwareManagementPage.taskAccepted"), translate("softwareManagementPage.taskWaitingForThe", { id: taskId }));
      tasks.reload();
      installed.reload();
    } catch (error) {
      setSubmissionError(acceptedTask
        ? translate("softwareManagementPage.taskWasCreatedBut", { id: String(acceptedTask), error: errorMessage(error, t) })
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
            {scope === "docker" ? translate("softwareManagementPage.dockerAppStore") : scope === "stacks" ? translate("softwareManagementPage.oneClickStacks") : windowsHost ? tx("已安装程序与软件", "Installed programs & software") : t("software.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {scope === "docker" ? translate("softwareManagementPage.pickAHostIt") : scope === "stacks" ? translate("softwareManagementPage.installAWholeStack") : windowsHost ? tx("查看 Windows 已安装程序、通过 Winget 安装/升级软件并快速管理常用配置。", "Browse Windows installed programs, install or upgrade packages via Winget, and manage configs.") : t("core.softwareDescription")}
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
      {scope !== "software" ? <SoftwareMarket hostId={host.hostId} ready={Boolean(host.hostId)} isAdmin={isAdmin} scope={scope} /> : windowsHost && host.hostId ? (
        <WindowsSoftwareWorkbench
          hostId={host.hostId}
          installedRaw={rows(installed.data, "installed")}
          loading={installed.loading}
          isAdmin={isAdmin}
        />
      ) : <Tabs defaultValue="market">
        <TabsList>
          <TabsTrigger value="market"><Store className="h-4 w-4" />{translate("softwareManagementPage.softwareMarket")}</TabsTrigger>
          <TabsTrigger value="classic"><Package className="h-4 w-4" />{translate("softwareManagementPage.systemPackages")}</TabsTrigger>
          {isAdmin && host.hostId && <>
            <TabsTrigger value="updates">{translate("softwareManagementPage.updatesAndRollback")}</TabsTrigger>
            <TabsTrigger value="runtimes">{translate("softwareManagementPage.runtimeVersions")}</TabsTrigger>
            <TabsTrigger value="configs">{translate("softwareManagementPage.configFiles")}</TabsTrigger>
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
              aria-label={translate("softwareManagementPage.searchSoftware")}
              value={catalogQuery}
              onChange={(event) => setCatalogQuery(event.target.value)}
              placeholder={translate("softwareManagementPage.searchNameIdOr")}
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
                  {display(item) === "system" ? translate("softwareManagementPage.fromTheSystemRepositories") : display(item)}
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
                  {selectedInstallable ? translate("softwareManagementPage.installable") : translate("softwareManagementPage.catalogOnly")}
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
                  {compatibilityRecord.recommended ? translate("softwareManagementPage.recommended", { version: display(compatibilityRecord.recommended) }) : ""}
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
          <DataTable
            id="host-installed-software"
            rows={installed.data ? rows(installed.data, "installed") : undefined}
            rowKey={(item) => display(item.id || item.name || item.softwareId)}
            loading={installed.loading && !installed.data}
            error={installed.data ? undefined : installed.error}
            onRetry={installed.reload}
            emptyTitle={t("core.noData")}
            searchable
            columns={[
              { key: "name", header: t("core.software"), required: true, value: (item) => display(item.name || item.softwareId), cell: (item) => <span className="font-medium">{display(item.name || item.softwareId)}</span> },
              { key: "version", header: t("core.version"), value: (item) => display(item.version), cell: (item) => display(item.version) },
              { key: "status", header: t("common.status"), value: (item) => display(item.status ?? item.serviceStatus), cell: (item) => <Badge variant={statusVariant(display(item.status ?? item.serviceStatus))}>{statusLabel(display(item.status ?? item.serviceStatus), t)}</Badge> },
              { key: "source", header: t("core.source"), value: (item) => display(item.source), cell: (item) => display(item.source) },
            ]}
          />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("core.installTasks")}</CardTitle>
        </CardHeader>
        <CardContent>
          {submissionError && <p role="alert" className="mb-3 text-sm text-destructive">{submissionError}</p>}
          {observedTaskId && <SoftwareTaskObservation key={observedTaskId} taskId={observedTaskId} />}
          <DataTable
            id="host-software-tasks"
            rows={tasks.data ? rows(tasks.data, "tasks") : undefined}
            rowKey={(item) => display(item.id)}
            loading={tasks.loading && !tasks.data}
            error={tasks.data ? undefined : tasks.error}
            onRetry={tasks.reload}
            emptyTitle={t("core.noData")}
            initialSort={{ key: "updatedAt", direction: "desc" }}
            columns={[
              { key: "software", header: t("core.software"), required: true, value: (item) => display(item.software || item.softwareId).replace(/^market:/, ""), cell: (item) => display(item.software || item.softwareId).replace(/^market:/, "") },
              { key: "operation", header: t("core.action"), value: (item) => display(item.operation), cell: (item) => operationLabel(display(item.operation)) },
              { key: "status", header: t("common.status"), value: (item) => display(item.status), cell: (item) => <Badge variant={statusVariant(display(item.status))}>{statusLabel(display(item.status), t)}</Badge> },
              { key: "updatedAt", header: t("core.updatedAt"), value: (item) => String(item.updatedAt || item.createdAt || ""), cell: (item) => formatTimestamp(item.updatedAt || item.createdAt) },
              { key: "details", header: translate("softwareManagementPage.taskDetails"), cell: (item) => <Button variant="outline" size="sm" onClick={() => setObservedTaskId(String(item.id))}>{translate("softwareManagementPage.stagesAndLogs")}</Button> },
            ]}
          />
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

/** Failed reads red, finished or running green, anything in between amber. */
function statusVariant(status: string): "success" | "warning" | "danger" {
  const value = status.toLowerCase();
  if (/fail|error|cancel|stopped|inactive|not[_ -]?installed/.test(value)) return "danger";
  if (/^(success|succeeded|completed|complete|done|running|active|installed|ok|enabled)$/.test(value)) return "success";
  return "warning";
}
