import { lazy, Suspense, useEffect, useState } from "react";
import { MainLayout } from "@/layouts/main-layout";
import {
  APP_ROUTES,
  appPath,
  appRelativePath,
  routeFromPath,
  routeMetadata,
  settingsSectionFromPath,
  type RouteKey,
} from "@/app/routes";
const DashboardPage = lazy(() =>
  import("@/pages/dashboard-page").then((module) => ({
    default: module.DashboardPage,
  })),
);
const HostsPage = lazy(() =>
  import("@/pages/hosts-page").then((module) => ({
    default: module.HostsPage,
  })),
);
const DockerPage = lazy(() =>
  import("@/pages/docker-page").then((module) => ({
    default: module.DockerPage,
  })),
);
const ComposePage = lazy(() =>
  import("@/pages/compose-page").then((module) => ({
    default: module.ComposePage,
  })),
);
const AIAssistantPage = lazy(() =>
  import("@/pages/ai-assistant-page").then((module) => ({
    default: module.AIAssistantPage,
  })),
);
const DiagnosticPage = lazy(() =>
  import("@/pages/diagnostic-page").then((module) => ({
    default: module.DiagnosticPage,
  })),
);
const ServicesPage = lazy(() =>
  import("@/pages/services-page").then((module) => ({
    default: module.ServicesPage,
  })),
);
const MCPPage = lazy(() =>
  import("@/pages/mcp-page").then((module) => ({ default: module.MCPPage })),
);
const PluginsPage = lazy(() =>
  import("@/pages/plugins-page").then((module) => ({
    default: module.PluginsPage,
  })),
);
const DeploymentsPage = lazy(() =>
  import("@/pages/deployments-page").then((module) => ({
    default: module.DeploymentsPage,
  })),
);
const ApplicationCenterPage = lazy(() =>
  import("@/pages/application-center-page").then((module) => ({
    default: module.ApplicationCenterPage,
  })),
);
const HostWorkspacePage = lazy(() =>
  import("@/pages/core-pages").then((module) => ({
    default: module.HostWorkspacePage,
  })),
);
const MonitoringPage = lazy(() =>
  import("@/pages/core-pages").then((module) => ({
    default: module.MonitoringPage,
  })),
);
const SettingsPage = lazy(() =>
  import("@/pages/core-pages").then((module) => ({
    default: module.SettingsPage,
  })),
);
const TerminalPage = lazy(() =>
  import("@/pages/terminal-page").then((module) => ({
    default: module.TerminalPage,
  })),
);
const FileManagerPage = lazy(() =>
  import("@/pages/file-manager-page").then((module) => ({
    default: module.FileManagerPage,
  })),
);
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
const ProductAuditPage = lazy(() =>
  import("@/pages/control-pages").then((module) => ({
    default: module.ProductAuditPage,
  })),
);
const ProductTasksPage = lazy(() =>
  import("@/pages/control-pages").then((module) => ({
    default: module.ProductTasksPage,
  })),
);
const ProductTransfersPage = lazy(() =>
  import("@/pages/control-pages").then((module) => ({
    default: module.ProductTransfersPage,
  })),
);
const SoftwareManagementPage = lazy(() =>
  import("@/pages/software-management-page").then((module) => ({
    default: module.SoftwareManagementPage,
  })),
);
const ProviderRegistryPage = lazy(() =>
  import("@/pages/provider-registry-page").then((module) => ({
    default: module.ProviderRegistryPage,
  })),
);
const UserManagementPage = lazy(() =>
  import("@/pages/user-management-page").then((module) => ({
    default: module.UserManagementPage,
  })),
);
const GlobalSearchPage = lazy(() =>
  import("@/pages/global-search-page").then((module) => ({
    default: module.GlobalSearchPage,
  })),
);
const NotificationsPage = lazy(() =>
  import("@/pages/notifications-page").then((module) => ({
    default: module.NotificationsPage,
  })),
);
const BackupCenterPage = lazy(() =>
  import("@/pages/backup-center-page").then((module) => ({
    default: module.BackupCenterPage,
  })),
);
const DatabaseManagementPage = lazy(() =>
  import("@/pages/database-management-page").then((module) => ({
    default: module.DatabaseManagementPage,
  })),
);
import {
  AppErrorBoundary,
  RouteErrorBoundary,
} from "@/components/route-error-boundary";
import {
  AppStoreProvider,
  reconcileHostSelection,
  useAppStore,
} from "@/stores/app-store";
import { ThemeProvider } from "@/themes/theme-provider";
import { ToastProvider } from "@/components/ui/toast";
import { useToast } from "@/components/ui/toast";
import { I18nProvider, useI18n } from "@/i18n";
import { v8Api } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";

