import { useWorkbenchFocused } from "@/layouts/workbench-context";
import {
  lazy,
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
  Boxes,
  CheckCircle2,
  ChevronRight,
  Clock3,
  Database,
  File,
  Folder,
  FolderOpen,
  Gauge,
  Globe2,
  Loader2,
  Network,
  PackageCheck,
  RefreshCw,
  Search,
  Server,
  Settings2,
  TerminalSquare,
  Workflow,
  Trash2,
  Wifi,
  XCircle,
} from "lucide-react";
import { v8Api, v8DatabaseBackupURL, v8FileURL, v8TerminalURL, type V8Host } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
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
import { hasCapability } from "@/api/capabilities";
import { useToast } from "@/components/ui/toast";
import { useTheme, type ThemeMode } from "@/themes/theme-provider";
const NetworkPage = lazy(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.NetworkPage,
  })),
);
const PortsPage = lazy(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.PortsPage,
  })),
);
const ProcessesPage = lazy(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.ProcessesPage,
  })),
);
const ProductCronPage = lazy(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.ProductCronPage,
  })),
);
const ProductWebsitePage = lazy(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.ProductWebsitePage,
  })),
);
const FileManagerPage = lazy(() =>
  import("@/pages/file-manager-page").then((module) => ({
    default: module.FileManagerPage,
  })),
);
const ProductTerminalPage = lazy(() =>
  import("@/pages/terminal-page").then((module) => ({
    default: module.TerminalPage,
  })),
);
const SoftwareManagementPage = lazy(() =>
  import("@/pages/software-management-page").then((module) => ({
    default: module.SoftwareManagementPage,
  })),
);
const DatabaseManagementPage = lazy(() =>
  import("@/pages/database-management-page").then((module) => ({
    default: module.DatabaseManagementPage,
  })),
);
const ComposePage = lazy(() =>
  import("@/pages/compose-page").then((module) => ({
    default: module.ComposePage,
  })),
);
const BackupCenterPage = lazy(() =>
  import("@/pages/backup-center-page").then((module) => ({
    default: module.BackupCenterPage,
  })),
);
const RemoteDesktopPage = lazy(() =>
  import("@/pages/remote-desktop-page").then((module) => ({
    default: module.RemoteDesktopPage,
  })),
);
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
  deriveHostConnection,
  hostAvailabilityMessage,
  resolveHostAvailability,
  type HostAvailabilityState,
} from "@/lib/host-availability";
import { capabilityUnavailableMessage } from "@/lib/host-capability";
import { PageHeader } from "@/components/page-header";
import { readHostStatus } from "@/lib/host-availability";
import { compareRuntimeContract, getRuntimeManifest } from "@/api/runtime";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { v8WebSocketURL } from "@/lib/network";

type JsonRecord = Record<string, unknown>;
type HostPageProps = { hostId?: string };
type HostReadyProps = HostPageProps & {
  hostReady?: boolean;
  hostReadyMessage?: string;
};

