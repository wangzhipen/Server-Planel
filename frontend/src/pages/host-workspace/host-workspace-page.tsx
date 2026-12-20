// The workspace of one host: its header tabs and the module shown below them.
import { ProductTransfersPage } from "@/pages/control-pages";
import { statusText } from "@/i18n/status";
import { isDetachedWindow } from "@/lib/desktop";
import { useEffect, useRef } from "react";
import { Activity, Boxes, HardDrive, ChevronRight, Clock3, Database, Globe2, Monitor, Network, PackageCheck, Files, ShieldAlert, Settings2, TerminalSquare, Users, Workflow } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n, localize } from "@/i18n";
import { errorMessage } from "@/errors";
import { hasCapability } from "@/api/capabilities";
import { formatTimestamp } from "@/lib/formatters";
import { deriveHostConnection, hostAvailabilityMessage, resolveHostAvailability, readHostStatus } from "@/lib/host-availability";
import { capabilityUnavailableMessage } from "@/lib/host-capability";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { type JsonRecord, record, requireSuccess, stringValue } from "@/pages/host-workspace/shared";
import { WorkspaceOverview } from "@/pages/host-workspace/overview";
import { MonitoringPage } from "@/pages/monitoring-page";
import { BackupCenterPage, ComposePage, HostAccountsPage, DatabaseManagementPage, FileManagerPage, NetworkPage, PortsPage, ProcessesPage, ProductCronPage, ProductTerminalPage, ProductWebsitePage, RemoteDesktopPage, SoftwareManagementPage, StoragePage } from "@/pages/host-workspace/lazy-pages";
import { DiagnosticPageAdapter, DockerPageAdapter, ServicesPageAdapter } from "@/pages/host-workspace/adapters";
import { NavTab, NavUnderline, TileButton } from "@/components/ui/nav-tabs";
import { hostModuleLabel, isHostModuleVisible, isWindowsHost, visibleHostTabs } from "@/pages/host-workspace/workspace-tabs";
import { displayKernel } from "@/pages/host-workspace/overview-facts";
import "@/i18n/pages/host-workspace";
import "@/i18n/pages/host-workspace-page";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-hosts";
import "@/i18n/pages/shared-apps";

