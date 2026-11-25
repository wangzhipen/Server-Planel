// The app's pages, loaded on demand, and which one a route shows.
import { lazyPage } from "@/lib/stale-bundle";
import { appRelativePath, hostIdFromPath, settingsSectionFromPath, type RouteKey } from "@/app/routes";
import { ModuleGate } from "@/components/module-gate";
// The overview is a page like the others: it loads on demand, so the shell
// (navigation, header, tabs) is all the first download carries.
const DashboardPage = lazyPage(() => import("@/pages/dashboard-page").then((module) => ({ default: module.DashboardPage })));

// The component gallery (/dev/components) exists only in development builds;
// production builds drop it and its chunk.
const DevComponentsPage = import.meta.env.DEV ? lazyPage(() => import("@/pages/dev-components").then((module) => ({ default: module.DevComponentsPage }))) : null;

const SetupWizardPage = lazyPage(() =>
  import("@/pages/setup-wizard").then((module) => ({
    default: module.SetupWizardPage,
  })),
);

const AgentGuidePage = lazyPage(() =>
  import("@/pages/agent-guide-page").then((module) => ({
    default: module.AgentGuidePage,
  })),
);

const HostsPage = lazyPage(() =>
  import("@/pages/hosts-page").then((module) => ({
    default: module.HostsPage,
  })),
);

const DiagnosticPage = lazyPage(() =>
  import("@/pages/diagnostic-page").then((module) => ({
    default: module.DiagnosticPage,
  })),
);

const ServicesPage = lazyPage(() =>
  import("@/pages/services-page").then((module) => ({
    default: module.ServicesPage,
  })),
);

const MCPPage = lazyPage(() =>
  import("@/pages/mcp-page").then((module) => ({
    default: module.MCPPage,
  })),
);

const PluginsPage = lazyPage(() =>
  import("@/pages/plugins-page").then((module) => ({
    default: module.PluginsPage,
  })),
);

const DeploymentsPage = lazyPage(() =>
  import("@/pages/deployments-page").then((module) => ({
    default: module.DeploymentsPage,
  })),
);

const ApplicationCenterPage = lazyPage(() =>
  import("@/pages/application-center-page").then((module) => ({
    default: module.ApplicationCenterPage,
  })),
);

const K8sPage = lazyPage(() =>
  import("@/pages/k8s/k8s-page").then((module) => ({
    default: module.K8sPage,
  })),
);

export const HostWorkspacePage = lazyPage(() =>
  import("@/pages/host-workspace/host-workspace-page").then((module) => ({
    default: module.HostWorkspacePage,
  })),
);

const MonitoringPage = lazyPage(() =>
  import("@/pages/monitoring-page").then((module) => ({
    default: module.MonitoringPage,
  })),
);

const SettingsPage = lazyPage(() =>
  import("@/pages/settings-page").then((module) => ({
    default: module.SettingsPage,
  })),
);

const ProductAuditPage = lazyPage(() =>
  import("@/pages/audit-page").then((module) => ({
    default: module.ProductAuditPage,
  })),
);

const ProductTasksPage = lazyPage(() =>
  import("@/pages/control-pages").then((module) => ({
    default: module.ProductTasksPage,
  })),
);

const ProductTransfersPage = lazyPage(() =>
  import("@/pages/control-pages").then((module) => ({
    default: module.ProductTransfersPage,
  })),
);

const UserManagementPage = lazyPage(() =>
  import("@/pages/user-management-page").then((module) => ({
    default: module.UserManagementPage,
  })),
);

const GlobalSearchPage = lazyPage(() =>
  import("@/pages/global-search-page").then((module) => ({
    default: module.GlobalSearchPage,
  })),
);

const NotificationsPage = lazyPage(() =>
  import("@/pages/notifications-page").then((module) => ({
    default: module.NotificationsPage,
  })),
);

const AlertCenterPage = lazyPage(() =>
  import("@/pages/alert-center-page").then((module) => ({
    default: module.AlertCenterPage,
  })),
);

const ProbePage = lazyPage(() =>
  import("@/pages/probe-page").then((module) => ({
    default: module.ProbePage,
  })),
);

const SecurityCenterPage = lazyPage(() =>
  import("@/pages/security-center-page").then((module) => ({
    default: module.SecurityCenterPage,
  })),
);

const PenetrationPage = lazyPage(() =>
  import("@/pages/penetration-page").then((module) => ({
    default: module.PenetrationPage,
  })),
);

const DockerPage = lazyPage(() =>
  import("@/pages/docker-page").then((module) => ({
    default: module.DockerPage,
  })),
);

const ComposePage = lazyPage(() =>
  import("@/pages/compose-page").then((module) => ({
    default: module.ComposePage,
  })),
);

const AIAssistantPage = lazyPage(() =>
  import("@/pages/ai-assistant-page").then((module) => ({
    default: module.AIAssistantPage,
  })),
);

const RemoteDesktopPage = lazyPage(() =>
  import("@/pages/remote-desktop-page").then((module) => ({
    default: module.RemoteDesktopPage,
  })),
);

