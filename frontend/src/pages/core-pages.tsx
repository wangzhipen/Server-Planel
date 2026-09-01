import {
  useEffect,
  useRef,
  useState,
  type Dispatch,
  type FormEvent,
  type ReactNode,
  type SetStateAction,
} from "react";
import {
  Activity,
  ArrowLeft,
  CheckCircle2,
  ChevronRight,
  File,
  Folder,
  FolderOpen,
  Loader2,
  RefreshCw,
  Server,
  TerminalSquare,
  Trash2,
  Wifi,
  XCircle,
} from "lucide-react";
import { coreApi, type CoreHost, type CoreMonitorSample } from "@/api/core";
import {
  v8Api,
  type V8MonitoringHost,
  type V8MonitoringPreflightResult,
  type V8MonitoringSettings,
} from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useTaskPolling } from "@/hooks/use-task-polling";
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import {
  normalizeTerminalInput,
  terminalOutputFromFrame,
} from "@/api/terminal";
import {
  hasCapabilityMatrix,
  type CapabilityMatrixEntry,
} from "@/api/capabilities";
import { useToast } from "@/components/ui/toast";
import { MonitoringTrendChart } from "@/components/monitoring-trend-chart";
import { useTheme, type ThemeMode } from "@/themes/theme-provider";
import {
  NetworkPage,
  PortsPage,
  ProcessesPage,
  ProductCronPage,
  ProductWebsitePage,
} from "@/pages/operations-pages";
import { FileManagerPage } from "@/pages/file-manager-page";
import { TerminalPage as ProductTerminalPage } from "@/pages/terminal-page";
import { SoftwareManagementPage } from "@/pages/software-management-page";
import { DatabaseManagementPage } from "@/pages/database-management-page";
import { ComposePage } from "@/pages/compose-page";
import { BackupCenterPage } from "@/pages/backup-center-page";
import { ErrorNotice } from "@/components/error-notice";
import {
  formatBytes,
  formatDuration,
  formatPercent,
  formatRate,
  formatTimestamp,
} from "@/lib/formatters";
import {
  capabilityCategoryLabel,
  capabilityEntries,
  capabilityStateLabel,
} from "@/lib/capability-labels";
import { appPath } from "@/app/routes";
import {
  hostAvailabilityMessage,
  resolveHostAvailability,
  type HostAvailabilityState,
} from "@/lib/host-availability";
import { capabilityUnavailableMessage } from "@/lib/host-capability";
import { PageHeader } from "@/components/page-header";
import { readHostStatus } from "@/lib/host-availability";
import { compareRuntimeContract, getRuntimeManifest } from "@/api/runtime";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";

type JsonRecord = Record<string, unknown>;
type HostPageProps = { hostId?: string };
type HostReadyProps = HostPageProps & {
  hostReady?: boolean;
  hostReadyMessage?: string;
};

function isAdminRole(role: unknown) {
  return [
    "admin",
    "administrator",
    "owner",
    "superadmin",
    "super_admin",
  ].includes(
    String(role || "")
      .trim()
      .toLowerCase(),
  );
}

function record(value: unknown): JsonRecord {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as JsonRecord)
    : {};
}
function stringValue(value: unknown, fallback = "—") {
  if (value === undefined || value === null || value === "") return fallback;
  if (typeof value === "string") return value.trim() || fallback;
  if (typeof value === "object") return fallback;
  return String(value);
}
function numberValue(value: unknown, fallback = 0) {
  return typeof value === "number" ? value : Number(value) || fallback;
}
function arrayValue(value: unknown): JsonRecord[] {
  return Array.isArray(value) ? value.map(record) : [];
}
function responseItems(value: unknown, key: string): JsonRecord[] {
  return arrayValue(record(value)[key]);
}
export function taskDetailView(
  selected: string,
  detailError?: unknown,
  logsError?: unknown,
) {
  if (!selected) return "select" as const;
  if (detailError || logsError) return "error" as const;
  return "content" as const;
}
function statusVariant(value?: string) {
  return value === "online" ||
    value === "running" ||
    value === "active" ||
    value === "success"
    ? ("success" as const)
    : value === "offline" || value === "failed" || value === "error"
      ? ("danger" as const)
      : ("warning" as const);
}
function wsURL(path: string) {
  return `${window.location.protocol === "https:" ? "wss:" : "ws:"}//${window.location.host}${path}`;
}
export function operationResponseSucceeded(
  response: JsonRecord,
  area: string,
  action: string,
) {
  if (response.success !== true) return false;
  if (area !== "processes" || action !== "terminate") return true;
  const result = record(response.result);
  const task = record(response.task);
  const explicitSuccess = result.success ?? task.success;
  if (explicitSuccess === false) return false;
  const status = String(result.status ?? task.status ?? "")
    .toLowerCase()
    .replace(/[\s-]+/g, "_");
  if (!status) return true;
  return [
    "success",
    "succeeded",
    "completed",
    "done",
    "terminated",
    "already_exited",
    "exited",
  ].includes(status);
}

