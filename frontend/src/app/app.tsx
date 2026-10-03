import { lazy, Suspense, useEffect, useState } from "react";
import { MainLayout } from "@/layouts/main-layout";
import {
  APP_ROUTES,
  appPath,
  appRelativePath,
  hostIdFromPath,
  routeFromPath,
  routeMetadata,
  settingsSectionFromPath,
  type RouteKey,
} from "@/app/routes";
import { DashboardPage } from "@/pages/dashboard-page";
import { HostsPage } from "@/pages/hosts-page";
import { DiagnosticPage } from "@/pages/diagnostic-page";
import { ServicesPage } from "@/pages/services-page";
import { SoftwarePage } from "@/pages/software-page";
import { MCPPage } from "@/pages/mcp-page";
import { PluginsPage } from "@/pages/plugins-page";
import { DeploymentsPage } from "@/pages/deployments-page";
import { ApplicationCenterPage } from "@/pages/application-center-page";
import {
  HostWorkspacePage,
  MonitoringPage,
  SettingsPage,
} from "@/pages/core-pages";
import {
  ProductAuditPage,
  ProductTasksPage,
  ProductTransfersPage,
} from "@/pages/control-pages";
import { ProviderRegistryPage } from "@/pages/provider-registry-page";
import { UserManagementPage } from "@/pages/user-management-page";
import { GlobalSearchPage } from "@/pages/global-search-page";
import { NotificationsPage } from "@/pages/notifications-page";
import { PenetrationPage } from "@/pages/penetration-page";
import {
  AppErrorBoundary,
  RouteErrorBoundary,
} from "@/components/route-error-boundary";
import {
  AppStoreProvider,
  reconcileHostSelection,
  resolveRequestedHostRoute,
  useAppStore,
} from "@/stores/app-store";
import { ThemeProvider } from "@/themes/theme-provider";
import { ToastProvider } from "@/components/ui/toast";
import { useToast } from "@/components/ui/toast";
import { I18nProvider, useI18n } from "@/i18n";
import { v8Api } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useRuntimeEvents } from "@/hooks/use-runtime-events";
import { addWorkbenchPath, clampWorkbenchSplitRatio, closeWorkbenchPath, focusWorkbenchPath, reorderWorkbenchPaths } from "@/layouts/workbench-state";
import type { WorkbenchTab } from "@/layouts/main-layout";