const workspaceSections = [
  "overview",
  "monitoring",
  "terminal",
  "files",
  "transfers",
  "services",
  "accounts",
  "processes",
  "ports",
  "software",
  "cron",
  "network",
  "storage",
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
    accounts: "terminal",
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
  const windowsHost = isWindowsHost(system.os, host?.os);
  const agentCapabilities = connectionMode === "direct" ? undefined : agent?.capabilities;
  const tabs = visibleHostTabs({ windows: windowsHost, agentCapabilities });
  const hostSummary = [
    `${host?.address || "—"}${connectionMode === "direct" && host?.sshPort ? `:${host.sshPort}` : ""}`,
    stringValue(system.os || host?.os, ""),
    displayKernel(system.kernel, system.osVersion) || "",
    stringValue(system.architecture, ""),
    record(system.memory).total ? translate("hostWorkspacePage.memory", { value: stringValue(record(system.memory).total) }) : "",
    agent?.lastHeartbeat ? `${t("hosts.lastHeartbeat")} ${formatTimestamp(agent.lastHeartbeat)}` : "",
  ].filter(Boolean).join(" · ");
  const go = (value: WorkspaceSection | WorkspacePrimarySection) =>
    onNavigate(`/hosts/${encodeURIComponent(hostId)}/${value}`);
  return (
    <div className={current === "terminal" ? "host-module flex h-full min-h-0 flex-col gap-4" : "host-module flex flex-col gap-4"} data-workbench-host-mode={connectionMode} data-workbench-host-ready={String(hostReadyBase)} data-workbench-terminal-ready={String(sectionReady("terminal"))}>
      {/* The page header already names the host and its status; this bar is
          only the module switcher plus the everyday shortcuts. */}
      {/* A terminal in a window of its own is only that terminal. */}
      <section className={`flex shrink-0 items-center gap-3 max-md:hidden rounded-2xl border border-border/70 bg-card pl-4 pr-2 shadow-elev1 ${current === "terminal" && isDetachedWindow() ? "hidden" : ""}`} title={hostSummary}>
        <nav ref={moduleNavRef} aria-label={translate("hostWorkspacePage.hostModules")} className="nav-sliding relative flex min-w-0 flex-1 gap-5 overflow-x-auto [scrollbar-width:none]">
          <NavUnderline />
          {tabs.map(([key, label]) => {
            const active = key === current || (key === "overview" && !tabs.some(([value]) => value === current));
            return (
              <NavTab
                key={key}
                active={active}
                disabled={key !== "overview" && !hostReadyBase}
                onClick={() => go(key as WorkspaceSection)}
              >
                {t(label)}
              </NavTab>
            );
          })}
        </nav>
        <div className="flex shrink-0 gap-1.5 border-l border-border/70 py-1.5 pl-2">
          {windowsHost && (
            <Button size="sm" variant={current === "remote-desktop" ? "secondary" : "ghost"} disabled={!hostReadyBase} onClick={() => go("remote-desktop")}>
              <Monitor className="h-4 w-4" />{t("remoteDesktop.title")}
            </Button>
          )}
          <Button size="sm" variant={current === "terminal" ? "secondary" : "ghost"} disabled={!sectionReady("terminal")} onClick={() => go("terminal")}><TerminalSquare className="h-4 w-4" />{t("core.terminal")}</Button>
          <Button size="sm" variant={current === "files" ? "secondary" : "ghost"} disabled={!hostReadyBase} onClick={() => go("files")}><Files className="h-4 w-4" />{t("core.files")}</Button>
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
            <p className="font-medium">{translate("hostWorkspacePage.thisSshAccountHas")}</p>
            <p className="text-xs leading-relaxed text-muted-foreground">
              {translate("hostWorkspacePage.readOnlyViewsWork")}
            </p>
          </div>
          <Button size="sm" variant="outline" className="shrink-0" onClick={() => onNavigate("/hosts")}>{translate("hostWorkspacePage.editHost")}</Button>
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
          windows={windowsHost}
          agentCapabilities={agentCapabilities}
          onNavigate={go}
        />
      )}
      {current === "containers" && (
        <WorkspaceGroupPage
          group="containers"
          hostReady={hostReadyBase}
          windows={windowsHost}
          agentCapabilities={agentCapabilities}
          onNavigate={go}
        />
      )}
      {current === "data" && (
        <WorkspaceGroupPage
          group="data"
          hostReady={hostReadyBase}
          windows={windowsHost}
          agentCapabilities={agentCapabilities}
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
        <div className="min-h-0 flex-1">
          <ProductTerminalPage
            hostId={hostId}
            hostReady={sectionReady("terminal")}
            hostReadyMessage={readinessMessage("terminal")}
            compact
          />
        </div>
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
        <ProductTransfersPage />
      )}
      {current === "services" && (
        <ServicesPageAdapter
          hostId={hostId}
          hostReady={sectionReady("services")}
          hostReadyMessage={readinessMessage("services")}
        />
      )}
      {current === "accounts" && (
        <HostAccountsPage
          hostId={hostId}
          hostReady={sectionReady("accounts")}
          hostReadyMessage={readinessMessage("accounts")}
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
      {current === "storage" && (
        <StoragePage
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
  windows,
  agentCapabilities,
  onNavigate,
}: {
  group: WorkspaceGroup;
  hostReady: boolean;
  windows: boolean;
  agentCapabilities?: readonly string[];
  onNavigate: (path: WorkspaceSection | WorkspacePrimarySection) => void;
}) {
  const { t } = useI18n();
  const groups: Record<WorkspaceGroup, { title: string; description: string; icon: typeof Settings2; entries: Array<{ path: WorkspaceSection; label: string; description: string; icon: typeof Settings2 }> }> = {
    system: {
      title: t("core.system"),
      description: t("core.systemDescription"),
      icon: Settings2,
      entries: [
        { path: "services", label: t(hostModuleLabel("services", "core.services", windows)), description: t("core.servicesDescription"), icon: Settings2 },
        { path: "accounts", label: t(hostModuleLabel("accounts", "hostWorkspace.accounts", windows)), description: t(windows ? "hostWorkspace.windowsAccountsDescription" : "hostWorkspace.accountsDescription"), icon: Users },
        { path: "processes", label: t("core.processes"), description: t("core.processesDescription"), icon: Activity },
        { path: "ports", label: t("core.ports"), description: t("core.portsDescription"), icon: Network },
        { path: "network", label: t("core.network"), description: t("core.networkDescription"), icon: Network },
        { path: "storage", label: t(hostModuleLabel("storage", "nav.storage.label", windows)), description: t(windows ? "hostWorkspace.windowsStorageDescription" : "core.storageDescription"), icon: HardDrive },
        { path: "software", label: t(hostModuleLabel("software", "core.software", windows)), description: t("core.softwareDescription"), icon: PackageCheck },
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
  const entries = value.entries.filter((entry) => isHostModuleVisible(entry.path, { windows, agentCapabilities }));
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
          {entries.map((entry) => {
            const EntryIcon = entry.icon;
            return (
              <TileButton
                key={entry.path}
                disabled={!hostReady}
                onClick={() => onNavigate(entry.path)}
              >
                <div className="flex items-center justify-between gap-3"><EntryIcon className="h-5 w-5 text-primary" /><ChevronRight className="h-4 w-4 text-muted-foreground transition group-hover:translate-x-0.5" /></div>
                <p className="mt-4 text-sm font-semibold">{entry.label}</p>
                <p className="mt-1 text-xs leading-5 text-muted-foreground">{entry.description}</p>
              </TileButton>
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
  return <Card><CardHeader><CardTitle>{t("nav.apps.label")}</CardTitle><CardDescription>{t("apps.description")}</CardDescription></CardHeader><CardContent className="space-y-3">{applications.loading && <p className="text-sm text-muted-foreground">{t("common.loading")}</p>}{applications.error && <p className="text-sm text-muted-foreground">{errorMessage(applications.error, t)}</p>}{!applications.loading && !applications.error && !applications.data?.instances.length && <p className="text-sm text-muted-foreground">{t("apps.noInstances")}</p>}{applications.data?.instances.map((item) => <TileButton key={item.id} onClick={() => onNavigate(`/apps/instances/${encodeURIComponent(item.id)}`)} className="flex w-full items-center justify-between rounded-lg p-3"><span><span className="block text-sm font-medium">{item.name}</span><span className="block text-xs text-muted-foreground">{item.templateVersion}</span></span><Badge variant="outline">{statusText(item.status, t)}</Badge></TileButton>)}</CardContent></Card>;
}