function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function useCoreHosts(preferredHostId?: string) {
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useAsync(
    (signal) =>
      coreApi
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "core-hosts" },
  );
  const session = useAsync(
    (signal) =>
      v8Api
        .getCurrentSession({ signal })
        .then((response) =>
          requireSuccess(response, t("header.sessionUnavailable")),
        ),
    [],
    { passSignal: true, dedupKey: "current-session" },
  );
  const isAdmin = isAdminRole(session.data?.user?.role);
  const activeHostId = preferredHostId || selectedHostId;
  useEffect(() => {
    if (preferredHostId && preferredHostId !== selectedHostId)
      setSelectedHostId(preferredHostId, { syncUrl: false });
    else if (!activeHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [
    activeHostId,
    hosts.data,
    preferredHostId,
    selectedHostId,
    setSelectedHostId,
  ]);
  const host = hosts.data?.hosts.find((item) => item.id === activeHostId);
  const capabilities = useAsync(
    (signal) =>
      activeHostId && host
        ? v8Api
            .getHostCapabilities(activeHostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [activeHostId, Boolean(host)],
    {
      enabled: Boolean(activeHostId && hosts.data && host),
      passSignal: true,
      dedupKey: activeHostId ? `host-capabilities:${activeHostId}` : undefined,
    },
  );
  const connectionMode = String(host?.connectionMode || "agent").toLowerCase();
  const agent = capabilities.data?.agent;
  const hostReady = Boolean(
    activeHostId &&
    capabilities.data &&
    !capabilities.error &&
    hasCapabilityMatrix(capabilities.data.capabilityMatrix, "inventory"),
  );
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId: activeHostId,
    selectedHostExists: Boolean(host),
    connectionMode,
    hostStatus: readHostStatus(host),
    agentStatus: agent?.status,
    capabilityReady: hostReady,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const canUseCapability = (name: string) =>
    hostReady && hasCapabilityMatrix(capabilities.data?.capabilityMatrix, name);
  const hostReadyMessage = capabilities.loading
    ? t("core.loading")
    : capabilities.error
      ? hostAvailabilityMessage(availabilityState, t, {
          isAdmin,
          connectionMode,
        }) || errorMessage(capabilities.error, t)
      : hostAvailabilityMessage(availabilityState, t, {
          isAdmin,
          connectionMode,
        });
  return {
    hosts,
    host,
    hostId: activeHostId,
    setSelectedHostId,
    capabilities,
    hostReady,
    canUseCapability,
    hostReadyMessage,
    hostAvailabilityState: availabilityState,
    isAdmin,
    readinessMessage: (name: string) => {
      if (capabilities.loading) return t("core.loading");
      if (capabilities.error)
        return (
          hostAvailabilityMessage(availabilityState, t, {
            isAdmin,
            capability: name,
            connectionMode,
          }) || errorMessage(capabilities.error, t)
        );
      if (!hostReady)
        return hostAvailabilityMessage(availabilityState, t, {
          isAdmin,
          capability: name,
          connectionMode,
        });
      return canUseCapability(name)
        ? ""
        : hostAvailabilityMessage("CAPABILITY_UNAVAILABLE", t, {
            capability: name,
          });
    },
  };
}

function HostPicker({
  hostId,
  onChange,
  hosts,
}: {
  hostId: string;
  onChange: (id: string) => void;
  hosts: CoreHost[];
}) {
  const { t } = useI18n();
  return (
    <select
      aria-label={t("common.selectHost")}
      value={hostId}
      onChange={(event) => onChange(event.target.value)}
      className="h-10 rounded-md border bg-background px-3 text-sm"
    >
      <option value="">{t("common.selectHost")}</option>
      {hosts.map((host) => (
        <option key={host.id} value={host.id}>
          {host.name || host.address}
        </option>
      ))}
    </select>
  );
}

function ErrorCard({ error }: { error: unknown }) {
  return <ErrorNotice error={error} />;
}
function Loading() {
  const { t } = useI18n();
  return (
    <div className="flex justify-center py-12">
      <Loader2
        aria-label={t("core.loading")}
        className="h-5 w-5 animate-spin text-muted-foreground"
      />
    </div>
  );
}
function Empty({ label }: { label: string }) {
  return (
    <p className="py-10 text-center text-sm text-muted-foreground">{label}</p>
  );
}

const workspaceSections = [
  "overview",
  "monitoring",
  "terminal",
  "files",
  "transfers",
  "services",
  "processes",
  "ports",
  "software",
  "cron",
  "network",
  "docker",
  "compose",
  "websites",
  "database",
  "backups",
  "diagnostic",
  "apps",
] as const;
type WorkspaceSection = (typeof workspaceSections)[number];

export function HostWorkspacePage({
  hostId,
  section = "overview",
  onNavigate,
}: {
  hostId: string;
  section?: string;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const { setSelectedHostId } = useAppStore();
  const hosts = useAsync(
    (signal) =>
      coreApi
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "workspace-hosts" },
  );
  const host = hosts.data?.hosts.find((item) => item.id === hostId);
  const workspace = useAsync(
    (signal) =>
      coreApi
        .getWorkspace(hostId, { signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [hostId, t],
    {
      enabled: Boolean(hosts.data && host),
      passSignal: true,
      dedupKey: "workspace-" + hostId,
    },
  );
  const capabilities = useAsync(
    (signal) =>
      v8Api
        .getHostCapabilities(hostId, { signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [hostId, t],
    {
      enabled: Boolean(hosts.data && host),
      passSignal: true,
      dedupKey: "workspace-capabilities-" + hostId,
    },
  );
  const connectionMode = String(host?.connectionMode || "agent").toLowerCase();
  const agent = capabilities.data?.agent;
  const hostReadyBase = Boolean(
    capabilities.data &&
    !capabilities.error &&
    hasCapabilityMatrix(capabilities.data.capabilityMatrix, "inventory"),
  );
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId: hostId,
    selectedHostExists: Boolean(host),
    connectionMode,
    hostStatus: readHostStatus(host),
    agentStatus: agent?.status,
    capabilityReady: hostReadyBase,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const hostReadyMessage = capabilities.loading
    ? t("core.loading")
    : capabilities.error
      ? hostAvailabilityMessage(availabilityState, t, {
          isAdmin: true,
          connectionMode,
        }) || errorMessage(capabilities.error, t)
      : hostAvailabilityMessage(availabilityState, t, {
          isAdmin: true,
          connectionMode,
        });
  const canUseCapability = (name: string) =>
    hostReadyBase &&
    hasCapabilityMatrix(capabilities.data?.capabilityMatrix, name);
  const capabilityForSection: Partial<Record<WorkspaceSection, string>> = {
    monitoring: "monitoring",
    terminal: "terminal",
    files: "files",
    transfers: "transfers",
    services: "services",
    processes: "processes",
    ports: "network",
    software: "software",
    cron: "cron",
    network: "network",
    docker: "docker",
    compose: "compose",
    websites: "websites",
    database: "databases",
    diagnostic: "monitoring",
  };
  const sectionReady = (value: WorkspaceSection) =>
    !capabilityForSection[value] ||
    canUseCapability(capabilityForSection[value] as string);
  const readinessMessage = (value: WorkspaceSection) =>
    !hostReadyBase
      ? hostReadyMessage
      : sectionReady(value)
        ? ""
        : capabilityUnavailableMessage(
            capabilityForSection[value] || "",
            connectionMode,
            t,
          );
  const current = workspaceSections.includes(section as WorkspaceSection)
    ? (section as WorkspaceSection)
    : "overview";
  useEffect(
    () => setSelectedHostId(hostId, { syncUrl: false }),
    [hostId, setSelectedHostId],
  );
  const tabs: Array<[WorkspaceSection, string]> = [
    ["overview", "core.overview"],
    ["monitoring", "core.monitoring"],
    ["terminal", "core.terminal"],
    ["files", "core.files"],
    ["transfers", "core.transfers"],
    ["services", "core.services"],
    ["processes", "core.processes"],
    ["ports", "core.ports"],
    ["software", "core.software"],
    ["cron", "core.cron"],
    ["network", "core.network"],
    ["docker", "core.docker"],
    ["compose", "core.compose"],
    ["websites", "core.website"],
    ["database", "core.database"],
    ["backups", "core.backup"],
    ["diagnostic", "core.aiDiagnosis"],
    ["apps", "nav.apps.label"],
  ];
  const go = (value: WorkspaceSection) =>
    onNavigate(`/hosts/${encodeURIComponent(hostId)}/${value}`);
  return (
    <div className="space-y-6">
      <PageHeader
        title={host?.name || host?.address || t("core.workspace")}
        description={t("core.workspaceDescription")}
        actions={
          <>
            <Badge variant={statusVariant(agent?.status)}>
              {statusLabel(agent?.status, t)}
            </Badge>
            <Button variant="outline" onClick={() => onNavigate("/hosts")}>
              <ArrowLeft className="h-4 w-4" />
              {t("nav.hosts.label")}
            </Button>
          </>
        }
      />
      <div className="flex gap-2 overflow-x-auto pb-1">
        {tabs.map(([key, label]) => (
          <Button
            key={key}
            size="sm"
            variant={key === current ? "default" : "outline"}
            disabled={!sectionReady(key)}
            onClick={() => go(key)}
          >
            {t(label)}
          </Button>
        ))}
      </div>
      {!hostReadyBase && (
        <HostAvailabilityNotice
          state={availabilityState}
          message={hostReadyMessage}
        />
      )}
      {workspace.error && <ErrorCard error={workspace.error} />}
      {current === "overview" && (
        <WorkspaceOverview
          host={host}
          workspace={workspace.data}
          capabilities={capabilities.data as unknown as JsonRecord | undefined}
          onNavigate={onNavigate}
        />
      )}
      {current === "monitoring" && (
        <MonitoringPage
          hostId={hostId}
          hostReady={sectionReady("monitoring")}
          hostReadyMessage={readinessMessage("monitoring")}
        />
      )}
      {current === "terminal" && (
        <ProductTerminalPage
          hostId={hostId}
          hostReady={sectionReady("terminal")}
          hostReadyMessage={readinessMessage("terminal")}
        />
      )}
      {current === "files" && (
        <FileManagerPage
          hostId={hostId}
          hostReady={sectionReady("files")}
          hostReadyMessage={readinessMessage("files")}
        />
      )}
      {current === "transfers" && (
        <TransfersPage
          hostId={hostId}
          hostReady={sectionReady("transfers")}
          hostReadyMessage={readinessMessage("transfers")}
        />
      )}
      {current === "services" && (
        <ServicesPageAdapter
          hostId={hostId}
          hostReady={sectionReady("services")}
          hostReadyMessage={readinessMessage("services")}
        />
      )}
      {current === "software" && (
        <SoftwareManagementPage
          hostId={hostId}
          hostReady={sectionReady("software")}
          hostReadyMessage={readinessMessage("software")}
        />
      )}
      {current === "docker" && (
        <DockerPageAdapter
          hostId={hostId}
          hostReady={sectionReady("docker")}
          hostReadyMessage={readinessMessage("docker")}
        />
      )}
      {current === "compose" && (
        <ComposePage
          hostId={hostId}
          hostReady={sectionReady("compose")}
          hostReadyMessage={readinessMessage("compose")}
        />
      )}
      {current === "diagnostic" && (
        <DiagnosticPageAdapter
          hostId={hostId}
          hostReady={sectionReady("diagnostic")}
          hostReadyMessage={readinessMessage("diagnostic")}
        />
      )}
      {current === "processes" && (
        <ProcessesPage
          hostId={hostId}
          hostReady={sectionReady(current)}
          hostReadyMessage={readinessMessage(current)}
        />
      )}
      {current === "ports" && (
        <PortsPage
          hostId={hostId}
          hostReady={sectionReady(current)}
          hostReadyMessage={readinessMessage(current)}
        />
      )}
      {current === "cron" && (
        <ProductCronPage
          hostId={hostId}
          hostReady={sectionReady(current)}
          hostReadyMessage={readinessMessage(current)}
        />
      )}
      {current === "network" && (
        <NetworkPage
          hostId={hostId}
          hostReady={sectionReady(current)}
          hostReadyMessage={readinessMessage(current)}
        />
      )}
      {current === "websites" && (
        <ProductWebsitePage
          hostId={hostId}
          hostReady={sectionReady(current)}
          hostReadyMessage={readinessMessage(current)}
        />
      )}
      {current === "database" && (
        <DatabaseManagementPage
          hostId={hostId}
          hostReady={sectionReady(current)}
          hostReadyMessage={readinessMessage(current)}
        />
      )}
      {current === "backups" && (
        <BackupCenterPage
          pathname={`/backups?hostId=${encodeURIComponent(hostId)}`}
          onNavigate={onNavigate}
        />
      )}
      {current === "apps" && (
        <HostApplicationsPage hostId={hostId} onNavigate={onNavigate} />
      )}
    </div>
  );
}

function HostApplicationsPage({
  hostId,
  onNavigate,
}: {
  hostId: string;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const applications = useAsync(
    (signal) =>
      v8Api.listAppInstances({
        signal,
        query: `?hostId=${encodeURIComponent(hostId)}`,
      }),
    [hostId],
    { passSignal: true, dedupKey: `host-applications:${hostId}` },
  );
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("nav.apps.label")}</CardTitle>
        <CardDescription>{t("apps.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {applications.loading && (
          <p className="text-sm text-muted-foreground">{t("common.loading")}</p>
        )}
        {applications.error && (
          <p className="text-sm text-muted-foreground">
            {applications.error.message}
          </p>
        )}
        {!applications.loading &&
          !applications.error &&
          !applications.data?.instances.length && (
            <p className="text-sm text-muted-foreground">
              {t("apps.noInstances")}
            </p>
          )}
        {applications.data?.instances.map((item) => (
          <button
            type="button"
            key={item.id}
            onClick={() =>
              onNavigate(`/apps/instances/${encodeURIComponent(item.id)}`)
            }
            className="flex w-full items-center justify-between rounded-lg border p-3 text-left hover:bg-muted"
          >
            <span>
              <span className="block text-sm font-medium">{item.name}</span>
              <span className="block text-xs text-muted-foreground">
                {item.templateVersion}
              </span>
            </span>
            <Badge variant="outline">{item.status}</Badge>
          </button>
        ))}
      </CardContent>
    </Card>
  );
}

function WorkspaceOverview({
  host,
  workspace,
  capabilities,
  onNavigate,
}: {
  host?: CoreHost;
  workspace?: JsonRecord;
  capabilities?: JsonRecord;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const system = record(record(capabilities).system);
  const agent = record(record(capabilities).agent);
  const links: Array<[string, string]> = [
    ["monitoring", "core.monitoring"],
    ["terminal", "core.terminal"],
    ["files", "core.files"],
    ["docker", "core.docker"],
    ["diagnostic", "core.aiDiagnosis"],
  ];
  const capabilityMatrix = Array.isArray(capabilities?.capabilityMatrix)
    ? (capabilities.capabilityMatrix as CapabilityMatrixEntry[])
    : undefined;
  const visibleLinks = links.filter(([name]) =>
    hasCapabilityMatrix(
      capabilityMatrix,
      name === "diagnostic" ? "monitoring" : name,
    ),
  );
  const mode = String(
    host?.connectionMode || record(workspace).connectionMode || "agent",
  ).toLowerCase();
  const memory = record(system.memory);
  const disk = Array.isArray(system.disks)
    ? (system.disks[0] as JsonRecord | undefined)
    : undefined;
  const firstIP = Array.isArray(system.ips)
    ? system.ips[0]
    : Array.isArray(host?.addresses)
      ? host?.addresses[0]
      : host?.address;
  const facts: Array<[string, unknown]> = [
    [t("hosts.hostname"), system.hostname || host?.name],
    [t("hosts.os"), system.os || host?.os],
    [t("hosts.kernel"), system.kernel],
    [t("hosts.architecture"), system.architecture],
    [t("core.cpu"), system.cpuModel || system.cpu],
    [t("core.memory"), memory.totalBytes || memory.total_bytes || memory.total],
    [t("docker.size"), disk?.mountpoint || disk?.usage || disk?.percent],
    [t("hosts.lastHeartbeat"), agent.lastHeartbeat],
    ["IP", firstIP],
    ["Agent", agent.version],
  ];
  return (
    <div className="space-y-4">
      <section className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Metric
          icon={Server}
          label={t("core.connectionMode")}
          value={
            mode === "direct" ? t("hosts.directMode") : t("hosts.agentMode")
          }
        />
        <Metric
          icon={Wifi}
          label={t("core.agentState")}
          value={statusLabel(stringValue(agent.status, "unknown"), t)}
        />
        <Metric
          icon={Activity}
          label={t("hosts.hostname")}
          value={stringValue(system.hostname || host?.name)}
        />
        <Metric
          icon={TerminalSquare}
          label={t("hosts.kernel")}
          value={stringValue(system.kernel)}
        />
      </section>
      <Card>
        <CardHeader>
          <CardTitle>{t("core.overview")}</CardTitle>
          <CardDescription>{t("core.realData")}</CardDescription>
        </CardHeader>
        <CardContent>
          <dl className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {facts.map(([label, value]) => (
              <div key={label} className="rounded-lg border bg-muted/20 p-3">
                <dt className="text-xs text-muted-foreground">{label}</dt>
                <dd className="mt-1 truncate text-sm font-medium">
                  {stringValue(value)}
                </dd>
              </div>
            ))}
          </dl>
          <div className="mt-4 flex flex-wrap gap-2">
            {visibleLinks.map(([path, label]) => (
              <Button
                key={path}
                variant="outline"
                onClick={() =>
                  onNavigate(
                    `/hosts/${encodeURIComponent(host?.id || "")}/${path}`,
                  )
                }
              >
                {t(label)}
                <ChevronRight className="h-4 w-4" />
              </Button>
            ))}
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
function Metric({
  icon: Icon,
  label,
  value,
}: {
  icon: typeof Activity;
  label: string;
  value: string;
}) {
  return (
    <Card>
      <CardContent className="flex items-center gap-3 pt-5">
        <Icon className="h-5 w-5 text-primary" />
        <div className="min-w-0">
          <p className="text-xs text-muted-foreground">{label}</p>
          <p className="mt-1 truncate text-sm font-semibold">{value}</p>
        </div>
      </CardContent>
    </Card>
  );
}

export function MonitoringPage({
  hostId: preferredHostId,
  hostReady: requestedHostReady,
  hostReadyMessage: requestedHostReadyMessage,
}: HostReadyProps = {}) {
  const { t } = useI18n();
  const {
    hosts,
    hostId,
    setSelectedHostId,
    capabilities,
    canUseCapability,
    readinessMessage,
    hostAvailabilityState,
    isAdmin,
  } = useCoreHosts(preferredHostId);
  const hostReady = requestedHostReady ?? canUseCapability("monitoring");
  const hostReadyMessage =
    requestedHostReadyMessage || readinessMessage("monitoring");
  const [range, setRange] = useState("realtime");
  const current = useAsync(
    (signal) =>
      hostId
        ? coreApi
            .getMonitorCurrent(hostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId, hostReady, t],
    {
      enabled: Boolean(hostId && hostReady),
      passSignal: true,
      dedupKey: hostId ? `monitor-current:${hostId}` : undefined,
    },
  );
  const history = useAsync(
    (signal) =>
      hostId && range !== "realtime"
        ? v8Api
            .getMonitoringTrends(hostId, {
              query: `?range=${encodeURIComponent(range)}`,
              signal,
            })
            .then((response) => {
              if (response.success !== true)
                throw new Error(t("core.operationFailed"));
              return response;
            })
        : Promise.resolve(undefined),
    [hostId, range, hostReady, t],
    {
      enabled: Boolean(hostId && hostReady && range !== "realtime"),
      passSignal: true,
      dedupKey:
        hostId && range !== "realtime"
          ? `monitor-history:${hostId}:${range}`
          : undefined,
    },
  );
  const overview = useAsync(
    (signal) => v8Api.getMonitoringSummary({ signal }),
    [],
    { passSignal: true, dedupKey: "monitoring-summary" },
  );
  useEffect(() => {
    const timer = window.setInterval(overview.reload, 5000);
    return () => window.clearInterval(timer);
  }, [overview.reload]);
  useTaskPolling({
    enabled: Boolean(hostId && hostReady),
    intervalMs: 10000,
    onPoll: current.reload,
  });
  const sample = current.data?.sample;
  const selectedSummary = overview.data?.hosts.items.find(
    (item) => item.hostId === hostId,
  );
  return (
    <div className="space-y-6">
      <PageHeader
        title={t("nav.monitor.label")}
        description={t("nav.monitor.description")}
        actions={
          <>
            {!preferredHostId && (
              <HostPicker
                hostId={hostId}
                onChange={setSelectedHostId}
                hosts={hosts.data?.hosts || []}
              />
            )}
            <Button
              variant="outline"
              onClick={current.reload}
              disabled={!hostReady}
            >
              <RefreshCw className="h-4 w-4" />
              {t("core.refreshData")}
            </Button>
          </>
        }
      />
      <MonitoringOverviewPanel
        data={overview.data}
        loading={overview.loading}
        error={overview.error}
      />
      <MonitoringSetupCard
        hostId={hostId}
        host={selectedSummary}
        isAdmin={isAdmin}
        hostReady={hostReady}
        onRefresh={overview.reload}
      />
      {!hostReady && (
        <ReadinessNotice
          state={hostAvailabilityState}
          message={hostReadyMessage || t("core.offlineHint")}
        />
      )}
      {current.error && <ErrorCard error={current.error} />}
      <div className="flex flex-wrap gap-2">
        {[
          ["realtime", "core.monitoringRealtime"],
          ["15m", "core.fifteenMinutes"],
          ["1h", "core.oneHour"],
          ["6h", "core.sixHours"],
          ["24h", "core.oneDay"],
          ["7d", "core.sevenDays"],
        ].map(([value, label]) => (
          <Button
            key={value}
            size="sm"
            variant={range === value ? "default" : "outline"}
            onClick={() => setRange(value)}
          >
            {t(label)}
          </Button>
        ))}
      </div>
      {range === "realtime" ? (
        <MonitorSummary sample={sample} />
      ) : (
        <HistoryTable
          points={trendRows(history.data?.points || [])}
          rawPoints={history.data?.points || []}
          loading={history.loading}
          error={history.error}
        />
      )}
    </div>
  );
}

function MonitoringSetupCard({
  hostId,
  host,
  isAdmin,
  hostReady,
  onRefresh,
}: {
  hostId?: string;
  host?: V8MonitoringHost;
  isAdmin: boolean;
  hostReady: boolean;
  onRefresh: () => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [preflight, setPreflight] = useState<V8MonitoringPreflightResult>();
  const [busy, setBusy] = useState(false);
  if (!isAdmin || !hostId || !host || host.monitoringState !== "not_enabled")
    return null;
  const selectedHostId = hostId;
  const mode = host.collectionMode === "direct" ? "direct" : "agent";
  async function runPreflight() {
    setBusy(true);
    try {
      const result = await v8Api.preflightMonitoring(selectedHostId, {
        port: 9100,
        mode,
        enableCAdvisor: false,
      });
      if (result.success !== true) throw new Error(t("core.operationFailed"));
      setPreflight(result);
      if (result.status === "blocked")
        toast(t("monitoring.preflightBlocked"), result.reason || "");
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  async function enableMonitoring() {
    setBusy(true);
    try {
      const result = await v8Api.enableMonitoring(selectedHostId, {
        component: "node_exporter",
        port: 9100,
        mode,
        enableCAdvisor: false,
      });
      if (result.success !== true) throw new Error(t("core.operationFailed"));
      toast(t("monitoring.taskStarted"), String(result.taskId || ""));
      onRefresh();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("monitoring.setupTitle")}</CardTitle>
        <CardDescription>{t("monitoring.setupDescription")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {!hostReady && (
          <p className="text-sm text-muted-foreground">
            {t("monitoring.setupNeedsHost")}
          </p>
        )}
        {preflight && (
          <div className="rounded-lg border bg-muted/20 p-3 text-sm">
            <div className="flex items-center justify-between gap-3">
              <span>{t("monitoring.preflightResult")}</span>
              <Badge
                variant={
                  preflight.status === "pass"
                    ? "success"
                    : preflight.status === "warning"
                      ? "warning"
                      : "danger"
                }
              >
                {preflight.status}
              </Badge>
            </div>
            <ul className="mt-2 space-y-1 text-xs text-muted-foreground">
              {preflight.checks.map((check) => (
                <li key={check.name}>
                  {check.name}: {check.status}
                  {check.detail ? ` — ${check.detail}` : ""}
                </li>
              ))}
            </ul>
          </div>
        )}
        <div className="flex flex-wrap gap-2">
          <Button
            variant="outline"
            onClick={runPreflight}
            disabled={busy || !hostReady}
          >
            <RefreshCw className="h-4 w-4" />
            {t("monitoring.runPreflight")}
          </Button>
          <Button
            onClick={enableMonitoring}
            disabled={
              busy ||
              !hostReady ||
              !preflight?.ready ||
              preflight.status === "blocked"
            }
          >
            <CheckCircle2 className="h-4 w-4" />
            {t("monitoring.enableNodeExporter")}
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}

function MonitoringOverviewPanel({
  data,
  loading,
  error,
}: {
  data?: import("@/api/v8").V8MonitoringSummary;
  loading: boolean;
  error?: Error;
}) {
  const { t } = useI18n();
  const availability =
    data?.availability.state || (loading ? "loading" : "unavailable");
  const hosts = data?.hosts.items || [];
  return (
    <Card>
      <CardHeader className="flex flex-row items-start justify-between gap-4 space-y-0">
        <div>
          <CardTitle>{t("monitoring.overviewTitle")}</CardTitle>
          <CardDescription>
            {t("monitoring.overviewDescription")}
          </CardDescription>
        </div>
        <Badge variant={availability === "available" ? "default" : "outline"}>
          {availability === "available"
            ? t("monitoring.available")
            : availability}
        </Badge>
      </CardHeader>
      <CardContent className="space-y-4">
        {error ? (
          <p className="text-sm text-amber-700">
            {t("monitoring.unavailable")}
          </p>
        ) : null}
        {!error && data?.prometheus.state === "unavailable" ? (
          <p className="text-sm text-amber-700">
            {t("monitoring.prometheusUnavailable")}
          </p>
        ) : null}
        {hosts.length ? (
          <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
            {hosts.slice(0, 6).map((host) => (
              <div
                key={host.hostId}
                className="flex min-w-0 items-center justify-between rounded-lg border p-3"
              >
                <div className="min-w-0">
                  <p className="truncate text-sm font-medium">
                    {host.name || host.hostId}
                  </p>
                  <p className="truncate text-xs text-muted-foreground">
                    {host.address}
                  </p>
                </div>
                <Badge
                  variant={host.status === "online" ? "default" : "outline"}
                >
                  {host.status === "online"
                    ? t("monitoring.online")
                    : t("monitoring.offline")}
                </Badge>
              </div>
            ))}
          </div>
        ) : (
          <p className="text-sm text-muted-foreground">
            {t("monitoring.noHosts")}
          </p>
        )}
      </CardContent>
    </Card>
  );
}

function percentValue(value: unknown) {
  return formatPercent(value, 1);
}
function MonitorSummary({ sample }: { sample?: CoreMonitorSample }) {
  const { t } = useI18n();
  const current = record(sample);
  const cpu = current.cpu;
  const memory = current.memory;
  const disk = arrayValue(current.disk)[0] || {};
  const network = arrayValue(current.network)[0] || {};
  const load = current.load;
  const cpuUsage = record(cpu).usage ?? record(cpu).percent;
  const memoryUsage = record(memory).usage ?? record(memory).percent;
  const diskUsage = disk.usage ?? disk.percent;
  const loadValue =
    record(load).load1 ??
    record(load).one ??
    record(load).average1 ??
    record(load).value;
  const networkValue =
    network.rxRate !== undefined || network.txRate !== undefined
      ? `${formatRate(network.rxRate)} / ${formatRate(network.txRate)}`
      : network.rxBytes !== undefined || network.txBytes !== undefined
        ? `${formatBytes(network.rxBytes)} / ${formatBytes(network.txBytes)}`
        : "—";
  return (
    <section className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <Metric
        icon={Activity}
        label={t("core.cpu")}
        value={percentValue(cpuUsage)}
      />
      <Metric
        icon={Activity}
        label={t("core.memory")}
        value={percentValue(memoryUsage)}
      />
      <Metric
        icon={Activity}
        label={t("docker.size")}
        value={percentValue(diskUsage)}
      />
      <Metric
        icon={Activity}
        label={t("core.systemLoad")}
        value={stringValue(loadValue)}
      />
      <Metric icon={Wifi} label={t("core.networkRxTx")} value={networkValue} />
      <Metric
        icon={Activity}
        label={t("core.uptime")}
        value={formatDuration(current.uptimeSeconds)}
      />
      <Metric
        icon={Activity}
        label={t("core.tcpConnections")}
        value={stringValue(current.tcpConnections)}
      />
      <Metric
        icon={Activity}
        label={t("hosts.lastHeartbeat")}
        value={stringValue(sample?.capturedAt)}
      />
    </section>
  );
}
function trendRows(points: Array<Record<string, unknown>>) {
  const rows = new Map<string, Record<string, unknown>>();
  for (const point of points) {
    const capturedAt = String(point.capturedAt || point.timestamp || "");
    if (!capturedAt) continue;
    const row = rows.get(capturedAt) || { capturedAt };
    const metric = String(point.metric || "");
    if (metric === "cpu") row.cpu = point.value;
    if (metric === "memory") row.memory = point.value;
    if (metric === "disk") row.disk = point.value;
    if (metric === "network_receive") row.networkReceive = point.value;
    if (metric === "network_transmit") row.networkTransmit = point.value;
    rows.set(capturedAt, row);
  }
  return [...rows.values()].sort((left, right) =>
    String(left.capturedAt).localeCompare(String(right.capturedAt)),
  );
}

function HistoryTable({
  points,
  rawPoints,
  loading,
  error,
}: {
  points: Array<Record<string, unknown>>;
  rawPoints: Array<Record<string, unknown>>;
  loading: boolean;
  error?: Error;
}) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("core.monitoringHistory")}</CardTitle>
      </CardHeader>
      <CardContent>
        <MonitoringTrendChart
          points={rawPoints}
          loading={loading}
          title={t("core.monitoringHistory")}
          description={t("core.monitoringTrendDescription")}
        />
        {loading ? (
          <Loading />
        ) : error ? (
          <ErrorCard error={error} />
        ) : !points.length ? (
          <Empty label={t("core.historyUnavailable")} />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("core.createdAt")}</TableHead>
                <TableHead>{t("core.cpu")}</TableHead>
                <TableHead>{t("core.memory")}</TableHead>
                <TableHead>{t("docker.size")}</TableHead>
                <TableHead>{t("core.networkRxTx")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {points.map((point, index) => (
                <TableRow
                  key={String(point.timestamp || point.capturedAt || index)}
                >
                  <TableCell>
                    {formatTimestamp(point.timestamp || point.capturedAt)}
                  </TableCell>
                  <TableCell>{percentValue(point.cpu)}</TableCell>
                  <TableCell>{percentValue(point.memory)}</TableCell>
                  <TableCell>{percentValue(point.disk)}</TableCell>
                  <TableCell>
                    {formatRatePair(
                      point.networkReceive,
                      point.networkTransmit,
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

export function TerminalPage({
  hostId: preferredHostId,
  hostReady: requestedHostReady,
  hostReadyMessage: requestedHostReadyMessage,
}: HostReadyProps = {}) {
  const { t } = useI18n();
  const {
    hosts,
    hostId,
    host,
    setSelectedHostId,
    capabilities,
    canUseCapability,
    readinessMessage,
    hostAvailabilityState,
  } = useCoreHosts(preferredHostId);
  const hostReady = requestedHostReady ?? canUseCapability("terminal");
  const hostReadyMessage =
    requestedHostReadyMessage || readinessMessage("terminal");
  const [output, setOutput] = useState("");
  const [input, setInput] = useState("");
  const [connected, setConnected] = useState(false);
  const [error, setError] = useState("");
  const socketRef = useRef<WebSocket | null>(null);
  const mode = String(host?.connectionMode || "agent");
  function disconnect() {
    socketRef.current?.close();
    socketRef.current = null;
    setConnected(false);
  }
  function connect() {
    if (!hostId || !hostReady) return;
    disconnect();
    setError("");
    const socket = new WebSocket(wsURL(coreApi.terminalURL(hostId, mode)));
    socketRef.current = socket;
    socket.onopen = () => {
      setConnected(true);
      setOutput(
        (value) => `${value}${value ? "\n" : ""}[${t("core.connected")}]`,
      );
    };
    socket.onmessage = (event) => {
      try {
        const message = record(JSON.parse(event.data));
        const terminalOutput = terminalOutputFromFrame(message);
        if (terminalOutput !== undefined)
          setOutput((value) => value + terminalOutput);
        else if (message.type === "error")
          setError(stringValue(message.error, t("core.sessionFailed")));
      } catch {
        setOutput((value) => value + event.data);
      }
    };
    socket.onerror = () => setError(t("core.sessionFailed"));
    socket.onclose = () => setConnected(false);
  }
  function send(event: FormEvent) {
    event.preventDefault();
    if (!socketRef.current || socketRef.current.readyState !== WebSocket.OPEN)
      return;
    socketRef.current.send(
      JSON.stringify({ type: "input", data: normalizeTerminalInput(input) }),
    );
    setInput("");
  }
  useEffect(() => () => disconnect(), []);
  return (
    <div className="space-y-6">
      <PageHeader
        title={t("nav.terminal.label")}
        description={t("nav.terminal.description")}
        actions={
          <>
            {!preferredHostId && (
              <HostPicker
                hostId={hostId}
                onChange={setSelectedHostId}
                hosts={hosts.data?.hosts || []}
              />
            )}
            <Button
              onClick={connect}
              disabled={!hostId || !hostReady || connected}
            >
              <Wifi className="h-4 w-4" />
              {t("core.connect")}
            </Button>
            <Button
              variant="outline"
              onClick={disconnect}
              disabled={!connected}
            >
              <XCircle className="h-4 w-4" />
              {t("core.disconnect")}
            </Button>
          </>
        }
      />
      {!hostReady && (
        <ReadinessNotice
          state={hostAvailabilityState}
          message={hostReadyMessage || t("core.offlineHint")}
        />
      )}
      {error && <ErrorCard error={new Error(error)} />}
      <Card>
        <CardHeader>
          <CardTitle>{t("core.terminalOutput")}</CardTitle>
          <CardDescription>{t("core.currentCoreDescription")}</CardDescription>
        </CardHeader>
        <CardContent>
          <pre className="min-h-72 overflow-auto rounded-lg bg-slate-950 p-4 text-xs leading-6 text-slate-200">
            {output || t("core.terminalPlaceholder")}
          </pre>
          <form className="mt-4 flex gap-2" onSubmit={send}>
            <input
              value={input}
              onChange={(event) => setInput(event.target.value)}
              placeholder={t("core.terminalPlaceholder")}
              className="h-10 flex-1 rounded-md border bg-background px-3 text-sm"
              disabled={!connected}
            />
            <Button type="submit" disabled={!connected || !input}>
              {t("core.send")}
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}

type FileEntry = {
  name?: string;
  path?: string;
  directory?: boolean;
  size?: number;
  modifiedAt?: string;
  permissions?: string;
  owner?: string;
};
export function FilesPage({
  hostId: preferredHostId,
  hostReady: requestedHostReady,
  hostReadyMessage: requestedHostReadyMessage,
}: HostReadyProps = {}) {
  const { t } = useI18n();
  const {
    hosts,
    hostId,
    host,
    setSelectedHostId,
    capabilities,
    canUseCapability,
    readinessMessage,
    hostAvailabilityState,
  } = useCoreHosts(preferredHostId);
  const hostReady = requestedHostReady ?? canUseCapability("files");
  const hostReadyMessage =
    requestedHostReadyMessage || readinessMessage("files");
  const [socket, setSocket] = useState<WebSocket | null>(null);
  const [entries, setEntries] = useState<FileEntry[]>([]);
  const [roots, setRoots] = useState<string[]>([]);
  const [path, setPath] = useState("");
  const [error, setError] = useState("");
  const [pendingDelete, setPendingDelete] = useState<FileEntry | null>(null);
  const mode = String(host?.connectionMode || "agent");
  function send(request: JsonRecord) {
    if (hostReady && socket?.readyState === WebSocket.OPEN)
      socket.send(JSON.stringify({ type: "file", request }));
  }
  function openPath(value: string) {
    if (!hostReady) return;
    setPath(value);
    setEntries([]);
    send({ action: "list", path: value });
  }
  function connect() {
    if (!hostId || !hostReady) return;
    socket?.close();
    const next = new WebSocket(wsURL(coreApi.fileURL(hostId, mode)));
    next.onopen = () =>
      next.send(
        JSON.stringify({ type: "file", request: { action: "drives" } }),
      );
    next.onerror = () => setError(t("core.sessionFailed"));
    next.onclose = () => setSocket(null);
    next.onmessage = (event) => {
      try {
        const message = record(JSON.parse(event.data));
        if (message.type === "opened")
          next.send(
            JSON.stringify({ type: "file", request: { action: "drives" } }),
          );
        if (message.type === "error")
          setError(stringValue(message.error, t("core.operationFailed")));
        if (message.type === "data") {
          if (
            Array.isArray(message.payload) &&
            message.payload.every((item) => typeof item === "string")
          ) {
            const values = message.payload as string[];
            setRoots(values);
            if (values[0]) {
              setPath(values[0]);
              next.send(
                JSON.stringify({
                  type: "file",
                  request: { action: "list", path: values[0] },
                }),
              );
            }
          } else if (Array.isArray(message.payload))
            setEntries(message.payload as FileEntry[]);
        }
      } catch {
        setError(t("core.serverResponse"));
      }
    };
    setSocket(next);
  }
  useEffect(() => () => socket?.close(), [socket]);
  const parent =
    path.replace(/[\\/]+$/, "").replace(/[\\/][^\\/]+$/, "") ||
    roots[0] ||
    path;
  return (
    <div className="space-y-6">
      <PageHeader
        title={t("nav.files.label")}
        description={t("nav.files.description")}
        actions={
          <>
            {!preferredHostId && (
              <HostPicker
                hostId={hostId}
                onChange={setSelectedHostId}
                hosts={hosts.data?.hosts || []}
              />
            )}
            <Button onClick={connect} disabled={!hostId || !hostReady}>
              <FolderOpen className="h-4 w-4" />
              {t("core.connect")}
            </Button>
            <Button
              variant="outline"
              onClick={() => openPath(path)}
              disabled={!path || !hostReady}
            >
              <RefreshCw className="h-4 w-4" />
              {t("core.refreshData")}
            </Button>
          </>
        }
      />
      {!hostReady && (
        <ReadinessNotice
          state={hostAvailabilityState}
          message={hostReadyMessage || t("core.offlineHint")}
        />
      )}
      {error && <ErrorCard error={new Error(error)} />}
      <Card>
        <CardHeader>
          <CardTitle>{t("core.filePath")}</CardTitle>
          <CardDescription>{path || t("core.disconnected")}</CardDescription>
        </CardHeader>
        <CardContent>
          <div className="mb-4 flex gap-2">
            <Button
              size="sm"
              variant="outline"
              onClick={() => openPath(parent)}
              disabled={!path || parent === path || !hostReady}
            >
              {t("core.up")}
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={!hostReady || !socket}
              onClick={() => {
                const name = `new-folder-${Date.now()}`;
                if (name)
                  send({
                    action: "mkdir",
                    path: `${path.replace(/[\\/]$/, "")}/${name}`,
                  });
              }}
            >
              {t("core.newFolder")}
            </Button>
          </div>
          {!entries.length ? (
            <Empty
              label={path ? t("core.emptyDirectory") : t("core.connect")}
            />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("core.filePath")}</TableHead>
                  <TableHead>{t("docker.size")}</TableHead>
                  <TableHead>{t("core.createdAt")}</TableHead>
                  <TableHead>{t("core.actions")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {entries.map((entry) => (
                  <TableRow key={entry.path || entry.name}>
                    <TableCell>
                      <button
                        type="button"
                        className="flex items-center gap-2 font-medium"
                        onClick={() =>
                          entry.directory && openPath(entry.path || "")
                        }
                      >
                        {entry.directory ? (
                          <Folder className="h-4 w-4 text-primary" />
                        ) : (
                          <File className="h-4 w-4" />
                        )}
                        {entry.name}
                      </button>
                    </TableCell>
                    <TableCell>
                      {entry.directory ? "—" : `${numberValue(entry.size)} B`}
                    </TableCell>
                    <TableCell>{stringValue(entry.modifiedAt)}</TableCell>
                    <TableCell>
                      <div className="flex gap-1">
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={!hostReady || !socket}
                          onClick={() => {
                            if (entry.name && entry.path)
                              send({
                                action: "rename",
                                path: entry.path,
                                target: `${path.replace(/[\\/]$/, "")}/${entry.name}`,
                              });
                          }}
                        >
                          {t("core.rename")}
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={!hostReady || !socket}
                          onClick={() => setPendingDelete(entry)}
                        >
                          <Trash2 className="h-4 w-4" />
                          {t("core.remove")}
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      <Dialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => !open && setPendingDelete(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>{t("core.confirmRemove")}</DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingDelete(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              disabled={!hostReady || !socket}
              onClick={() => {
                if (pendingDelete?.path)
                  send({
                    action: pendingDelete.directory ? "rmdir" : "delete",
                    path: pendingDelete.path,
                  });
                setPendingDelete(null);
              }}
            >
              {t("core.remove")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export function OperationsPage({
  hostId: preferredHostId,
  hostReady: requestedHostReady,
  hostReadyMessage: requestedHostReadyMessage,
  area = "processes",
}: HostReadyProps & { area?: string }) {
  const { t } = useI18n();
  const {
    hosts,
    hostId,
    setSelectedHostId,
    capabilities,
    canUseCapability,
    readinessMessage,
    hostAvailabilityState,
  } = useCoreHosts(preferredHostId);
  const operationCapability =
    area === "processes"
      ? "processes"
      : area === "ports"
        ? "network"
        : area === "cron"
          ? "cron"
          : area === "network"
            ? "network"
            : area === "website"
              ? "website"
              : "database";
  const hostReady = requestedHostReady ?? canUseCapability(operationCapability);
  const hostReadyMessage =
    requestedHostReadyMessage || readinessMessage(operationCapability);
  const [output, setOutput] = useState("");
  const [search, setSearch] = useState("");
  const [pending, setPending] = useState<JsonRecord | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<unknown>();
  async function run(action: string, extra: JsonRecord = {}) {
    if (!hostId) return false;
    if (!hostReady) {
      setError(new Error(hostReadyMessage || t("core.offlineHint")));
      return false;
    }
    setLoading(true);
    setError(undefined);
    try {
      const response = await coreApi.runOperation(hostId, area, {
        area,
        action,
        ...extra,
      });
      if (!operationResponseSucceeded(record(response), area, action)) {
        throw new Error(t("core.operationFailed"));
      }
      const result = record(response.result);
      const value = result.output ?? result.Output ?? response.task ?? response;
      setOutput(
        typeof value === "string" ? value : JSON.stringify(value, null, 2),
      );
      return true;
    } catch (value) {
      setError(value);
      return false;
    } finally {
      setLoading(false);
    }
  }
  const filtered = output
    .split("\n")
    .filter(
      (line) => !search || line.toLowerCase().includes(search.toLowerCase()),
    )
    .join("\n");
  const title =
    area === "processes"
      ? t("nav.processes.label")
      : area === "ports"
        ? t("nav.ports.label")
        : area === "cron"
          ? t("nav.cron.label")
          : area === "network"
            ? t("nav.network.label")
            : area === "website"
              ? t("nav.websites.label")
              : t("nav.database.label");
  return (
    <div className="space-y-6">
      <PageHeader
        title={title}
        description={t("core.currentCoreDescription")}
        actions={
          <>
            {!preferredHostId && (
              <HostPicker
                hostId={hostId}
                onChange={setSelectedHostId}
                hosts={hosts.data?.hosts || []}
              />
            )}
            <Button
              variant="outline"
              onClick={() =>
                run(
                  area === "processes" || area === "ports" || area === "cron"
                    ? "list"
                    : "status",
                )
              }
              disabled={!hostId || !hostReady || loading}
            >
              <RefreshCw className="h-4 w-4" />
              {t("core.refreshData")}
            </Button>
          </>
        }
      />
      {!hostReady && (
        <ReadinessNotice
          state={hostAvailabilityState}
          message={hostReadyMessage || t("core.offlineHint")}
        />
      )}
      {Boolean(error) && <ErrorCard error={error} />}
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <CardTitle>{t("core.list")}</CardTitle>
              <CardDescription>
                {t("core.realData")} · {t("common.permission")} +{" "}
                {t("common.audit")}
              </CardDescription>
            </div>
            <div className="flex gap-2">
              <input
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                placeholder={t("core.search")}
                className="h-9 rounded-md border bg-background px-3 text-sm"
              />
              {area === "processes" && (
                <Button
                  size="sm"
                  variant="destructive"
                  disabled={!hostReady}
                  onClick={() => setPending({ action: "terminate" })}
                >
                  {t("core.danger")}
                </Button>
              )}
            </div>
          </div>
        </CardHeader>
        <CardContent>
          <pre className="min-h-56 whitespace-pre-wrap rounded-lg bg-muted/40 p-4 text-sm">
            {loading ? t("core.loading") : filtered || t("core.noData")}
          </pre>
        </CardContent>
      </Card>
      <Dialog
        open={Boolean(pending)}
        onOpenChange={(open) => !open && setPending(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>
              {t("core.danger")}：{t("core.permissionDenied")}。
            </DialogDescription>
          </DialogHeader>
          <input
            type="number"
            placeholder={t("core.pid")}
            className="h-10 rounded-md border bg-background px-3 text-sm"
            onChange={(event) =>
              setPending((value) => ({
                ...(value || {}),
                pid: Number(event.target.value),
              }))
            }
          />
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPending(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              disabled={!hostReady || !numberValue(pending?.pid) || loading}
              onClick={async () => {
                const completed = await run("terminate", {
                  pid: numberValue(pending?.pid),
                  confirm: true,
                });
                if (completed) setPending(null);
              }}
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export function TransfersPage({
  hostId,
  hostReady: requestedHostReady,
  hostReadyMessage: requestedHostReadyMessage,
}: HostReadyProps = {}) {
  const { t } = useI18n();
  const {
    hosts,
    hostId: selectedHostId,
    setSelectedHostId,
    capabilities,
    canUseCapability,
    readinessMessage,
    hostAvailabilityState,
  } = useCoreHosts(hostId);
  const hostReady = requestedHostReady ?? canUseCapability("files");
  const hostReadyMessage =
    requestedHostReadyMessage || readinessMessage("files");
  const transfers = useAsync(
    (signal) =>
      coreApi
        .listTransfers({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "core-transfers" },
  );
  const [sourcePath, setSourcePath] = useState("");
  const [destinationPath, setDestinationPath] = useState("");
  const [destinationHostId, setDestinationHostId] = useState("");
  const [message, setMessage] = useState("");
  async function create(event: FormEvent) {
    event.preventDefault();
    if (!hostReady) {
      setMessage(hostReadyMessage || t("core.offlineHint"));
      return;
    }
    if (
      !selectedHostId ||
      !destinationHostId ||
      !sourcePath ||
      !destinationPath
    )
      return;
    try {
      requireSuccess(
        await coreApi.createTransfer({
          sourceHostId: selectedHostId,
          destinationHostId,
          sourcePath,
          destinationPath,
        }),
        t("core.operationFailed"),
      );
      setMessage(t("core.operationSuccess"));
      transfers.reload();
    } catch (error) {
      setMessage(errorMessage(error, t));
    }
  }
  return (
    <div className="space-y-6">
      <PageHeader
        title={t("nav.transfers.label")}
        description={t("nav.transfers.description")}
        actions={
          <>
            {!hostId && (
              <HostPicker
                hostId={selectedHostId}
                onChange={setSelectedHostId}
                hosts={hosts.data?.hosts || []}
              />
            )}
          </>
        }
      />
      {!hostReady && (
        <ReadinessNotice
          state={hostAvailabilityState}
          message={hostReadyMessage || t("core.offlineHint")}
        />
      )}
      <Card>
        <CardHeader>
          <CardTitle>{t("core.create")}</CardTitle>
        </CardHeader>
        <CardContent>
          <form className="grid gap-3 md:grid-cols-4" onSubmit={create}>
            <input
              value={sourcePath}
              onChange={(event) => setSourcePath(event.target.value)}
              placeholder={t("core.filePath")}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            />
            <select
              value={destinationHostId}
              onChange={(event) => setDestinationHostId(event.target.value)}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("core.select")}</option>
              {hosts.data?.hosts.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name || item.address}
                </option>
              ))}
            </select>
            <input
              value={destinationPath}
              onChange={(event) => setDestinationPath(event.target.value)}
              placeholder={t("core.filePath")}
              className="h-10 rounded-md border bg-background px-3 py-2 text-sm"
            />
            <Button type="submit" disabled={!hostReady}>
              {t("core.create")}
            </Button>
          </form>
          {message && (
            <p className="mt-3 text-sm text-muted-foreground">{message}</p>
          )}
        </CardContent>
      </Card>
      <ListCard
        title={t("core.list")}
        loading={transfers.loading}
        error={transfers.error}
        items={responseItems(transfers.data, "tasks")}
        columns={[
          {
            label: t("core.createdAt"),
            value: (item) => item.createdAt || item.time,
          },
          { label: t("common.status"), value: (item) => item.status },
          {
            label: t("core.filePath"),
            value: (item) => item.sourcePath || item.destinationPath,
          },
        ]}
      />
    </div>
  );
}

export function TasksPage() {
  const { t } = useI18n();
  const tasks = useAsync(() => coreApi.listTasks(), []);
  const [selected, setSelected] = useState<string>("");
  const detail = useAsync(
    () => (selected ? coreApi.getTask(selected) : Promise.resolve(undefined)),
    [selected],
  );
  const logs = useAsync(
    () =>
      selected ? coreApi.getTaskLogs(selected) : Promise.resolve(undefined),
    [selected],
  );
  const detailView = taskDetailView(selected, detail.error, logs.error);
  return (
    <div className="space-y-6">
      <PageHeader
        title={t("nav.tasks.label")}
        description={t("nav.tasks.description")}
        actions={
          <Button variant="outline" onClick={tasks.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        }
      />
      <div className="grid gap-4 lg:grid-cols-[1fr_1.2fr]">
        <Card>
          <CardHeader>
            <CardTitle>{t("core.list")}</CardTitle>
          </CardHeader>
          <CardContent>
            {tasks.error ? (
              <ErrorCard error={tasks.error} />
            ) : (
              <>
                <Table>
                  <TableBody>
                    {responseItems(tasks.data, "tasks").map((item, index) => {
                      const id = stringValue(item.id, String(index));
                      return (
                        <TableRow
                          key={id}
                          className="cursor-pointer"
                          onClick={() => setSelected(id)}
                        >
                          <TableCell>
                            {stringValue(item.name || item.source || id)}
                          </TableCell>
                          <TableCell>
                            <Badge
                              variant={statusVariant(stringValue(item.status))}
                            >
                              {statusLabel(stringValue(item.status), t)}
                            </Badge>
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
                {tasks.loading && <Loading />}
                {!tasks.loading &&
                  !responseItems(tasks.data, "tasks").length && (
                    <Empty label={t("core.noData")} />
                  )}
              </>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>{t("core.serverResponse")}</CardTitle>
          </CardHeader>
          <CardContent>
            {detailView === "error" ? (
              <ErrorCard error={detail.error || logs.error} />
            ) : (
              <pre className="max-h-96 overflow-auto whitespace-pre-wrap text-xs">
                {detailView === "select"
                  ? t("core.select")
                  : detail.loading || logs.loading
                    ? t("core.loading")
                    : JSON.stringify(
                        { task: detail.data?.task, logs: logs.data?.logs },
                        null,
                        2,
                      )}
              </pre>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

export function AuditPage() {
  const { t } = useI18n();
  const audit = useAsync(() => coreApi.listAudit(), []);
  const events = responseItems(audit.data, "events");
  return (
    <div className="space-y-6">
      <PageHeader
        title={t("nav.audit.label")}
        description={t("nav.audit.description")}
        actions={
          <Button variant="outline" onClick={audit.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        }
      />
      <Card>
        <CardContent className="pt-5">
          {audit.loading ? (
            <Loading />
          ) : audit.error ? (
            <ErrorCard error={audit.error} />
          ) : !events.length ? (
            <Empty label={t("core.noData")} />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("core.createdAt")}</TableHead>
                  <TableHead>{t("core.user")}</TableHead>
                  <TableHead>{t("core.actions")}</TableHead>
                  <TableHead>{t("common.status")}</TableHead>
                  <TableHead>{t("core.serverResponse")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {events.map((item, index) => (
                  <TableRow key={String(item.id || index)}>
                    <TableCell>
                      {stringValue(item.createdAt || item.time)}
                    </TableCell>
                    <TableCell>
                      {stringValue(item.userId || item.username)}
                    </TableCell>
                    <TableCell>{stringValue(item.action)}</TableCell>
                    <TableCell>
                      {statusLabel(stringValue(item.outcome || item.status), t)}
                    </TableCell>
                    <TableCell className="max-w-md truncate">
                      {stringValue(item.message)}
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

export function UsersPage() {
  const { t } = useI18n();
  const users = useAsync(() => coreApi.listUsers(), []);
  const hosts = useAsync(() => coreApi.listHosts(), []);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [role, setRole] = useState("member");
  const [message, setMessage] = useState("");
  async function create(event: FormEvent) {
    event.preventDefault();
    try {
      await coreApi.createUser({ username, password, role });
      setPassword("");
      setUsername("");
      setMessage(t("core.userCreated"));
      users.reload();
    } catch (error) {
      setMessage(errorMessage(error, t));
    }
  }
  return (
    <div className="space-y-6">
      <PageHeader
        title={t("nav.users.label")}
        description={t("nav.users.description")}
      />
      <Card>
        <CardHeader>
          <CardTitle>{t("core.create")}</CardTitle>
          <CardDescription>{t("core.permissionDenied")}</CardDescription>
        </CardHeader>
        <CardContent>
          <form className="grid gap-3 md:grid-cols-4" onSubmit={create}>
            <input
              required
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              placeholder={t("core.user")}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            />
            <input
              required
              type="password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              placeholder="••••••••"
              autoComplete="new-password"
              className="h-10 rounded-md border bg-background px-3 text-sm"
            />
            <select
              value={role}
              onChange={(event) => setRole(event.target.value)}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="member">{t("core.member")}</option>
              <option value="admin">{t("core.admin")}</option>
            </select>
            <Button type="submit">{t("core.create")}</Button>
          </form>
          {message && (
            <p className="mt-3 text-sm text-muted-foreground">{message}</p>
          )}
        </CardContent>
      </Card>
      <ListCard
        title={t("core.list")}
        loading={users.loading}
        error={users.error}
        items={responseItems(users.data, "users")}
        columns={[
          {
            label: t("core.user"),
            value: (item) => item.username || item.name,
          },
          { label: t("core.role"), value: (item) => item.role },
          { label: t("common.status"), value: (item) => item.status },
          {
            label: t("core.lastSeen"),
            value: (item) =>
              item.lastSeen ||
              item.updatedAt ||
              (hosts.data ? t("core.noData") : t("core.loading")),
          },
        ]}
      />
    </div>
  );
}

export type SettingsSection =
  "general" | "appearance" | "runtime" | "agent" | "ai";

export function SettingsPage({
  section = "general",
}: { section?: SettingsSection } = {}) {
  const { t, language, setLanguage } = useI18n();
  const { toast } = useToast();
  const { mode, setMode } = useTheme();
  const settings = useAsync(() => coreApi.getSettings(), []);
  const features = useAsync(() => coreApi.getFeatures(), []);
  const runtime = useAsync(getRuntimeManifest, []);
  const agentContext = useCoreHosts();
  const [value, setValue] = useState<JsonRecord>({});
  useEffect(() => {
    if (settings.data?.settings) setValue(settings.data.settings);
  }, [settings.data]);
  const settingFields = [
    { key: "defaultDir", label: t("core.settingDefaultDir"), type: "text" },
    {
      key: "terminalFontSize",
      label: t("core.settingTerminalFontSize"),
      type: "number",
      min: 12,
      max: 20,
      step: 1,
    },
    {
      key: "toastDuration",
      label: t("core.settingToastDuration"),
      type: "number",
      min: 1000,
      max: 60000,
      step: 100,
    },
    {
      key: "monitorInterval",
      label: t("core.settingMonitorInterval"),
      type: "number",
      min: 5000,
      max: 120000,
      step: 1000,
    },
    {
      key: "monitorSampleIntervalSeconds",
      label: t("core.settingMonitorSampleInterval"),
      type: "number",
      min: 30,
      max: 3600,
      step: 1,
    },
    {
      key: "monitorRetentionDays",
      label: t("core.settingMonitorRetentionDays"),
      type: "number",
      min: 1,
      max: 90,
      step: 1,
    },
    {
      key: "monitorMaxConcurrency",
      label: t("core.settingMonitorMaxConcurrency"),
      type: "number",
      min: 1,
      max: 20,
      step: 1,
    },
    {
      key: "alertHistoryRetentionDays",
      label: t("core.settingAlertHistoryRetentionDays"),
      type: "number",
      min: 1,
      max: 365,
      step: 1,
    },
    {
      key: "notificationHistoryRetentionDays",
      label: t("core.settingNotificationHistoryRetentionDays"),
      type: "number",
      min: 1,
      max: 365,
      step: 1,
    },
    {
      key: "softwareTaskMaxConcurrency",
      label: t("core.settingSoftwareTaskMaxConcurrency"),
      type: "number",
      min: 1,
      max: 10,
      step: 1,
    },
    {
      key: "softwareTaskTimeoutSeconds",
      label: t("core.settingSoftwareTaskTimeout"),
      type: "number",
      min: 60,
      max: 7200,
      step: 1,
    },
    {
      key: "softwareTaskRetentionDays",
      label: t("core.settingSoftwareTaskRetentionDays"),
      type: "number",
      min: 1,
      max: 365,
      step: 1,
    },
    {
      key: "softwareTaskLogRetentionDays",
      label: t("core.settingSoftwareTaskLogRetentionDays"),
      type: "number",
      min: 1,
      max: 365,
      step: 1,
    },
  ] as const;
  const validSettings = settingFields.every((field) => {
    const raw = value[field.key];
    if (field.type === "text") return typeof raw === "string" && raw.trim();
    const number = typeof raw === "number" ? raw : Number(raw);
    return (
      Number.isInteger(number) && number >= field.min && number <= field.max
    );
  });
  const visibleFields =
    section === "general"
      ? settingFields.filter((field) =>
          ["defaultDir", "toastDuration"].includes(field.key),
        )
      : section === "agent"
        ? settingFields.filter((field) =>
            [
              "terminalFontSize",
              "softwareTaskMaxConcurrency",
              "softwareTaskTimeoutSeconds",
              "softwareTaskRetentionDays",
              "softwareTaskLogRetentionDays",
            ].includes(field.key),
          )
        : section === "runtime"
          ? settingFields.filter((field) =>
              [
                "monitorInterval",
                "monitorSampleIntervalSeconds",
                "monitorRetentionDays",
                "monitorMaxConcurrency",
                "alertHistoryRetentionDays",
                "notificationHistoryRetentionDays",
              ].includes(field.key),
            )
          : [];
  const settingsSections: Array<{ key: SettingsSection; label: string }> = [
    { key: "general", label: t("settings.sections.general") },
    { key: "appearance", label: t("settings.sections.appearance") },
    { key: "runtime", label: t("settings.sections.runtime") },
    { key: "agent", label: t("settings.sections.agent") },
    { key: "ai", label: t("settings.sections.ai") },
  ];
  const runtimeState = runtime.data
    ? compareRuntimeContract(runtime.data)
    : undefined;
  const runtimeStatusLabel = runtimeState
    ? (
        {
          aligned: t("settings.runtimeStatusAligned"),
          mismatch: t("settings.runtimeStatusMismatch"),
          unavailable: t("settings.runtimeStatusUnavailable"),
          development: t("settings.runtimeStatusDevelopment"),
        } as const
      )[runtimeState.status]
    : t("common.loading");
  const capabilityGroups = new Map<
    string,
    ReturnType<typeof capabilityEntries>
  >();
  for (const entry of capabilityEntries(
    (features.data?.features || {}) as Record<string, unknown>,
    t,
  )) {
    const group = capabilityGroups.get(entry.metadata.category) || [];
    group.push(entry);
    capabilityGroups.set(entry.metadata.category, group);
  }
  async function save() {
    if (!validSettings) {
      toast(t("errors.invalidRequest"));
      return;
    }
    try {
      const payload = Object.fromEntries(
        settingFields.map((field) => [
          field.key,
          field.type === "text"
            ? String(value[field.key] || "")
            : Number(value[field.key]),
        ]),
      );
      const response = await coreApi.saveSettings(payload);
      if (
        response &&
        typeof response === "object" &&
        "success" in response &&
        response.success === false
      )
        throw new Error(t("core.operationFailed"));
      toast(t("core.saveSuccess"));
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }
  return (
    <div className="space-y-6">
      <PageHeader
        title={t(`settings.sections.${section}`)}
        description={t(`settings.sectionDescriptions.${section}`)}
        actions={
          ["general", "runtime", "agent"].includes(section) && (
            <Button
              onClick={save}
              disabled={settings.loading || !settings.data}
            >
              <CheckCircle2 className="h-4 w-4" />
              {t("core.save")}
            </Button>
          )
        }
      />
      <nav
        aria-label={t("settings.navigation")}
        className="flex flex-wrap gap-2 rounded-xl border bg-card p-2"
      >
        {settingsSections.map((item) => (
          <a
            key={item.key}
            href={appPath(`/settings/${item.key}`)}
            className={`rounded-lg px-3 py-2 text-sm ${section === item.key ? "bg-accent font-medium text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`}
          >
            {item.label}
          </a>
        ))}
      </nav>
      {settings.error && <ErrorCard error={settings.error} />}
      {section === "general" && (
        <Card>
          <CardHeader>
            <CardTitle>{t("settings.generalSettings")}</CardTitle>
            <CardDescription>
              {t("settings.generalSettingsDescription")}
            </CardDescription>
          </CardHeader>
          <CardContent className="grid gap-4 md:grid-cols-2">
            {visibleFields.map((field) => (
              <SettingsField
                key={field.key}
                field={field}
                value={value}
                onChange={setValue}
              />
            ))}
          </CardContent>
        </Card>
      )}
      {section === "appearance" && (
        <Card>
          <CardHeader>
            <CardTitle>{t("settings.appearanceSettings")}</CardTitle>
            <CardDescription>
              {t("settings.appearanceSettingsDescription")}
            </CardDescription>
          </CardHeader>
          <CardContent className="grid gap-4 md:grid-cols-2">
            <label className="space-y-1 text-sm">
              <span className="text-muted-foreground">
                {t("core.themeMode")}
              </span>
              <select
                value={mode}
                onChange={(event) => setMode(event.target.value as ThemeMode)}
                className="h-10 w-full rounded-md border bg-background px-3"
              >
                <option value="system">{t("core.themeSystem")}</option>
                <option value="light">{t("core.themeLight")}</option>
                <option value="dark">{t("core.themeDark")}</option>
              </select>
            </label>
            <label className="space-y-1 text-sm">
              <span className="text-muted-foreground">
                {t("core.interfaceLanguage")}
              </span>
              <select
                value={language}
                onChange={(event) =>
                  setLanguage(event.target.value as "zh-CN" | "en-US")
                }
                className="h-10 w-full rounded-md border bg-background px-3"
              >
                <option value="zh-CN">{t("core.languageZh")}</option>
                <option value="en-US">{t("core.languageEn")}</option>
              </select>
            </label>
          </CardContent>
        </Card>
      )}
      {section === "runtime" && (
        <>
          <Card>
            <CardHeader>
              <CardTitle>{t("settings.runtimeTitle")}</CardTitle>
              <CardDescription>
                {t("settings.runtimeDescription")}
              </CardDescription>
            </CardHeader>
            <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              <SettingsInfoItem
                label={t("settings.version")}
                value={runtime.data?.version || "—"}
              />
              <SettingsInfoItem
                label={t("settings.commit")}
                value={runtime.data?.commit || "—"}
                mono
              />
              <SettingsInfoItem
                label={t("settings.frontendHash")}
                value={
                  runtime.data?.builtFrontendHash ||
                  runtime.data?.frontendHash ||
                  "—"
                }
                mono
              />
              <SettingsInfoItem
                label={t("settings.contractHash")}
                value={
                  runtimeState?.backendHash ||
                  runtime.data?.apiContractHash ||
                  "—"
                }
                mono
              />
              <SettingsInfoItem
                label={t("settings.runtimeStatus")}
                value={runtimeStatusLabel}
              />
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>{t("settings.capabilityGroups")}</CardTitle>
              <CardDescription>
                {t("core.runtimeCapabilitiesDescription")}
              </CardDescription>
            </CardHeader>
            <CardContent>
              {features.loading ? (
                <Loading />
              ) : features.error ? (
                <ErrorCard error={features.error} />
              ) : (
                <div className="space-y-6">
                  {[...capabilityGroups.entries()].map(
                    ([category, entries]) => (
                      <section key={category}>
                        <h2 className="mb-3 text-sm font-semibold">
                          {capabilityCategoryLabel(
                            category as Parameters<
                              typeof capabilityCategoryLabel
                            >[0],
                            t,
                          )}
                        </h2>
                        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                          {entries.map(({ key, name, metadata, state }) => (
                            <div
                              key={key}
                              className="rounded-lg border bg-muted/20 p-3"
                            >
                              <p className="text-sm font-medium">{name}</p>
                              <p className="mt-1 text-xs text-muted-foreground">
                                {t(metadata.description)}
                              </p>
                              <Badge
                                className="mt-2"
                                variant={
                                  state === "enabled"
                                    ? "success"
                                    : state === "unavailable"
                                      ? "secondary"
                                      : "warning"
                                }
                              >
                                {capabilityStateLabel(state, t)}
                              </Badge>
                            </div>
                          ))}
                        </div>
                      </section>
                    ),
                  )}
                </div>
              )}
            </CardContent>
          </Card>
          <SettingsFieldsCard
            fields={visibleFields}
            value={value}
            onChange={setValue}
          />
          <MonitoringSettingsCard />
        </>
      )}
      {section === "agent" && (
        <>
          <Card>
            <CardHeader>
              <CardTitle>{t("settings.agentTitle")}</CardTitle>
              <CardDescription>
                {t("settings.agentDescription")}
              </CardDescription>
            </CardHeader>
            <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              <SettingsInfoItem
                label={t("settings.currentHost")}
                value={
                  agentContext.host?.name ||
                  agentContext.host?.address ||
                  t("settings.noAgentHost")
                }
              />
              <SettingsInfoItem
                label={t("settings.agentStatus")}
                value={statusLabel(
                  agentContext.capabilities.data?.agent?.status,
                  t,
                )}
              />
              <SettingsInfoItem
                label={t("settings.agentVersion")}
                value={agentContext.capabilities.data?.agent?.version || "—"}
              />
              <SettingsInfoItem label={t("settings.protocol")} value="V8" />
              <SettingsInfoItem
                label={t("settings.connectionInfo")}
                value={
                  agentContext.host
                    ? `${agentContext.host.address}:${agentContext.host.sshPort || 22} · ${String(agentContext.host.connectionMode || "agent")}`
                    : t("settings.noAgentData")
                }
                mono
              />
              <SettingsInfoItem
                label={t("settings.capabilitySummary")}
                value={
                  agentContext.capabilities.data?.agent?.capabilities?.length
                    ? String(
                        agentContext.capabilities.data.agent.capabilities
                          .length,
                      )
                    : "—"
                }
              />
            </CardContent>
          </Card>
          <SettingsFieldsCard
            fields={visibleFields}
            value={value}
            onChange={setValue}
          />
        </>
      )}
      {section === "ai" && (
        <Card>
          <CardHeader>
            <CardTitle>{t("settings.aiTitle")}</CardTitle>
            <CardDescription>{t("settings.aiDescription")}</CardDescription>
          </CardHeader>
        </Card>
      )}
    </div>
  );
}

function formatRatePair(receive: unknown, transmit: unknown) {
  const rx = Number(receive);
  const tx = Number(transmit);
  if (!Number.isFinite(rx) && !Number.isFinite(tx)) return "—";
  return `${formatRate(rx)} / ${formatRate(tx)}`;
}

function MonitoringSettingsCard() {
  const { t } = useI18n();
  const { toast } = useToast();
  const settings = useAsync(() => v8Api.getMonitoringSettings(), [], {
    dedupKey: "monitoring-settings",
  });
  const [value, setValue] = useState<V8MonitoringSettings>({
    enabled: false,
    retentionDays: 15,
    grafanaEnabled: false,
    grafanaURL: "",
    collectionMode: "agent",
  });
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    if (settings.data?.settings) setValue(settings.data.settings);
  }, [settings.data]);
  async function saveMonitoring() {
    setSaving(true);
    try {
      await v8Api.updateMonitoringSettings(value);
      toast(t("settings.monitoringSaved"));
      settings.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("settings.monitoringTitle")}</CardTitle>
        <CardDescription>{t("settings.monitoringDescription")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-4 md:grid-cols-2">
        <label className="flex items-center gap-3 text-sm md:col-span-2">
          <input
            type="checkbox"
            checked={value.enabled}
            onChange={(event) =>
              setValue((current) => ({
                ...current,
                enabled: event.target.checked,
              }))
            }
          />
          <span>{t("settings.monitoringEnabled")}</span>
        </label>
        <label className="space-y-1 text-sm">
          <span className="text-muted-foreground">
            {t("settings.monitoringRetention")}
          </span>
          <select
            className="h-10 w-full rounded-md border bg-background px-3"
            value={value.retentionDays}
            onChange={(event) =>
              setValue((current) => ({
                ...current,
                retentionDays: Number(event.target.value),
              }))
            }
          >
            <option value={7}>7d</option>
            <option value={15}>15d</option>
            <option value={30}>30d</option>
          </select>
        </label>
        <label className="space-y-1 text-sm">
          <span className="text-muted-foreground">
            {t("settings.monitoringMode")}
          </span>
          <select
            className="h-10 w-full rounded-md border bg-background px-3"
            value={value.collectionMode}
            onChange={(event) =>
              setValue((current) => ({
                ...current,
                collectionMode: event.target.value,
              }))
            }
          >
            <option value="agent">{t("settings.monitoringModeAgent")}</option>
            <option value="direct">{t("settings.monitoringModeDirect")}</option>
          </select>
        </label>
        <p className="text-sm text-muted-foreground md:col-span-2">
          {t("settings.monitoringPrometheusManaged")}
        </p>
        <label className="flex items-center gap-3 text-sm md:col-span-2">
          <input
            type="checkbox"
            checked={value.grafanaEnabled}
            onChange={(event) =>
              setValue((current) => ({
                ...current,
                grafanaEnabled: event.target.checked,
              }))
            }
          />
          <span>{t("settings.monitoringGrafanaEnabled")}</span>
        </label>
        <label className="space-y-1 text-sm md:col-span-2">
          <span className="text-muted-foreground">
            {t("settings.monitoringGrafanaURL")}
          </span>
          <input
            className="h-10 w-full rounded-md border bg-background px-3"
            value={value.grafanaURL || ""}
            onChange={(event) =>
              setValue((current) => ({
                ...current,
                grafanaURL: event.target.value,
              }))
            }
            placeholder="https://grafana.internal"
          />
        </label>
        <div className="md:col-span-2">
          <Button
            onClick={saveMonitoring}
            disabled={saving || settings.loading}
          >
            <CheckCircle2 className="h-4 w-4" />
            {t("settings.monitoringSave")}
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}

type SettingsFieldDefinition = {
  key: string;
  label: string;
  type: "text" | "number";
  min?: number;
  max?: number;
  step?: number;
};

function SettingsField({
  field,
  value,
  onChange,
}: {
  field: SettingsFieldDefinition;
  value: JsonRecord;
  onChange: Dispatch<SetStateAction<JsonRecord>>;
}) {
  return (
    <label className="space-y-1 text-sm">
      <span className="text-muted-foreground">{field.label}</span>
      <input
        type={field.type}
        min={field.min}
        max={field.max}
        step={field.step}
        value={String(value[field.key] ?? "")}
        onChange={(event) =>
          onChange((current) => ({
            ...current,
            [field.key]: event.target.value,
          }))
        }
        className="h-10 w-full rounded-md border bg-background px-3"
      />
    </label>
  );
}

function SettingsFieldsCard({
  fields,
  value,
  onChange,
}: {
  fields: readonly SettingsFieldDefinition[];
  value: JsonRecord;
  onChange: Dispatch<SetStateAction<JsonRecord>>;
}) {
  if (!fields.length) return null;
  return (
    <Card>
      <CardContent className="grid gap-4 pt-5 md:grid-cols-2">
        {fields.map((field) => (
          <SettingsField
            key={field.key}
            field={field}
            value={value}
            onChange={onChange}
          />
        ))}
      </CardContent>
    </Card>
  );
}

function SettingsInfoItem({
  label,
  value,
  mono = false,
}: {
  label: string;
  value: string;
  mono?: boolean;
}) {
  return (
    <div className="min-w-0 rounded-lg border bg-muted/20 p-3">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p
        className={`mt-1 break-all text-sm font-medium ${mono ? "font-mono" : ""}`}
      >
        {value}
      </p>
    </div>
  );
}

function backupStorageAvailable(value: unknown) {
  const data = record(value);
  const status = String(data.storageStatus ?? data.storage ?? "available")
    .toLowerCase()
    .trim();
  return (
    data.storageAvailable !== false &&
    !["unavailable", "offline", "full", "false"].includes(status)
  );
}

function backupActionReady(item: JsonRecord, action: "restore" | "delete") {
  const status = String(item.status ?? item.state ?? "unknown")
    .toLowerCase()
    .replace(/[\s-]+/g, "_");
  if (action === "restore") {
    if (item.canRestore === false) return false;
    return (
      item.canRestore === true ||
      ["complete", "completed", "succeeded", "success", "verified"].includes(
        status,
      )
    );
  }
  return [
    "complete",
    "completed",
    "succeeded",
    "success",
    "verified",
    "failed",
    "cancelled",
  ].includes(status);
}

function backupTaskActive(value: unknown) {
  const status = String(value ?? "")
    .toLowerCase()
    .replace(/[\s-]+/g, "_");
  return [
    "pending",
    "queued",
    "running",
    "verifying",
    "restoring",
    "rollback_running",
  ].includes(status);
}

function backupActionHint(
  item: JsonRecord,
  action: "restore" | "delete",
  hostReady: boolean,
  storageAvailable: boolean,
  t: ReturnType<typeof useI18n>["t"],
) {
  if (!hostReady) return t("core.backupOfflineAction");
  if (!storageAvailable) return t("core.backupStorageUnavailable");
  if (!backupActionReady(item, action)) return t("core.backupStateUnavailable");
  return undefined;
}

export function BackupsPage({ hostId: preferredHostId }: HostPageProps = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const {
    hostId,
    host,
    canUseCapability,
    hostReadyMessage,
    hostAvailabilityState,
  } = useCoreHosts(preferredHostId);
  const hostReady = canUseCapability("database");
  const [engine, setEngine] = useState("mysql");
  const [credentialId, setCredentialId] = useState("");
  const [database, setDatabase] = useState("");
  const [pending, setPending] = useState<{
    action: "create" | "restore" | "delete";
    id?: string;
  } | null>(null);
  const backups = useAsync(
    (signal) =>
      hostId
        ? coreApi.listHostBackups(hostId, { signal })
        : Promise.resolve(undefined),
    [hostId, hostReady],
    {
      enabled: Boolean(hostId && hostReady),
      passSignal: true,
      dedupKey: hostId ? `host-backups:${hostId}` : undefined,
    },
  );
  const credentials = useAsync(
    (signal) =>
      v8Api
        .listCredentials({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [t],
    { passSignal: true, dedupKey: "backup-credentials" },
  );
  const items = responseItems(backups.data, "backups");
  const storageAvailable = backupStorageAvailable(backups.data);
  useTaskPolling({
    enabled: Boolean(
      hostReady &&
      items.some((item) => backupTaskActive(item.status ?? item.state)),
    ),
    intervalMs: 5000,
    onPoll: () => backups.reload(),
  });
  async function confirmAction() {
    if (!hostId || !pending || !hostReady || !storageAvailable) return;
    try {
      if (pending.action === "create") {
        const response = await coreApi.createHostBackup(hostId, {
          engine,
          credentialId,
          database,
          confirm: true,
        });
        if (response.success !== true)
          throw new Error(t("core.operationFailed"));
      } else {
        const item = items.find(
          (value) => stringValue(value.id, "") === pending.id,
        );
        if (!item || !backupActionReady(item, pending.action)) return;
        if (pending.action === "restore") {
          const response = await coreApi.restoreHostBackup(
            hostId,
            pending.id || "",
            {
              engine: stringValue(item.engine, engine),
              credentialId,
              database: stringValue(item.database, database),
              restoreDatabase: stringValue(item.database, database),
              confirm: true,
            },
          );
          if (response.success !== true)
            throw new Error(t("core.operationFailed"));
        } else {
          const response = await coreApi.deleteHostBackup(
            hostId,
            pending.id || "",
          );
          if (response.success !== true)
            throw new Error(t("core.operationFailed"));
        }
      }
      toast(t("core.operationSuccess"));
      backups.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setPending(null);
    }
  }
  return (
    <div className="space-y-6">
      <PageHeader
        title={t("nav.backups.label")}
        description={t("core.backupsDescription")}
        actions={
          <Button
            variant="outline"
            onClick={() => backups.reload()}
            disabled={!hostReady}
          >
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        }
      />
      {!hostReady && (
        <ReadinessNotice
          state={hostAvailabilityState}
          message={hostReadyMessage || t("core.offlineHint")}
        />
      )}
      <Card>
        <CardHeader>
          <CardTitle>{t("core.create")}</CardTitle>
          <CardDescription>
            {t("core.backupCredentialBoundary")}
          </CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 md:grid-cols-4">
          <select
            value={engine}
            onChange={(event) => setEngine(event.target.value)}
            className="h-10 rounded-md border bg-background px-3 text-sm"
          >
            <option value="mysql">MySQL / MariaDB</option>
            <option value="mariadb">MariaDB</option>
          </select>
          <label className="space-y-1 text-sm">
            <span className="text-muted-foreground">
              {t("core.credentialSelector")}
            </span>
            <select
              value={credentialId}
              onChange={(event) => setCredentialId(event.target.value)}
              className="h-10 w-full rounded-md border bg-background px-3 text-sm"
            >
              <option value="">
                {credentials.loading
                  ? t("core.loadingCredentials")
                  : t("core.selectCredential")}
              </option>
              {credentials.data?.credentials
                .filter((item) => item.configured)
                .map((item) => (
                  <option key={item.id} value={item.id}>
                    {item.displayName || item.id} · {item.id}
                  </option>
                ))}
            </select>
            {credentials.error && (
              <span className="text-xs text-red-600">
                {errorMessage(credentials.error, t)}
              </span>
            )}
          </label>
          <input
            value={database}
            onChange={(event) => setDatabase(event.target.value)}
            placeholder={t("core.backupDatabasePlaceholder")}
            className="h-10 rounded-md border bg-background px-3 text-sm"
          />
          <Button
            onClick={() => setPending({ action: "create" })}
            disabled={
              !hostReady || !storageAvailable || !credentialId || !database
            }
            title={
              !storageAvailable ? t("core.backupStorageUnavailable") : undefined
            }
          >
            {t("core.create")}
          </Button>
        </CardContent>
      </Card>
      <ListCard
        title={t("core.list")}
        loading={backups.loading}
        error={backups.error}
        items={items}
        columns={[
          { label: t("core.backupDatabase"), value: (item) => item.database },
          { label: t("core.backupEngine"), value: (item) => item.engine },
          {
            label: t("core.backupStatus"),
            value: (item) => item.status || "unknown",
          },
          { label: t("core.progress"), value: (item) => item.progress ?? "—" },
          { label: t("core.size"), value: (item) => item.size ?? "—" },
          {
            label: t("core.checksum"),
            value: (item) => item.sha256 ?? item.checksum ?? "—",
          },
          { label: t("core.createdAt"), value: (item) => item.createdAt },
          { label: t("core.actions"), value: () => "" },
        ]}
        renderAction={(item) => (
          <div className="flex flex-wrap justify-end gap-2">
            <a
              className="inline-flex h-9 items-center rounded-md border px-3 text-sm"
              href={
                hostId
                  ? coreApi.downloadHostBackup(hostId, stringValue(item.id, ""))
                  : "#"
              }
            >
              {t("core.backupDownload")}
            </a>
            <Button
              size="sm"
              variant="outline"
              disabled={
                !hostReady ||
                !storageAvailable ||
                !credentialId ||
                !backupActionReady(item, "restore")
              }
              title={backupActionHint(
                item,
                "restore",
                hostReady,
                storageAvailable,
                t,
              )}
              onClick={() =>
                setPending({ action: "restore", id: stringValue(item.id, "") })
              }
            >
              {t("core.restore")}
            </Button>
            <Button
              size="sm"
              variant="destructive"
              disabled={
                !hostReady ||
                !storageAvailable ||
                !backupActionReady(item, "delete")
              }
              title={backupActionHint(
                item,
                "delete",
                hostReady,
                storageAvailable,
                t,
              )}
              onClick={() =>
                setPending({ action: "delete", id: stringValue(item.id, "") })
              }
            >
              {t("core.delete")}
            </Button>
          </div>
        )}
      />
      <Dialog
        open={Boolean(pending)}
        onOpenChange={(open) => !open && setPending(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>
              {pending?.action === "create"
                ? t("core.backupCreateConfirm")
                : pending?.action === "restore"
                  ? t("core.backupRestoreConfirm")
                  : t("core.backupDeleteConfirm")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPending(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant={
                pending?.action === "delete" || pending?.action === "restore"
                  ? "destructive"
                  : "default"
              }
              disabled={!hostReady || !storageAvailable}
              onClick={() => void confirmAction()}
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

type ListColumn = { label: string; value: (item: JsonRecord) => unknown };
function ListCard({
  title,
  loading,
  error,
  items,
  columns,
  renderAction,
}: {
  title: string;
  loading: boolean;
  error?: Error;
  items: JsonRecord[];
  columns: ListColumn[];
  renderAction?: (item: JsonRecord) => ReactNode;
}) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
      </CardHeader>
      <CardContent>
        {loading ? (
          <Loading />
        ) : error ? (
          <ErrorCard error={error} />
        ) : !items.length ? (
          <Empty label={t("core.noData")} />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                {columns.map((column) => (
                  <TableHead key={column.label}>{column.label}</TableHead>
                ))}
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item, index) => (
                <TableRow key={String(item.id || item.name || index)}>
                  {columns.map((column, columnIndex) => (
                    <TableCell key={column.label} className="max-w-xs truncate">
                      {columnIndex === columns.length - 1 && renderAction
                        ? renderAction(item)
                        : stringValue(column.value(item))}
                    </TableCell>
                  ))}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

import { ServicesPage } from "@/pages/services-page";
import { SoftwarePage } from "@/pages/software-page";
import { DockerPage } from "@/pages/docker-page";
import { DiagnosticPage } from "@/pages/diagnostic-page";

function ReadinessNotice({
  state,
  message,
}: {
  state: HostAvailabilityState;
  message: string;
}) {
  return <HostAvailabilityNotice state={state} message={message} />;
}

// These adapters keep the existing V8 pages intact while the new Core routes
// provide one host-workspace navigation boundary.
function ServicesPageAdapter({
  hostId,
  hostReady,
  hostReadyMessage,
}: {
  hostId: string;
  hostReady: boolean;
  hostReadyMessage: string;
}) {
  return (
    <ServicesPage
      hostId={hostId}
      locked
      hostReady={hostReady}
      hostReadyMessage={hostReadyMessage}
    />
  );
}
function SoftwarePageAdapter({
  hostId,
  hostReady,
  hostReadyMessage,
}: {
  hostId: string;
  hostReady: boolean;
  hostReadyMessage: string;
}) {
  return (
    <SoftwarePage
      hostId={hostId}
      locked
      hostReady={hostReady}
      hostReadyMessage={hostReadyMessage}
    />
  );
}
function DockerPageAdapter({
  hostId,
  hostReady,
  hostReadyMessage,
}: {
  hostId: string;
  hostReady: boolean;
  hostReadyMessage: string;
}) {
  return (
    <DockerPage
      hostId={hostId}
      locked
      hostReady={hostReady}
      hostReadyMessage={hostReadyMessage}
    />
  );
}
function DiagnosticPageAdapter({
  hostId,
  hostReady,
  hostReadyMessage,
}: {
  hostId: string;
  hostReady: boolean;
  hostReadyMessage: string;
}) {
  return (
    <DiagnosticPage
      hostId={hostId}
      locked
      hostReady={hostReady}
      hostReadyMessage={hostReadyMessage}
    />
  );
}