// Keep the first route shell small. Heavy editors, terminal and AI code are
// fetched only when their route or floating assistant is actually opened.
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
const RemoteDesktopPage = lazy(() =>
  import("@/pages/remote-desktop-page").then((module) => ({
    default: module.RemoteDesktopPage,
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
const DatabaseManagementPage = lazy(() =>
  import("@/pages/database-management-page").then((module) => ({
    default: module.DatabaseManagementPage,
  })),
);
const SoftwareManagementPage = lazy(() =>
  import("@/pages/software-management-page").then((module) => ({
    default: module.SoftwareManagementPage,
  })),
);
const BackupCenterPage = lazy(() =>
  import("@/pages/backup-center-page").then((module) => ({
    default: module.BackupCenterPage,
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
const VMLabPage = lazy(() =>
  import("@/pages/vmlab-page").then((module) => ({ default: module.VMLabPage })),
);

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
  if (route === "ai") return <AIAssistantPage mode="page" />;
  if (route === "desktop") return <RemoteDesktopPage />;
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
  if (route === "vmlab") return <VMLabPage onNavigate={onNavigate} />;
  if (route === "monitor") {
    const hostId = hostIdFromPath(pathname);
    return <MonitoringPage hostId={hostId} global={!pathname.includes("/hosts/") && !hostId} />;
  }
  if (route === "terminal") return <TerminalPage />;
  if (route === "files") return <FileManagerPage />;
  if (route === "transfers") return <ProductTransfersPage />;
  if (route === "processes") return <ProcessesPage />;
  if (route === "ports") return <PortsPage />;
  if (route === "cron") return <ProductCronPage />;
  if (route === "network") return <NetworkPage />;
  if (route === "penetration") return <PenetrationPage />;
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
  useRuntimeEvents();
  const [pathname, setPathname] = useState(browserPath);
  const [openPaths, setOpenPaths] = useState<string[]>(() => [browserPath()]);
  const [splitPath, setSplitPath] = useState("");
  const [splitDirection, setSplitDirection] = useState<"columns" | "rows">("columns");
  const [splitRatio, setSplitRatio] = useState(0.5);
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
        : workspaceRoute === "remote-desktop"
          ? "desktop"
        : workspaceRoute === "system" ||
            workspaceRoute === "containers" ||
            workspaceRoute === "data"
          ? "hosts"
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
    const onPopState = () => {
      const nextPath = browserPath();
      setSplitPath((current) => focusWorkbenchPath(pathname, current, nextPath).splitPath);
      setPathname(nextPath);
    };
    const onAppNavigate = (event: Event) => {
      const path = (event as CustomEvent<{ path?: string }>).detail?.path;
      if (path) setPathname(path);
    };
    window.addEventListener("popstate", onPopState);
    window.addEventListener("server-panel:navigate", onAppNavigate);
    return () => {
      window.removeEventListener("popstate", onPopState);
      window.removeEventListener("server-panel:navigate", onAppNavigate);
    };
  }, [pathname, pathWithoutQuery]);

  useEffect(() => {
    setOpenPaths((current) => addWorkbenchPath(current, pathname));
  }, [pathname]);

  function navigate(path: string) {
    const nextPath = appPath(path);
    if (nextPath === pathname) return;
    setSplitPath((current) => focusWorkbenchPath(pathname, current, nextPath).splitPath);
    window.history.pushState({}, "", nextPath);
    setPathname(nextPath);
    setOpenPaths((current) => addWorkbenchPath(current, nextPath));
  }

  function activateTab(path: string) {
    setOpenPaths((current) => addWorkbenchPath(current, path));
    if (path === pathname) return;
    setSplitPath((current) => focusWorkbenchPath(pathname, current, path).splitPath);
    window.history.pushState({}, "", path);
    setPathname(path);
  }

  function closeTab(path: string) {
    const result = closeWorkbenchPath(openPaths, path, pathname);
    const nextPaths = result.paths.map((item) => item === "/" ? appPath("/") : item);
    const nextActive = result.nextActive === "/" ? appPath("/") : result.nextActive;
    setOpenPaths(nextPaths);
    if (splitPath === path || path === pathname) setSplitPath("");
    if (path === pathname && nextActive !== pathname) {
      window.history.pushState({}, "", nextActive);
      setPathname(nextActive);
    }
  }

  const tabs: WorkbenchTab[] = openPaths.map((path) => {
    const tabRoute = routeFromPath(path);
    const relative = appRelativePath(path).split("?", 1)[0] || "/";
    const match = relative.match(/^\/hosts\/([^/]+)(?:\/([^/]+))?\/?$/);
    const module = match?.[2] || "overview";
    const routeKey = module === "overview" ? "hosts" : module === "monitoring" ? "monitor" : module === "remote-desktop" ? "desktop" : (module as RouteKey);
    const tabMetadata = routeMetadata(APP_ROUTES.find((item) => item.key === routeKey) || APP_ROUTES[0], path);
    const hostId = match?.[1] ? decodeURIComponent(match[1]) : hostIdFromPath(path);
    const content = match ? (
      <HostWorkspacePage
        key={`${decodeURIComponent(match[1])}:${module}`}
        hostId={decodeURIComponent(match[1])}
        section={module}
        onNavigate={navigate}
        compact
      />
    ) : pageFor(tabRoute, navigate, path);
    return {
      path,
      route: tabRoute,
      title: t(tabMetadata.titleKey || tabMetadata.labelKey),
      hostId,
      content: (
        <RouteErrorBoundary
          // Each tab carries its own route/host context. Switching active hosts
          // must not remount unrelated workspaces or drop terminal/file state.
          key={path}
          title={t("errors.pageTitle")}
          description={t("errors.pageDescription")}
          reloadLabel={t("actions.reload")}
          homeLabel={t("nav.dashboard.label")}
          onHome={() => navigate("/")}
        >
          <Suspense fallback={<div className="flex min-h-32 items-center justify-center text-sm text-muted-foreground">Loading…</div>}>
            {content}
          </Suspense>
        </RouteErrorBoundary>
      ),
    };
  });
  return (
    <ThemeProvider>
      <AppStoreProvider>
        <HostContextReconciler pathname={pathname} />
        <ToastProvider>
          <HostAccessNotice />
          <MainLayout
            activeRoute={route}
            activePath={pathname}
            title={t(headerMetadata.titleKey || headerMetadata.labelKey)}
            description={t(headerMetadata.descriptionKey)}
            tabs={tabs}
            splitPath={splitPath}
            splitDirection={splitDirection}
            splitRatio={splitRatio}
            onNavigate={navigate}
            onActivateTab={activateTab}
            onCloseTab={closeTab}
            onReorderTabs={(source, target) => setOpenPaths((current) => reorderWorkbenchPaths(current, source, target))}
            onToggleSplit={() => setSplitPath((current) => {
              if (current) return "";
              const next = openPaths.find((path) => path !== pathname);
              return next || "";
            })}
            onSplitRatioChange={(value) => setSplitRatio(clampWorkbenchSplitRatio(value))}
            onSplitDirectionChange={setSplitDirection}
            onSplitPathChange={setSplitPath}
          />
        </ToastProvider>
      </AppStoreProvider>
    </ThemeProvider>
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
  const requestedHostRoute = resolveRequestedHostRoute(
    requestedHostId,
    hosts.data?.hosts.map((host) => host.id) || [],
    hostProbe.loading,
    hostProbe.data?.id || "",
    Number((hostProbe.error as { status?: unknown } | undefined)?.status),
  );
  useEffect(() => {
    if (!hosts.data?.hosts) return;
    if (requestedHostId && requestedHostRoute !== "none") {
      if (requestedHostRoute === "loading") return;
      if (requestedHostRoute === "accessible") {
        if (selectedHostId !== requestedHostId) {
          setSelectedHostId(requestedHostId, { syncUrl: false });
        }
        return;
      }
      invalidateSelectedHost(requestedHostId, {
        status: requestedHostRoute === "denied" ? 403 : 404,
      });
      return;
    }
    const next = reconcileHostSelection(
      selectedHostId,
      hosts.data.hosts.map((host) => host.id),
    );
    if (next !== selectedHostId) setSelectedHostId(next);
  }, [
    invalidateSelectedHost,
    requestedHostRoute,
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