const TerminalPage = lazyPage(() =>
  import("@/pages/terminal-page").then((module) => ({
    default: module.TerminalPage,
  })),
);

const FileManagerPage = lazyPage(() =>
  import("@/pages/file-manager-page").then((module) => ({
    default: module.FileManagerPage,
  })),
);

const DatabaseManagementPage = lazyPage(() =>
  import("@/pages/database-management-page").then((module) => ({
    default: module.DatabaseManagementPage,
  })),
);

const SoftwareManagementPage = lazyPage(() =>
  import("@/pages/software-management-page").then((module) => ({
    default: module.SoftwareManagementPage,
  })),
);

const BackupCenterPage = lazyPage(() =>
  import("@/pages/backup-center-page").then((module) => ({
    default: module.BackupCenterPage,
  })),
);

const GlobalStoragePage = lazyPage(() =>
  import("@/pages/storage/storage-page").then((module) => ({
    default: module.SelectedHostStoragePage,
  })),
);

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

const VMLabPage = lazyPage(() =>
  import("@/pages/vmlab-page").then((module) => ({ default: module.VMLabPage })),
);

export function pageFor(
  route: RouteKey,
  onNavigate: (path: string) => void,
  pathname = "",
) {
  if (DevComponentsPage && appRelativePath(pathname) === "/dev/components") return <DevComponentsPage />;
  if (route === "hosts")
    return appRelativePath(pathname).startsWith("/agent-guide") ? <AgentGuidePage onNavigate={onNavigate} /> : <HostsPage onNavigate={onNavigate} />;
  if (route === "search") return <GlobalSearchPage onNavigate={onNavigate} />;
  if (route === "notifications")
    return <NotificationsPage onNavigate={onNavigate} />;
  if (route === "docker") return <DockerPage />;
  if (route === "compose") return <ComposePage />;
  // Inside the workbench the AI tab hosts the full conversation view; the
  // "page" mode only renders a floating launcher and left the tab empty.
  if (route === "ai") return <AIAssistantPage mode="page" initialContext="ai" initialSource={pathname} />;
  if (route === "desktop") return <RemoteDesktopPage />;
  if (route === "diagnostic") return <DiagnosticPage />;
  if (route === "services") return <ServicesPage />;
  if (route === "software") return <SoftwareManagementPage />;
  // The optional modules show a notice instead while they are turned off.
  if (route === "mcp") return <ModuleGate module="mcp" onNavigate={onNavigate}><MCPPage /></ModuleGate>;
  if (route === "plugins") return <ModuleGate module="plugins" onNavigate={onNavigate}><PluginsPage /></ModuleGate>;
  if (route === "deployments") return <DeploymentsPage />;
  if (route === "apps")
    return (
      <ApplicationCenterPage pathname={pathname} onNavigate={onNavigate} />
    );
  if (route === "k8s") return <ModuleGate module="k8s" onNavigate={onNavigate}><K8sPage pathname={pathname} onNavigate={onNavigate} /></ModuleGate>;
  if (route === "vmlab") return <ModuleGate module="vmlab" onNavigate={onNavigate}><VMLabPage onNavigate={onNavigate} /></ModuleGate>;
  if (route === "monitor") {
    const hostId = hostIdFromPath(pathname);
    return <MonitoringPage hostId={hostId} global={!pathname.includes("/hosts/") && !hostId} />;
  }
  if (route === "terminal") return <TerminalPage />;
  if (route === "files") return <FileManagerPage hostId={hostIdFromPath(pathname)} />;
  if (route === "transfers") return <ProductTransfersPage />;
  if (route === "processes") return <ProcessesPage />;
  if (route === "ports") return <PortsPage />;
  if (route === "cron") return <ProductCronPage />;
  if (route === "network") return <NetworkPage />;
  if (route === "storage") return <GlobalStoragePage />;
  if (route === "penetration") return <PenetrationPage />;
  if (route === "websites") return <ProductWebsitePage />;
  if (route === "database") return <DatabaseManagementPage onBack={() => onNavigate("/hosts")} />;
  if (route === "backups")
    return <BackupCenterPage pathname={pathname} onNavigate={onNavigate} />;
  if (route === "tasks") return <ProductTasksPage />;
  if (route === "audit") return <ProductAuditPage />;
  if (route === "security") return <SecurityCenterPage />;
  if (route === "probe") return <ProbePage />;
  if (route === "alerts") return <AlertCenterPage onNavigate={onNavigate} />;
  if (route === "users") return <UserManagementPage />;
  if (route === "settings")
    return appRelativePath(pathname).startsWith("/setup") ? <SetupWizardPage onNavigate={onNavigate} /> : <SettingsPage section={settingsSectionFromPath(pathname)} />;
  return <DashboardPage onNavigate={onNavigate} />;
}

/** Fetches a page's code before it is opened (see lazyPage). */
export function preloadPage(route: RouteKey, pathname = "") {
  let element = pageFor(route, () => undefined, pathname);
  // An optional module's page sits inside its ModuleGate.
  if (element.type === ModuleGate) element = (element.props as { children: typeof element }).children;
  (element.type as { preload?: () => void }).preload?.();
}