function pageFor(
  route: RouteKey,
  onNavigate: (path: string) => void,
  pathname = "",
) {
  if (route === "hosts") return <HostsPage onNavigate={onNavigate} />;
  if (route === "search") return <GlobalSearchPage onNavigate={onNavigate} />;
  if (route === "notifications")
    return <NotificationsPage onNavigate={onNavigate} />;
  if (route === "docker") return <DockerPage />;
  if (route === "compose") return <ComposePage />;
  if (route === "ai") return <AIAssistantPage />;
  if (route === "diagnostic") return <DiagnosticPage />;
  if (route === "services") return <ServicesPage />;
  if (route === "software") return <SoftwareManagementPage />;
  if (route === "mcp") return <MCPPage />;
  if (route === "plugins") return <PluginsPage />;
  if (route === "deployments") return <DeploymentsPage />;
  if (route === "apps")
    return (
      <ApplicationCenterPage pathname={pathname} onNavigate={onNavigate} />
    );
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
  if (route === "backups")
    return <BackupCenterPage pathname={pathname} onNavigate={onNavigate} />;
  if (route === "tasks") return <ProductTasksPage />;
  if (route === "audit") return <ProductAuditPage />;
  if (route === "users") return <UserManagementPage />;
  if (route === "settings")
    return (
      <>
        <SettingsPage section={settingsSectionFromPath(pathname)} />
        {settingsSectionFromPath(pathname) === "ai" && <ProviderRegistryPage />}
      </>
    );
  return <DashboardPage onNavigate={onNavigate} />;
}

function browserPath() {
  return `${window.location.pathname}${window.location.search}`;
}

export function App() {
  return (
    <I18nProvider>
      <AppFrame />
    </I18nProvider>
  );
}

function AppFrame() {
  const { t } = useI18n();
  return (
    <AppErrorBoundary
      title={t("errors.appTitle")}
      description={t("errors.appDescription")}
      reloadLabel={t("actions.reload")}
      homeLabel={t("nav.dashboard.label")}
      onHome={() => window.location.assign(appPath("/"))}
    >
      <AppContent />
    </AppErrorBoundary>
  );
}

function AppContent() {
  const { t } = useI18n();
  const [pathname, setPathname] = useState(browserPath);
  const [hostRevision, setHostRevision] = useState(0);
  const route = routeFromPath(pathname);
  const metadata = routeMetadata(
    APP_ROUTES.find((item) => item.key === route) || APP_ROUTES[0],
    pathname,
  );
  const pathWithoutQuery = appRelativePath(pathname).split("?", 1)[0] || "/";
  const workspaceMatch = pathWithoutQuery.match(
    /^\/hosts\/([^/]+)(?:\/([^/]+))?\/?$/,
  );
  const workspaceRoute = workspaceMatch?.[2] || "dashboard";
  const workspaceRouteKey =
    workspaceRoute === "overview"
      ? "dashboard"
      : workspaceRoute === "monitoring"
        ? "monitor"
        : workspaceRoute;
  const headerMetadata = workspaceMatch
    ? routeMetadata(
        APP_ROUTES.find((item) => item.key === workspaceRouteKey) ||
          APP_ROUTES[0],
        pathname,
      )
    : metadata;

  useEffect(() => {
    if (pathWithoutQuery === "/settings") {
      const nextPath = appPath("/settings/general");
      window.history.replaceState({}, "", nextPath);
      setPathname(nextPath);
      return;
    }
    const onPopState = () => setPathname(browserPath());
    const onAppNavigate = (event: Event) => {
      const path = (event as CustomEvent<{ path?: string }>).detail?.path;
      if (path) setPathname(path);
    };
    window.addEventListener("popstate", onPopState);
    window.addEventListener("server-panel:navigate", onAppNavigate);
    const onHostReset = () => setHostRevision((value) => value + 1);
    window.addEventListener("server-panel:host-context-reset", onHostReset);
    return () => {
      window.removeEventListener("popstate", onPopState);
      window.removeEventListener("server-panel:navigate", onAppNavigate);
      window.removeEventListener(
        "server-panel:host-context-reset",
        onHostReset,
      );
    };
  }, [pathname, pathWithoutQuery]);

  function navigate(path: string) {
    const nextPath = appPath(path);
    window.history.pushState({}, "", nextPath);
    setPathname(nextPath);
  }

  const page = workspaceMatch ? (
    <HostWorkspacePage
      key={workspaceMatch[1] + ":" + (workspaceMatch[2] || "overview")}
      hostId={decodeURIComponent(workspaceMatch[1])}
      section={workspaceMatch[2]}
      onNavigate={navigate}
    />
  ) : (
    pageFor(route, navigate, pathname)
  );
  return (
    <ThemeProvider>
      <AppStoreProvider>
        <HostContextReconciler pathname={pathname} />
        <ToastProvider>
          <HostAccessNotice />
          <MainLayout
            activeRoute={route}
            title={t(headerMetadata.titleKey || headerMetadata.labelKey)}
            description={t(headerMetadata.descriptionKey)}
            onNavigate={navigate}
          >
            <RouteErrorBoundary
              key={`${route}:${hostRevision}`}
              title={t("errors.pageTitle")}
              description={t("errors.pageDescription")}
              reloadLabel={t("actions.reload")}
              homeLabel={t("nav.dashboard.label")}
              onHome={() => navigate("/")}
            >
              <Suspense fallback={<RouteLoading />}>{page}</Suspense>
            </RouteErrorBoundary>
          </MainLayout>
        </ToastProvider>
      </AppStoreProvider>
    </ThemeProvider>
  );
}

