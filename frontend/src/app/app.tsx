import { useEffect, useState } from "react";
import { MainLayout } from "@/layouts/main-layout";
import { APP_ROUTES, appPath, appRelativePath, routeFromPath, type RouteKey } from "@/app/routes";
import { DashboardPage } from "@/pages/dashboard-page";
import { HostsPage } from "@/pages/hosts-page";
import { DockerPage } from "@/pages/docker-page";
import { AIAssistantPage } from "@/pages/ai-assistant-page";
import { DiagnosticPage } from "@/pages/diagnostic-page";
import { ServicesPage } from "@/pages/services-page";
import { SoftwarePage } from "@/pages/software-page";
import { MCPPage } from "@/pages/mcp-page";
import { PluginsPage } from "@/pages/plugins-page";
import { DeploymentsPage } from "@/pages/deployments-page";
import { BackupsPage, HostWorkspacePage, MonitoringPage, SettingsPage, TransfersPage } from "@/pages/core-pages";
import { TerminalPage } from "@/pages/terminal-page";
import { FileManagerPage } from "@/pages/file-manager-page";
import { NetworkPage, PortsPage, ProcessesPage, ProductCronPage, ProductWebsitePage } from "@/pages/operations-pages";
import { ProductAuditPage, ProductTasksPage, ProductTransfersPage } from "@/pages/control-pages";
import { SoftwareManagementPage } from "@/pages/software-management-page";
import { ProviderRegistryPage } from "@/pages/provider-registry-page";
import { UserManagementPage } from "@/pages/user-management-page";
import { DatabaseManagementPage } from "@/pages/database-management-page";
import { AppStoreProvider } from "@/stores/app-store";
import { ThemeProvider } from "@/themes/theme-provider";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider, useI18n } from "@/i18n";

function pageFor(route: RouteKey, onNavigate: (path: string) => void) {
  if (route === "hosts") return <HostsPage onNavigate={onNavigate} />;
  if (route === "docker") return <DockerPage />;
  if (route === "ai") return <AIAssistantPage />;
  if (route === "diagnostic") return <DiagnosticPage />;
  if (route === "services") return <ServicesPage />;
  if (route === "software") return <SoftwareManagementPage />;
  if (route === "mcp") return <MCPPage />;
  if (route === "plugins") return <PluginsPage />;
  if (route === "deployments") return <DeploymentsPage />;
  if (route === "monitor") return <MonitoringPage />;
  if (route === "terminal") return <TerminalPage />;
  if (route === "files") return <FileManagerPage />;
  if (route === "transfers") return <ProductTransfersPage />;
  if (route === "processes") return <ProcessesPage />;
  if (route === "ports") return <PortsPage />;
  if (route === "cron") return <ProductCronPage />;
  if (route === "network") return <NetworkPage />;
  if (route === "websites") return <ProductWebsitePage />;
  if (route === "database") return <DatabaseManagementPage />;
  if (route === "backups") return <BackupsPage />;
  if (route === "tasks") return <ProductTasksPage />;
  if (route === "audit") return <ProductAuditPage />;
  if (route === "users") return <UserManagementPage />;
  if (route === "settings") return <><SettingsPage /><ProviderRegistryPage /></>;
  return <DashboardPage onNavigate={onNavigate} />;
}

export function App() {
  return <I18nProvider><AppContent /></I18nProvider>;
}

function AppContent() {
  const { t } = useI18n();
  const [pathname, setPathname] = useState(() => window.location.pathname);
  const route = routeFromPath(pathname);
  const metadata = APP_ROUTES.find((item) => item.key === route) || APP_ROUTES[0];
  const workspaceMatch = appRelativePath(pathname).match(/^\/hosts\/([^/]+)(?:\/([^/]+))?\/?$/);

  useEffect(() => {
    const onPopState = () => setPathname(window.location.pathname);
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  function navigate(path: string) {
    const nextPath = appPath(path);
    window.history.pushState({}, "", nextPath);
    setPathname(nextPath);
  }

  const page = workspaceMatch ? <HostWorkspacePage hostId={decodeURIComponent(workspaceMatch[1])} section={workspaceMatch[2]} onNavigate={navigate} /> : pageFor(route, navigate);
  return <ThemeProvider><AppStoreProvider><ToastProvider><MainLayout activeRoute={route} title={t(metadata.labelKey)} description={t(metadata.descriptionKey)} onNavigate={navigate}>{page}</MainLayout></ToastProvider></AppStoreProvider></ThemeProvider>;
}
