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
import { AuditPage, BackupsPage, FilesPage, HostWorkspacePage, MonitoringPage, OperationsPage, SettingsPage, TasksPage, TerminalPage, TransfersPage, UsersPage } from "@/pages/core-pages";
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
  if (route === "software") return <SoftwarePage />;
  if (route === "mcp") return <MCPPage />;
  if (route === "plugins") return <PluginsPage />;
  if (route === "deployments") return <DeploymentsPage />;
  if (route === "monitor") return <MonitoringPage />;
  if (route === "terminal") return <TerminalPage />;
  if (route === "files") return <FilesPage />;
  if (route === "transfers") return <TransfersPage />;
  if (route === "processes") return <OperationsPage area="processes" />;
  if (route === "ports") return <OperationsPage area="ports" />;
  if (route === "cron") return <OperationsPage area="cron" />;
  if (route === "network") return <OperationsPage area="network" />;
  if (route === "websites") return <OperationsPage area="website" />;
  if (route === "database") return <OperationsPage area="database" />;
  if (route === "backups") return <BackupsPage />;
  if (route === "tasks") return <TasksPage />;
  if (route === "audit") return <AuditPage />;
  if (route === "users") return <UsersPage />;
  if (route === "settings") return <SettingsPage />;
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