function isAdminRole(role: unknown) {
  return ["admin", "administrator", "owner", "superadmin", "super_admin"].includes(
    String(role || "").trim().toLowerCase(),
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
const wsURL = v8WebSocketURL;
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

type MonitorSample = Record<string, any> & { source?: string; capturedAt?: string };

function normalizeV8Hosts(response: Awaited<ReturnType<typeof v8Api.listHosts>>): V8Host[] {
  return response.hosts.map((host) => ({ ...host })) as V8Host[];
}

function useV8Hosts(preferredHostId?: string) {
  const focused = useWorkbenchFocused();
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          ({
            ...requireSuccess(response, t("core.operationFailed")),
            hosts: normalizeV8Hosts(response),
          }),
        ),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const session = useV8Query(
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
    if (!focused) return;
    if (preferredHostId && preferredHostId !== selectedHostId)
      setSelectedHostId(preferredHostId, { syncUrl: false });
    else if (!activeHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [
    focused,
    activeHostId,
    hosts.data,
    preferredHostId,
    selectedHostId,
    setSelectedHostId,
  ]);
  const host = hosts.data?.hosts.find((item) => item.id === activeHostId);
  const capabilities = useV8Query(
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
      cacheTtlMs: 5000,
    },
  );
  const connectionMode = String(host?.connectionMode || "agent").toLowerCase();
  const agent = capabilities.data?.agent;
  const hostReady = Boolean(
    activeHostId &&
    capabilities.data &&
    !capabilities.error &&
    (connectionMode === "direct" || agent?.status === "online"),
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
    connectionMode === "direct"
      ? hostReady &&
        (name.toLowerCase() !== "files" ||
          capabilities.data?.capabilityMatrix?.some(
            (item) => item.name.toLowerCase() === "files" && item.status === "SUPPORTED",
          ) === true)
      : hostReady && hasCapability(agent?.capabilities, name);
  const hostReadyMessage = capabilities.loading
    ? t("core.loading")
    : capabilities.error
      ? hostAvailabilityMessage(availabilityState, t, { isAdmin, connectionMode }) || errorMessage(capabilities.error, t)
      : hostAvailabilityMessage(availabilityState, t, { isAdmin, connectionMode });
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
      if (capabilities.error) return hostAvailabilityMessage(availabilityState, t, { isAdmin, capability: name, connectionMode }) || errorMessage(capabilities.error, t);
      if (!hostReady) return hostAvailabilityMessage(availabilityState, t, { isAdmin, capability: name, connectionMode });
      if (canUseCapability(name)) return "";
      const reason = capabilities.data?.capabilityMatrix?.find(
        (item) => item.name.toLowerCase() === name.toLowerCase(),
      )?.reason || "";
      const capabilityMessage = capabilityUnavailableMessage(name, connectionMode, t, reason);
      return capabilityMessage || hostAvailabilityMessage("CAPABILITY_UNAVAILABLE", t, { capability: name });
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
  hosts: V8Host[];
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
  "system",
  "containers",
  "data",
  "remote-desktop",
] as const;
type WorkspaceSection = (typeof workspaceSections)[number];

const workspacePrimarySections = [
  "overview",
  "terminal",
  "files",
  "system",
  "containers",
  "data",
  "backups",
  "remote-desktop",
] as const;
type WorkspacePrimarySection = (typeof workspacePrimarySections)[number];

const workspaceSectionAliases: Record<string, WorkspacePrimarySection> = {
  overview: "overview",
  monitoring: "system",
  terminal: "terminal",
  files: "files",
  transfers: "files",
  services: "system",
  processes: "system",
  ports: "system",
  software: "system",
  cron: "system",
  network: "system",
  diagnostic: "system",
  docker: "containers",
  compose: "containers",
  websites: "data",
  database: "data",
  apps: "data",
  backups: "backups",
  system: "system",
  containers: "containers",
  data: "data",
  "remote-desktop": "remote-desktop",
};

export function HostWorkspacePage({
  hostId,
  section = "overview",
  onNavigate,
  compact = false,
}: {
  hostId: string;
  section?: string;
  onNavigate: (path: string) => void;
  compact?: boolean;
}) {
  const { t } = useI18n();
  const { setSelectedHostId } = useAppStore();
  const workspace = useV8Query(
    `workspace:${hostId}`,
    (signal) =>
      v8Api
        .getHostWorkspace(hostId, { signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [hostId, t],
    {
      enabled: Boolean(hostId),
      cacheTtlMs: 10000,
    },
  );
  const capabilityQuery = useV8Query(
    (signal) =>
      hostId
        ? v8Api
            .getHostCapabilities(hostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId, t],
    {
      enabled: Boolean(hostId),
      passSignal: true,
      dedupKey: `host-capabilities:${hostId}`,
      cacheTtlMs: 5000,
    },
  );
  const host = workspace.data?.host;
  const capabilities = workspace.data;
  const capabilityMatrix = capabilityQuery.data?.capabilityMatrix || [];
  const connectionMode = String(host?.connectionMode || capabilities?.connection?.mode || "agent").toLowerCase();
  const agent = capabilities?.agent;
  const hostReadyBase = Boolean(
    workspace.data &&
    !workspace.error &&
    (connectionMode === "direct" || agent?.status === "online"),
  );
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(workspace.data),
    hostsCount: workspace.data ? 1 : 0,
    selectedHostId: hostId,
    selectedHostExists: Boolean(host),
    connectionMode,
    hostStatus: readHostStatus(host),
    agentStatus: agent?.status,
    capabilityReady: hostReadyBase,
    capabilityKnown: Boolean(workspace.data && !workspace.error),
  });
  const hostReadyMessage = workspace.loading
    ? t("core.loading")
    : workspace.error
      ? hostAvailabilityMessage(availabilityState, t, { isAdmin: true, connectionMode }) || errorMessage(workspace.error, t)
      : hostAvailabilityMessage(availabilityState, t, { isAdmin: true, connectionMode });
  const connection = deriveHostConnection({
    hostsLoaded: Boolean(workspace.data),
    hostsCount: workspace.data ? 1 : 0,
    selectedHostId: hostId,
    selectedHostExists: Boolean(host),
    connectionMode,
    hostStatus: readHostStatus(host),
    agentStatus: agent?.status,
    capabilityReady: hostReadyBase,
    capabilityKnown: Boolean(workspace.data && !workspace.error),
    loading: workspace.loading,
    error: workspace.error,
  });
  const canUseCapability = (name: string) =>
    connectionMode === "direct"
      ? hostReadyBase &&
        (name.toLowerCase() !== "files" ||
          capabilityMatrix.some(
            (item) => item.name.toLowerCase() === "files" && item.status === "SUPPORTED",
          ))
      : hostReadyBase && hasCapability(agent?.capabilities, name);
  const capabilityForSection: Partial<Record<WorkspaceSection, string>> = {
    monitoring: "monitoring",
    terminal: "terminal",
    files: "files",
    transfers: "files",
    services: "services",
    processes: "processes",
    ports: "network",
    software: "software",
    cron: "cron",
    network: "network",
    docker: "docker",
    compose: "docker",
    websites: "website",
    database: "database",
    diagnostic: "monitoring",
    "remote-desktop": "remote_desktop",
  };
  const sectionReady = (value: WorkspaceSection) =>
    !capabilityForSection[value] ||
    canUseCapability(capabilityForSection[value] as string);
  const readinessMessage = (value: WorkspaceSection) => {
    const capability = capabilityForSection[value] || "";
    if (!hostReadyBase) return hostReadyMessage;
    if (connectionMode === "direct" && capability === "files" && capabilityQuery.loading)
      return t("core.loading");
    if (sectionReady(value)) return "";
    const reason = capabilityMatrix.find(
      (item) => item.name.toLowerCase() === capability.toLowerCase(),
    )?.reason || "";
    return capabilityUnavailableMessage(capability, connectionMode, t, reason);
  };
  const current = workspaceSections.includes(section as WorkspaceSection)
    ? (section as WorkspaceSection)
    : "overview";
  const primaryCurrent = workspaceSectionAliases[current] || "overview";
  useEffect(() => {
    if (!compact) setSelectedHostId(hostId, { syncUrl: false });
  }, [compact, hostId, setSelectedHostId]);
  const tabs: Array<[WorkspacePrimarySection, string]> = [
    ["overview", "core.overview"],
    ["terminal", "core.terminal"],
    ["files", "core.files"],
    ["system", "core.system"],
    ["containers", "core.containers"],
    ["data", "core.websiteAndData"],
    ["backups", "core.backup"],
    ["remote-desktop", "remoteDesktop.title"],
  ];
  const go = (value: WorkspaceSection | WorkspacePrimarySection) =>
    onNavigate(`/hosts/${encodeURIComponent(hostId)}/${value}`);
  return (
    <div className="space-y-6" data-workbench-host-mode={connectionMode} data-workbench-host-ready={String(hostReadyBase)} data-workbench-terminal-ready={String(sectionReady("terminal"))}>
      {!compact && <PageHeader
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
      />}
      {!compact && <div className="rounded-xl border bg-card/70 p-4">
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <span className="text-sm font-semibold">{host?.name || host?.address || t("core.workspace")}</span>
          <span className="text-xs text-muted-foreground">{host?.address || "—"}{host?.sshPort ? `:${host.sshPort}` : ""}</span>
          <Badge variant={statusVariant(connection.status.toLowerCase())}>{statusLabel(connection.status.toLowerCase(), t)}</Badge>
          <span className="text-xs text-muted-foreground">{connectionMode === "direct" ? "SSH 直连" : "安全连接"}</span>
          <span className="text-xs text-muted-foreground">{agent?.lastHeartbeat ? `${t("hosts.lastHeartbeat")}: ${formatTimestamp(agent.lastHeartbeat)}` : t("core.connectionChecking")}</span>
        </div>
      </div>}
      {!compact && <div className="flex gap-2 overflow-x-auto pb-1">
        {tabs.map(([key, label]) => (
          <Button
            key={key}
            size="sm"
            variant={key === primaryCurrent ? "default" : "outline"}
            disabled={key !== "overview" && !hostReadyBase}
            onClick={() => go(key)}
          >
            {t(label)}
          </Button>
        ))}
      </div>}
      {!hostReadyBase && (
        <HostAvailabilityNotice
          state={availabilityState}
          message={hostReadyMessage}
        />
      )}
      {current === "overview" && (
        <WorkspaceOverview
          host={host}
          capabilities={capabilities as unknown as JsonRecord | undefined}
          onNavigate={onNavigate}
        />
      )}
      {current === "system" && (
        <WorkspaceGroupPage
          group="system"
          hostReady={hostReadyBase}
          onNavigate={go}
        />
      )}
      {current === "containers" && (
        <WorkspaceGroupPage
          group="containers"
          hostReady={hostReadyBase}
          onNavigate={go}
        />
      )}
      {current === "data" && (
        <WorkspaceGroupPage
          group="data"
          hostReady={hostReadyBase}
          onNavigate={go}
        />
      )}
      {current === "monitoring" && (
        <MonitoringPage
          hostId={hostId}
          hostReady={sectionReady("monitoring")}
          hostReadyMessage={readinessMessage("monitoring")}
          compact
        />
      )}
      {current === "terminal" && (
        <ProductTerminalPage
          hostId={hostId}
          hostReady={sectionReady("terminal")}
          hostReadyMessage={readinessMessage("terminal")}
          compact
        />
      )}
      {current === "files" && (
        <FileManagerPage
          hostId={hostId}
          hostReady={sectionReady("files")}
          hostReadyMessage={readinessMessage("files")}
          compact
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
      {current === "backups" && <BackupCenterPage pathname={`/backups?hostId=${encodeURIComponent(hostId)}`} onNavigate={onNavigate} />}
      {current === "remote-desktop" && <RemoteDesktopPage />}
      {current === "apps" && <HostApplicationsPage hostId={hostId} onNavigate={onNavigate} />}
    </div>
  );
}

type WorkspaceGroup = "system" | "containers" | "data";

function WorkspaceGroupPage({
  group,
  hostReady,
  onNavigate,
}: {
  group: WorkspaceGroup;
  hostReady: boolean;
  onNavigate: (path: WorkspaceSection | WorkspacePrimarySection) => void;
}) {
  const { t } = useI18n();
  const groups: Record<WorkspaceGroup, { title: string; description: string; icon: typeof Settings2; entries: Array<{ path: WorkspaceSection; label: string; description: string; icon: typeof Settings2 }> }> = {
    system: {
      title: t("core.system"),
      description: t("core.systemDescription"),
      icon: Settings2,
      entries: [
        { path: "services", label: t("core.services"), description: t("core.servicesDescription"), icon: Settings2 },
        { path: "processes", label: t("core.processes"), description: t("core.processesDescription"), icon: Activity },
        { path: "ports", label: t("core.ports"), description: t("core.portsDescription"), icon: Network },
        { path: "network", label: t("core.network"), description: t("core.networkDescription"), icon: Network },
        { path: "software", label: t("core.software"), description: t("core.softwareDescription"), icon: PackageCheck },
        { path: "cron", label: t("core.cron"), description: t("core.cronDescription"), icon: Clock3 },
      ],
    },
    containers: {
      title: t("core.containers"),
      description: t("core.containersDescription"),
      icon: Boxes,
      entries: [
        { path: "docker", label: t("core.docker"), description: t("core.dockerDescription"), icon: Boxes },
        { path: "compose", label: t("core.compose"), description: t("core.composeDescription"), icon: Workflow },
      ],
    },
    data: {
      title: t("core.websiteAndData"),
      description: t("core.websiteAndDataDescription"),
      icon: Database,
      entries: [
        { path: "websites", label: t("core.website"), description: t("core.websiteDescription"), icon: Globe2 },
        { path: "database", label: t("core.database"), description: t("core.databaseDescription"), icon: Database },
      ],
    },
  };
  const value = groups[group];
  const GroupIcon = value.icon;
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-4">
          <div>
            <CardTitle className="flex items-center gap-2"><GroupIcon className="h-5 w-5 text-primary" />{value.title}</CardTitle>
            <CardDescription>{value.description}</CardDescription>
          </div>
          <Badge variant={hostReady ? "success" : "warning"}>{hostReady ? t("core.ready") : t("core.waitingForConnection")}</Badge>
        </CardHeader>
        <CardContent className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          {value.entries.map((entry) => {
            const EntryIcon = entry.icon;
            return (
              <button
                key={entry.path}
                type="button"
                disabled={!hostReady}
                onClick={() => onNavigate(entry.path)}
                className="group rounded-xl border p-4 text-left transition hover:border-primary/50 hover:bg-muted/40 disabled:cursor-not-allowed disabled:opacity-50"
              >
                <div className="flex items-center justify-between gap-3"><EntryIcon className="h-5 w-5 text-primary" /><ChevronRight className="h-4 w-4 text-muted-foreground transition group-hover:translate-x-0.5" /></div>
                <p className="mt-4 text-sm font-semibold">{entry.label}</p>
                <p className="mt-1 text-xs leading-5 text-muted-foreground">{entry.description}</p>
              </button>
            );
          })}
        </CardContent>
      </Card>
    </div>
  );
}

function HostApplicationsPage({ hostId, onNavigate }: { hostId: string; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const applications = useV8Query((signal) => v8Api.listAppInstances({ signal, query: `?hostId=${encodeURIComponent(hostId)}` }), [hostId], { passSignal: true, dedupKey: `host-applications:${hostId}` });
  return <Card><CardHeader><CardTitle>{t("nav.apps.label")}</CardTitle><CardDescription>{t("apps.description")}</CardDescription></CardHeader><CardContent className="space-y-3">{applications.loading && <p className="text-sm text-muted-foreground">{t("common.loading")}</p>}{applications.error && <p className="text-sm text-muted-foreground">{errorMessage(applications.error, t)}</p>}{!applications.loading && !applications.error && !applications.data?.instances.length && <p className="text-sm text-muted-foreground">{t("apps.noInstances")}</p>}{applications.data?.instances.map((item) => <button type="button" key={item.id} onClick={() => onNavigate(`/apps/instances/${encodeURIComponent(item.id)}`)} className="flex w-full items-center justify-between rounded-lg border p-3 text-left hover:bg-muted"><span><span className="block text-sm font-medium">{item.name}</span><span className="block text-xs text-muted-foreground">{item.templateVersion}</span></span><Badge variant="outline">{item.status}</Badge></button>)}</CardContent></Card>;
}

function WorkspaceOverview({
  host,
  capabilities,
  onNavigate,
}: {
  host?: V8Host;
  capabilities?: JsonRecord;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const system = record(record(capabilities).system);
  const agent = record(record(capabilities).agent);
  const links: Array<[string, string]> = [
    ["terminal", "core.terminal"],
    ["files", "core.files"],
    ["docker", "core.docker"],
    ["remote-desktop", "remoteDesktop.title"],
  ];
  const memory = record(system.memory);
  const disk = Array.isArray(system.disks)
    ? (system.disks[0] as JsonRecord | undefined)
    : undefined;
  const firstIP = Array.isArray(system.ips) ? system.ips[0] : host?.address;
  const facts: Array<[string, unknown]> = [
    [t("hosts.hostname"), system.hostname || host?.name],
    [t("hosts.os"), system.os || host?.os],
    [t("hosts.kernel"), system.kernel],
    [t("hosts.architecture"), system.architecture],
    [t("core.cpu"), system.cpuModel || system.cpu],
    [t("core.memory"), memory.totalBytes || memory.total_bytes || memory.total],
    [t("dashboard.disk"), disk?.usage !== undefined ? `${disk.usage}%` : disk?.percent ?? disk?.mountpoint],
    [t("hosts.lastHeartbeat"), agent.lastHeartbeat ? formatTimestamp(agent.lastHeartbeat) : undefined],
    ["IP", firstIP],
  ];
  const memoryUsage = memory.usedPercent ?? memory.percent ?? memory.used_percentage ?? memory.usage;
  const diskUsage = disk?.usagePercent ?? disk?.percent ?? disk?.usage;
  const networkValue = Array.isArray(system.network)
    ? `${system.network.length} ${t("core.networkInterfaces")}`
    : stringValue(system.network || null);
  return (
    <div className="space-y-4">
      <section className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
        <Metric
          icon={Gauge}
          label={t("dashboard.cpu")}
          value={stringValue((system.cpuUsage ?? system.cpuPercent ?? system.cpuModel) || null)}
        />
        <Metric
          icon={Activity}
          label={t("dashboard.memory")}
          value={stringValue(memoryUsage)}
        />
        <Metric
          icon={Boxes}
          label={t("dashboard.disk")}
          value={typeof diskUsage === "number" ? `${diskUsage}%` : stringValue(diskUsage)}
        />
        <Metric
          icon={Network}
          label={t("core.network")}
          value={networkValue}
        />
        <Metric
          icon={Wifi}
          label={t("core.agentState")}
          value={statusLabel(stringValue(agent.status, "unknown"), t)}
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
              <div key={label} className="rounded-xl border border-border/70 bg-muted/30 p-3 transition-colors hover:bg-accent/40">
                <dt className="text-xs font-medium text-muted-foreground">{label}</dt>
                <dd className="mt-1 truncate text-sm font-semibold" title={stringValue(value)}>
                  {stringValue(value)}
                </dd>
              </div>
            ))}
          </dl>
          <div className="mt-4 flex flex-wrap gap-2">
            {links.map(([path, label]) => (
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
          <div className="mt-3 border-t pt-3">
            <Button
              variant="ghost"
              onClick={() => onNavigate(`/monitor?hostId=${encodeURIComponent(host?.id || "")}`)}
            >
              {t("core.viewDetailedMonitoring")}
              <ChevronRight className="h-4 w-4" />
            </Button>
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
  // Percent-like values (e.g. "42.5%" or "1.5% (4 cores)") get a usage bar.
  const percentMatch = /(-?\d+(?:\.\d+)?)\s*%/.exec(value);
  const percent = percentMatch ? Math.max(0, Math.min(100, Number(percentMatch[1]))) : undefined;
  const tone = percent === undefined ? "" : percent >= 90 ? "bg-destructive" : percent >= 70 ? "bg-warning" : "bg-success";
  return (
    <Card className="group overflow-hidden hover:shadow-elev3">
      <CardContent className="p-4">
        <div className="flex min-w-0 items-center gap-2.5">
          <span className="grid h-8 w-8 shrink-0 place-items-center rounded-lg bg-accent text-accent-foreground ring-1 ring-primary/10 transition-transform duration-200 group-hover:scale-105">
            <Icon className="h-4 w-4" />
          </span>
          <p className="min-w-0 truncate text-xs font-medium text-muted-foreground" title={label}>{label}</p>
        </div>
        <p className="mt-3 break-words text-lg font-semibold leading-tight tabular-nums tracking-tight" title={value}>{value}</p>
        {percent !== undefined && <div className="mt-2.5 h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden="true"><div className={`h-full rounded-full transition-[width] duration-500 ${tone}`} style={{ width: `${percent}%` }} /></div>}
      </CardContent>
    </Card>
  );
}

export function MonitoringPage({
  hostId: preferredHostId,
  hostReady: requestedHostReady,
  hostReadyMessage: requestedHostReadyMessage,
  global = false,
  compact = false,
}: HostReadyProps & { global?: boolean; compact?: boolean } = {}) {
  if (global) return <GlobalMonitoringPage />;
  const { t } = useI18n();
  const {
    hosts,
    hostId,
    setSelectedHostId,
    capabilities,
    canUseCapability,
    readinessMessage,
    hostAvailabilityState,
  } = useV8Hosts(preferredHostId);
  const hostReady = requestedHostReady ?? canUseCapability("monitoring");
  const hostReadyMessage = requestedHostReadyMessage || readinessMessage("monitoring");
  const [range, setRange] = useState("realtime");
  const current = useV8Query(
    (signal) =>
      hostId
        ? v8Api
            .getMonitoringCurrent({ query: { hostId }, signal })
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
  const history = useV8Query(
    (signal) =>
      hostId && range !== "realtime"
        ? v8Api
            .getMonitoringRange({ query: { hostId, range }, signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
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
  const monitoringStatus = useV8Query(
    (signal) => v8Api.getMonitoringStatus({ signal }),
    [],
    { passSignal: true, dedupKey: "monitoring-status", cacheTtlMs: 5000 },
  );
  useTaskPolling({
    enabled: Boolean(hostId && hostReady),
    intervalMs: 10000,
    onPoll: current.reload,
  });
  const sample = current.data?.sample;
  const sampledAt = typeof sample?.capturedAt === "string" ? Date.parse(sample.capturedAt) : NaN;
  const sampleAge = Number.isFinite(sampledAt) ? Math.max(0, Date.now() - sampledAt) : undefined;
  const currentEnvelope = record(current.data);
  const monitoringState = String(currentEnvelope.monitoringState || "").toUpperCase();
  const dataStatus = current.loading ? "LOADING" : current.error ? "ERROR" : sampleAge !== undefined && sampleAge > 60000 ? "STALE" : String(currentEnvelope.status || (sample ? "AVAILABLE" : "NO_DATA")).toUpperCase();
  const prometheus = record(monitoringStatus.data?.prometheus);
  const prometheusState = String(prometheus.state || "NOT_CONFIGURED").toUpperCase();
  const prometheusVariant = prometheusState === "RUNNING" ? "success" : prometheusState === "DEGRADED" || prometheusState === "ERROR" ? "danger" : "warning";
  return (
    <div className="space-y-6">
      {!compact ? <PageHeader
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
              disabled={!hostReady || current.loading || current.refreshing}
              loading={current.loading || current.refreshing}
            >
              <RefreshCw className="h-4 w-4" />
              {t("core.refreshData")}
            </Button>
          </>
        }
      /> : <div className="flex justify-end"><Button size="sm" variant="outline" onClick={current.reload} disabled={!hostReady}><RefreshCw className="h-4 w-4" />{t("core.refreshData")}</Button></div>}
      {!hostReady && (
        <ReadinessNotice
          state={hostAvailabilityState}
          message={hostReadyMessage || t("core.offlineHint")}
        />
      )}
      <Card>
        <CardContent className="flex flex-wrap items-center justify-between gap-3 py-3 text-sm">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="text-muted-foreground">Prometheus 监控后端</span>
            <Badge variant={monitoringStatus.error ? "danger" : prometheusVariant}>
              {monitoringStatus.loading ? "检查中" : monitoringStatus.error ? "不可用" : prometheusState}
            </Badge>
            {prometheus.reason ? <span className="text-xs text-muted-foreground">{String(prometheus.reason)}</span> : null}
          </div>
          <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
            <span>目标：{hosts.data?.hosts.find((host) => host.id === hostId)?.name || hostId || "未选择"}</span>
            <span>来源：{typeof sample?.source === "string" ? sample.source : "未知"} · 采样：{formatTimestamp(sample?.capturedAt)}{sampleAge !== undefined ? ` · ${Math.floor(sampleAge / 1000)}秒前` : ""}</span>
            <span>主机连接：{monitoringState || "等待数据"}</span>
            <span>数据：{dataStatus === "LOADING" ? "加载中" : dataStatus === "ERROR" ? "读取失败" : dataStatus === "AVAILABLE" ? "实时" : dataStatus === "STALE" ? "已过期" : dataStatus === "DEGRADED" ? "已降级" : "暂无"}</span>
          </div>
        </CardContent>
      </Card>
      {current.error && <ErrorCard error={current.error} />}
      {!current.loading && !current.error && dataStatus !== "AVAILABLE" && (
        <Card className={dataStatus === "DEGRADED" || dataStatus === "STALE" ? "border-amber-300" : "border-dashed"}>
          <CardContent className="flex flex-wrap items-center justify-between gap-3 py-4 text-sm">
            <div>
              <p className="font-medium">{dataStatus === "NO_DATA" ? "暂无监控数据" : dataStatus === "STALE" ? "监控数据已过期" : "监控已降级"}</p>
              <p className="mt-1 text-xs text-muted-foreground">{String(currentEnvelope.errorCode || "等待主机上报并完成 Prometheus 首次采样")}</p>
            </div>
            <Button size="sm" variant="outline" onClick={current.reload}>重新获取</Button>
          </CardContent>
        </Card>
      )}
      <div className="flex flex-wrap gap-2">
        {[
          ["realtime", "core.monitoringRealtime"],
          ["15m", "core.fifteenMinutes"],
          ["1h", "core.oneHour"],
          ["6h", "core.sixHours"],
          ["24h", "core.oneDay"],
          ["7d", "core.sevenDays"],
          ["30d", "core.thirtyDays"],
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
        <MonitorSummary sample={dataStatus === "AVAILABLE" ? sample : undefined} />
      ) : (
        <HistoryCharts
          points={history.data?.points || []}
          loading={history.loading}
          error={history.error}
        />
      )}
    </div>
  );
}

function GlobalMonitoringPage() {
  const { t } = useI18n();
  const overview = useV8Query(
    (signal) => v8Api.getMonitoringOverview({ signal }).then((response) => requireSuccess(response, t("core.operationFailed"))),
    [t],
    { passSignal: true, dedupKey: "monitoring-overview", cacheTtlMs: 5000 },
  );
  const body = record(overview.data?.overview);
  const hostState = record(body.hosts);
  const hosts = arrayValue(hostState.items);
  const availability = record(body.availability);
  const prometheus = record(body.prometheus);
  const metrics = record(body.metrics);
  const metricValue = (key: string) => {
    const metric = record(metrics[key]);
    return metric.available === false ? "暂无" : formatPercent(metric.value, 1);
  };
  return <div className="space-y-6">
    <PageHeader title="全局监控" description="查看所有有权访问主机的实时健康状态与 Prometheus 数据。" />
    {overview.error ? <ErrorCard error={overview.error} /> : null}
    <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <Metric icon={Server} label="主机总数" value={stringValue(hostState.total)} />
      <Metric icon={CheckCircle2} label="在线主机" value={stringValue(hostState.online)} />
      <Metric icon={XCircle} label="离线 / 降级" value={stringValue(hostState.offline)} />
      <Metric icon={Activity} label="当前告警" value={stringValue(record(body.alerts).firing ?? record(body.alerts).active ?? 0)} />
    </div>
    <Card><CardContent className="flex flex-wrap items-center gap-3 py-3 text-sm"><span>Prometheus</span><Badge variant={String(prometheus.state).toLowerCase() === "available" ? "success" : "warning"}>{stringValue(prometheus.state, "未配置")}</Badge><span className="text-muted-foreground">监控总状态：{stringValue(availability.state, "暂无")}</span></CardContent></Card>
    <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-6">
      <Metric icon={Activity} label="平均 CPU" value={metricValue("cpu")} />
      <Metric icon={Activity} label="平均内存" value={metricValue("memory")} />
      <Metric icon={Activity} label="平均磁盘" value={metricValue("disk")} />
      <Metric icon={Activity} label="平均负载" value={String(record(metrics.load).available === false ? "暂无" : record(metrics.load).value ?? "暂无")} />
      <Metric icon={Wifi} label="网络接收" value={formatRate(record(metrics.networkReceive).value)} />
      <Metric icon={Wifi} label="网络发送" value={formatRate(record(metrics.networkTransmit).value)} />
    </div>
    <Card><CardHeader><CardTitle>主机监控状态</CardTitle><CardDescription>连接在线不代表监控已就绪；只有收到 Prometheus 首样本才会标记 READY。</CardDescription></CardHeader><CardContent className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>主机</TableHead><TableHead>连接</TableHead><TableHead>监控状态</TableHead><TableHead>CPU</TableHead><TableHead>内存</TableHead><TableHead>磁盘</TableHead><TableHead>最后采样</TableHead></TableRow></TableHeader><TableBody>{overview.loading ? <TableRow><TableCell colSpan={7}>加载中…</TableCell></TableRow> : hosts.length ? hosts.map((host, index) => { const metrics = record(host.metrics); const readiness = String(host.readiness || ""); const variant = readiness.toUpperCase() === "READY" ? "success" : readiness.toUpperCase() === "DEGRADED" ? "danger" : "warning"; return <TableRow key={String(host.hostId || index)}><TableCell className="max-w-[220px] truncate">{stringValue(host.name || host.hostId)}</TableCell><TableCell>{stringValue(host.status)}</TableCell><TableCell><Badge variant={variant}>{readiness || "暂无"}</Badge></TableCell><TableCell>{formatPercent(record(metrics.cpu).value, 1)}</TableCell><TableCell>{formatPercent(record(metrics.memory).value, 1)}</TableCell><TableCell>{formatPercent(record(metrics.disk).value, 1)}</TableCell><TableCell>{formatTimestamp(host.lastSampleAt)}</TableCell></TableRow>; }) : <TableRow><TableCell colSpan={7}>暂无可访问主机</TableCell></TableRow>}</TableBody></Table></CardContent></Card>
  </div>;
}

function percentValue(value: unknown) {
  return formatPercent(value, 1);
}
function MonitorSummary({ sample }: { sample?: MonitorSample }) {
  const { t } = useI18n();
  if (!sample) {
    return <Card><CardContent className="py-12 text-center text-sm text-muted-foreground">暂无监控数据，等待 Agent 或 SSH 采集器上报首个样本。</CardContent></Card>;
  }
  const current = record(sample);
  const cpu = current.cpu;
  const memory = current.memory;
  const disks = arrayValue(current.disk);
  const disk = disks.reduce((largest, item) => Number(item.usage || item.percent || 0) > Number(largest.usage || largest.percent || 0) ? item : largest, {} as JsonRecord);
  const networks = arrayValue(current.network);
  const sumKnown = (primary: string, fallback: string) => {
    const values = networks.map((item) => item[primary] ?? item[fallback]).filter((value) => typeof value === "number" && Number.isFinite(value)) as number[];
    return values.length ? values.reduce((total, value) => total + value, 0) : undefined;
  };
  const network = { rxRate: sumKnown("receiveRateBytes", "rxRate"), txRate: sumKnown("transmitRateBytes", "txRate") };
  const load = current.load;
  const cpuUsage = record(cpu).usage ?? record(cpu).percent;
  const memoryUsage = record(memory).usage ?? record(memory).percent;
  const diskUsage = disk.usage ?? disk.percent;
  const loadValue =
    record(load).load1 ??
    record(load).one ??
    record(load).average1 ??
    record(load).value;
  const loadFive = record(load).load5 ?? record(load).five ?? record(load).average5;
  const loadFifteen = record(load).load15 ?? record(load).fifteen ?? record(load).average15;
  const networkValue =
    network.rxRate !== undefined || network.txRate !== undefined
      ? `${formatRate(network.rxRate)} / ${formatRate(network.txRate)}`
      : "—（未采集速率）";
  return (
    <>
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
        label={t("dashboard.disk")}
        value={percentValue(diskUsage)}
      />
      <Metric
        icon={Activity}
        label={t("core.systemLoad")}
        value={`${stringValue(loadValue)} / ${stringValue(loadFive)} / ${stringValue(loadFifteen)}`}
      />
      <Metric icon={Wifi} label="网络接收 / 发送速率（B/s）" value={networkValue} />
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
        value={formatTimestamp(sample?.capturedAt)}
      />
      </section>
      <Card>
      <CardHeader><CardTitle className="text-sm">{t("core.metricDetails")}</CardTitle><CardDescription>{t("core.metricDetailsDescription")}</CardDescription></CardHeader>
      <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Metric icon={Activity} label="CPU user / system / IOWait / idle" value={`${percentValue(record(cpu).user)} / ${percentValue(record(cpu).system)} / ${percentValue(record(cpu).iowait)} / ${percentValue(record(cpu).idle)}`} />
        <Metric icon={Activity} label="Memory total / available / cache" value={`${formatBytes(record(memory).totalBytes)} / ${formatBytes(record(memory).availableBytes)} / ${formatBytes(record(memory).cacheBytes)}`} />
        <Metric icon={Activity} label="Swap used / total" value={`${formatBytes(record(current.swap).usedBytes)} / ${formatBytes(record(current.swap).totalBytes)}`} />
        <Metric icon={Wifi} label="Data source" value={`${stringValue(sample?.source, "unknown")} · ${formatTimestamp(sample?.capturedAt)}`} />
      </CardContent>
      </Card>
      {disks.length > 0 && <Card>
        <CardHeader><CardTitle className="text-sm">磁盘挂载点</CardTitle><CardDescription>按挂载点显示容量，缺少 IO 采集时明确保留暂无数据。</CardDescription></CardHeader>
        <CardContent className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>挂载点</TableHead><TableHead>已用</TableHead><TableHead>容量</TableHead><TableHead>使用率</TableHead></TableRow></TableHeader><TableBody>{disks.map((item, index) => <TableRow key={`${String(item.mount || item.filesystem || "disk")}-${index}`}><TableCell>{stringValue(item.mount || item.filesystem)}</TableCell><TableCell>{formatBytes(item.usedBytes)}</TableCell><TableCell>{formatBytes(item.totalBytes)}</TableCell><TableCell>{formatPercent(item.usage ?? item.percent, 1)}</TableCell></TableRow>)}</TableBody></Table></CardContent>
      </Card>}
    </>
  );
}
function HistoryCharts({
  points,
  loading,
  error,
}: {
  points: Array<Record<string, unknown>>;
  loading: boolean;
  error?: Error;
}) {
  const { t } = useI18n();
  const charts: Array<{ metricKey: string; label: string; unit: string; color: string }> = [
    { metricKey: "cpu", label: t("core.cpu"), unit: "%", color: "#2563eb" },
    { metricKey: "memory", label: t("core.memory"), unit: "%", color: "#7c3aed" },
    { metricKey: "diskUsage", label: t("dashboard.disk"), unit: "%", color: "#d97706" },
    { metricKey: "networkReceive", label: t("core.networkReceive"), unit: "B/s", color: "#059669" },
    { metricKey: "networkTransmit", label: t("core.networkTransmit"), unit: "B/s", color: "#0f766e" },
    { metricKey: "load", label: t("core.systemLoad"), unit: "load", color: "#dc2626" },
  ];
  return (
    <div className="space-y-4">
      {loading ? <Loading /> : error ? <ErrorCard error={error} /> : !points.length ? <Card><CardContent><Empty label={t("core.historyUnavailable")} /></CardContent></Card> : <>
        <div className="grid gap-4 lg:grid-cols-2">
          {charts.map((chart) => <MetricChart key={chart.metricKey} {...chart} points={points} />)}
        </div>
        <Card>
          <CardHeader><CardTitle>{t("core.monitoringHistory")}</CardTitle><CardDescription>{t("core.historySourceDescription")}</CardDescription></CardHeader>
          <CardContent className="overflow-x-auto">
            <Table><TableHeader><TableRow><TableHead>{t("core.createdAt")}</TableHead><TableHead>{t("core.cpu")}</TableHead><TableHead>{t("core.memory")}</TableHead><TableHead>{t("dashboard.disk")}</TableHead><TableHead>{t("core.systemLoad")}</TableHead></TableRow></TableHeader><TableBody>{points.map((point, index) => <TableRow key={String(point.capturedAt || index)}><TableCell>{formatTimestamp(point.capturedAt)}</TableCell><TableCell>{formatMetric(point.cpu)}</TableCell><TableCell>{formatMetric(point.memory)}</TableCell><TableCell>{formatMetric(point.diskUsage)}</TableCell><TableCell>{formatMetric(point.load)}</TableCell></TableRow>)}</TableBody></Table>
          </CardContent>
        </Card>
      </>}
    </div>
  );
}

function metricRecord(value: unknown) {
  return record(value);
}

function metricValue(point: JsonRecord, key: string) {
  const metric = metricRecord(point[key]);
  const raw = metric.avg ?? metric.average ?? metric.value;
  if (raw === null || raw === undefined || raw === "") return undefined;
  const value = Number(raw);
  return Number.isFinite(value) ? value : undefined;
}

function formatMetric(value: unknown) {
  const metric = metricRecord(value);
  const min = Number(metric.min);
  const avg = Number(metric.avg ?? metric.average);
  const max = Number(metric.max);
  if (![min, avg, max].every(Number.isFinite)) return "—";
  return `${min.toFixed(1)} / ${avg.toFixed(1)} / ${max.toFixed(1)}`;
}

function MetricChart({
  metricKey,
  label,
  unit,
  color,
  points,
}: {
  metricKey: string;
  label: string;
  unit: string;
  color: string;
  points: Array<Record<string, unknown>>;
}) {
  const values = points.map((point) => metricValue(point, metricKey));
  const numeric = values.filter((value): value is number => value !== undefined);
  if (!numeric.length) return <Card><CardHeader className="pb-2"><CardTitle className="text-sm">{label}</CardTitle></CardHeader><CardContent className="py-10 text-center text-sm text-muted-foreground">暂无该指标数据</CardContent></Card>;
  const maximum = Math.max(...numeric, 1);
  const minimum = Math.min(...numeric, 0);
  const spread = maximum - minimum || 1;
  const width = 640;
  const height = 180;
  let previousDefined = false;
  const path = values.map((value, index) => {
    if (value === undefined) {
      previousDefined = false;
      return "";
    }
    const x = values.length === 1 ? width / 2 : (index / (values.length - 1)) * width;
    const y = height - ((value - minimum) / spread) * (height - 18) - 9;
    const command = previousDefined ? "L" : "M";
    previousDefined = true;
    return `${command}${x.toFixed(1)},${y.toFixed(1)}`;
  }).join(" ");
  const average = numeric.reduce((sum, value) => sum + value, 0) / numeric.length;
  return <Card><CardHeader className="pb-2"><div className="flex items-center justify-between gap-3"><div><CardTitle className="text-sm">{label}</CardTitle><CardDescription>{unit} · min {minimum.toFixed(1)} · avg {average.toFixed(1)} · max {maximum.toFixed(1)}</CardDescription></div><span className="h-2.5 w-2.5 rounded-full" style={{ backgroundColor: color }} /></div></CardHeader><CardContent><svg viewBox={`0 0 ${width} ${height}`} role="img" aria-label={label} className="h-44 w-full overflow-visible"><path d={`M0,${height - 9} L${width},${height - 9}`} stroke="currentColor" strokeOpacity="0.12" /><path d={path} fill="none" stroke={color} strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" />{values.map((value, index) => { if (value === undefined) return null; const x = values.length === 1 ? width / 2 : (index / (values.length - 1)) * width; const y = height - ((value - minimum) / spread) * (height - 18) - 9; return <circle key={`${index}-${value}`} cx={x} cy={y} r="3.5" fill={color} tabIndex={0} aria-label={`${formatTimestamp(points[index].capturedAt)} · ${value.toFixed(2)} ${unit}`}><title>{`${formatTimestamp(points[index].capturedAt)} · ${value.toFixed(2)} ${unit}`}</title></circle>; })}</svg><div className="mt-2 flex justify-between gap-2 text-[11px] text-muted-foreground"><span>{formatTimestamp(points[0]?.capturedAt)}</span><span>范围 {minimum.toFixed(1)}–{maximum.toFixed(1)} {unit}</span><span>{formatTimestamp(points[points.length - 1]?.capturedAt)}</span></div></CardContent></Card>;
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
  } = useV8Hosts(preferredHostId);
  const hostReady = requestedHostReady ?? canUseCapability("terminal");
  const hostReadyMessage = requestedHostReadyMessage || readinessMessage("terminal");
  const [output, setOutput] = useState("");
  const [input, setInput] = useState("");
  const [connected, setConnected] = useState(false);
  const [error, setError] = useState("");
  const socketRef = useRef<WebSocket | null>(null);
  const socketGenerationRef = useRef(0);
  const mode = String(host?.connectionMode || "agent");
  function disconnect() {
    socketGenerationRef.current += 1;
    socketRef.current?.close();
    socketRef.current = null;
    setConnected(false);
  }
  function connect() {
    if (!hostId || !hostReady) return;
    disconnect();
    setError("");
    const socket = new WebSocket(wsURL(v8TerminalURL(hostId, mode)));
    const generation = ++socketGenerationRef.current;
    socketRef.current = socket;
    socket.onopen = () => {
      if (generation !== socketGenerationRef.current || socketRef.current !== socket) return;
      setConnected(true);
      setOutput(
        (value) => `${value}${value ? "\n" : ""}[${t("core.connected")}]`,
      );
    };
    socket.onmessage = (event) => {
      if (generation !== socketGenerationRef.current || socketRef.current !== socket) return;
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
    socket.onerror = () => {
      if (generation === socketGenerationRef.current && socketRef.current === socket) setError(t("core.sessionFailed"));
    };
    socket.onclose = () => {
      if (generation !== socketGenerationRef.current || socketRef.current !== socket) return;
      setConnected(false);
      socketRef.current = null;
    };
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
          <CardDescription>{t("core.coreApiDescription")}</CardDescription>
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
  } = useV8Hosts(preferredHostId);
  const hostReady = requestedHostReady ?? canUseCapability("files");
  const hostReadyMessage = requestedHostReadyMessage || readinessMessage("files");
  const [socket, setSocket] = useState<WebSocket | null>(null);
  const [entries, setEntries] = useState<FileEntry[]>([]);
  const [roots, setRoots] = useState<string[]>([]);
  const [path, setPath] = useState("");
  const [error, setError] = useState("");
  const [pendingDelete, setPendingDelete] = useState<FileEntry | null>(null);
  const mode = String(host?.connectionMode || "agent");
  const socketGenerationRef = useRef(0);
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
    const generation = ++socketGenerationRef.current;
    socket?.close();
    const next = new WebSocket(wsURL(v8FileURL(hostId, mode)));
    setError("");
    next.onopen = () => {
      if (generation !== socketGenerationRef.current) return;
      next.send(JSON.stringify({ type: "file", request: { action: "drives" } }));
    };
    next.onerror = () => {
      if (generation === socketGenerationRef.current) setError(t("core.sessionFailed"));
    };
    next.onclose = () => {
      if (generation === socketGenerationRef.current) setSocket(null);
    };
    next.onmessage = (event) => {
      if (generation !== socketGenerationRef.current) return;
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
            if (values.length === 0) {
              setPath("");
              setEntries([]);
              setError(t("core.directFileRootsUnavailable"));
              return;
            }
            if (values[0]) {
              setError("");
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
  } = useV8Hosts(preferredHostId);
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
  const hostReadyMessage = requestedHostReadyMessage || readinessMessage(operationCapability);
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
      const response = await v8Api.runHostOperation(hostId, area, {
        area,
        action,
        ...extra,
      });
      if (!operationResponseSucceeded(record(response), area, action)) {
        throw new Error(t("core.operationFailed"));
      }
      const result = record(response.result);
      const value = result.output ?? result.Output ?? response;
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
        description={t("core.coreApiDescription")}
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
  } = useV8Hosts(hostId);
  const hostReady = requestedHostReady ?? canUseCapability("files");
  const hostReadyMessage = requestedHostReadyMessage || readinessMessage("files");
  const transfers = useV8Query(
    (signal) =>
      v8Api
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
        await v8Api.createTransfer({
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
  const tasks = useV8Query(() => v8Api.listTasks(), []);
  const [selected, setSelected] = useState<string>("");
  const detail = useV8Query(
    () => (selected ? v8Api.getTask(selected) : Promise.resolve(undefined)),
    [selected],
  );
  const logs = useV8Query(
    () =>
      selected ? v8Api.getTaskLogs(selected) : Promise.resolve(undefined),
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
  // Every API call is audited as "api.v8.request"; hide that stream by default
  // so operator actions (logins, file, service, host changes) stay visible.
  const [showRequests, setShowRequests] = useState(false);
  const [keyword, setKeyword] = useState("");
  const audit = useV8Query(
    () => v8Api.listAudit({ query: showRequests ? "?limit=200" : "?limit=200&excludeAction=api.v8.request" }),
    [showRequests],
  );
  const needle = keyword.trim().toLowerCase();
  const events = responseItems(audit.data, "events").filter((item) =>
    !needle || [item.username, item.userId, item.action, item.target, item.message, item.hostId].some((value) => String(value || "").toLowerCase().includes(needle)),
  );
  return (
    <div className="space-y-6">
      <PageHeader
        title={t("nav.audit.label")}
        description={t("nav.audit.description")}
        actions={
          <>
            <label className="relative">
              <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
              <input value={keyword} onChange={(event) => setKeyword(event.target.value)} placeholder="筛选用户、操作或目标" aria-label="筛选审计记录" className="h-9 w-56 rounded-lg border bg-background pl-8 pr-2 text-sm" />
            </label>
            <label className="flex h-9 cursor-pointer items-center gap-2 rounded-lg border bg-background px-3 text-sm text-muted-foreground">
              <input type="checkbox" checked={showRequests} onChange={(event) => setShowRequests(event.target.checked)} />
              显示接口请求日志
            </label>
            <Button variant="outline" onClick={audit.reload}>
              <RefreshCw className="h-4 w-4" />
              {t("common.refresh")}
            </Button>
          </>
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
                  <TableHead>目标</TableHead>
                  <TableHead>{t("common.status")}</TableHead>
                  <TableHead>{t("core.serverResponse")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {events.map((item, index) => {
                  const outcome = stringValue(item.outcome || item.status).toLowerCase();
                  return (
                    <TableRow key={String(item.id || index)}>
                      <TableCell className="whitespace-nowrap tabular-nums text-muted-foreground">
                        {formatTimestamp(item.createdAt || item.time)}
                      </TableCell>
                      <TableCell className="whitespace-nowrap font-medium">
                        {stringValue(item.username || item.userId)}
                      </TableCell>
                      <TableCell><code className="rounded bg-muted px-1.5 py-0.5 text-xs">{stringValue(item.action)}</code></TableCell>
                      <TableCell className="max-w-[16rem] truncate text-muted-foreground" title={stringValue(item.target)}>{stringValue(item.target)}</TableCell>
                      <TableCell>
                        <Badge variant={outcome === "success" ? "success" : outcome === "failed" || outcome === "denied" ? "danger" : "secondary"}>
                          {statusLabel(outcome, t)}
                        </Badge>
                      </TableCell>
                      <TableCell className="max-w-md truncate" title={stringValue(item.message)}>
                        {stringValue(item.message)}
                      </TableCell>
                    </TableRow>
                  );
                })}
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
  const users = useV8Query(() => v8Api.listUsers(), []);
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [role, setRole] = useState("member");
  const [message, setMessage] = useState("");
  async function create(event: FormEvent) {
    event.preventDefault();
    try {
      await v8Api.createUser({ username, password, role });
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

export type SettingsSection = "general" | "appearance" | "members" | "credentials" | "notifications" | "security" | "advanced" | "about" | "runtime" | "agent" | "ai";

export function SettingsPage({ section = "general" }: { section?: SettingsSection } = {}) {
  const { t, language, setLanguage } = useI18n();
  const { toast } = useToast();
  const { mode, setMode } = useTheme();
  const settings = useV8Query(() => v8Api.getSettings(), []);
  const features = useV8Query(() => v8Api.getFeatures(), []);
  const runtime = useV8Query(
    "runtime-contract",
    (signal) => getRuntimeManifest(signal),
    [],
    { cacheTtlMs: 10_000, staleWhileRevalidate: false, retry: 0, timeoutMs: 3_000 },
  );
  const agentContext = useV8Hosts();
  const isAdmin = agentContext.isAdmin;
  const currentSection: SettingsSection = section === "advanced" && !isAdmin ? "general" : section;
  const [value, setValue] = useState<JsonRecord>({});
  const [webhookEndpoint, setWebhookEndpoint] = useState("");
  const [webhookEnabled, setWebhookEnabled] = useState(false);
  const [webhookBusy, setWebhookBusy] = useState(false);
  const [webhookLoading, setWebhookLoading] = useState(false);
  const [webhookLoaded, setWebhookLoaded] = useState(false);
  const [webhookStatus, setWebhookStatus] = useState("");
  const [webhookError, setWebhookError] = useState("");
  useEffect(() => {
    if (settings.data?.settings) setValue(settings.data.settings);
  }, [settings.data]);
  useEffect(() => {
    if (currentSection !== "notifications" || !isAdmin) return;
    const controller = new AbortController();
    setWebhookLoading(true);
    setWebhookLoaded(false);
    setWebhookError("");
    void v8Api.getNotificationWebhook({ signal: controller.signal }).then((response) => {
      if (controller.signal.aborted) return;
      if (response?.success && response.settings) {
        setWebhookEndpoint(response.settings.endpoint || "");
        setWebhookEnabled(Boolean(response.settings.enabled));
        setWebhookStatus(response.settings.lastDeliveryStatus || "");
        setWebhookError(response.settings.lastDeliveryError || "");
        setWebhookLoaded(true);
      } else {
        throw new Error(t("settings.webhookLoadFailed"));
      }
    }).catch((error) => {
      if (!controller.signal.aborted) {
        setWebhookError(errorMessage(error, t));
        toast(t("settings.webhookLoadFailed"), errorMessage(error, t));
      }
    }).finally(() => {
      if (!controller.signal.aborted) setWebhookLoading(false);
    });
    return () => controller.abort();
  }, [currentSection, isAdmin, t, toast]);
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
      key: "auditHistoryRetentionDays",
      label: t("core.settingAuditHistoryRetentionDays"),
      type: "number",
      min: 0,
      max: 3650,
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
  const visibleFields = currentSection === "general"
    ? settingFields.filter((field) => ["defaultDir", "toastDuration"].includes(field.key))
    : currentSection === "agent"
      ? settingFields.filter((field) => ["terminalFontSize", "softwareTaskMaxConcurrency", "softwareTaskTimeoutSeconds", "softwareTaskRetentionDays", "softwareTaskLogRetentionDays"].includes(field.key))
      : currentSection === "runtime"
        ? settingFields.filter((field) => ["monitorInterval", "monitorSampleIntervalSeconds", "monitorRetentionDays", "monitorMaxConcurrency", "alertHistoryRetentionDays", "notificationHistoryRetentionDays"].includes(field.key))
        : [];
  const settingsSections: Array<{ key: SettingsSection; label: string }> = [
    { key: "general", label: t("settings.sections.general") },
    { key: "appearance", label: t("settings.sections.appearance") },
    { key: "members", label: t("settings.sections.members") },
    { key: "credentials", label: t("settings.sections.credentials") },
    { key: "ai", label: t("settings.sections.ai") },
    { key: "notifications", label: t("settings.sections.notifications") },
    { key: "security", label: t("settings.sections.security") },
    ...(isAdmin ? [{ key: "advanced" as const, label: t("settings.sections.advanced") }] : []),
    { key: "about", label: t("settings.sections.about") },
  ];
  const runtimeState = runtime.data ? compareRuntimeContract(runtime.data) : undefined;
  const runtimeStatusLabel = runtimeState
    ? ({
        aligned: t("settings.runtimeStatusAligned"),
        mismatch: t("settings.runtimeStatusMismatch"),
        unavailable: t("settings.runtimeStatusUnavailable"),
        development: t("settings.runtimeStatusDevelopment"),
      } as const)[runtimeState.status]
    : t("common.loading");
  const capabilityGroups = new Map<string, ReturnType<typeof capabilityEntries>>();
  for (const entry of capabilityEntries((features.data?.features || {}) as Record<string, unknown>, t)) {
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
      const response = await v8Api.saveSettings(payload);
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
  async function saveWebhook() {
    setWebhookBusy(true);
    try {
      const response = await v8Api.saveNotificationWebhook({ enabled: webhookEnabled, endpoint: webhookEndpoint.trim() });
      if (!response?.success) throw new Error(t("core.operationFailed"));
      setWebhookStatus(response.settings?.lastDeliveryStatus || "");
      setWebhookError(response.settings?.lastDeliveryError || "");
      toast(t("settings.webhookSaved"));
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setWebhookBusy(false);
    }
  }
  async function testWebhook() {
    setWebhookBusy(true);
    try {
      const response = await v8Api.testNotificationWebhook();
      if (!response?.success) throw new Error(t("core.operationFailed"));
      setWebhookStatus(response.settings?.lastDeliveryStatus || "success");
      setWebhookError(response.settings?.lastDeliveryError || "");
      toast(t("settings.webhookTestSuccess"));
    } catch (error) {
      setWebhookStatus("failed");
      setWebhookError(errorMessage(error, t));
      toast(t("settings.webhookTestFailed"), errorMessage(error, t));
    } finally {
      setWebhookBusy(false);
    }
  }
  return (
    <div className="space-y-6">
      <PageHeader
        title={t(`settings.sections.${currentSection}`)}
        description={t(`settings.sectionDescriptions.${currentSection}`)}
        actions={
          ["general", "runtime", "agent"].includes(currentSection) && <Button onClick={save} disabled={settings.loading || !settings.data}>
            <CheckCircle2 className="h-4 w-4" />
            {t("core.save")}
          </Button>
        }
      />
      <nav aria-label={t("settings.navigation")} className="flex flex-wrap gap-2 rounded-xl border bg-card p-2">
        {settingsSections.map((item) => (
          <a key={item.key} href={appPath(`/settings/${item.key}`)} className={`rounded-lg px-3 py-2 text-sm ${currentSection === item.key ? "bg-accent font-medium text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`}>
            {item.label}
          </a>
        ))}
      </nav>
      {settings.error && <ErrorCard error={settings.error} />}
      {currentSection === "general" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.generalSettings")}</CardTitle>
          <CardDescription>{t("settings.generalSettingsDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          {visibleFields.map((field) => (
            <SettingsField key={field.key} field={field} value={value} onChange={setValue} />
          ))}
        </CardContent>
      </Card>}
      {currentSection === "appearance" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.appearanceSettings")}</CardTitle>
          <CardDescription>{t("settings.appearanceSettingsDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <label className="space-y-1 text-sm">
            <span className="text-muted-foreground">{t("core.themeMode")}</span>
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
      </Card>}
      {currentSection === "members" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.members")}</CardTitle>
          <CardDescription>{t("settings.sectionDescriptions.members")}</CardDescription>
        </CardHeader>
        <CardContent>
          <a className="inline-flex h-10 items-center rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground" href={appPath("/users")}>{t("settings.openMembers")}</a>
        </CardContent>
      </Card>}
      {currentSection === "credentials" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.credentials")}</CardTitle>
          <CardDescription>{t("settings.credentialsDescription")}</CardDescription>
        </CardHeader>
        <CardContent>
          <a className="inline-flex h-10 items-center rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground" href={appPath("/hosts")}>{t("settings.openHostCredentials")}</a>
        </CardContent>
      </Card>}
      {currentSection === "notifications" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.notifications")}</CardTitle>
          <CardDescription>{t("settings.sectionDescriptions.notifications")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-5">
          <div className="flex flex-wrap gap-2">
            <a className="inline-flex h-10 items-center rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground" href={appPath("/notifications")}>{t("settings.openNotifications")}</a>
          </div>
          {isAdmin && <div className="space-y-4 rounded-lg border p-4">
            <div>
              <h3 className="font-medium">{t("settings.webhookTitle")}</h3>
              <p className="mt-1 text-sm text-muted-foreground">{t("settings.webhookDescription")}</p>
            </div>
            {webhookLoading && <p role="status" className="text-xs text-muted-foreground">{t("settings.webhookLoading")}</p>}
            {!webhookLoading && !webhookLoaded && webhookError && <p role="alert" className="text-sm text-destructive">{t("settings.webhookLoadFailed")}: {webhookError}</p>}
            <label className="flex items-center gap-2 text-sm">
              <input type="checkbox" checked={webhookEnabled} disabled={!webhookLoaded || webhookLoading || webhookBusy} onChange={(event) => setWebhookEnabled(event.target.checked)} />
              <span>{t("settings.webhookEnabled")}</span>
            </label>
            <label className="block space-y-1 text-sm">
              <span className="text-muted-foreground">{t("settings.webhookEndpoint")}</span>
              <input type="url" inputMode="url" autoComplete="off" value={webhookEndpoint} disabled={!webhookLoaded || webhookLoading || webhookBusy} onChange={(event) => setWebhookEndpoint(event.target.value)} placeholder="http://127.0.0.1:9009/events" className="h-10 w-full rounded-md border bg-background px-3 font-mono text-sm disabled:cursor-not-allowed disabled:opacity-60" />
            </label>
            <div className="flex flex-wrap gap-2">
              <Button onClick={() => void saveWebhook()} disabled={!webhookLoaded || webhookLoading || webhookBusy || (webhookEnabled && !webhookEndpoint.trim())}>{webhookBusy ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{t("core.save")}</Button>
              <Button variant="outline" onClick={() => void testWebhook()} disabled={!webhookLoaded || webhookLoading || webhookBusy || !webhookEnabled}>{webhookBusy ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{t("settings.webhookSendTest")}</Button>
            </div>
            {(webhookStatus || webhookError) && <p role="status" className={`text-sm ${webhookStatus === "failed" ? "text-destructive" : "text-muted-foreground"}`}>
              {webhookStatus === "failed" ? t("settings.webhookDeliveryFailed") : <>{t("settings.webhookLastStatus")} <code>{webhookStatus}</code></>}
              {webhookError && <span className="ml-2">{webhookError}</span>}
            </p>}
          </div>}
        </CardContent>
      </Card>}
      {currentSection === "security" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.security")}</CardTitle>
          <CardDescription>{t("settings.securityDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="text-sm text-muted-foreground">{t("settings.securityDescription")}</CardContent>
      </Card>}
      {currentSection === "advanced" && isAdmin && <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.advanced")}</CardTitle>
          <CardDescription>{t("settings.sectionDescriptions.advanced")}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          <a className="inline-flex h-10 items-center rounded-md border px-4 text-sm font-medium hover:bg-muted" href={appPath("/plugins")}>{t("settings.openPlugins")}</a>
          <a className="inline-flex h-10 items-center rounded-md border px-4 text-sm font-medium hover:bg-muted" href={appPath("/mcp")}>{t("settings.openMcp")}</a>
          <a className="inline-flex h-10 items-center rounded-md border px-4 text-sm font-medium hover:bg-muted" href={appPath("/settings/runtime")}>{t("settings.openRuntime")}</a>
          <a className="inline-flex h-10 items-center rounded-md border px-4 text-sm font-medium hover:bg-muted" href={appPath("/settings/agent")}>{t("settings.openConnectionDetails")}</a>
        </CardContent>
      </Card>}
      {currentSection === "about" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.about")}</CardTitle>
          <CardDescription>{t("settings.sectionDescriptions.about")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2">
          <SettingsInfoItem label={t("settings.productName")} value="Server Panel V8" />
          <SettingsInfoItem label={t("settings.version")} value={runtime.data?.version || "—"} />
          <p className="text-sm text-muted-foreground sm:col-span-2">{t("settings.aboutTechnicalHint")}</p>
        </CardContent>
      </Card>}
      {currentSection === "runtime" && <>
      <Card>
        <CardHeader>
          <CardTitle>{t("settings.runtimeTitle")}</CardTitle>
          <CardDescription>{t("settings.runtimeDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <SettingsInfoItem label={t("settings.version")} value={runtime.data?.version || "—"} />
          <SettingsInfoItem label={t("settings.commit")} value={runtime.data?.commit || "—"} mono />
          <SettingsInfoItem label={t("settings.frontendHash")} value={runtime.data?.builtFrontendHash || runtime.data?.frontendHash || "—"} mono />
          <SettingsInfoItem label={t("settings.contractHash")} value={runtimeState?.backendHash || runtime.data?.apiContractHash || "—"} mono />
          <SettingsInfoItem label={t("settings.runtimeStatus")} value={runtimeStatusLabel} />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("settings.capabilityGroups")}</CardTitle>
          <CardDescription>{t("core.runtimeCapabilitiesDescription")}</CardDescription>
        </CardHeader>
        <CardContent>
          {features.loading ? (
            <Loading />
          ) : features.error ? (
            <ErrorCard error={features.error} />
          ) : (
            <div className="space-y-6">
              {[...capabilityGroups.entries()].map(([category, entries]) => (
                <section key={category}>
                  <h2 className="mb-3 text-sm font-semibold">{capabilityCategoryLabel(category as Parameters<typeof capabilityCategoryLabel>[0], t)}</h2>
                  <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                    {entries.map(({ key, name, metadata, state }) => (
                      <div key={key} className="rounded-lg border bg-muted/20 p-3">
                        <p className="text-sm font-medium">{name}</p>
                        <p className="mt-1 text-xs text-muted-foreground">{t(metadata.description)}</p>
                        <Badge className="mt-2" variant={state === "enabled" ? "success" : state === "unavailable" ? "secondary" : "warning"}>
                          {capabilityStateLabel(state, t)}
                        </Badge>
                      </div>
                    ))}
                  </div>
                </section>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
      <SettingsFieldsCard fields={visibleFields} value={value} onChange={setValue} />
      </>}
      {currentSection === "agent" && <>
      <Card>
        <CardHeader>
          <CardTitle>{t("settings.agentTitle")}</CardTitle>
          <CardDescription>{t("settings.agentDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <SettingsInfoItem label={t("settings.currentHost")} value={agentContext.host?.name || agentContext.host?.address || t("settings.noAgentHost")} />
          <SettingsInfoItem label={t("settings.agentStatus")} value={statusLabel(agentContext.capabilities.data?.agent?.status, t)} />
          <SettingsInfoItem label={t("settings.agentVersion")} value={agentContext.capabilities.data?.agent?.version || "—"} />
          <SettingsInfoItem label={t("settings.protocol")} value="V8" />
          <SettingsInfoItem label={t("settings.connectionInfo")} value={agentContext.host ? `${agentContext.host.address}:${agentContext.host.sshPort || 22} · ${String(agentContext.host.connectionMode || "agent")}` : t("settings.noAgentData")} mono />
          <SettingsInfoItem label={t("settings.capabilitySummary")} value={agentContext.capabilities.data?.agent?.capabilities?.length ? String(agentContext.capabilities.data.agent.capabilities.length) : "—"} />
        </CardContent>
      </Card>
      <SettingsFieldsCard fields={visibleFields} value={value} onChange={setValue} />
      </>}
      {currentSection === "ai" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.aiTitle")}</CardTitle>
          <CardDescription>{t("settings.aiDescription")}</CardDescription>
        </CardHeader>
      </Card>}
    </div>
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
          onChange((current) => ({ ...current, [field.key]: event.target.value }))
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
          <SettingsField key={field.key} field={field} value={value} onChange={onChange} />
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
      <p className={`mt-1 break-all text-sm font-medium ${mono ? "font-mono" : ""}`}>{value}</p>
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
  } =
    useV8Hosts(preferredHostId);
  const hostReady = canUseCapability("database");
  const [engine, setEngine] = useState("mysql");
  const [credentialId, setCredentialId] = useState("");
  const [database, setDatabase] = useState("");
  const [pending, setPending] = useState<{
    action: "create" | "restore" | "delete";
    id?: string;
  } | null>(null);
  const backups = useV8Query(
    (signal) =>
      hostId
        ? v8Api.listDatabaseBackups(hostId, { signal })
        : Promise.resolve(undefined),
    [hostId, hostReady],
    {
      enabled: Boolean(hostId && hostReady),
      passSignal: true,
      dedupKey: hostId ? `host-backups:${hostId}` : undefined,
    },
  );
  const credentials = useV8Query(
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
        const response = await v8Api.createDatabaseBackup(hostId, {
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
          const response = await v8Api.restoreDatabase(hostId, {
            engine: stringValue(item.engine, engine),
            credentialId,
            database: stringValue(item.database, database),
            restoreDatabase: stringValue(item.database, database),
            backupId: pending.id || "",
            confirm: true,
          });
          if (response.success !== true)
            throw new Error(t("core.operationFailed"));
        } else {
          const response = await v8Api.deleteDatabaseBackup(hostId, pending.id || "", { confirm: true });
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
                  ? v8DatabaseBackupURL(hostId, stringValue(item.id, ""))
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
const DockerPage = lazy(() =>
  import("@/pages/docker-page").then((module) => ({
    default: module.DockerPage,
  })),
);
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