function RouteLoading() {
  const { t } = useI18n();
  return (
    <div
      className="flex min-h-48 items-center justify-center text-sm text-muted-foreground"
      role="status"
    >
      {t("common.loading")}
    </div>
  );
}

function HostContextReconciler({ pathname }: { pathname: string }) {
  const { selectedHostId, setSelectedHostId, invalidateSelectedHost } =
    useAppStore();
  const workspaceMatch = appRelativePath(pathname).match(/^\/hosts\/([^/]+)/);
  const requestedHostId = workspaceMatch?.[1]
    ? decodeURIComponent(workspaceMatch[1])
    : "";
  const hosts = useAsync((signal) => v8Api.listHosts({ signal }), [], {
    passSignal: true,
    dedupKey: "hosts-list",
  });
  const requestedHostAccessible = Boolean(
    requestedHostId &&
    hosts.data?.hosts.some((host) => host.id === requestedHostId),
  );
  const hostProbe = useAsync(
    (signal) =>
      requestedHostId
        ? v8Api.getHost(requestedHostId, { signal })
        : Promise.resolve(undefined),
    [requestedHostId, requestedHostAccessible],
    {
      enabled: Boolean(
        hosts.data && requestedHostId && !requestedHostAccessible,
      ),
      passSignal: true,
      dedupKey: requestedHostId
        ? `host-route-probe:${requestedHostId}`
        : undefined,
    },
  );
  useEffect(() => {
    if (!hosts.data?.hosts) return;
    if (requestedHostId && !requestedHostAccessible) {
      if (hostProbe.loading) return;
      const status =
        Number(
          (hostProbe.error as { status?: unknown } | undefined)?.status,
        ) === 403
          ? 403
          : 404;
      invalidateSelectedHost(requestedHostId, { status });
      return;
    }
    const next = reconcileHostSelection(
      selectedHostId,
      hosts.data.hosts.map((host) => host.id),
    );
    if (next !== selectedHostId) setSelectedHostId(next);
  }, [
    hostProbe.error,
    hostProbe.loading,
    invalidateSelectedHost,
    requestedHostAccessible,
    requestedHostId,
    hosts.data,
    pathname,
    selectedHostId,
    setSelectedHostId,
  ]);
  return null;
}

function HostAccessNotice() {
  const { t } = useI18n();
  const { toast } = useToast();
  useEffect(() => {
    const listener = (event: Event) => {
      const status = Number(
        (event as CustomEvent<{ status?: number }>).detail?.status,
      );
      toast(
        status === 403
          ? t("hostAvailability.hostNoPermission")
          : t("hostAvailability.hostNotFound"),
        t("hostAvailability.permissionDenied"),
      );
    };
    window.addEventListener("server-panel:host-invalid", listener);
    return () =>
      window.removeEventListener("server-panel:host-invalid", listener);
  }, [t, toast]);
  return null;
}
