import { lazyPage } from "@/lib/stale-bundle";
import { CommandPalette } from "@/components/command-palette";
import { KeyboardShortcuts } from "@/components/keyboard-shortcuts";
import { ConnectionBanner } from "@/components/connection-banner";
import { copyText } from "@/lib/clipboard";
import { DESKTOP_TAB_LIMIT, desktopPost, isDesktop, loadDesktopTabs, openDesktopTab, panelOrigin, saveDesktopTabs, type DesktopActions } from "@/lib/desktop";
import { AccountGate } from "@/components/account-gate";
import { WorkspaceRouteContext, requestWorkspaceLeave } from "@/lib/workspace-leave";
import { useVisualViewport } from "@/hooks/use-visual-viewport";
import { Suspense, useEffect, useRef, useState } from "react";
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
import { recentWorkbenchPaths, clampWorkbenchSplitRatio, closeWorkbenchPath, focusWorkbenchPath, reorderWorkbenchPaths } from "@/layouts/workbench-state";
import type { WorkbenchTab } from "@/layouts/main-layout";

// Keep the first route shell small. Heavy editors, terminal and AI code are
// fetched only when their route or floating assistant is actually opened.
import { onboardingApi } from "@/pages/setup-reminder";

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
const SoftwarePage = lazyPage(() =>
  import("@/pages/software-page").then((module) => ({
    default: module.SoftwarePage,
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
const HostWorkspacePage = lazyPage(() =>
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

function pageFor(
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
  if (route === "mcp") return <MCPPage />;
  if (route === "plugins") return <PluginsPage />;
  if (route === "deployments") return <DeploymentsPage />;
  if (route === "apps")
    return (
      <ApplicationCenterPage pathname={pathname} onNavigate={onNavigate} />
    );
  if (route === "k8s") return <K8sPage pathname={pathname} onNavigate={onNavigate} />;
  if (route === "vmlab") return <VMLabPage onNavigate={onNavigate} />;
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

/** AI model settings moved into the assistant (its "Model settings" dialog), so old links land there. */
function currentPagePath(path: string) {
  return settingsSectionFromPath(path) === "ai" ? appPath("/ai") : path;
}

function browserPath() {
  return currentPagePath(`${window.location.pathname}${window.location.search}`);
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
      <AccountGate>
        <AppContent />
      </AccountGate>
    </AppErrorBoundary>
  );
}

function AppContent() {
  useVisualViewport();
  const historyPosition = useRef(0);
  const ignorePop = useRef(false);
  const approvedPop = useRef(false);
  useEffect(() => {
    const position = typeof history.state?.panelPosition === "number" ? history.state.panelPosition : 0;
    historyPosition.current = position;
    history.replaceState({ ...history.state, panelPosition: position }, "", browserPath() + window.location.hash);
  }, []);
  const { t } = useI18n();
  useRuntimeEvents();
  // Any 401 means the sign-in session ended: go to sign-in once instead of
  // leaving modules erroring one by one.
  useEffect(() => {
    let leaving = false;
    const expired = () => {
      if (leaving) return;
      leaving = true;
      window.location.assign(isDesktop() ? `/login?next=${encodeURIComponent(window.location.pathname + window.location.search)}` : "/login");
    };
    window.addEventListener("server-panel:session-expired", expired);
    return () => window.removeEventListener("server-panel:session-expired", expired);
  }, []);
  const desktop = isDesktop();
  const [restored] = useState(() => {
    const stored = loadDesktopTabs();
    const saved = stored && { paths: [...new Set(stored.paths.map(currentPagePath))], active: currentPagePath(stored.active) };
    // The client always starts at the panel's root; only that start resumes
    // the saved tabs, so a link to a specific page still opens that page.
    const start = browserPath();
    if (!saved) return null;
    if (appRelativePath(start).split("?", 1)[0] !== "/") {
      const paths = openDesktopTab(saved.paths, saved.active, start, true);
      if (paths.includes(start)) return { paths, active: start };
      window.history.replaceState({}, "", saved.active);
      return saved;
    }
    window.history.replaceState({}, "", saved.active);
    return saved;
  });
  const [pathname, setPathname] = useState(() => restored?.active || browserPath());
  const [openPaths, setOpenPaths] = useState<string[]>(() => restored?.paths || [browserPath()]);
  // Restored tabs only load once they are looked at.
  const [visitedPaths, setVisitedPaths] = useState<ReadonlySet<string>>(() => new Set([restored?.active || browserPath()]));
  const lastPathname = useRef(pathname);
  const newTabIntent = useRef(false);
  const pendingNewTab = useRef(false);
  const closedPaths = useRef<string[]>([]);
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
      if (ignorePop.current) { ignorePop.current = false; return; }
      const nextPath = browserPath();
      const target = window.history.state?.panelPosition;
      // Entries that only open or close a sheet keep the page as it is.
      if (nextPath === pathname) { if (typeof target === "number") historyPosition.current = target; return; }
      const apply = () => {
        if (typeof target === "number") historyPosition.current = target;
        setSplitPath((current) => focusWorkbenchPath(pathname, current, nextPath).splitPath);
        setPathname(nextPath);
      };
      if (approvedPop.current) { approvedPop.current = false; apply(); return; }
      let deferred = false;
      const blocked = requestWorkspaceLeave(pathname, () => {
        if (!deferred) { apply(); return; }
        if (typeof target === "number") {
          approvedPop.current = true;
          window.history.go(target - historyPosition.current);
        } else { window.location.assign(nextPath); }
      });
      if (blocked) {
        deferred = true;
        if (typeof target === "number") { ignorePop.current = true; window.history.go(historyPosition.current - target); }
        else window.history.replaceState({ panelPosition: historyPosition.current }, "", pathname);
      }
    };
    const onAppNavigate = (event: Event) => {
      const path = (event as CustomEvent<{ path?: string }>).detail?.path;
      if (path) { historyPosition.current = window.history.state?.panelPosition ?? historyPosition.current; setPathname(path); }
    };
    window.addEventListener("popstate", onPopState);
    window.addEventListener("server-panel:navigate", onAppNavigate);
    return () => {
      window.removeEventListener("popstate", onPopState);
      window.removeEventListener("server-panel:navigate", onAppNavigate);
    };
  }, [pathname, pathWithoutQuery]);

  useEffect(() => {
    if (desktop) {
      const previous = lastPathname.current;
      const newTab = pendingNewTab.current;
      pendingNewTab.current = false;
      const opened = openDesktopTab(openPaths, previous, pathname, newTab);
      if (!opened.includes(pathname)) {
        window.history.replaceState({ panelPosition: historyPosition.current }, "", previous);
        setPathname(previous);
        window.dispatchEvent(new Event("server-panel:desktop-tab-limit"));
        return;
      }
      lastPathname.current = pathname;
      setOpenPaths(opened);
      setVisitedPaths((current) => current.has(pathname) ? current : new Set([...current, pathname]));
      return;
    }
    setOpenPaths((current) => recentWorkbenchPaths(current, pathname));
  }, [desktop, pathname]);

  useEffect(() => {
    if (desktop) saveDesktopTabs(openPaths, pathname);
  }, [desktop, openPaths, pathname]);

  useEffect(() => {
    if (desktop && splitPath) setVisitedPaths((current) => current.has(splitPath) ? current : new Set([...current, splitPath]));
  }, [desktop, splitPath]);

  // Ctrl+click on anything that navigates opens it in a new tab.
  useEffect(() => {
    if (!desktop) return;
    const mark = (event: MouseEvent) => {
      if (!event.ctrlKey) return;
      newTabIntent.current = true;
      window.setTimeout(() => { newTabIntent.current = false; }, 0);
    };
    const paletteClosed = () => { newTabIntent.current = false; };
    window.addEventListener("click", mark, true);
    window.addEventListener("server-panel:command-palette-closed", paletteClosed);
    return () => {
      window.removeEventListener("click", mark, true);
      window.removeEventListener("server-panel:command-palette-closed", paletteClosed);
    };
  }, [desktop]);

  // A plain link to a panel page is followed inside the app instead of
  // reloading it: a reload costs every open page its state, and in the client
  // it brings the page back as one more tab each time.
  const navigateRef = useRef(navigate);
  navigateRef.current = navigate;

  // A new panel opens the first-run wizard when an administrator lands on the
  // overview (delivery plan 2.1); others get a 403 and nothing happens.
  useEffect(() => {
    if (appRelativePath(window.location.pathname) !== "/") return;
    let live = true;
    onboardingApi.get()
      .then((response) => {
        if (live && response.state === "pending" && appRelativePath(window.location.pathname) === "/") navigateRef.current("/setup");
      })
      .catch(() => undefined);
    return () => { live = false; };
  }, []);
  useEffect(() => {
    const base = appPath("/").replace(/\/$/, "");
    const follow = (event: MouseEvent) => {
      if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.shiftKey || event.altKey || (event.ctrlKey && !desktop)) return;
      const link = (event.target as Element | null)?.closest?.("a[href]") as HTMLAnchorElement | null;
      if (!link || link.hasAttribute("download") || (link.target && link.target !== "_self")) return;
      const url = new URL(link.href, window.location.href);
      if (url.origin !== window.location.origin) return;
      if (base && url.pathname !== base && !url.pathname.startsWith(`${base}/`)) return;
      // A jump within the same page is the browser's to make.
      if (url.hash && url.pathname === window.location.pathname && url.search === window.location.search) return;
      event.preventDefault();
      navigateRef.current(appRelativePath(url.pathname) + url.search + url.hash);
    };
    document.addEventListener("click", follow);
    return () => document.removeEventListener("click", follow);
  }, [desktop]);

  function navigate(path: string) {
    const nextPath = currentPagePath(appPath(path));
    if (nextPath === pathname) return;
    const newTab = newTabIntent.current;
    newTabIntent.current = false;
    if (desktop && !openDesktopTab(openPaths, pathname, nextPath, newTab).includes(nextPath)) {
      window.dispatchEvent(new Event("server-panel:desktop-tab-limit"));
      return;
    }
    requestWorkspaceLeave(desktop ? "" : pathname, () => {
    pendingNewTab.current = newTab;
    setSplitPath((current) => focusWorkbenchPath(pathname, current, nextPath).splitPath);
    window.history.pushState({ panelPosition: ++historyPosition.current }, "", nextPath);
    setPathname(nextPath);
    if (!desktop) setOpenPaths((current) => recentWorkbenchPaths(current, nextPath));
    });
  }

  function activateTab(path: string) {
    if (path === pathname) return;
    if (desktop && !openDesktopTab(openPaths, pathname, path, true).includes(path)) {
      window.dispatchEvent(new Event("server-panel:desktop-tab-limit"));
      return;
    }
    // In the client the page being left stays open in its tab, so nothing is lost.
    requestWorkspaceLeave(desktop ? "" : pathname, () => {
    if (!desktop) setOpenPaths((current) => recentWorkbenchPaths(current, path));
    setSplitPath((current) => focusWorkbenchPath(pathname, current, path).splitPath);
    window.history.pushState({ panelPosition: ++historyPosition.current }, "", path);
    setPathname(path);
    });
  }

  function toggleSplit() {
    setSplitPath((current) => {
      if (current) return "";
      const next = openPaths.find((path) => path !== pathname);
      return next || "";
    });
  }

  // Asks each page in turn; any of them can object and stop the rest.
  function leaveEach(paths: readonly string[], done: () => void) {
    if (!paths.length) { done(); return; }
    requestWorkspaceLeave(paths[0], () => leaveEach(paths.slice(1), done));
  }

  function keepOnlyTabs(keep: readonly string[], focus: string) {
    const closing = openPaths.filter((path) => !keep.includes(path));
    leaveEach(closing, () => {
      closedPaths.current.push(...closing);
      setOpenPaths([...keep]);
      if (closing.includes(splitPath)) setSplitPath("");
      if (focus !== pathname) {
        window.history.pushState({ panelPosition: ++historyPosition.current }, "", focus);
        setPathname(focus);
      }
    });
  }

  const desktopActions: DesktopActions = {
    activate: activateTab,
    close: (path) => { if (openPaths.length > 1 || path !== appPath("/")) closeTab(path); },
    reorder: (source, target) => setOpenPaths((current) => reorderWorkbenchPaths(current, source, target)),
    newTab: (toggle = false) => {
      newTabIntent.current = true;
      window.dispatchEvent(new CustomEvent("server-panel:command-palette", { detail: { toggle } }));
    },
    toggleSplit,
    splitWith: (path) => setSplitPath((current) => current === path ? "" : path),
    navigate,
    openTab: (path) => {
      newTabIntent.current = true;
      navigate(path);
      newTabIntent.current = false;
    },
    closeOthers: (path) => keepOnlyTabs([path], path),
    closeRight: (path) => {
      const keep = openPaths.slice(0, openPaths.indexOf(path) + 1);
      keepOnlyTabs(keep, keep.includes(pathname) ? pathname : path);
    },
    copyLink: (path) => { void copyText(panelOrigin() + path); },
    reopenClosed: () => {
      const path = closedPaths.current.at(-1);
      if (!path) return;
      if (desktop && !openDesktopTab(openPaths, pathname, path, true).includes(path)) {
        window.dispatchEvent(new Event("server-panel:desktop-tab-limit"));
        return;
      }
      closedPaths.current.pop();
      newTabIntent.current = false;
      pendingNewTab.current = true;
      window.history.pushState({ panelPosition: ++historyPosition.current }, "", path);
      setPathname(path);
    },
    openSet: (paths, active) => {
      const wanted = [...new Set(paths.map(currentPagePath))].slice(0, DESKTOP_TAB_LIMIT);
      if (!wanted.length) return;
      const focus = wanted.includes(currentPagePath(active)) ? currentPagePath(active) : wanted[0];
      const closing = openPaths.filter((path) => !wanted.includes(path));
      leaveEach(closing, () => {
        closedPaths.current.push(...closing);
        setOpenPaths(wanted);
        setSplitPath("");
        if (focus !== pathname) {
          window.history.pushState({ panelPosition: ++historyPosition.current }, "", focus);
          setPathname(focus);
        }
      });
    },
    requestClose: () => {
      desktopPost({ t: "closeAck" });
      leaveEach(openPaths, () => desktopPost({ t: "closeOK" }));
    },
  };

  function closeTab(path: string) {
    requestWorkspaceLeave(path, () => {
    if (desktop) closedPaths.current.push(path);
    const result = closeWorkbenchPath(openPaths, path, pathname);
    const nextPaths = result.paths.map((item) => item === "/" ? appPath("/") : item);
    const nextActive = result.nextActive === "/" ? appPath("/") : result.nextActive;
    setOpenPaths(nextPaths);
    if (splitPath === path || path === pathname) setSplitPath("");
    if (path === pathname && nextActive !== pathname) {
      window.history.pushState({ panelPosition: ++historyPosition.current }, "", nextActive);
      setPathname(nextActive);
    }
    });
  }

  const tabs: WorkbenchTab[] = openPaths.map((path) => {
    const tabRoute = routeFromPath(path);
    const relative = appRelativePath(path).split("?", 1)[0] || "/";
    const match = relative.match(/^\/hosts\/([^/]+)(?:\/([^/]+))?\/?$/);
    const module = match?.[2] || "overview";
    // Only host workspace paths carry a module segment; global pages (users,
    // apps, VM lab, ...) must keep their own route title instead of "Hosts".
    const routeKey = !match ? tabRoute : module === "overview" ? "hosts" : module === "monitoring" ? "monitor" : module === "remote-desktop" ? "desktop" : (module as RouteKey);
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
      content: desktop && !visitedPaths.has(path) && path !== pathname && path !== splitPath ? null : (
        <WorkspaceRouteContext.Provider value={path}><RouteErrorBoundary
          // Each tab carries its own route/host context. Switching active hosts
          // must not remount unrelated workspaces or drop terminal/file state.
          key={path}
          title={t("errors.pageTitle")}
          description={t("errors.pageDescription")}
          reloadLabel={t("actions.reload")}
          homeLabel={t("nav.dashboard.label")}
          onHome={() => navigate("/")}
        >
          <Suspense fallback={<div className="flex min-h-32 items-center justify-center text-sm text-muted-foreground">{t("core.loading")}</div>}>
            {content}
          </Suspense>
        </RouteErrorBoundary></WorkspaceRouteContext.Provider>
      ),
    };
  });
  return (
    <ThemeProvider>
      <AppStoreProvider>
        <HostContextReconciler pathname={pathname} />
        <ToastProvider>
          <HostAccessNotice />
          <DesktopTabLimitNotice />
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
            onToggleSplit={toggleSplit}
            onSplitRatioChange={(value) => setSplitRatio(clampWorkbenchSplitRatio(value))}
            onSplitDirectionChange={setSplitDirection}
            onSplitPathChange={setSplitPath}
            desktopActions={desktopActions}
          />
          <CommandPalette onNavigate={navigate} />
          <KeyboardShortcuts onNavigate={navigate} />
          {!desktop && <ConnectionBanner />}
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
    hostProbe.data?.host.id || "",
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
    if (next !== selectedHostId) setSelectedHostId(next, { syncUrl: false });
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

function DesktopTabLimitNotice() {
  const { toast } = useToast();
  const { tx } = useI18n();
  useEffect(() => {
    const show = () => toast(tx("标签已达上限，请先关闭一个标签", "Tab limit reached. Close a tab first."));
    window.addEventListener("server-panel:desktop-tab-limit", show);
    return () => window.removeEventListener("server-panel:desktop-tab-limit", show);
  }, [toast, tx]);
  return null;
}
