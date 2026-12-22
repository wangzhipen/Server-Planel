// The Windows client's main layout: rail, tabs, split view and pages.
import { hostDisplayName } from "@/lib/host-name";
import { CONNECTION_BACK_EVENT } from "@/lib/network";
import { clearOfflineAnswers, offlineDataSince, subscribeOfflineAnswers } from "@/lib/offline-data";
import { invalidateAsyncCache } from "@/hooks/use-async";
import { useClientSync } from "@/desktop/client-sync";
import "@/i18n/pages/offline-data";
import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type PointerEvent as ReactPointerEvent } from "react";
import { useToast } from "@/components/ui/toast";
import { ExternalLink, PanelTopClose, Pin, PinOff, ArrowDownUp, ArrowLeft, ArrowRight, Bell, Download, ListTodo, PanelLeftOpen, RefreshCw, Search, Sparkles, WifiOff, X } from "lucide-react";
import { aiContextFromPath, appRelativePath, navKeyOf, type RouteKey } from "@/app/routes";
import { v8Api } from "@/api/v8";
import { AgentDock } from "@/desktop/shell/agent-dock";
import { useTrayDuty, useTrayWaiting } from "@/desktop/shell/tray-waiting";
import { useTrayPending } from "@/desktop/shell/tray-pending";
import { useClientToolHost } from "@/desktop/shell/client-tool-host";
import { PreferenceEffects, useFiringAlerts } from "@/components/preference-effects";
import { PageBarSlotContext } from "@/components/page-bar-actions";
import { NAV_GROUPS } from "@/components/sidebar";
import { ContextMenuHost } from "@/components/context-menu";
import { HostDropBar } from "@/components/host-drop-bar";
import { useShellSession } from "@/hooks/use-shell-session";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { WorkbenchVisibilityProvider } from "@/layouts/workbench-context";
import { HostResourceTree, connectionLabel, hostStatus, pathHostId, type WorkbenchTab } from "@/layouts/workbench-shared";
import { clampWorkbenchSplitRatio } from "@/layouts/workbench-state";
import { onAskAI, openAIConversation } from "@/lib/ask-ai";
import { desktopPost, forgetDesktopTabs, type DesktopActions } from "@/lib/desktop";
import { emitPanelEvent, onPanelEvent, PANEL_EVENTS } from "@/lib/events";
import { cn } from "@/lib/utils";
import { useAppStore } from "@/stores/app-store";
import { ClientSettingsDialog, CloseAskDialog, updateText } from "@/desktop/client-dialogs";
import { PanelIdentityDialog } from "@/desktop/panel-identity";
import { CertificateChangeDialog, PanelCompatNotice } from "@/desktop/panel-address";
import { isPlainHttp, isPrivateAddress } from "@/desktop/panel-connection";
import type { HealthStreak } from "@/desktop/health-streak";
import { hostChanges } from "@/desktop/host-notices";
import { ClientDownloads, downloadPercent, useClientDownloads } from "@/lib/client-downloads";
import { inQuietHours, loadPreferences } from "@/lib/preferences";
import { isEditorKeysTarget, isTerminalTarget, useNativeEvent, useNativeState } from "@/desktop/native";
import { canPopOut, popOutTab, returnTab, TabStrip, type StripTab } from "@/desktop/tab-strip";
import { ResizeGrips, WindowControls, dragHandlers } from "@/desktop/window-controls";
import { installScrollMemory } from "@/desktop/page-scroll";
import { UpdateDialog, openUpdateDialog } from "@/desktop/update-dialog";
import { DropTerminal } from "@/desktop/drop-terminal";
import { ShellExtras } from "@/desktop/shell-extras";
import { useSuspendedTabs } from "@/desktop/shell/tab-suspend";
import { installColumnResize } from "@/desktop/table-columns";
import { PlainButton } from "@/components/ui/plain-button";
import { ActivityRail, clampRail, layoutKey, PanelSwitcher, RAIL_NARROW, readLayout, useGatewayHealth } from "@/desktop/shell/rail";
import { useAlertCenterFiring } from "@/components/alert-center-count";
import "@/i18n/pages/main-layout";

const InboxBell = lazy(() => import("@/components/inbox-bell").then((module) => ({ default: module.InboxBell })));
const TaskTray = lazy(() => import("@/components/task-tray").then((module) => ({ default: module.TaskTray })));
const SelectionAskAI = lazy(() => import("@/components/selection-ask-ai").then((module) => ({ default: module.SelectionAskAI })));
const SlowRequestIndicator = lazy(() => import("@/components/slow-request-indicator").then((module) => ({ default: module.SlowRequestIndicator })));
const UnsentNotice = lazy(() => import("@/components/slow-request-indicator").then((module) => ({ default: module.UnsentNotice })));
const ShortcutSheet = lazy(() => import("@/desktop/shortcut-sheet").then((module) => ({ default: module.ShortcutSheet })));

const ProductTasksPage = lazy(() => import("@/pages/control-pages").then((module) => ({ default: module.ProductTasksPage })));

const ProductTransfersPage = lazy(() => import("@/pages/control-pages").then((module) => ({ default: module.ProductTransfersPage })));

