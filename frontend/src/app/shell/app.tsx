// The app: sign-in, the frame and the page the address names.
import { copyText } from "@/lib/clipboard";
import { DESKTOP_TAB_LIMIT, desktopPost, isDesktop, loadDesktopTabs, openDesktopTab, panelOrigin, saveDesktopTabs, type DesktopActions } from "@/lib/desktop";
import { AccountGate } from "@/components/account-gate";
import { WorkspaceRouteContext, requestWorkspaceLeave } from "@/lib/workspace-leave";
import { useVisualViewport } from "@/hooks/use-visual-viewport";
import { Suspense, lazy, useEffect, useRef, useState } from "react";
import { MainLayout, type WorkbenchTab } from "@/layouts/main-layout";
import { APP_ROUTES, appPath, appRelativePath, currentPagePath, hostIdFromPath, routeFromPath, routeMetadata, type RouteKey } from "@/app/routes";
import { AppErrorBoundary, RouteErrorBoundary } from "@/components/route-error-boundary";
import { AppStoreProvider } from "@/stores/app-store";
import { ThemeProvider } from "@/themes/theme-provider";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider, useI18n } from "@/i18n";
import { PageLoading } from "@/components/page-loading";
import { useRuntimeEvents } from "@/hooks/use-runtime-events";
import { recentWorkbenchPaths, clampWorkbenchSplitRatio, closeWorkbenchPath, focusWorkbenchPath, reorderWorkbenchPaths } from "@/layouts/workbench-state";
import { onboardingApi } from "@/pages/setup-reminder";
import { HostWorkspacePage, pageFor } from "@/app/shell/pages";
import { DesktopTabLimitNotice, HostAccessNotice, HostContextReconciler } from "@/app/shell/notices";

// The command palette loads after the first page; its shortcut works once it has.
const CommandPalette = lazy(() => import("@/components/command-palette").then((module) => ({ default: module.CommandPalette })));
const KeyboardShortcuts = lazy(() => import("@/components/keyboard-shortcuts").then((module) => ({ default: module.KeyboardShortcuts })));
// The getting-started tour (first sign-in of a new account, or the user menu)
// and the account's mail language load after the first page.
// The recycle-bin name prompt (LA7) and re-auth dialog load on demand.
const ReauthHost = lazy(() => import("@/components/reauth-host").then((module) => ({ default: module.ReauthHost })));
const RecoveryConfirmHost = lazy(() => import("@/components/recovery-confirm-host").then((module) => ({ default: module.RecoveryConfirmHost })));
// The connection strip first checks 30 s in, so it can load after the first page.
const ConnectionBanner = lazy(() => import("@/components/connection-banner").then((module) => ({ default: module.ConnectionBanner })));
const AccountBackground = lazy(() => import("@/components/account-background").then((module) => ({ default: module.AccountBackground })));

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
      <Suspense fallback={null}><ReauthHost /></Suspense>
      <Suspense fallback={null}><RecoveryConfirmHost /></Suspense>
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
  // An old address that now opens somewhere else shows the new one.
  useEffect(() => {
    const actual = window.location.pathname + window.location.search;
    if (browserPath() !== actual) window.history.replaceState(window.history.state, "", browserPath() + window.location.hash);
  }, []);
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
      const detail = (event as CustomEvent<{ path?: string; newTab?: boolean }>).detail;
      if (!detail?.path) return;
      historyPosition.current = window.history.state?.panelPosition ?? historyPosition.current;
      if (detail.newTab) pendingNewTab.current = true;
      setPathname(detail.path);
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

  // The reliability smoke test drives tabs through DevTools; only when the
  // client was started with --debug-port.
  if (desktop && window.__SP_DESKTOP__?.debug) window.__SP_SHELL__ = desktopActions;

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
          <Suspense fallback={<PageLoading />}>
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
          <Suspense fallback={null}><CommandPalette onNavigate={navigate} /></Suspense>
          <Suspense fallback={null}><KeyboardShortcuts onNavigate={navigate} /></Suspense>
          <Suspense fallback={null}><AccountBackground pathname={pathname} onNavigate={navigate} /></Suspense>
          {!desktop && <Suspense fallback={null}><ConnectionBanner /></Suspense>}
        </ToastProvider>
      </AppStoreProvider>
    </ThemeProvider>
  );
}
