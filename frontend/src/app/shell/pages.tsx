// The app's pages, loaded on demand, and which one a route shows.
import { lazyNamed } from "@/lib/stale-bundle";
import { appRelativePath, hostIdFromPath, settingsSectionFromPath, type RouteKey } from "@/app/routes";
import { ModuleGate } from "@/components/module-gate";
import { isDesktop } from "@/lib/desktop";
import { InboxFrame } from "@/components/inbox-tabs";
// The overview is a page like the others: it loads on demand, so the shell
// (navigation, header, tabs) is all the first download carries.
const DashboardPage = lazyNamed(() => import("@/pages/dashboard-page"), "DashboardPage");

// The component gallery (/dev/components) exists only in development builds;
// production builds drop it and its chunk.
const DevComponentsPage = import.meta.env.DEV ? lazyNamed(() => import("@/pages/dev-components"), "DevComponentsPage") : null;

const SetupWizardPage = lazyNamed(() => import("@/pages/setup-wizard"), "SetupWizardPage");

const AgentGuidePage = lazyNamed(() => import("@/pages/agent-guide-page"), "AgentGuidePage");

const HostsPage = lazyNamed(() => import("@/pages/hosts-page"), "HostsPage");

const DiagnosticPage = lazyNamed(() => import("@/pages/diagnostic-page"), "DiagnosticPage");

const ServicesPage = lazyNamed(() => import("@/pages/services-page"), "ServicesPage");

const HostAccountsRoutePage = lazyNamed(() => import("@/pages/host-accounts"), "HostAccountsRoutePage");

const MCPPage = lazyNamed(() => import("@/pages/mcp-page"), "MCPPage");

const PluginsPage = lazyNamed(() => import("@/pages/plugins-page"), "PluginsPage");

const DeploymentsPage = lazyNamed(() => import("@/pages/deployments-page"), "DeploymentsPage");

const ApplicationCenterPage = lazyNamed(() => import("@/pages/application-center-page"), "ApplicationCenterPage");

const K8sPage = lazyNamed(() => import("@/pages/k8s/k8s-page"), "K8sPage");

export const HostWorkspacePage = lazyNamed(() => import("@/pages/host-workspace/host-workspace-page"), "HostWorkspacePage");

const MonitoringPage = lazyNamed(() => import("@/pages/monitoring-page"), "MonitoringPage");

const SettingsPage = lazyNamed(() => import("@/pages/settings-page"), "SettingsPage");

const ProductAuditPage = lazyNamed(() => import("@/pages/audit-page"), "ProductAuditPage");

const ProductTasksPage = lazyNamed(() => import("@/pages/control-pages"), "ProductTasksPage");

const ProductTransfersPage = lazyNamed(() => import("@/pages/control-pages"), "ProductTransfersPage");

const UserManagementPage = lazyNamed(() => import("@/pages/user-management-page"), "UserManagementPage");

const GlobalSearchPage = lazyNamed(() => import("@/pages/global-search-page"), "GlobalSearchPage");

const NotificationsPage = lazyNamed(() => import("@/pages/notifications-page"), "NotificationsPage");

const AlertCenterPage = lazyNamed(() => import("@/pages/alert-center-page"), "AlertCenterPage");

const ProbePage = lazyNamed(() => import("@/pages/probe-page"), "ProbePage");

const SecurityCenterPage = lazyNamed(() => import("@/pages/security-center-page"), "SecurityCenterPage");

const PenetrationPage = lazyNamed(() => import("@/pages/penetration-page"), "PenetrationPage");

const DockerPage = lazyNamed(() => import("@/pages/docker-page"), "DockerPage");

const ComposePage = lazyNamed(() => import("@/pages/compose-page"), "ComposePage");

const AIAssistantPage = lazyNamed(() => import("@/pages/ai-assistant-page"), "AIAssistantPage");

const RemoteDesktopPage = lazyNamed(() => import("@/pages/remote-desktop-page"), "RemoteDesktopPage");

const TerminalPage = lazyNamed(() => import("@/pages/terminal-page"), "TerminalPage");

const IDEPage = lazyNamed(() => import("@/pages/ide/ide-page"), "IDEPage");
const DesktopOnlyNotice = lazyNamed(() => import("@/components/desktop-only-notice"), "DesktopOnlyNotice");

const FileManagerPage = lazyNamed(() => import("@/pages/file-manager-page"), "FileManagerPage");

const DatabaseManagementPage = lazyNamed(() => import("@/pages/database-management-page"), "DatabaseManagementPage");

const SoftwareManagementPage = lazyNamed(() => import("@/pages/software-management-page"), "SoftwareManagementPage");

const BackupCenterPage = lazyNamed(() => import("@/pages/backup-center-page"), "BackupCenterPage");

const GlobalStoragePage = lazyNamed(() => import("@/pages/storage/storage-page"), "SelectedHostStoragePage");

const NetworkPage = lazyNamed(() => import("@/pages/operations-pages"), "NetworkPage");

const PortsPage = lazyNamed(() => import("@/pages/operations-pages"), "PortsPage");

const ProcessesPage = lazyNamed(() => import("@/pages/operations-pages"), "ProcessesPage");

const ProductCronPage = lazyNamed(() => import("@/pages/cron-page"), "ProductCronPage");

const ProductWebsitePage = lazyNamed(() => import("@/pages/operations-pages"), "ProductWebsitePage");

const VMLabPage = lazyNamed(() => import("@/pages/vmlab-page"), "VMLabPage");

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
    return <InboxFrame active="notifications" onNavigate={onNavigate}><NotificationsPage onNavigate={onNavigate} /></InboxFrame>;
  if (route === "docker") return <DockerPage />;
  if (route === "compose") return <ComposePage />;
  // Inside the workbench the AI tab hosts the full conversation view; the
  // "page" mode only renders a floating launcher and left the tab empty.
  if (route === "ai") return <AIAssistantPage mode="page" initialContext="ai" initialSource={pathname} />;
  if (route === "desktop") return <RemoteDesktopPage />;
  if (route === "diagnostic") return <DiagnosticPage />;
  if (route === "services") return <ServicesPage />;
  if (route === "accounts") return <HostAccountsRoutePage />;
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
  // The code editor is the Windows client's; a browser or a phone says so.
  if (route === "ide") return isDesktop() ? <IDEPage /> : <DesktopOnlyNotice />;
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
  if (route === "tasks") return <InboxFrame active="tasks" onNavigate={onNavigate}><ProductTasksPage /></InboxFrame>;
  if (route === "audit") return <ProductAuditPage />;
  if (route === "security") return <SecurityCenterPage />;
  if (route === "probe") return <ProbePage />;
  if (route === "alerts" || route === "inbox") return <InboxFrame active="alerts" onNavigate={onNavigate}><AlertCenterPage onNavigate={onNavigate} /></InboxFrame>;
  if (route === "users") return <UserManagementPage />;
  if (route === "settings")
    return appRelativePath(pathname).startsWith("/setup") ? <SetupWizardPage onNavigate={onNavigate} /> : <SettingsPage section={settingsSectionFromPath(pathname)} />;
  return <DashboardPage onNavigate={onNavigate} />;
}

/** Fetches a page's code before it is opened (see lazyPage). */
export function preloadPage(route: RouteKey, pathname = "") {
  let element = pageFor(route, () => undefined, pathname);
  // An optional module's page sits inside its ModuleGate.
  if (element.type === ModuleGate || element.type === InboxFrame) element = (element.props as { children: typeof element }).children;
  (element.type as { preload?: () => void }).preload?.();
}