export function MainLayout({
  activeRoute, activePath, title, description, tabs, splitPath, splitDirection, splitRatio,
  onNavigate, onActivateTab, onCloseTab, onSplitRatioChange, onSplitDirectionChange, desktopActions,
}: {
  activeRoute: RouteKey;
  activePath: string;
  title: string;
  description: string;
  tabs: WorkbenchTab[];
  splitPath: string;
  splitDirection: "columns" | "rows";
  splitRatio: number;
  onNavigate: (path: string) => void;
  onActivateTab: (path: string) => void;
  onCloseTab: (path: string) => void;
  onReorderTabs: (source: string, target: string) => void;
  onToggleSplit: () => void;
  onSplitRatioChange: (ratio: number) => void;
  onSplitDirectionChange: (direction: "columns" | "rows") => void;
  onSplitPathChange: (path: string) => void;
  desktopActions?: DesktopActions;
}) {
  const actions = desktopActions as DesktopActions;
  const { t, tx, language } = useI18n();
  const { toast } = useToast();
  useEffect(() => onPanelEvent(PANEL_EVENTS.windowTransferFailed, () => toast(t("mainLayout.couldNotMoveThe"))), [t, toast]);
  const { selectedHostId } = useAppStore();
  const boot = window.__SP_DESKTOP__;
  const panelLabel = boot?.panel?.name || (boot?.panel?.url || "").replace(/^https?:\/\//, "") || "Server Panel";
  const native = useNativeState();
  useClientSync(native.settings);
  const health = useGatewayHealth();
  const currentPanel = native.panels.find((panel) => panel.current);
  const [checkingCert, setCheckingCert] = useState(false);
  const [editingAddress, setEditingAddress] = useState(false);

  const stored = useMemo(readLayout, []);
  const [railWidth, setRailWidth] = useState(stored.railWidth);
  // The width the sidebar goes back to when it is expanded again.
  const [railWide, setRailWide] = useState(stored.railWide > RAIL_NARROW ? stored.railWide : 196);
  // A narrow window (or one zoomed in) keeps its saved widths but lends the
  // room to the page: the sidebar shows icons and the host tree slims down.
  const [viewportWidth, setViewportWidth] = useState(() => window.innerWidth);
  useEffect(() => {
    const resize = () => setViewportWidth(window.innerWidth);
    window.addEventListener("resize", resize);
    return () => window.removeEventListener("resize", resize);
  }, []);
  const cramped = viewportWidth < 900;
  // Asked for by hand while cramped: shown wide until the window is wide again.
  const [railOpened, setRailOpened] = useState(false);
  useEffect(() => { if (!cramped) setRailOpened(false); }, [cramped]);
  const railShown = cramped && !railOpened ? RAIL_NARROW : railWidth;
  const railIsWide = railShown > RAIL_NARROW;
  const toggleRail = useCallback(() => {
    if (cramped) {
      setRailOpened((value) => !value);
      setRailWidth((value) => value > RAIL_NARROW ? value : railWide);
      return;
    }
    setRailWidth((value) => value > RAIL_NARROW ? RAIL_NARROW : railWide);
  }, [cramped, railWide]);
  const [treeWidth, setTreeWidth] = useState(stored.treeWidth);
  const treeShown = cramped ? Math.min(treeWidth, 200) : viewportWidth < 1180 ? Math.min(treeWidth, 232) : treeWidth;
  const [treeCollapsed, setTreeCollapsed] = useState(stored.treeCollapsed);
  const [treeQuery, setTreeQuery] = useState("");
  const [aiOpen, setAiOpen] = useState(stored.aiOpen);
  const [dockOpen, setDockOpen] = useState(stored.dockOpen);
  const [dockTab, setDockTab] = useState<"tasks" | "transfers">("tasks");
  const [dockHeight, setDockHeight] = useState(stored.dockHeight);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [closeAsk, setCloseAsk] = useState(false);
  const [fullscreen, setFullscreen] = useState(false);
  const [dragging, setDragging] = useState<"rail" | "tree" | "dock" | "split" | null>(null);
  useEffect(() => { if (railWidth > RAIL_NARROW) setRailWide(railWidth); }, [railWidth]);
  const dragOrigin = useRef({ x: 0, y: 0, value: 0 });
  const panes = useRef<HTMLDivElement>(null);
  // The shown page puts its everyday actions here, beside its title.
  const [barSlot, setBarSlot] = useState<HTMLDivElement | null>(null);

  useEffect(() => {
    try { window.localStorage.setItem(layoutKey, JSON.stringify({ railWidth, railWide, treeWidth, treeCollapsed, aiOpen, dockHeight, dockOpen })); } catch { /* Layout is a convenience. */ }
  }, [railWidth, railWide, treeWidth, treeCollapsed, aiOpen, dockHeight, dockOpen]);
  useEffect(() => onAskAI(() => setAiOpen(true)), []);
  // The quick AI shortcut: the assistant opens on this page, ready to type.
  useNativeEvent("askAI", (event) => {
    // From the quick-ask window: its conversation continues here (plan CA6).
    if (typeof event.conversation === "string" && event.conversation) openAIConversation(event.conversation);
    setAiOpen(true);
    window.setTimeout(() => document.querySelector<HTMLTextAreaElement>("textarea[data-ai-composer]")?.focus(), 150);
  });

  const activeTab = tabs.find((tab) => tab.path === activePath);
  const { hosts: hostsQuery, username, role } = useShellSession(activeTab?.title || title, onNavigate);
  const hosts = useMemo(() => hostsQuery.data?.hosts || [], [hostsQuery.data]);
  const hostLabel = useCallback((id?: string) => hostDisplayName(id, hostsQuery.data?.hosts, t), [hostsQuery.data, t]);
  const fleet = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, dedupKey: "dashboard-monitoring-overview", cacheTtlMs: 15_000 });
  const reloadFleet = useRef(fleet.reload);
  reloadFleet.current = fleet.reload;
  useEffect(() => {
    const timer = window.setInterval(() => reloadFleet.current(), 30_000);
    return () => window.clearInterval(timer);
  }, []);
  const hostStatuses = useMemo(() => {
    const items = ((fleet.data as { overview?: { hosts?: { items?: Array<{ hostId?: string; status?: string }> } } } | undefined)?.overview?.hosts?.items) || [];
    return Object.fromEntries(items.filter((item) => item.hostId && item.status).map((item) => [item.hostId as string, item.status === "stale" ? "offline" : String(item.status)]));
  }, [fleet.data]);
  const firingAlerts = useFiringAlerts();

  // The tray shows what the program cannot read itself: hosts, how loaded they
  // are and what is firing on them, and whether the panel answers.
  const trayHosts = useMemo(() => {
    const items = ((fleet.data as { overview?: { hosts?: { items?: Array<{ hostId?: string; metrics?: Record<string, { value?: unknown } | undefined> }> } } } | undefined)?.overview?.hosts?.items) || [];
    const load = new Map(items.map((item) => [item.hostId, item.metrics || {}]));
    const level = (value: unknown) => typeof value === "number" && Number.isFinite(value) ? Math.round(value * 10) / 10 : undefined;
    return JSON.stringify(hosts.filter((host) => host.enabled !== false).map((host) => {
      const metrics = load.get(host.id);
      const alerts = (firingAlerts || []).filter((item) => item.HostID === host.id).length;
      return { id: host.id, name: host.name || host.address, online: hostStatuses[host.id] !== "offline", cpu: level(metrics?.cpu?.value), memory: level(metrics?.memory?.value), alerts: alerts || undefined };
    }));
  }, [hosts, hostStatuses, fleet.data, firingAlerts]);
  useEffect(() => {
    desktopPost({ t: "trayStatus", hosts: JSON.parse(trayHosts), panelDown: health.known && !health.online });
  }, [trayHosts, health.known, health.online]);
  useEffect(() => () => desktopPost({ t: "trayStatus", hosts: [], panelDown: false }), []);
  useTrayWaiting(!native.detached, hostLabel);
  useTrayDuty(!native.detached);
  useTrayPending(!native.detached, role === "admin", onNavigate);
  useClientToolHost(actions, native, true);

  // A host changing state is news when the window is out of sight.
  const hostStreaks = useRef(new Map<string, HealthStreak>());
  useEffect(() => {
    if (!Object.keys(hostStatuses).length) return;
    const changes = hostChanges(hostStreaks.current, hostStatuses);
    if (inQuietHours(loadPreferences())) return;
    for (const change of changes.slice(0, 3)) {
      const name = hostDisplayName(change.id, hostsQuery.data?.hosts, t);
      desktopPost({
        t: "notify",
        title: change.online ? t("mainLayout.isBackOnline", { name }) : t("mainLayout.wentOffline", { name }),
        body: change.online ? t("mainLayout.theHostReconnectedTo") : t("mainLayout.theHostLostIts"),
        severity: change.online ? "info" : "warning",
        path: `/hosts/${encodeURIComponent(change.id)}`,
        tag: `host:${change.id}`,
      });
    }
  }, [hostStatuses]); // eslint-disable-line react-hooks/exhaustive-deps

  const hostScoped = Boolean(pathHostId(activePath));
  const activeHostId = pathHostId(activePath) || selectedHostId;
  const activeHost = hosts.find((host) => host.id === activeHostId);
  const activeWorkspace = useV8Query(
    (signal) => activeHostId ? v8Api.getHostWorkspace(activeHostId, { signal }).then((result) => {
      if (result.success !== true) throw new Error(t("mainLayout.unableToReadThe"));
      return result;
    }) : Promise.resolve(undefined),
    [activeHostId, activeHost?.enabled],
    { enabled: Boolean(hostScoped && activeHostId && activeHost?.enabled), passSignal: true, dedupKey: activeHostId ? `workspace:${activeHostId}` : undefined, cacheTtlMs: 10_000 },
  );
  const fleetStatus = activeHostId ? hostStatuses[activeHostId] : undefined;
  const activeHostStatus = activeHost?.enabled === false ? "disabled"
    : activeWorkspace.data && activeHost ? hostStatus(activeHost, activeWorkspace.data)
    : fleetStatus && activeHost ? hostStatus(activeHost, { connection: { status: fleetStatus } })
    : activeWorkspace.error ? "unavailable" : "checking";

  const stripTabs: StripTab[] = tabs.map((tab) => {
    const host = tab.hostId && tab.path.includes("/hosts/") ? hosts.find((item) => item.id === tab.hostId) : undefined;
    const status = host ? hostStatuses[host.id] : undefined;
    return { path: tab.path, title: tab.title, host: host ? host.name || host.address : undefined, offline: status === "offline" };
  });

  // The window's own title, for the taskbar and Alt+Tab.
  const windowTitle = activeHost && hostScoped ? `${activeTab?.title || title} · ${activeHost.name || activeHost.address}` : activeTab?.title || title;
  useEffect(() => { desktopPost({ t: "title", title: windowTitle }); }, [windowTitle]);
  // Pages looked at for a while go in the taskbar's jump list.
  useEffect(() => {
    const path = appRelativePath(activePath);
    if (!path || path === "/") return;
    const timer = window.setTimeout(() => desktopPost({ t: "recent", path, title: windowTitle }), 4_000);
    return () => window.clearTimeout(timer);
  }, [activePath, windowTitle]);
  useEffect(() => { desktopPost({ t: "lang", lang: language }); }, [language]);

  // A link may carry the page address as copied (/app/probe) or relative to
  // the app (/probe, as the jump list writes it); both open the same page.
  useNativeEvent("navigate", (event) => { if (typeof event.path === "string") actions.navigate(appRelativePath(event.path)); });
  useNativeEvent("adopt", (event) => { if (typeof event.path === "string") actions.openTab(event.path); });
  useNativeEvent("palette", (event) => actions.newTab(event.toggle === true));
  useEffect(() => {
    const closed = (event: Event) => desktopPost({ t: "paletteClosed", on: (event as CustomEvent<{ chosen?: boolean }>).detail?.chosen === true });
    window.addEventListener("server-panel:command-palette-closed", closed);
    return () => window.removeEventListener("server-panel:command-palette-closed", closed);
  }, []);
  useNativeEvent("windowGone", (event) => { if (typeof event.id === "string") forgetDesktopTabs(event.id); });
  useNativeEvent("requestClose", () => actions.requestClose());
  useNativeEvent("closeAsk", () => setCloseAsk(true));
  useNativeEvent("openSettings", () => setSettingsOpen(true));
  useNativeEvent("openUpdate", openUpdateDialog);
  useEffect(() => {
    const show = () => setSettingsOpen(true);
    window.addEventListener("server-panel:client-settings", show);
    return () => window.removeEventListener("server-panel:client-settings", show);
  }, []);
  // After a sleep or an outage nothing waits for the next poll: what can
  // reconnect does so at once.
  const reconnectNow = useRef(() => {});
  reconnectNow.current = () => {
    void health.check();
    reloadFleet.current();
    window.dispatchEvent(new Event(CONNECTION_BACK_EVENT));
  };
  useNativeEvent("resume", () => reconnectNow.current());
  // A dropped file never replaces the page: a page that takes files handles it,
  // and anywhere else on a host's page it is offered for upload (ShellExtras).
  useEffect(() => {
    const keep = (event: DragEvent) => { if (event.dataTransfer?.types.includes("Files")) event.preventDefault(); };
    window.addEventListener("dragover", keep);
    return () => window.removeEventListener("dragover", keep);
  }, []);
  const downloads = useClientDownloads();
  const downloading = downloads.filter((item) => item.state === "queued" || item.state === "preparing" || item.state === "receiving");
  const [windowShown, setWindowShown] = useState(true);
  useNativeEvent("windowShown", (message) => setWindowShown(message.shown !== false));
  useEffect(() => {
    const onOnline = () => reconnectNow.current();
    window.addEventListener("online", onOnline);
    return () => window.removeEventListener("online", onOnline);
  }, []);
  const wasOffline = useRef(false);
  const offlineSince = useSyncExternalStore(subscribeOfflineAnswers, offlineDataSince);
  useEffect(() => {
    if (!health.known) return;
    if (health.online && wasOffline.current) {
      window.dispatchEvent(new Event(CONNECTION_BACK_EVENT));
      // Pages showing the offline copy read again (C7).
      if (clearOfflineAnswers()) invalidateAsyncCache();
    }
    wasOffline.current = !health.online;
  }, [health.known, health.online]);
  useNativeEvent("fullscreen", (event) => setFullscreen(Boolean(event.on)));
  useEffect(() => setFullscreen(native.fullscreen), [native.fullscreen]);
  useEffect(() => {
    document.documentElement.toggleAttribute("data-desktop-fullscreen", fullscreen);
    return () => document.documentElement.removeAttribute("data-desktop-fullscreen");
  }, [fullscreen]);

  // Every shortcut lives here. While the terminal has the keyboard, the plain
  // Ctrl combinations are the shell's (Ctrl+W deletes a word there).
  const latest = useRef({ tabs, activePath, actions, zoom: native.settings.zoom, toggleRail });
  latest.current = { tabs, activePath, actions, zoom: native.settings.zoom, toggleRail };
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const { tabs: list, activePath: current, actions: run, zoom } = latest.current;
      const key = event.key.toLowerCase();
      const handled = () => { event.preventDefault(); event.stopPropagation(); };
      if (event.altKey || event.metaKey) return;
      const inEditor = isEditorKeysTarget(event.target);
      // The code editor has its own F1 (commands), Ctrl+/ (comment) and
      // Ctrl+Shift+T (reopen a closed file).
      if (inEditor && (event.key === "F5" || event.key === "F1" || (event.ctrlKey && !event.shiftKey && (event.key === "Tab" || key === "w" || key === "b" || key === "/")) || (event.ctrlKey && event.shiftKey && key === "t"))) return;
      if (event.key === "F11") { handled(); desktopPost({ t: "fullscreen" }); return; }
      if (event.key === "F5") { handled(); window.location.reload(); return; }
      if (event.key === "F1") { handled(); setShortcutsOpen((value) => !value); return; }
      if (!event.ctrlKey) return;
      if (event.key === "Tab") {
        handled();
        if (list.length < 2) return;
        const index = list.findIndex((tab) => tab.path === current);
        run.activate(list[(index + (event.shiftKey ? -1 : 1) + list.length) % list.length].path);
        return;
      }
      if (event.shiftKey) {
        if (key === "n") { handled(); desktopPost({ t: "newWindow" }); }
        if (key === "d") { handled(); if (canPopOut(current, list.length)) popOutTab(current, run); }
        if (key === "t") { handled(); run.reopenClosed(); }
        if (key === "w") { handled(); run.close(current); }
        return;
      }
      if (key === ",") { handled(); setSettingsOpen(true); return; }
      const setZoom = (value: number) => desktopPost({ t: "set", key: "zoom", value: Math.round(Math.min(1.5, Math.max(0.75, value)) * 100) / 100 });
      if (key === "=" || key === "+") { handled(); setZoom(zoom + 0.1); return; }
      if (key === "-") { handled(); setZoom(zoom - 0.1); return; }
      if (key === "0") { handled(); setZoom(1); return; }
      if (isTerminalTarget(event.target)) return;
      if (key === "/") { handled(); setShortcutsOpen((value) => !value); return; }
      if (key === "b") { handled(); latest.current.toggleRail(); return; }
      if (key === "t") { handled(); run.newTab(); return; }
      if (key === "w") { handled(); if (list.length > 1) run.close(current); return; }
      if (key === "r") { handled(); window.location.reload(); return; }
      if (key >= "1" && key <= "9") {
        handled();
        const target = key === "9" ? list[list.length - 1] : list[Number(key) - 1];
        if (target) run.activate(target.path);
      }
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);

  useEffect(() => {
    const box = panes.current;
    if (!box) return;
    const stopColumns = installColumnResize(box);
    const stopScroll = installScrollMemory(box, window.__SP_DESKTOP__?.windowId || "main");
    return () => { stopColumns(); stopScroll(); };
  }, []);

  useEffect(() => {
    if (!dragging) return;
    const move = (event: PointerEvent) => {
      const origin = dragOrigin.current;
      if (dragging === "rail") setRailWidth(clampRail(origin.value + event.clientX - origin.x));
      if (dragging === "tree") setTreeWidth(Math.min(420, Math.max(190, origin.value + event.clientX - origin.x)));
      if (dragging === "dock") setDockHeight(Math.min(480, Math.max(160, origin.value - (event.clientY - origin.y))));
      if (dragging === "split") {
        const box = panes.current;
        const size = splitDirection === "columns" ? box?.clientWidth : box?.clientHeight;
        const delta = splitDirection === "columns" ? event.clientX - origin.x : event.clientY - origin.y;
        onSplitRatioChange(clampWorkbenchSplitRatio(origin.value + delta / Math.max(1, size || 1)));
      }
    };
    const stop = () => setDragging(null);
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", stop, { once: true });
    window.addEventListener("pointercancel", stop, { once: true });
    return () => { window.removeEventListener("pointermove", move); window.removeEventListener("pointerup", stop); window.removeEventListener("pointercancel", stop); };
  }, [dragging, onSplitRatioChange, splitDirection]);
  const beginDrag = (kind: "rail" | "tree" | "dock" | "split", value: number) => (event: ReactPointerEvent) => {
    event.preventDefault();
    dragOrigin.current = { x: event.clientX, y: event.clientY, value };
    setDragging(kind);
  };

  const visiblePaths = splitPath && splitPath !== activePath ? [activePath, splitPath] : [activePath];
  const suspended = useSuspendedTabs(tabs.map((tab) => tab.path), visiblePaths);
  // A host's terminal and files pages light up the matching entry.
  const hostModule = appRelativePath(activePath).split(/[?#]/, 1)[0].match(/^\/hosts\/[^/]+\/(terminal|files)\/?$/)?.[1] as RouteKey | undefined;
  const railKeys = NAV_GROUPS.flatMap((group) => group.keys);
  const railRoute: RouteKey = hostModule || (!hostScoped && railKeys.includes(navKeyOf(activeRoute)) ? activeRoute : hostScoped || activeRoute === "hosts" ? "hosts" : activeRoute);
  const showTree = hostScoped && !native.detached;

  const onlineCount = Object.values(hostStatuses).filter((status) => status === "online").length;
  // The alert center's own count, so the status bar and the alert center agree.
  const alertCount = useAlertCenterFiring() ?? firingAlerts?.length ?? 0;
  const pageTitle = activeHost && hostScoped ? activeHost.name || activeHost.address : activeTab?.title || title;
  const pageDetail = activeHost && hostScoped
    ? `${activeHost.address} · ${activeHostStatus === "unavailable" ? t("mainLayout.connectionStatusUnavailable") : connectionLabel(activeHostStatus, t)} · ${activeHost.connectionMode === "direct" ? t("mainLayout.directSsh") : "Agent"}`
    : description;

  return (
    <div data-testid="workbench-shell" className={cn("dt-shell workbench-frame", fullscreen && "dt-fullscreen", native.maximized && "dt-maximized", !native.focused && "dt-blurred", dragging && "select-none")}>
      <header className="dt-titlebar" {...dragHandlers()}>
        <ResizeGrips />
        {!native.detached && <PanelSwitcher panelName={panelLabel} onOpenSettings={() => setSettingsOpen(true)} onOpenShortcuts={() => setShortcutsOpen(true)} />}
        <TabStrip tabs={stripTabs} active={activePath} split={splitPath} actions={actions} />
        {native.detached
          ? <>
              <PlainButton type="button" className={cn("dt-bar-button", native.pinned && "dt-bar-button-on")} aria-pressed={native.pinned} title={native.pinned ? t("mainLayout.stopKeepingOnTop") : t("mainLayout.keepOnTopOf")} aria-label={t("mainLayout.keepOnTop")} onClick={() => desktopPost({ t: "pin", on: !native.pinned })}>{native.pinned ? <PinOff className="h-4 w-4" /> : <Pin className="h-4 w-4" />}</PlainButton>
              {native.canAdopt && <PlainButton type="button" className="dt-bar-button" title={t("mainLayout.moveBackToMain")} aria-label={t("mainLayout.moveBackToMain")} onClick={() => returnTab(activePath, tabs.length < 2, actions, native.adoptTo)}><PanelTopClose className="h-4 w-4" /></PlainButton>}
            </>
          : <PlainButton type="button" className="dt-search" title={t("mainLayout.searchPagesAndActions")} onClick={() => emitPanelEvent(PANEL_EVENTS.commandPalette)}>
              <Search className="h-3.5 w-3.5" /><span>{t("mainLayout.search")}</span><kbd>Ctrl K</kbd>
            </PlainButton>}
        <div className="dt-bar-tools"><Suspense fallback={null}><InboxBell onNavigate={onNavigate} /></Suspense></div>
        <WindowControls />
      </header>

      <div className="dt-body">
        {!native.detached && <div className="dt-rail-wrap">
          <ActivityRail activeRoute={railRoute} username={username} role={role} wide={railIsWide} width={railShown} onToggle={toggleRail} onNavigate={onNavigate} onOpenSettings={() => setSettingsOpen(true)} />
          <div role="separator" aria-orientation="vertical" aria-label={t("mainLayout.resizeSidebar")} aria-valuenow={railWidth} tabIndex={0} title={t("mainLayout.dragToResizeDouble")} className="dt-sash-v" onPointerDown={beginDrag("rail", railWidth)} onDoubleClick={toggleRail} onKeyDown={(event) => { if (event.key === "ArrowLeft" || event.key === "ArrowRight") { event.preventDefault(); setRailWidth((value) => clampRail(value + (event.key === "ArrowRight" ? 16 : -16))); } }} />
        </div>}
        {showTree && !treeCollapsed && (
          <aside className="dt-tree" style={{ width: treeShown }}>
            <HostResourceTree hosts={hosts} hostStatuses={hostStatuses} activeHostId={activeHostId} activeHostStatus={activeHostStatus} activeHostCapabilities={activeWorkspace.data?.agent?.capabilities} activePath={activePath} query={treeQuery} loading={hostsQuery.loading} error={hostsQuery.error} onQuery={setTreeQuery} onRetry={hostsQuery.reload} onOpen={onNavigate} onCollapse={() => setTreeCollapsed(true)} />
            <div role="separator" aria-orientation="vertical" aria-label={t("mainLayout.resizeHostTree")} tabIndex={0} className="dt-sash-v" onPointerDown={beginDrag("tree", treeWidth)} onKeyDown={(event) => { if (event.key === "ArrowLeft" || event.key === "ArrowRight") { event.preventDefault(); setTreeWidth((value) => Math.min(420, Math.max(190, value + (event.key === "ArrowRight" ? 12 : -12)))); } }} />
          </aside>
        )}
        <main className="dt-main">
          <div className="dt-pagebar">
            {showTree && treeCollapsed && <PlainButton type="button" className="dt-bar-button" title={t("mainLayout.expandHostTree")} aria-label={t("mainLayout.expandHostTree")} onClick={() => setTreeCollapsed(false)}><PanelLeftOpen className="h-4 w-4" /></PlainButton>}
            <PlainButton type="button" className="dt-bar-button" title={t("mainLayout.back")} aria-label={t("mainLayout.back")} onClick={() => window.history.back()}><ArrowLeft className="h-4 w-4" /></PlainButton>
            <PlainButton type="button" className="dt-bar-button" title={t("mainLayout.forward")} aria-label={t("mainLayout.forward")} onClick={() => window.history.forward()}><ArrowRight className="h-4 w-4" /></PlainButton>
            <h1 className="dt-page-title">{pageTitle}</h1>
            {pageDetail && <p className="dt-page-detail" title={pageDetail}>{pageDetail}</p>}
            <span className="flex-1" />
            <div ref={setBarSlot} className="page-bar-slot dt-bar-slot" />
            {splitPath && <PlainButton type="button" className="dt-bar-button" title={splitDirection === "columns" ? t("mainLayout.stackTopAndBottom") : t("mainLayout.placeSideBySide")} aria-label={t("mainLayout.changeSplitDirection")} onClick={() => onSplitDirectionChange(splitDirection === "columns" ? "rows" : "columns")}><ArrowDownUp className="h-4 w-4" /></PlainButton>}
            {!native.detached && <PlainButton type="button" className="dt-bar-button" title={t("mainLayout.moveToItsOwn")} aria-label={t("mainLayout.moveToItsOwn2")} disabled={!canPopOut(activePath, tabs.length)} onClick={() => popOutTab(activePath, actions)}><ExternalLink className="h-3.5 w-3.5" /></PlainButton>}
            <PlainButton type="button" className="dt-bar-button" title={t("mainLayout.reloadF5")} aria-label={t("mainLayout.reload")} onClick={() => window.location.reload()}><RefreshCw className="h-3.5 w-3.5" /></PlainButton>
          </div>
          {health.known && !health.online && (
            <div role="alert" className="dt-offline">
              <WifiOff className="h-4 w-4 shrink-0" />
              <span className="min-w-0 flex-1 truncate">{health.code === "certificate"
                ? t("mainLayout.thePanelSCertificate")
                : offlineSince
                  ? t("offlineData.since", { time: new Date(offlineSince).toLocaleString() })
                  : health.lastOnline
                  ? t("mainLayout.thePanelCannotBe", { time: new Date(health.lastOnline).toLocaleTimeString() })
                  : native.lastKnown
                    ? t("mainLayout.thePanelCannotBe2", { time: new Date(native.lastKnown.at * 1000).toLocaleString() })
                    : t("mainLayout.thePanelCannotBe3")}
                {health.code !== "certificate" && native.settings.proxy && t("mainLayout.theClientConnectsThrough")}</span>
              {health.code === "certificate"
                ? <PlainButton type="button" className="dt-link shrink-0" onClick={() => setCheckingCert(true)}>{t("mainLayout.checkTheNewCertificate")}</PlainButton>
                : <PlainButton type="button" className="dt-link shrink-0" onClick={() => void health.check()}>{t("mainLayout.tryNow")}</PlainButton>}
              {currentPanel && <PlainButton type="button" className="dt-link shrink-0" onClick={() => setEditingAddress(true)}>{t("mainLayout.changeAddress")}</PlainButton>}
              {health.code !== "certificate" && native.settings.proxy && <PlainButton type="button" className="dt-link shrink-0" onClick={() => setSettingsOpen(true)}>{t("mainLayout.proxySettings")}</PlainButton>}
            </div>
          )}
          <PanelCompatNotice />
          <div ref={panes} className={cn("dt-panes", splitPath && "grid")} style={splitPath ? splitDirection === "columns" ? { gridTemplateColumns: `${splitRatio}fr 6px ${1 - splitRatio}fr` } : { gridTemplateRows: `${splitRatio}fr 6px ${1 - splitRatio}fr` } : undefined}>
            {tabs.map((tab) => {
              const index = visiblePaths.indexOf(tab.path);
              const visible = index >= 0;
              const placement = splitPath
                ? splitDirection === "columns" ? { gridColumn: index === 0 ? "1" : "3", gridRow: "1" } : { gridColumn: "1", gridRow: index === 0 ? "1" : "3" }
                : { position: "absolute" as const, inset: 0 };
              const disabledHost = hosts.find((host) => host.id === pathHostId(tab.path))?.enabled === false;
              return (
                <div
                  key={tab.path}
                  data-workbench-page={tab.path}
                  data-workbench-pane={visible ? tab.path : undefined}
                  aria-hidden={!visible}
                  ref={(node) => { if (node) node.inert = !visible; }}
                  data-active-pane={visible && tab.path === activePath}
                  style={visible ? placement : { position: "absolute", inset: 0, visibility: "hidden", pointerEvents: "none" }}
                  className={cn("workbench-page dt-page", splitPath && tab.path === activePath && "dt-page-focused")}
                  onFocusCapture={() => { if (visible && tab.path !== activePath) onActivateTab(tab.path); }}
                  onPointerDown={() => { if (visible && tab.path !== activePath) onActivateTab(tab.path); }}
                >
                  {disabledHost && <div role="status" className="mb-2 rounded border border-amber-500/40 bg-card p-2 text-sm">{t("mainLayout.theHostIsDisabled")}<PlainButton type="button" className="ml-2 underline" onClick={() => onNavigate("/hosts")}>{t("mainLayout.goToHosts")}</PlainButton></div>}
                  <PageBarSlotContext.Provider value={visible && tab.path === activePath && !disabledHost ? barSlot : null}>
                    <WorkbenchVisibilityProvider path={tab.path} active={visible && !disabledHost && windowShown} focused={visible && !disabledHost && tab.path === activePath}><div className="h-full min-h-0" ref={(node) => { if (node) node.inert = disabledHost; }} aria-disabled={disabledHost}>{suspended.has(tab.path) ? null : tab.content}</div></WorkbenchVisibilityProvider>
                  </PageBarSlotContext.Provider>
                </div>
              );
            })}
            {splitPath && <div role="separator" aria-label={t("mainLayout.resizeSplit")} aria-orientation={splitDirection === "columns" ? "vertical" : "horizontal"} aria-valuenow={Math.round(splitRatio * 100)} tabIndex={0} style={splitDirection === "columns" ? { gridColumn: "2", gridRow: "1" } : { gridColumn: "1", gridRow: "2" }} className={cn("z-10 bg-border hover:bg-primary/60", splitDirection === "columns" ? "cursor-col-resize" : "cursor-row-resize")} onPointerDown={beginDrag("split", splitRatio)} onKeyDown={(event) => { if (["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"].includes(event.key)) { event.preventDefault(); onSplitRatioChange(clampWorkbenchSplitRatio(splitRatio + (event.key === "ArrowLeft" || event.key === "ArrowUp" ? -0.03 : 0.03))); } }} />}
          </div>
          {dockOpen && (
            <section className="dt-dock" style={{ height: dockHeight }} aria-label={t("mainLayout.tasksAndTransfers")}>
              <div role="separator" aria-orientation="horizontal" aria-label={t("mainLayout.resizeTaskPanel")} tabIndex={0} className="dt-sash-h" onPointerDown={beginDrag("dock", dockHeight)} onKeyDown={(event) => { if (event.key === "ArrowUp" || event.key === "ArrowDown") { event.preventDefault(); setDockHeight((value) => Math.min(480, Math.max(160, value + (event.key === "ArrowUp" ? 16 : -16)))); } }} />
              <div className="dt-dock-tabs">
                <PlainButton type="button" className={cn(dockTab === "tasks" && "dt-dock-tab-on")} onClick={() => setDockTab("tasks")}>{t("nav.tasks.label")}</PlainButton>
                <PlainButton type="button" className={cn(dockTab === "transfers" && "dt-dock-tab-on")} onClick={() => setDockTab("transfers")}>{t("nav.transfers.label")}</PlainButton>
                <span className="flex-1" />
                <PlainButton type="button" className="dt-bar-button" aria-label={t("mainLayout.collapseTasksAndTransfers")} onClick={() => setDockOpen(false)}><X className="h-3.5 w-3.5" /></PlainButton>
              </div>
              <div className="workbench-bottom-content min-h-0 flex-1 overflow-auto px-3 pb-3"><Suspense fallback={null}>{dockTab === "tasks" ? <ProductTasksPage compact /> : <div className="space-y-3"><ClientDownloads /><ProductTransfersPage compact /></div>}</Suspense></div>
            </section>
          )}
        </main>
        <AgentDock open={aiOpen} onOpenChange={setAiOpen} context={aiContextFromPath(activePath, activeRoute)} source={activePath} hidden={activeRoute === "ai"} hostName={hostLabel} onOpenPage={() => onNavigate("/ai")} offline={health.known && !health.online} user={username} />
      </div>

      <CertificateChangeDialog panel={currentPanel} open={checkingCert} onClose={() => setCheckingCert(false)} onTrusted={() => void health.check()} />
      <PanelIdentityDialog panel={editingAddress && currentPanel ? currentPanel : null} onClose={() => setEditingAddress(false)} />
      <footer className="dt-statusbar">
        <span className="dt-status-item" title={health.online ? t("mainLayout.connectionToThePanel") : t("mainLayout.cannotReachThePanel")}>
          <span className="status-dot" data-status={!health.known ? "unknown" : health.online ? "online" : "offline"} />
          {!health.known ? t("mainLayout.checking") : health.online ? t("mainLayout.connected") : t("mainLayout.disconnected")}
          {health.online && typeof health.latencyMs === "number" && <span className="opacity-70">{health.latencyMs} ms</span>}
          {(currentPanel?.addresses?.length ?? 0) > 1 && <span className="opacity-70">{currentPanel?.url.replace(/^https?:\/\//, "")}</span>}
        </span>
        {currentPanel && isPlainHttp(currentPanel.url) && <span className="dt-status-item text-amber-600 dark:text-amber-400" title={isPrivateAddress(currentPanel.url) ? t("mainLayout.theConnectionIsnT") : t("mainLayout.theConnectionIsnT2")}>{t("mainLayout.notEncrypted")}</span>}
        <PlainButton type="button" className="dt-status-item" title={t("mainLayout.openHosts")} onClick={() => onNavigate("/hosts")}>{hosts.length === 0 && !health.online && native.lastKnown?.hosts?.length
          ? t("mainLayout.lastKnownHostsOnline", { online: native.lastKnown.hosts.filter((host) => host.online).length, total: native.lastKnown.hosts.length })
          : t("mainLayout.hostsOnline", { online: onlineCount, total: hosts.length })}</PlainButton>
        <PlainButton type="button" className={cn("dt-status-item", alertCount > 0 && "dt-status-alert")} title={t("mainLayout.openAlerts")} onClick={() => onNavigate("/alerts")}><Bell className="h-3 w-3" />{alertCount > 0 ? t("mainLayout.alerts", { count: alertCount }) : t("mainLayout.noAlerts")}</PlainButton>
        <span className="flex-1" />
        {native.update.state === "ready"
          ? <PlainButton type="button" className="dt-status-item dt-status-update" onClick={() => desktopPost({ t: "applyUpdate" })}><Download className="h-3 w-3" />{t("mainLayout.restartToUpdateTo", { version: native.update.version || "" })}</PlainButton>
          : native.update.state === "available" || (native.update.state === "failed" && native.update.downloadFailed)
          ? <PlainButton type="button" className="dt-status-item dt-status-update" onClick={openUpdateDialog}><Download className="h-3 w-3" />{t("mainLayout.newVersion", { version: native.update.version || "" })}</PlainButton>
          : native.update.state === "downloading" && <PlainButton type="button" className="dt-status-item" onClick={openUpdateDialog}>{updateText(native.update, tx)}</PlainButton>}
        {downloading.length > 0 && <PlainButton type="button" className="dt-status-item" title={downloading.map((item) => item.name).join(", ")} onClick={() => { setDockTab("transfers"); setDockOpen(true); }}><Download className="h-3 w-3" />{t("mainLayout.downloading", { n: downloading.length, p: downloadPercent(downloading) })}</PlainButton>}
        <Suspense fallback={null}><TaskTray onNavigate={onNavigate} docked /></Suspense>
        <PlainButton type="button" className={cn("dt-status-item", dockOpen && "dt-status-on")} aria-pressed={dockOpen} data-testid="workbench-toggle-tasks" onClick={() => setDockOpen((value) => !value)}><ListTodo className="h-3 w-3" />{t("mainLayout.tasksAndTransfers")}</PlainButton>
        <PlainButton type="button" className={cn("dt-status-item", aiOpen && "dt-status-on")} aria-pressed={aiOpen} onClick={() => setAiOpen((value) => !value)}><Sparkles className="h-3 w-3" />{t("mainLayout.aiAssistant")}</PlainButton>
        <PlainButton type="button" className="dt-status-item" title={t("mainLayout.clientSettings")} onClick={() => setSettingsOpen(true)}>v{boot?.version}</PlainButton>
      </footer>

      <PreferenceEffects alerts={firingAlerts} onNavigate={onNavigate} />
      <Suspense fallback={null}>
        {activeRoute !== "ai" && <SelectionAskAI hostId={pathHostId(activePath) || undefined} page={activeTab?.title || title} />}
        <SlowRequestIndicator /><UnsentNotice />
      </Suspense>
      <ContextMenuHost /><HostDropBar />
      <ClientSettingsDialog open={settingsOpen} onOpenChange={setSettingsOpen} />
      <ShellExtras hostId={hostScoped ? activeHostId : undefined} hostName={hostScoped && activeHost ? activeHost.name || activeHost.address : undefined} />
      <Suspense fallback={null}><ShortcutSheet open={shortcutsOpen} onOpenChange={setShortcutsOpen} /></Suspense>
      <UpdateDialog />
      <DropTerminal />
      <CloseAskDialog open={closeAsk} onOpenChange={setCloseAsk} />
      <div className="sr-only" aria-live="polite">{activeHost ? t("mainLayout.currentHost", { name: activeHost.name || activeHost.address }) : t("mainLayout.noHostSelected")}</div>
    </div>
  );
}
