import { lazyPage } from "@/lib/stale-bundle";
import { AccountSection } from "@/pages/account-settings";
import { SecuritySection } from "@/pages/security-settings";
import { AppearancePreferences, ThemePicker, GeneralPreferences, LoginPageSettings, NotificationPreferences, SessionPreferences, TerminalPreferences } from "@/pages/settings-preferences";
import { AISection, ChannelsSection, SystemSection } from "@/pages/system-settings";
import { useWorkbenchFocused } from "@/layouts/workbench-context";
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
  Files,
  Server,
  ShieldAlert,
  Settings2,
  TerminalSquare,
  Workflow,
  Trash2,
  Wifi,
  XCircle,
} from "lucide-react";
import { v8Api, v8DatabaseBackupURL, v8FileURL, v8TerminalURL, type V8Host } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { LiveMonitor } from "@/pages/monitoring-live";
import { ResourceMonitor } from "@/pages/security-resources";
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
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage, responseError } from "@/errors";
import {
  normalizeTerminalInput,
  terminalOutputFromFrame,
} from "@/api/terminal";
import { hasCapability } from "@/api/capabilities";
import { useToast } from "@/components/ui/toast";
import { useTheme, type ThemeMode } from "@/themes/theme-provider";
const NetworkPage = lazyPage(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.NetworkPage,
  })),
);
const PortsPage = lazyPage(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.PortsPage,
  })),
);
const ProcessesPage = lazyPage(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.ProcessesPage,
  })),
);
const ProductCronPage = lazyPage(() =>
  import("@/pages/cron-page").then((module) => ({
    default: module.ProductCronPage,
  })),
);
const ProductWebsitePage = lazyPage(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.ProductWebsitePage,
  })),
);
const FileManagerPage = lazyPage(() =>
  import("@/pages/file-manager-page").then((module) => ({
    default: module.FileManagerPage,
  })),
);
const ProductTerminalPage = lazyPage(() =>
  import("@/pages/terminal-page").then((module) => ({
    default: module.TerminalPage,
  })),
);
const SoftwareManagementPage = lazyPage(() =>
  import("@/pages/software-management-page").then((module) => ({
    default: module.SoftwareManagementPage,
  })),
);
const DatabaseManagementPage = lazyPage(() =>
  import("@/pages/database-management-page").then((module) => ({
    default: module.DatabaseManagementPage,
  })),
);
const ComposePage = lazyPage(() =>
  import("@/pages/compose-page").then((module) => ({
    default: module.ComposePage,
  })),
);
const BackupCenterPage = lazyPage(() =>
  import("@/pages/backup-center-page").then((module) => ({
    default: module.BackupCenterPage,
  })),
);
const RemoteDesktopPage = lazyPage(() =>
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
import { interfaceKind } from "@/lib/host-network";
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
function monitorStateText(value: unknown, fallback: string, tx: (zh: string, en: string) => string) {
  const state = String(value ?? "").toLowerCase();
  const words: Record<string, string> = { available: tx("可用", "Available"), running: tx("运行中", "Running"), degraded: tx("部分可用", "Degraded"), unavailable: tx("不可用", "Unavailable"), not_configured: tx("未配置", "Not configured") };
  return words[state] || stringValue(value, fallback);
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
    session: session.data?.user as { username?: string; role?: string } | undefined,
    readinessMessage: (name: string) => {
      if (capabilities.loading) return t("core.loading");
      if (capabilities.error) return hostAvailabilityMessage(availabilityState, t, { isAdmin, capability: name, connectionMode }) || errorMessage(capabilities.error, t);
      if (!hostReady) return hostAvailabilityMessage(availabilityState, t, { isAdmin, capability: name, connectionMode });
      if (canUseCapability(name)) return "";
      const reason = capabilities.data?.capabilityMatrix?.find(
        (item) => item.name.toLowerCase() === name.toLowerCase(),
      )?.reason || "";
      const capabilityMessage = capabilityUnavailableMessage(name, connectionMode, t, reason, String((capabilities.data as { system?: { os?: string } } | undefined)?.system?.os ?? ""));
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

/** Host modules in the order of the resource tree; shown as the host header tabs. */
const hostModuleTabs: Array<[string, string]> = [
  ["overview", "core.overview"],
  ["monitoring", "nav.monitor.label"],
  ["terminal", "core.terminal"],
  ["files", "core.files"],
  ["services", "nav.services.label"],
  ["processes", "nav.processes.label"],
  ["cron", "nav.cron.label"],
  ["ports", "nav.ports.label"],
  ["network", "nav.network.label"],
  ["software", "nav.software.label"],
  ["docker", "nav.docker.label"],
  ["compose", "nav.compose.label"],
  ["websites", "nav.websites.label"],
  ["database", "nav.database.label"],
  ["backups", "core.backup"],
  ["remote-desktop", "remoteDesktop.title"],
];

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
    return capabilityUnavailableMessage(capability, connectionMode, t, reason, String((capabilityQuery.data as { system?: { os?: string } } | undefined)?.system?.os ?? ""));
  };
  // Short aliases (`/hosts/:id/desktop`, `/monitor`) share route keys with the
  // header; without them the page title and the selected tab disagree.
  const sectionAlias: Record<string, WorkspaceSection> = { desktop: "remote-desktop", monitor: "monitoring", dashboard: "overview" };
  const requestedSection = sectionAlias[section] ?? section;
  const current = workspaceSections.includes(requestedSection as WorkspaceSection)
    ? (requestedSection as WorkspaceSection)
    : "overview";
  useEffect(() => {
    if (!compact) setSelectedHostId(hostId, { syncUrl: false });
  }, [compact, hostId, setSelectedHostId]);
  // Keep the selected module tab visible when the strip scrolls sideways.
  const moduleNavRef = useRef<HTMLElement>(null);
  useEffect(() => {
    const nav = moduleNavRef.current;
    const active = nav?.querySelector<HTMLElement>('[aria-current="page"]');
    if (!nav || !active) return;
    const left = active.offsetLeft;
    if (left < nav.scrollLeft || left + active.offsetWidth > nav.scrollLeft + nav.clientWidth) nav.scrollTo({ left: Math.max(0, left - 24) });
  }, [current]);
  const system = record(record(capabilities).system);
  const hostSummary = [
    `${host?.address || "—"}${host?.sshPort ? `:${host.sshPort}` : ""}`,
    stringValue(system.os || host?.os, ""),
    stringValue(system.kernel, ""),
    stringValue(system.architecture, ""),
    record(system.memory).total ? localize("内存 {value}", "Memory {value}", { value: stringValue(record(system.memory).total) }) : "",
    agent?.lastHeartbeat ? `${t("hosts.lastHeartbeat")} ${formatTimestamp(agent.lastHeartbeat)}` : "",
  ].filter(Boolean).join(" · ");
  const go = (value: WorkspaceSection | WorkspacePrimarySection) =>
    onNavigate(`/hosts/${encodeURIComponent(hostId)}/${value}`);
  return (
    <div className="host-module space-y-4" data-workbench-host-mode={connectionMode} data-workbench-host-ready={String(hostReadyBase)} data-workbench-terminal-ready={String(sectionReady("terminal"))}>
      {/* The page header already names the host and its status; this bar is
          only the module switcher plus the two everyday shortcuts. */}
      <section className="flex items-center gap-3 max-md:hidden rounded-2xl border border-border/70 bg-card pl-4 pr-2 shadow-elev1" title={hostSummary}>
        <nav ref={moduleNavRef} aria-label={localize("主机模块", "Host modules")} className="relative flex min-w-0 flex-1 gap-5 overflow-x-auto [scrollbar-width:none]">
          {hostModuleTabs.map(([key, label]) => {
            const active = key === current || (key === "overview" && !hostModuleTabs.some(([value]) => value === current));
            return (
              <button
                key={key}
                type="button"
                aria-current={active ? "page" : undefined}
                disabled={key !== "overview" && !hostReadyBase}
                onClick={() => go(key as WorkspaceSection)}
                className={`-mb-px h-10 shrink-0 whitespace-nowrap border-b-2 text-[13px] transition-colors disabled:opacity-40 ${active ? "border-primary font-semibold text-foreground" : "border-transparent text-muted-foreground hover:text-foreground"}`}
              >
                {t(label)}
              </button>
            );
          })}
        </nav>
        <div className="flex shrink-0 gap-1.5 border-l border-border/70 py-1.5 pl-2">
          <Button size="sm" variant="ghost" disabled={!sectionReady("terminal")} onClick={() => go("terminal")}><TerminalSquare className="h-4 w-4" />{t("core.terminal")}</Button>
          <Button size="sm" variant="ghost" disabled={!hostReadyBase} onClick={() => go("files")}><Files className="h-4 w-4" />{t("core.files")}</Button>
        </div>
      </section>
      {!hostReadyBase && (
        <HostAvailabilityNotice
          state={availabilityState}
          message={hostReadyMessage}
        />
      )}
      {connectionMode === "direct" && system.privilege === "none" && (
        <section role="note" className="flex items-start gap-3 rounded-2xl border border-amber-500/30 bg-amber-500/[0.07] px-4 py-3 text-sm">
          <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
          <div className="min-w-0 flex-1 space-y-1">
            <p className="font-medium">{localize("当前 SSH 账号没有 root 或免密 sudo 权限", "This SSH account has neither root nor passwordless sudo")}</p>
            <p className="text-xs leading-relaxed text-muted-foreground">
              {localize(
                "查看类功能正常；服务启停、软件安装、端口所属进程、Docker 与网站等需要管理员权限的操作会失败。任选其一即可：为该账号配置免密 sudo、改用 root 凭据，或安装 Agent（推荐，响应更快）。",
                "Read-only views work; service control, software installs, port owners, Docker and websites need administrator rights and will fail. Pick one: allow passwordless sudo for this account, use a root credential, or install the Agent (recommended, faster).",
              )}
            </p>
          </div>
          <Button size="sm" variant="outline" className="shrink-0" onClick={() => onNavigate("/hosts")}>{localize("编辑主机", "Edit host")}</Button>
        </section>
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
          onBack={() => go("overview")}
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

type OverviewMetric = { available?: boolean; value?: number };

function finiteNumber(value: unknown) {
  const parsed = typeof value === "number" ? value : Number(value);
  return Number.isFinite(parsed) ? parsed : undefined;
}

function percentOf(used: unknown, total: unknown) {
  const usedValue = finiteNumber(used);
  const totalValue = finiteNumber(total);
  return usedValue !== undefined && totalValue && totalValue > 0 ? (usedValue / totalValue) * 100 : undefined;
}

function percentText(value: number | undefined) {
  return value === undefined ? "—" : `${value < 10 ? value.toFixed(1) : Math.round(value)}%`;
}

/** Host workbench overview. Usage comes from live monitoring (the same
 * samples as the dashboard); memory and disk fall back to the Agent's
 * byte counts so the gauges are never blank while a sample is pending. */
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
  const hostId = host?.id || "";
  const monitoring = useV8Query(
    (signal) => v8Api.getMonitoringOverview({ signal }),
    [],
    { passSignal: true, dedupKey: "dashboard-monitoring-overview", enabled: Boolean(hostId) },
  );
  useEffect(() => {
    if (!hostId) return;
    const timer = window.setInterval(() => monitoring.reload(), 15000);
    return () => window.clearInterval(timer);
  }, [hostId, monitoring.reload]);
  const system = record(record(capabilities).system);
  const agent = record(record(capabilities).agent);
  const memory = record(system.memory);
  const disks = Array.isArray(system.disks) ? (system.disks as JsonRecord[]) : [];
  const rootDisk = disks.find((item) => item.mount === "/" || item.mountpoint === "/") || disks[0];
  const hostItems = (record(record(record(monitoring.data).overview).hosts).items as Array<{ hostId?: string; metrics?: Record<string, OverviewMetric> }> | undefined) || [];
  const live = hostItems.find((item) => item.hostId === hostId)?.metrics || {};
  const liveValue = (key: string) => (live[key]?.available ? finiteNumber(live[key]?.value) : undefined);

  const memoryTotal = memory.totalBytes ?? memory.total_bytes ?? memory.total;
  const memoryUsed = memory.usedBytes ?? memory.used_bytes ?? memory.used;
  const cpuUsage = liveValue("cpu") ?? finiteNumber(system.cpuUsage ?? system.cpuPercent);
  const memoryUsage = liveValue("memory") ?? finiteNumber(memory.usedPercent ?? memory.percent) ?? percentOf(memoryUsed, memoryTotal);
  const diskTotal = rootDisk?.totalBytes ?? rootDisk?.total_bytes;
  const diskUsed = rootDisk?.usedBytes ?? rootDisk?.used_bytes;
  const diskUsage = liveValue("disk") ?? finiteNumber(rootDisk?.usagePercent ?? rootDisk?.percent) ?? percentOf(diskUsed, diskTotal);
  const cores = /\((\d+) cores?\)/.exec(String(system.cpuModel || ""))?.[1];
  const load = liveValue("load");
  const interfaces = Array.isArray(system.network) ? (system.network as JsonRecord[]).filter((item) => String(item.key || "").startsWith("interface:")) : [];
  // Physical NICs first, Docker bridges and virtual links last.
  const nicRank = (name: unknown) => ({ physical: 0, wireless: 1, other: 2, virtual: 3, docker: 4, loopback: 5 })[interfaceKind(String(name || ""))];
  const addresses = interfaces
    .filter((item) => item.name !== "lo")
    .sort((left, right) => nicRank(left.name) - nicRank(right.name))
    .flatMap((item) => (Array.isArray(item.addresses) ? (item.addresses as string[]) : []))
    .filter((value) => value.includes(".") && !value.startsWith("127."))
    .map((value) => value.split("/")[0]);
  const facts: Array<[string, unknown]> = [
    [t("hosts.hostname"), system.hostname || host?.name],
    [t("hosts.os"), [system.os, system.osVersion].filter(Boolean).join(" ") || host?.os],
    [t("hosts.kernel"), system.kernel],
    [t("hosts.architecture"), system.architecture],
    [t("core.cpu"), [String(system.cpuModel || system.cpu || "").replace(/\s*\(\d+ cores?\)/, ""), cores ?localize("{count} 核", "{count} cores", { count: cores }) : ""].filter(Boolean).join(" · ")],
    [t("core.memory"), finiteNumber(memoryTotal) ? formatBytes(finiteNumber(memoryTotal)!) : undefined],
    [localize("系统盘", "System disk"), diskTotal ? `${String(rootDisk?.mount || rootDisk?.mountpoint || "/")} · ${formatBytes(finiteNumber(diskTotal) || 0)}` : undefined],
    [t("hosts.lastHeartbeat"), agent.lastHeartbeat ? formatTimestamp(agent.lastHeartbeat) : undefined],
    ["IP", addresses.slice(0, 3).join("、") || host?.address],
  ];
  return (
    <div className="space-y-4">
      <section className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(210px,1fr))]">
        <RingMetric
          label={t("dashboard.cpu")}
          value={percentText(cpuUsage)}
          detail={[cores ? localize("{count} 核", "{count} cores", { count: cores }) : "", load !== undefined ? localize("负载 {value}", "load {value}", { value: load.toFixed(2) }) : ""].filter(Boolean).join(" · ")}
          color="stroke-primary"
        />
        <RingMetric
          label={t("dashboard.memory")}
          value={percentText(memoryUsage)}
          detail={finiteNumber(memoryUsed) !== undefined && finiteNumber(memoryTotal) ? `${formatBytes(finiteNumber(memoryUsed)!)} / ${formatBytes(finiteNumber(memoryTotal)!)}` : ""}
          color="stroke-info"
        />
        <RingMetric
          label={t("dashboard.disk")}
          value={percentText(diskUsage)}
          detail={finiteNumber(diskUsed) !== undefined && finiteNumber(diskTotal) ? `${formatBytes(finiteNumber(diskUsed)!)} / ${formatBytes(finiteNumber(diskTotal)!)}` : ""}
          color="stroke-success"
        />
        <Metric
          icon={Network}
          label={t("core.network")}
          value={liveValue("networkReceive") !== undefined || liveValue("networkTransmit") !== undefined ? `↓ ${formatRate(liveValue("networkReceive"))}  ↑ ${formatRate(liveValue("networkTransmit"))}` : interfaces.length ? localize("{count} 块网卡", "{count} interfaces", { count: interfaces.length }) : "—"}
        />
        <Metric
          icon={Wifi}
          label={t("core.agentState")}
          value={statusLabel(stringValue(agent.status, "unknown"), t)}
        />
      </section>
      <Card>
        <CardHeader>
          <CardTitle>{localize("主机信息", "Host details")}</CardTitle>
        </CardHeader>
        <CardContent>
          <dl className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {facts.map(([label, value]) => (
              <div key={label} className="rounded-xl border border-border/70 bg-muted/30 p-3 transition-colors hover:bg-accent/40">
                <dt className="text-xs font-medium text-muted-foreground">{label}</dt>
                <dd className="mt-1 truncate text-sm font-semibold" title={stringValue(value)}>
                  {stringValue(value || null)}
                </dd>
              </div>
            ))}
          </dl>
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
/** Circular usage gauge; switches to warning/danger colour at 75%/90%. */
function RingMetric({ label, value, detail, color }: { label: string; value: string; detail?: string; color: string }) {
  const match = /(-?\d+(?:\.\d+)?)\s*%/.exec(value);
  const percent = match ? Math.max(0, Math.min(100, Number(match[1]))) : undefined;
  const circumference = 2 * Math.PI * 30;
  const stroke = percent === undefined ? "stroke-muted-foreground/30" : percent >= 90 ? "stroke-destructive" : percent >= 75 ? "stroke-warning" : color;
  return (
    <Card className="flex items-center gap-4 p-4">
      <svg width="76" height="76" viewBox="0 0 76 76" role="img" aria-label={`${label} ${percent === undefined ? localize("未知", "unknown") : `${percent}%`}`} className="shrink-0">
        <circle cx="38" cy="38" r="30" fill="none" className="stroke-muted" strokeWidth="8" />
        <circle cx="38" cy="38" r="30" fill="none" className={`${stroke} transition-[stroke-dasharray] duration-700`} strokeWidth="8" strokeLinecap="round" strokeDasharray={`${((percent ?? 0) / 100) * circumference} ${circumference}`} transform="rotate(-90 38 38)" />
        <text x="38" y="43" textAnchor="middle" className="num fill-foreground" fontSize="15" fontWeight="600">{percent === undefined ? "—" : `${percent < 10 ? percent.toFixed(1) : Math.round(percent)}%`}</text>
      </svg>
      <div className="min-w-0">
        <p className="whitespace-nowrap text-sm font-semibold">{label}</p>
        {detail && <p className="num mt-1 truncate text-xs text-muted-foreground" title={detail}>{detail}</p>}
      </div>
    </Card>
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
  const [range, setRange] = useState("realtime");
  const history = useV8Query(
    (signal) =>
      hostId && range !== "realtime" && range !== "resources"
        ? v8Api
            .getMonitoringRange({ query: { hostId, range }, signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId, range, hostReady, t],
    {
      enabled: Boolean(hostId && hostReady && range !== "realtime" && range !== "resources"),
      passSignal: true,
      dedupKey:
        hostId && range !== "realtime" && range !== "resources"
          ? `monitor-history:${hostId}:${range}`
          : undefined,
    },
  );
  const monitoringStatus = useV8Query(
    (signal) => v8Api.getMonitoringStatus({ signal }),
    [],
    { passSignal: true, dedupKey: "monitoring-status", cacheTtlMs: 5000 },
  );
  const prometheus = record(monitoringStatus.data?.prometheus);
  const prometheusState = String(prometheus.state || "NOT_CONFIGURED").toUpperCase();
  const prometheusVariant = prometheusState === "RUNNING" ? "success" : prometheusState === "DEGRADED" || prometheusState === "ERROR" ? "danger" : "warning";
  const hostName = hosts.data?.hosts.find((host) => host.id === hostId)?.name || hostId || tx("未选择", "None");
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
      <div className="flex flex-wrap items-center gap-2">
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
        {isAdmin ? <Button size="sm" variant={range === "resources" ? "default" : "outline"} onClick={() => setRange("resources")}>{tx("资源监视器", "Resource monitor")}</Button> : null}
        <div className="ml-auto flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span>{tx("目标", "Target")}：{hostName}</span>
          <span>{tx("历史存储", "History store")}</span>
          <Badge variant={monitoringStatus.error ? "danger" : prometheusVariant}>
            {monitoringStatus.loading ? tx("检查中", "Checking") : monitoringStatus.error ? tx("不可用", "Unavailable") : prometheusState === "NOT_CONFIGURED" ? tx("内置", "Built-in") : `Prometheus ${prometheusState}`}
          </Badge>
          {range !== "realtime" && range !== "resources" ? <Button size="sm" variant="outline" onClick={history.reload} loading={history.loading || history.refreshing}><RefreshCw className="h-4 w-4" />{t("core.refreshData")}</Button> : null}
        </div>
      </div>
      {range === "resources" ? (
        <ResourceMonitor hostId={hostId || ""} />
      ) : range === "realtime" ? (
        <LiveMonitor hostId={hostId || ""} enabled={Boolean(hostId && hostReady)} />
      ) : (
        <HistoryCharts
          points={historyRows(history.data?.points || [])}
          loading={history.loading}
          error={history.error}
        />
      )}
    </div>
  );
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
  const availability = record(body.availability);
  const prometheus = record(body.prometheus);
  const metrics = record(body.metrics);
  const none = tx("暂无", "N/A");
  const metricValue = (key: string) => {
    const metric = record(metrics[key]);
    return metric.available === false ? none : formatPercent(metric.value, 1);
  };
  return <div className="space-y-6">
    <PageHeader title={tx("全局监控", "Fleet monitoring")} description={tx("查看所有有权访问主机的实时健康状态与历史数据，每 15 秒自动刷新。", "Live health and history for every host you can access. Refreshes every 15 seconds.")} actions={<Button variant="outline" onClick={overview.reload} loading={overview.refreshing}><RefreshCw className="h-4 w-4" />{t("core.refreshData")}</Button>} />
    {overview.error ? <ErrorCard error={overview.error} /> : null}
    <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <Metric icon={Server} label={tx("主机总数", "Hosts")} value={stringValue(hostState.total)} />
      <Metric icon={CheckCircle2} label={tx("在线主机", "Online")} value={stringValue(hostState.online)} />
      <Metric icon={XCircle} label={tx("离线 / 降级", "Offline / degraded")} value={stringValue(hostState.offline)} />
      <Metric icon={Activity} label={tx("当前告警", "Active alerts")} value={stringValue(record(body.alerts).firing ?? record(body.alerts).active ?? 0)} />
    </div>
    <Card><CardContent className="flex flex-wrap items-center gap-3 py-3 text-sm"><span>{tx("历史存储", "History store")}</span><Badge variant={String(prometheus.state).toLowerCase() === "available" || String(prometheus.state).toUpperCase() === "RUNNING" ? "success" : "warning"}>{monitorStateText(prometheus.state, tx("未配置", "Not configured"), tx)}</Badge><span className="text-muted-foreground">{tx("监控总状态", "Overall")}：{monitorStateText(availability.state, none, tx)}</span></CardContent></Card>
    <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-6">
      <Metric icon={Activity} label={tx("平均 CPU", "Avg CPU")} value={metricValue("cpu")} />
      <Metric icon={Activity} label={tx("平均内存", "Avg memory")} value={metricValue("memory")} />
      <Metric icon={Activity} label={tx("平均磁盘", "Avg disk")} value={metricValue("disk")} />
      <Metric icon={Activity} label={tx("平均负载", "Avg load")} value={String(record(metrics.load).available === false ? none : record(metrics.load).value ?? none)} />
      <Metric icon={Wifi} label={tx("网络接收", "Network in")} value={formatRate(record(metrics.networkReceive).value)} />
      <Metric icon={Wifi} label={tx("网络发送", "Network out")} value={formatRate(record(metrics.networkTransmit).value)} />
    </div>
    <Card><CardHeader><CardTitle>{tx("主机监控状态", "Host monitoring status")}</CardTitle><CardDescription>{tx("连接在线不代表监控已就绪；收到首个样本后才会标记 READY。", "A connected host is READY only after its first sample arrives.")}</CardDescription></CardHeader><CardContent className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>{tx("主机", "Host")}</TableHead><TableHead>{tx("连接", "Connection")}</TableHead><TableHead>{tx("监控状态", "Monitoring")}</TableHead><TableHead>CPU</TableHead><TableHead>{tx("内存", "Memory")}</TableHead><TableHead>{tx("磁盘", "Disk")}</TableHead><TableHead>{tx("最后采样", "Last sample")}</TableHead></TableRow></TableHeader><TableBody>{overview.loading ? <TableRow><TableCell colSpan={7}>{tx("加载中…", "Loading…")}</TableCell></TableRow> : hosts.length ? hosts.map((host, index) => { const metrics = record(host.metrics); const readiness = String(host.readiness || ""); const variant = readiness.toUpperCase() === "READY" ? "success" : readiness.toUpperCase() === "DEGRADED" ? "danger" : "warning"; return <TableRow key={String(host.hostId || index)}><TableCell className="max-w-[220px] truncate">{stringValue(host.name || host.hostId)}</TableCell><TableCell>{stringValue(host.status)}</TableCell><TableCell><Badge variant={variant}>{readiness || none}</Badge></TableCell><TableCell>{formatPercent(record(metrics.cpu).value, 1)}</TableCell><TableCell>{formatPercent(record(metrics.memory).value, 1)}</TableCell><TableCell>{formatPercent(record(metrics.disk).value, 1)}</TableCell><TableCell>{formatTimestamp(host.lastSampleAt)}</TableCell></TableRow>; }) : <TableRow><TableCell colSpan={7}>{tx("暂无可访问主机", "No accessible hosts")}</TableCell></TableRow>}</TableBody></Table></CardContent></Card>
  </div>;
}

type ChartSeries = { key: string; name: string; color: string };
type ChartSpec = { id: string; label: string; kind: "percent" | "rate" | "number"; series: ChartSeries[] };

function HistoryCharts({
  points,
  loading,
  error,
}: {
  points: Array<Record<string, unknown>>;
  loading: boolean;
  error?: Error;
}) {
  const { t, tx } = useI18n();
  const charts: ChartSpec[] = [
    { id: "cpu", label: t("core.cpu"), kind: "percent", series: [{ key: "cpu", name: t("core.cpu"), color: "#5b7f6a" }] },
    { id: "memory", label: t("core.memory"), kind: "percent", series: [{ key: "memory", name: t("core.memory"), color: "#6b8cae" }] },
    { id: "disk", label: t("dashboard.disk"), kind: "percent", series: [{ key: "diskUsage", name: t("dashboard.disk"), color: "#c08a4a" }] },
    { id: "network", label: tx("网络", "Network"), kind: "rate", series: [
      { key: "networkReceive", name: tx("接收", "In"), color: "#5b8fb9" },
      { key: "networkTransmit", name: tx("发送", "Out"), color: "#c27c5a" },
    ] },
    { id: "load", label: t("core.systemLoad"), kind: "number", series: [{ key: "load", name: t("core.systemLoad"), color: "#c46a5a" }] },
  ];
  // One hovered time point is shared, so every chart marks the same moment.
  const [hover, setHover] = useState<number | null>(null);
  // Only metrics the history store actually has are drawn.
  const shown = charts.filter((chart) => chart.series.some((series) => points.some((point) => metricValue(point, series.key) !== undefined)));
  return (
    <div className="space-y-4">
      {loading ? <Loading /> : error ? <ErrorCard error={error} /> : !points.length || !shown.length ? <Card><CardContent><Empty label={t("core.historyUnavailable")} /></CardContent></Card> : <>
        <div className="grid gap-4 lg:grid-cols-2">
          {shown.map((chart) => <MetricChart key={chart.id} chart={chart} charts={shown} points={points} hover={hover} onHover={setHover} />)}
        </div>
        <details className="group rounded-xl border bg-card">
          <summary className="cursor-pointer select-none px-4 py-3 text-sm font-medium text-muted-foreground hover:text-foreground">{tx("查看数据明细（{count} 个时间点）", "Show the data ({count} points)", { count: points.length })}</summary>
          <div className="overflow-x-auto border-t px-4 pb-3">
            <Table><TableHeader><TableRow><TableHead>{tx("时间", "Time")}</TableHead><TableHead>{t("core.cpu")}</TableHead><TableHead>{t("core.memory")}</TableHead><TableHead>{t("dashboard.disk")}</TableHead><TableHead>{tx("接收", "In")}</TableHead><TableHead>{tx("发送", "Out")}</TableHead></TableRow></TableHeader>
              <TableBody>{[...points].reverse().map((point, index) => <TableRow key={String(point.capturedAt || index)}><TableCell className="whitespace-nowrap">{formatTimestamp(point.capturedAt)}</TableCell><TableCell>{chartValue(metricValue(point, "cpu"), "percent")}</TableCell><TableCell>{chartValue(metricValue(point, "memory"), "percent")}</TableCell><TableCell>{chartValue(metricValue(point, "diskUsage"), "percent")}</TableCell><TableCell>{chartValue(metricValue(point, "networkReceive"), "rate")}</TableCell><TableCell>{chartValue(metricValue(point, "networkTransmit"), "rate")}</TableCell></TableRow>)}</TableBody>
            </Table>
          </div>
        </details>
      </>}
    </div>
  );
}

const historyMetricKeys: Record<string, string> = {
  cpu: "cpu",
  memory: "memory",
  disk: "diskUsage",
  network_receive: "networkReceive",
  network_transmit: "networkTransmit",
  load: "load",
  load1: "load",
};

// historyRows turns the range API's one-point-per-metric samples
// ({capturedAt, metric, value}) into one row per timestamp, the shape the
// charts and the history table read ({min, avg, max} per metric). Rows that
// are already wide pass through.
export function historyRows(points: Array<Record<string, unknown>>) {
  if (!points.some((point) => typeof point.metric === "string")) return points;
  const rows = new Map<string, Record<string, unknown>>();
  for (const point of points) {
    const key = historyMetricKeys[String(point.metric)];
    const at = String(point.capturedAt || "");
    if (!key || !at) continue;
    const row = rows.get(at) || { capturedAt: point.capturedAt };
    // A single sample is its own minimum, average and maximum.
    row[key] = { min: point.value, avg: point.value, max: point.value };
    rows.set(at, row);
  }
  return [...rows.values()].sort((a, b) => String(a.capturedAt).localeCompare(String(b.capturedAt)));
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

function chartValue(value: number | undefined, kind: ChartSpec["kind"]) {
  if (value === undefined) return "—";
  if (kind === "number") return value.toFixed(2);
  return kind === "percent" ? `${value.toFixed(1)}%` : formatRate(value);
}

// niceCeiling rounds a rate maximum up to 1, 2 or 5 × a power of ten
// so the gridline labels read as round numbers.
function niceCeiling(value: number) {
  if (value <= 1024) return 1024;
  const magnitude = Math.pow(10, Math.floor(Math.log10(value)));
  for (const step of [1, 2, 5, 10]) if (step * magnitude >= value) return step * magnitude;
  return 10 * magnitude;
}

function axisTime(value: unknown, long: boolean) {
  const date = new Date(String(value || ""));
  if (Number.isNaN(date.getTime())) return "";
  const pad = (part: number) => String(part).padStart(2, "0");
  const clock = `${pad(date.getHours())}:${pad(date.getMinutes())}`;
  return long ? `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${clock}` : clock;
}

/** The hovered moment: its time and every metric recorded then, this chart's first. */
function ChartTooltip({ point, charts, active, side, at }: { point: Record<string, unknown>; charts: ChartSpec[]; active: string; side: "left" | "right"; at: number }) {
  const ordered = [...charts].sort((a, b) => (a.id === active ? -1 : b.id === active ? 1 : 0));
  return (
    <div
      className="pointer-events-none absolute top-1 z-10 w-48 rounded-lg border bg-card/95 p-2.5 text-xs shadow-lg backdrop-blur"
      style={side === "right" ? { left: `calc(${at}% + 12px)` } : { right: `calc(${100 - at}% + 12px)` }}
    >
      <p className="mb-1.5 font-medium tabular-nums">{formatTimestamp(point.capturedAt)}</p>
      <div className="space-y-1">
        {ordered.flatMap((chart) => chart.series.map((item) => {
          const value = metricValue(point, item.key);
          return (
            <div key={item.key} className={`flex items-center justify-between gap-3 ${chart.id === active ? "font-semibold" : "text-muted-foreground"}`}>
              <span className="flex min-w-0 items-center gap-1.5"><i className="h-2 w-2 shrink-0 rounded-full" style={{ backgroundColor: item.color }} /><span className="truncate">{chart.series.length > 1 ? `${chart.label} · ${item.name}` : item.name}</span></span>
              <span className="tabular-nums text-foreground">{chartValue(value, chart.kind)}</span>
            </div>
          );
        }))}
      </div>
    </div>
  );
}

function MetricChart({ chart, charts, points, hover, onHover }: { chart: ChartSpec; charts: ChartSpec[]; points: Array<Record<string, unknown>>; hover: number | null; onHover: (index: number | null) => void }) {
  const { tx } = useI18n();
  const series = chart.series.map((item) => ({ ...item, values: points.map((point) => metricValue(point, item.key)) }));
  const all = series.flatMap((item) => item.values.filter((value): value is number => value !== undefined));
  const peak = Math.max(...all, 0);
  const top = chart.kind === "percent" ? 100 : chart.kind === "number" ? Math.max(1, Math.ceil(peak * 1.2)) : niceCeiling(peak * 1.15);
  const width = 600;
  const height = 210;
  const left = 52;
  const right = 12;
  const topPad = 10;
  const bottom = 26;
  const plotW = width - left - right;
  const plotH = height - topPad - bottom;
  const x = (index: number) => left + (points.length === 1 ? plotW / 2 : (index / (points.length - 1)) * plotW);
  const y = (value: number) => topPad + plotH - (Math.min(value, top) / top) * plotH;
  const first = new Date(String(points[0]?.capturedAt || "")).getTime();
  const last = new Date(String(points[points.length - 1]?.capturedAt || "")).getTime();
  const long = Number.isFinite(first) && Number.isFinite(last) && last - first > 24 * 3600 * 1000;
  const tickCount = Math.min(points.length, 5);
  const ticks = Array.from(new Set(Array.from({ length: tickCount }, (_, index) => Math.round((index / Math.max(tickCount - 1, 1)) * (points.length - 1)))));
  const pathFor = (values: Array<number | undefined>) => {
    let open = false;
    return values.map((value, index) => {
      if (value === undefined) { open = false; return ""; }
      const command = open ? "L" : "M";
      open = true;
      return `${command}${x(index).toFixed(1)},${y(value).toFixed(1)}`;
    }).join(" ");
  };
  const single = series.length === 1 ? series[0] : null;
  const defined = single ? single.values.map((value, index) => ({ value, index })).filter((item): item is { value: number; index: number } => item.value !== undefined) : [];
  const area = single && defined.length > 1 ? `M${x(defined[0].index).toFixed(1)},${y(0)} ${defined.map((item) => `L${x(item.index).toFixed(1)},${y(item.value).toFixed(1)}`).join(" ")} L${x(defined[defined.length - 1].index).toFixed(1)},${y(0)} Z` : "";
  return (
    <Card>
      <CardHeader className="pb-1">
        <div className="flex items-start justify-between gap-3">
          <CardTitle className="shrink-0 whitespace-nowrap text-sm">{chart.label}</CardTitle>
          <div className="flex flex-wrap justify-end gap-x-4 gap-y-1 text-right">
            {series.map((item) => {
              const numeric = item.values.filter((value): value is number => value !== undefined);
              const latest = [...item.values].reverse().find((value) => value !== undefined);
              const average = numeric.length ? numeric.reduce((sum, value) => sum + value, 0) / numeric.length : undefined;
              return (
                <div key={item.key}>
                  <p className="flex items-center justify-end gap-1.5 text-base font-semibold tabular-nums"><span className="h-2 w-2 rounded-full" style={{ backgroundColor: item.color }} />{series.length > 1 && <span className="text-xs font-normal text-muted-foreground">{item.name}</span>}{chartValue(latest, chart.kind)}</p>
                  <p className="text-[11px] text-muted-foreground">{tx("平均 {avg} · 峰值 {max}", "avg {avg} · peak {max}", { avg: chartValue(average, chart.kind), max: chartValue(numeric.length ? Math.max(...numeric) : undefined, chart.kind) })}</p>
                </div>
              );
            })}
          </div>
        </div>
      </CardHeader>
      <CardContent>
        <div
          className="relative cursor-crosshair touch-pan-y select-none"
          onPointerMove={(event) => {
            const rect = event.currentTarget.getBoundingClientRect();
            const position = ((event.clientX - rect.left) / rect.width) * width;
            const index = points.length <= 1 ? 0 : Math.round(((position - left) / plotW) * (points.length - 1));
            onHover(Math.max(0, Math.min(points.length - 1, index)));
          }}
          onPointerLeave={() => onHover(null)}
        >
          <svg viewBox={`0 0 ${width} ${height}`} role="img" aria-label={chart.label} className="h-auto w-full text-muted-foreground">
            {[0, 0.25, 0.5, 0.75, 1].map((fraction) => {
              const value = top * fraction;
              return (
                <g key={fraction}>
                  <line x1={left} x2={width - right} y1={y(value)} y2={y(value)} stroke="currentColor" strokeOpacity={fraction === 0 ? 0.35 : 0.12} />
                  <text x={left - 8} y={y(value) + 4} textAnchor="end" fontSize="11" fill="currentColor">{chart.kind === "percent" ? `${Math.round(value)}%` : chart.kind === "number" ? (Number.isInteger(value) ? String(value) : value.toFixed(1)) : formatRate(value).replace(/\.\d+/, "")}</text>
                </g>
              );
            })}
            {ticks.map((index) => <text key={index} x={x(index)} y={height - 6} textAnchor={index === 0 ? "start" : index === points.length - 1 ? "end" : "middle"} fontSize="11" fill="currentColor">{axisTime(points[index]?.capturedAt, long)}</text>)}
            {single && area && <path d={area} fill={single.color} fillOpacity="0.12" />}
            {series.map((item) => <path key={item.key} d={pathFor(item.values)} fill="none" stroke={item.color} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />)}
            {points.length <= 40 ? series.map((item) => item.values.map((value, index) => value === undefined ? null : <circle key={`${item.key}-${index}`} cx={x(index)} cy={y(value)} r={2.5} fill={item.color} />)) : null}
            {hover !== null && points[hover] ? <line x1={x(hover)} x2={x(hover)} y1={topPad} y2={topPad + plotH} stroke="currentColor" strokeOpacity={0.45} strokeDasharray="4 4" /> : null}
            {hover !== null ? series.map((item) => {
              const value = item.values[hover];
              return value === undefined ? null : <circle key={item.key} cx={x(hover)} cy={y(value)} r={4.5} fill={item.color} stroke="hsl(var(--card))" strokeWidth={2} />;
            }) : null}
          </svg>
          {hover !== null && points[hover] ? <ChartTooltip point={points[hover]} charts={charts} active={chart.id} side={x(hover) > width / 2 ? "left" : "right"} at={(x(hover) / width) * 100} /> : null}
        </div>
      </CardContent>
    </Card>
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

export type SettingsSection = "account" | "system" | "general" | "appearance" | "terminal" | "members" | "credentials" | "notifications" | "security" | "advanced" | "about" | "runtime" | "agent" | "ai";

export function SettingsPage({ section = "general" }: { section?: SettingsSection } = {}) {
  const { t, tx, language, setLanguage } = useI18n();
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
  const currentSection: SettingsSection = (section === "advanced" || section === "system") && !isAdmin ? "general" : section;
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
      ? settingFields.filter((field) => ["softwareTaskMaxConcurrency", "softwareTaskTimeoutSeconds", "softwareTaskRetentionDays", "softwareTaskLogRetentionDays"].includes(field.key))
      : currentSection === "runtime"
        ? settingFields.filter((field) => ["monitorInterval", "monitorSampleIntervalSeconds", "monitorRetentionDays", "monitorMaxConcurrency", "alertHistoryRetentionDays", "notificationHistoryRetentionDays", "auditHistoryRetentionDays"].includes(field.key))
        : [];
  const settingsSections: Array<{ key: SettingsSection; label: string }> = [
    { key: "account", label: tx("我的账号", "My account") },
    { key: "general", label: t("settings.sections.general") },
    { key: "appearance", label: t("settings.sections.appearance") },
    { key: "terminal", label: tx("终端", "Terminal") },
    { key: "members", label: t("settings.sections.members") },
    { key: "credentials", label: t("settings.sections.credentials") },
    { key: "notifications", label: t("settings.sections.notifications") },
    { key: "security", label: t("settings.sections.security") },
    ...(isAdmin ? [{ key: "system" as const, label: tx("系统", "System") }, { key: "advanced" as const, label: t("settings.sections.advanced") }] : []),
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
      if (!response?.success) throw responseError(response, t);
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
      if (!response?.success) throw responseError(response, t);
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
        title={currentSection === "account" ? tx("我的账号", "My account") : currentSection === "system" ? tx("系统", "System") : currentSection === "terminal" ? tx("终端", "Terminal") : t(`settings.sections.${currentSection}`)}
        description={currentSection === "account" ? tx("个人资料、密码、两步验证和登录设备。", "Profile, password, two-factor authentication and signed-in devices.") : currentSection === "terminal" ? tx("Web 终端的字体、配色、光标、滚动缓冲和复制粘贴行为。", "Font, colours, cursor, scrollback and copy/paste of the web terminal.") : currentSection === "system" ? tx("对外地址、Relay、端口映射范围、更新检查和配置导入导出。", "Public address, Relay, port-mapping range, update check and configuration import/export.") : t(`settings.sectionDescriptions.${currentSection}`)}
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
      {settings.error && currentSection !== "account" && currentSection !== "security" && <ErrorCard error={settings.error} />}
      {currentSection === "account" && <AccountSection />}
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
      {currentSection === "general" && <GeneralPreferences />}
      {currentSection === "terminal" && <TerminalPreferences />}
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
      {currentSection === "appearance" && <ThemePicker isAdmin={isAdmin} />}
      {currentSection === "appearance" && <AppearancePreferences />}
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
          <NotificationPreferences />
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
          {isAdmin && <ChannelsSection />}
        </CardContent>
      </Card>}
      {currentSection === "security" && isAdmin && <LoginPageSettings />}
      {currentSection === "security" && <SessionPreferences />}
      {currentSection === "security" && (isAdmin ? <SecuritySection /> : <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.security")}</CardTitle>
          <CardDescription>{tx("面板的密码策略和登录保护由管理员设置。你可以在「我的账号」中修改密码、开启两步验证和管理登录设备。", "Administrators set the password and sign-in policy. Change your password, enable two-factor authentication and manage devices under My account.")}</CardDescription>
        </CardHeader>
        <CardContent><a className="inline-flex h-10 items-center rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground" href={appPath("/settings/account")}>{tx("前往我的账号", "Open My account")}</a></CardContent>
      </Card>)}
      {currentSection === "advanced" && isAdmin && <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.advanced")}</CardTitle>
          <CardDescription>{t("settings.sectionDescriptions.advanced")}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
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
          <SettingsInfoItem label={t("settings.commit")} value={(runtime.data?.commit || "—").slice(0, 12)} mono />
          <SettingsInfoItem label={t("settings.runtimeStatus")} value={runtimeStatusLabel} />
          <SettingsInfoItem label={tx("当前用户", "Signed in as")} value={`${agentContext.session?.username || "—"}`} />
          <SettingsInfoItem label={tx("界面语言", "Language")} value={language === "en-US" ? "English" : tx("中文", "Chinese")} />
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
      {currentSection === "ai" && <AISection isAdmin={isAdmin} />}
      {currentSection === "system" && isAdmin && <SystemSection />}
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
const DockerPage = lazyPage(() =>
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
