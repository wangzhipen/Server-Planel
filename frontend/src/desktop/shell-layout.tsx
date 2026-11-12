import { CONNECTION_BACK_EVENT } from "@/lib/network";
import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";
import { useToast } from "@/components/ui/toast";
import {
  ExternalLink, PanelTopClose, Pin, PinOff, ArrowDownUp, ArrowLeft, ArrowRight, Bell, CircleUser, Download, Languages, Layers, ListTodo, LogOut, MonitorCog, Moon, MoreHorizontal, PanelLeftClose, PanelLeftOpen, Pencil, Plus, RefreshCw, Search, Sparkles, Sun, UserRound, WifiOff, X,
} from "lucide-react";
import { APP_ROUTES, aiContextFromPath, appRelativePath, type RouteKey } from "@/app/routes";
import { v8Api } from "@/api/v8";
import { AIFloating } from "@/components/ai-floating";
import { InboxBell } from "@/components/inbox-bell";
import { HelpButton } from "@/components/help-drawer";
import { PreferenceEffects, useFiringAlerts } from "@/components/preference-effects";
import { PageBarSlotContext } from "@/components/page-bar-actions";
import { NAV_GROUPS } from "@/components/sidebar";
import { SlowRequestIndicator, UnsentNotice } from "@/components/slow-request-indicator";
import { ContextMenuHost } from "@/components/context-menu";
import { HostDropBar } from "@/components/host-drop-bar";
import { TaskTray } from "@/components/task-tray";
import { initials, useShellSession } from "@/hooks/use-shell-session";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { WorkbenchVisibilityProvider } from "@/layouts/workbench-context";
import { HostResourceTree, connectionLabel, hostStatus, pathHostId, type WorkbenchTab } from "@/layouts/workbench-layout";
import { clampWorkbenchSplitRatio } from "@/layouts/workbench-state";
import { onAskAI } from "@/lib/ask-ai";
import { SelectionAskAI } from "@/components/selection-ask-ai";
import { desktopPost, forgetDesktopTabs, type DesktopActions } from "@/lib/desktop";
import { cn } from "@/lib/utils";
import { useAppStore } from "@/stores/app-store";
import { useTheme } from "@/themes/theme-provider";
import { ClientSettingsDialog, CloseAskDialog, updateText } from "@/desktop/client-dialogs";
import { PanelIdentityDialog, PanelMark, panelTitle } from "@/desktop/panel-identity";
import { CertificateChangeDialog, PanelCompatNotice } from "@/desktop/panel-address";
import { isPlainHttp, isPrivateAddress } from "@/desktop/panel-connection";
import { settleHealth, type HealthStreak } from "@/desktop/health-streak";
import { hostChanges } from "@/desktop/host-notices";
import { ClientDownloads, downloadPercent, useClientDownloads } from "@/lib/client-downloads";
import { inQuietHours, loadPreferences } from "@/lib/preferences";
import { Menu, type MenuEntry } from "@/desktop/menu";
import { isTerminalTarget, useNativeEvent, useNativeState } from "@/desktop/native";
import { canPopOut, popOutTab, returnTab, TabStrip, type StripTab } from "@/desktop/tab-strip";
import { ResizeGrips, WindowControls, dragHandlers } from "@/desktop/window-controls";
import { installScrollMemory } from "@/desktop/page-scroll";
import { ShortcutSheet } from "@/desktop/shortcut-sheet";
import { UpdateDialog, openUpdateDialog } from "@/desktop/update-dialog";
import { DropTerminal } from "@/desktop/drop-terminal";
import { ShellExtras } from "@/desktop/shell-extras";
import { installColumnResize } from "@/desktop/table-columns";
import { PlainButton } from "@/components/ui/plain-button";

export type { WorkbenchTab } from "@/layouts/workbench-layout";

const ProductTasksPage = lazy(() => import("@/pages/control-pages").then((module) => ({ default: module.ProductTasksPage })));
const ProductTransfersPage = lazy(() => import("@/pages/control-pages").then((module) => ({ default: module.ProductTransfersPage })));

const layoutKey = "server-panel-desktop-layout-v1";
const routeByKey = new Map(APP_ROUTES.map((route) => [route.key, route]));

// The sidebar is either icons alone or wide enough to read its labels.
const RAIL_NARROW = 56;
const RAIL_MIN_WIDE = 148;
const RAIL_MAX = 300;
const clampRail = (value: number) => value < (RAIL_NARROW + RAIL_MIN_WIDE) / 2 ? RAIL_NARROW : Math.min(RAIL_MAX, Math.max(RAIL_MIN_WIDE, value));

function readLayout() {
  const defaults = { railWidth: 196, railWide: 196, treeWidth: 264, treeCollapsed: false, aiOpen: false, dockHeight: 280, dockOpen: false };
  try {
    const value = JSON.parse(window.localStorage.getItem(layoutKey) || "{}") as Partial<typeof defaults>;
    return {
      railWidth: clampRail(Number(value.railWidth) || defaults.railWidth),
      railWide: clampRail(Number(value.railWide) || defaults.railWide),
      treeWidth: Math.min(420, Math.max(190, Number(value.treeWidth) || defaults.treeWidth)),
      treeCollapsed: value.treeCollapsed === true,
      aiOpen: value.aiOpen === true,
      dockHeight: Math.min(480, Math.max(160, Number(value.dockHeight) || defaults.dockHeight)),
      dockOpen: value.dockOpen === true,
    };
  } catch {
    return defaults;
  }
}

/** How the panel server answers the gateway, read every 15 seconds (sooner while it is down). */
function useGatewayHealth() {
  const [health, setHealth] = useState<{ online: boolean; latencyMs?: number; code?: string; known: boolean; lastOnline?: number }>({ online: true, known: false });
  const lastOnline = useRef<number | undefined>(undefined);
  const streak = useRef<HealthStreak>({ shown: true, known: false, against: 0 });
  const check = useCallback(async () => {
    let answer: { online: boolean; latencyMs?: number; code?: string };
    try {
      const response = await fetch("/__gateway/health", { cache: "no-store" });
      const body = (await response.json()) as { online?: boolean; latencyMs?: number; code?: string };
      answer = { online: Boolean(body.online), latencyMs: body.latencyMs, code: body.code };
    } catch {
      answer = { online: false };
    }
    // A changed certificate is a fact to act on, not a passing failure.
    streak.current = answer.code === "certificate" ? { shown: false, known: true, against: 0 } : settleHealth(streak.current, answer.online);
    if (answer.online) lastOnline.current = Date.now();
    setHealth({ ...answer, online: streak.current.shown, known: true, lastOnline: lastOnline.current });
    // A disagreeing answer is checked again soon, not at the next poll.
    if (streak.current.against > 0) window.setTimeout(() => void checkAgain.current(), 3_000);
  }, []);
  const checkAgain = useRef(check);
  checkAgain.current = check;
  useEffect(() => { void check(); }, [check]);
  useEffect(() => {
    const timer = window.setInterval(() => void check(), health.online ? 15_000 : 4_000);
    return () => window.clearInterval(timer);
  }, [check, health.online]);
  return { ...health, check };
}

function ActivityRail({ activeRoute, username, role, wide, width, onToggle, onNavigate, onOpenSettings }: { activeRoute: RouteKey; username: string; role: string; wide: boolean; width: number; onToggle: () => void; onNavigate: (path: string) => void; onOpenSettings: () => void }) {
  const { t, tx, language, setLanguage } = useI18n();
  const { theme, toggleTheme } = useTheme();
  const [menu, setMenu] = useState<null | { kind: "more" | "user"; x: number; y: number }>(null);
  const [main, more] = NAV_GROUPS;
  const primary = main.keys.filter((key) => key !== "settings" && routeByKey.has(key));
  const moreKeys = more.keys.filter((key) => routeByKey.has(key));
  const item = (key: RouteKey) => {
    const route = routeByKey.get(key)!;
    const Icon = route.icon;
    const label = t(route.labelKey);
    return <PlainButton key={key} type="button" className={cn("dt-rail-item", activeRoute === key && "dt-rail-item-active")} title={label} aria-label={label} aria-current={activeRoute === key ? "page" : undefined} onClick={() => onNavigate(route.path)}><Icon className="h-[18px] w-[18px] shrink-0" />{wide && <span className="dt-rail-label">{label}</span>}</PlainButton>;
  };
  const moreEntries: MenuEntry[] = moreKeys.map((key) => {
    const route = routeByKey.get(key)!;
    const Icon = route.icon;
    return { label: t(route.labelKey), icon: <Icon className="h-3.5 w-3.5" />, checked: activeRoute === key, onSelect: () => onNavigate(route.path) };
  });
  const userEntries: MenuEntry[] = [
    { label: t("header.personalSettings"), icon: <UserRound className="h-3.5 w-3.5" />, onSelect: () => onNavigate("/settings/account") },
    { label: theme === "light" ? t("header.switchToDark") : t("header.switchToLight"), icon: theme === "light" ? <Moon className="h-3.5 w-3.5" /> : <Sun className="h-3.5 w-3.5" />, onSelect: toggleTheme },
    { label: tx("English", "中文"), icon: <Languages className="h-3.5 w-3.5" />, onSelect: () => setLanguage(language === "zh-CN" ? "en-US" : "zh-CN") },
    { label: tx("客户端设置", "Client settings"), icon: <MonitorCog className="h-3.5 w-3.5" />, hint: "Ctrl+,", onSelect: onOpenSettings },
    { separator: true },
    { label: t("header.logout"), icon: <LogOut className="h-3.5 w-3.5" />, danger: true, onSelect: () => window.location.assign("/logout") },
  ];
  const open = (kind: "more" | "user") => (event: React.MouseEvent) => {
    const box = event.currentTarget.getBoundingClientRect();
    setMenu({ kind, x: box.right + 6, y: kind === "more" ? box.top : box.bottom - 8 });
  };
  const moreActive = moreKeys.includes(activeRoute);
  return (
    <nav className={cn("dt-rail", wide && "dt-rail-wide")} style={{ width }} aria-label={t("app.workspace")}>
      <div className="dt-rail-group">{primary.map(item)}
        {wide
          ? <><p className="dt-rail-heading">{tx(more.title, more.en)}</p>{moreKeys.map(item)}</>
          : <PlainButton type="button" className={cn("dt-rail-item", moreActive && "dt-rail-item-active")} title={tx("更多", "More")} aria-label={tx("更多", "More")} aria-haspopup="menu" onClick={open("more")}><MoreHorizontal className="h-[18px] w-[18px]" /></PlainButton>}
      </div>
      <div className="dt-rail-group">
        {routeByKey.has("settings") && item("settings")}
        <PlainButton type="button" className="dt-rail-item" title={wide ? tx("收起侧栏（Ctrl+B）", "Collapse sidebar (Ctrl+B)") : tx("展开侧栏（Ctrl+B）", "Expand sidebar (Ctrl+B)")} aria-label={wide ? tx("收起侧栏", "Collapse sidebar") : tx("展开侧栏", "Expand sidebar")} aria-expanded={wide} onClick={onToggle}>{wide ? <PanelLeftClose className="h-[18px] w-[18px] shrink-0" /> : <PanelLeftOpen className="h-[18px] w-[18px] shrink-0" />}{wide && <span className="dt-rail-label">{tx("收起侧栏", "Collapse sidebar")}</span>}</PlainButton>
        <PlainButton type="button" className="dt-rail-user" title={`${username} · ${role}`} aria-label={t("header.userMenu")} aria-haspopup="menu" onClick={open("user")}><span className="dt-rail-avatar">{initials(username)}</span>{wide && <span className="dt-rail-who"><span className="dt-rail-label">{username}</span><small>{role}</small></span>}</PlainButton>
      </div>
      {menu?.kind === "more" && <Menu x={menu.x} y={menu.y} width={200} entries={moreEntries} onClose={() => setMenu(null)} />}
      {menu?.kind === "user" && (
        <Menu
          x={menu.x}
          y={menu.y}
          width={248}
          entries={userEntries}
          onClose={() => setMenu(null)}
          header={<div className="flex items-center gap-2.5 px-2.5 pb-2 pt-1.5"><CircleUser className="h-7 w-7 shrink-0 text-muted-foreground" /><div className="min-w-0"><p className="truncate text-body-sm font-medium">{username}</p><p className="truncate text-xs text-muted-foreground">{role}</p></div></div>}
        />
      )}
    </nav>
  );
}

function PanelSwitcher({ panelName, onOpenSettings, onOpenShortcuts }: { panelName: string; onOpenSettings: () => void; onOpenShortcuts: () => void }) {
  const { tx } = useI18n();
  const { panels } = useNativeState();
  const [menu, setMenu] = useState<{ x: number; y: number } | null>(null);
  const [editing, setEditing] = useState(false);
  const current = panels.find((panel) => panel.current);
  const entries: MenuEntry[] = [
    ...panels.map<MenuEntry>((panel) => {
      const host = panel.url.replace(/^https?:\/\//, "");
      return { label: panel.name || host, sub: panel.name ? host : undefined, icon: panel.icon ? <PanelMark icon={panel.icon} size={16} /> : undefined, checked: panel.current, onSelect: () => { if (!panel.current) desktopPost({ t: "switchPanel", id: panel.id }); } };
    }),
    ...panels.filter((panel) => !panel.current).map<MenuEntry>((panel) => ({
      label: tx("在新窗口打开 {name}", "Open {name} in a window", { name: panel.name || panel.url.replace(/^https?:\/\//, "") }),
      onSelect: () => desktopPost({ t: "openPanel", id: panel.id }),
    })),
    { separator: true },
    ...(current ? [{ label: tx("名称、图标和地址…", "Name, picture and addresses…"), icon: <Pencil className="h-3.5 w-3.5" />, onSelect: () => setEditing(true) }] : []),
    { label: tx("连接其他面板…", "Connect to another panel…"), icon: <Plus className="h-3.5 w-3.5" />, onSelect: () => desktopPost({ t: "showConnect" }) },
    { label: tx("新建窗口", "New window"), hint: "Ctrl+Shift+N", onSelect: () => desktopPost({ t: "newWindow" }) },
    { separator: true },
    { label: tx("客户端设置", "Client settings"), hint: "Ctrl+,", onSelect: onOpenSettings },
    { label: tx("键盘快捷键", "Keyboard shortcuts"), hint: "F1", onSelect: onOpenShortcuts },
    { label: tx("退出 Server Panel", "Quit Server Panel"), onSelect: () => desktopPost({ t: "quit" }) },
  ];
  return (
    <>
      <PlainButton type="button" className="dt-brand" title={tx("切换面板、新建窗口和客户端设置", "Switch panel, new window and client settings")} aria-haspopup="menu" onClick={(event) => { const box = event.currentTarget.getBoundingClientRect(); setMenu({ x: box.left + 4, y: box.bottom + 2 }); }}>
        <PanelMark icon={current?.icon} />
        <span className="dt-brand-name">{current ? panelTitle(current) : panelName}</span>
      </PlainButton>
      <PanelIdentityDialog panel={editing && current ? current : null} onClose={() => setEditing(false)} />
      {menu && <Menu x={menu.x} y={menu.y} width={280} entries={entries} onClose={() => setMenu(null)} />}
    </>
  );
}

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
  useEffect(() => {
    const failed = () => toast(tx("无法移到独立窗口，请关闭其他独立窗口后重试", "Could not move the tab. Close another detached window and retry."));
    window.addEventListener("server-panel:window-transfer-failed", failed);
    return () => window.removeEventListener("server-panel:window-transfer-failed", failed);
  }, [toast, tx]);
  const { selectedHostId } = useAppStore();
  const boot = window.__SP_DESKTOP__;
  const panelLabel = boot?.panel?.name || (boot?.panel?.url || "").replace(/^https?:\/\//, "") || "Server Panel";
  const native = useNativeState();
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
  useNativeEvent("askAI", () => {
    setAiOpen(true);
    window.setTimeout(() => document.querySelector<HTMLTextAreaElement>("textarea[data-ai-composer]")?.focus(), 150);
  });

  const activeTab = tabs.find((tab) => tab.path === activePath);
  const { hosts: hostsQuery, username, role } = useShellSession(activeTab?.title || title, onNavigate);
  const hosts = useMemo(() => hostsQuery.data?.hosts || [], [hostsQuery.data]);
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

  // A host changing state is news when the window is out of sight.
  const hostStreaks = useRef(new Map<string, HealthStreak>());
  useEffect(() => {
    if (!Object.keys(hostStatuses).length) return;
    const changes = hostChanges(hostStreaks.current, hostStatuses);
    if (inQuietHours(loadPreferences())) return;
    for (const change of changes.slice(0, 3)) {
      const host = hosts.find((item) => item.id === change.id);
      const name = host?.name || host?.address || change.id;
      desktopPost({
        t: "notify",
        title: change.online ? tx("{name} 已恢复在线", "{name} is back online", { name }) : tx("{name} 已离线", "{name} went offline", { name }),
        body: change.online ? tx("主机重新连上了面板。", "The host reconnected to the panel.") : tx("主机和面板断开了连接，点击查看。", "The host lost its connection to the panel. Click to look."),
        severity: change.online ? "info" : "warning",
        path: `/hosts/${encodeURIComponent(change.id)}`,
        tag: `host:${change.id}`,
      });
    }
  }, [hostStatuses]); // eslint-disable-line react-hooks/exhaustive-deps

  // The panel itself: a restart is over in a minute and is not worth a notice.
  const panelDownNotified = useRef(false);
  useEffect(() => {
    if (!health.known) return;
    if (health.online) {
      if (panelDownNotified.current) {
        panelDownNotified.current = false;
        desktopPost({ t: "notify", title: tx("面板已恢复", "The panel is back"), body: tx("连接恢复了，页面继续可用。", "The connection is back and your pages carry on."), severity: "info", path: "" });
      }
      return;
    }
    const timer = window.setTimeout(() => {
      panelDownNotified.current = true;
      desktopPost({ t: "notify", title: tx("面板连不上", "The panel cannot be reached"), body: tx("已经超过 1 分钟，告警提醒暂停，恢复后会告诉你。", "For over a minute now. Alerts cannot arrive until it is back, and you will be told when it is."), severity: "error", path: "" });
    }, 60_000);
    return () => window.clearTimeout(timer);
  }, [health.known, health.online]); // eslint-disable-line react-hooks/exhaustive-deps

  const hostScoped = Boolean(pathHostId(activePath));
  const activeHostId = pathHostId(activePath) || selectedHostId;
  const activeHost = hosts.find((host) => host.id === activeHostId);
  const activeWorkspace = useV8Query(
    (signal) => activeHostId ? v8Api.getHostWorkspace(activeHostId, { signal }).then((result) => {
      if (result.success !== true) throw new Error(tx("无法读取主机连接状态", "Unable to read the host connection status"));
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

  useNativeEvent("navigate", (event) => { if (typeof event.path === "string") actions.navigate(event.path); });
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
  useEffect(() => {
    if (!health.known) return;
    if (health.online && wasOffline.current) window.dispatchEvent(new Event(CONNECTION_BACK_EVENT));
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
  // A host's terminal and files pages light up the matching entry.
  const hostModule = appRelativePath(activePath).split(/[?#]/, 1)[0].match(/^\/hosts\/[^/]+\/(terminal|files)\/?$/)?.[1] as RouteKey | undefined;
  const railKeys = NAV_GROUPS.flatMap((group) => group.keys);
  const railRoute: RouteKey = hostModule || (!hostScoped && railKeys.includes(activeRoute) ? activeRoute : hostScoped || activeRoute === "hosts" ? "hosts" : activeRoute);
  const showTree = hostScoped && !native.detached;

  const onlineCount = Object.values(hostStatuses).filter((status) => status === "online").length;
  const alertCount = firingAlerts?.length || 0;
  const pageTitle = activeHost && hostScoped ? activeHost.name || activeHost.address : activeTab?.title || title;
  const pageDetail = activeHost && hostScoped
    ? `${activeHost.address} · ${activeHostStatus === "unavailable" ? tx("连接状态获取失败", "Connection status unavailable") : connectionLabel(activeHostStatus, t)} · ${activeHost.connectionMode === "direct" ? tx("SSH 直连", "Direct SSH") : "Agent"}`
    : description;

  return (
    <div data-testid="workbench-shell" className={cn("dt-shell workbench-frame", fullscreen && "dt-fullscreen", !native.focused && "dt-blurred", dragging && "select-none")}>
      <header className="dt-titlebar" {...dragHandlers()}>
        <ResizeGrips />
        {!native.detached && <PanelSwitcher panelName={panelLabel} onOpenSettings={() => setSettingsOpen(true)} onOpenShortcuts={() => setShortcutsOpen(true)} />}
        <TabStrip tabs={stripTabs} active={activePath} split={splitPath} actions={actions} />
        {native.detached
          ? <>
              <PlainButton type="button" className={cn("dt-bar-button", native.pinned && "dt-bar-button-on")} aria-pressed={native.pinned} title={native.pinned ? tx("取消置顶", "Stop keeping on top") : tx("保持在其他窗口之上", "Keep on top of other windows")} aria-label={tx("窗口置顶", "Keep on top")} onClick={() => desktopPost({ t: "pin", on: !native.pinned })}>{native.pinned ? <PinOff className="h-4 w-4" /> : <Pin className="h-4 w-4" />}</PlainButton>
              {native.canAdopt && <PlainButton type="button" className="dt-bar-button" title={tx("移回主窗口", "Move back to main window")} aria-label={tx("移回主窗口", "Move back to main window")} onClick={() => returnTab(activePath, tabs.length < 2, actions, native.adoptTo)}><PanelTopClose className="h-4 w-4" /></PlainButton>}
            </>
          : <PlainButton type="button" className="dt-search" title={tx("搜索页面和操作（Ctrl+K）", "Search pages and actions (Ctrl+K)")} onClick={() => window.dispatchEvent(new Event("server-panel:command-palette"))}>
              <Search className="h-3.5 w-3.5" /><span>{tx("搜索", "Search")}</span><kbd>Ctrl K</kbd>
            </PlainButton>}
        <div className="dt-bar-tools"><HelpButton /><InboxBell onNavigate={onNavigate} /></div>
        <WindowControls />
      </header>

      <div className="dt-body">
        {!native.detached && <div className="dt-rail-wrap">
          <ActivityRail activeRoute={railRoute} username={username} role={role} wide={railIsWide} width={railShown} onToggle={toggleRail} onNavigate={onNavigate} onOpenSettings={() => setSettingsOpen(true)} />
          <div role="separator" aria-orientation="vertical" aria-label={tx("调整侧栏宽度", "Resize sidebar")} aria-valuenow={railWidth} tabIndex={0} title={tx("拖动调整宽度，双击收起或展开", "Drag to resize, double-click to collapse or expand")} className="dt-sash-v" onPointerDown={beginDrag("rail", railWidth)} onDoubleClick={toggleRail} onKeyDown={(event) => { if (event.key === "ArrowLeft" || event.key === "ArrowRight") { event.preventDefault(); setRailWidth((value) => clampRail(value + (event.key === "ArrowRight" ? 16 : -16))); } }} />
        </div>}
        {showTree && !treeCollapsed && (
          <aside className="dt-tree" style={{ width: treeShown }}>
            <HostResourceTree hosts={hosts} hostStatuses={hostStatuses} activeHostId={activeHostId} activeHostStatus={activeHostStatus} activePath={activePath} query={treeQuery} loading={hostsQuery.loading} error={hostsQuery.error} onQuery={setTreeQuery} onRetry={hostsQuery.reload} onOpen={onNavigate} onCollapse={() => setTreeCollapsed(true)} />
            <div role="separator" aria-orientation="vertical" aria-label={tx("调整主机资源树宽度", "Resize host tree")} tabIndex={0} className="dt-sash-v" onPointerDown={beginDrag("tree", treeWidth)} onKeyDown={(event) => { if (event.key === "ArrowLeft" || event.key === "ArrowRight") { event.preventDefault(); setTreeWidth((value) => Math.min(420, Math.max(190, value + (event.key === "ArrowRight" ? 12 : -12)))); } }} />
          </aside>
        )}
        <main className="dt-main">
          <div className="dt-pagebar">
            {showTree && treeCollapsed && <PlainButton type="button" className="dt-bar-button" title={tx("展开主机资源树", "Expand host tree")} aria-label={tx("展开主机资源树", "Expand host tree")} onClick={() => setTreeCollapsed(false)}><PanelLeftOpen className="h-4 w-4" /></PlainButton>}
            <PlainButton type="button" className="dt-bar-button" title={tx("后退", "Back")} aria-label={tx("后退", "Back")} onClick={() => window.history.back()}><ArrowLeft className="h-4 w-4" /></PlainButton>
            <PlainButton type="button" className="dt-bar-button" title={tx("前进", "Forward")} aria-label={tx("前进", "Forward")} onClick={() => window.history.forward()}><ArrowRight className="h-4 w-4" /></PlainButton>
            <h1 className="dt-page-title">{pageTitle}</h1>
            {pageDetail && <p className="dt-page-detail" title={pageDetail}>{pageDetail}</p>}
            <span className="flex-1" />
            <div ref={setBarSlot} className="page-bar-slot dt-bar-slot" />
            {splitPath && <PlainButton type="button" className="dt-bar-button" title={splitDirection === "columns" ? tx("改为上下并排", "Stack top and bottom") : tx("改为左右并排", "Place side by side")} aria-label={tx("切换并排方向", "Change split direction")} onClick={() => onSplitDirectionChange(splitDirection === "columns" ? "rows" : "columns")}><ArrowDownUp className="h-4 w-4" /></PlainButton>}
            {!native.detached && <PlainButton type="button" className="dt-bar-button" title={tx("移到独立窗口（Ctrl+Shift+D）", "Move to its own window (Ctrl+Shift+D)")} aria-label={tx("移到独立窗口", "Move to its own window")} disabled={!canPopOut(activePath, tabs.length)} onClick={() => popOutTab(activePath, actions)}><ExternalLink className="h-3.5 w-3.5" /></PlainButton>}
            <PlainButton type="button" className="dt-bar-button" title={tx("重新载入（F5）", "Reload (F5)")} aria-label={tx("重新载入", "Reload")} onClick={() => window.location.reload()}><RefreshCw className="h-3.5 w-3.5" /></PlainButton>
          </div>
          {health.known && !health.online && (
            <div role="alert" className="dt-offline">
              <WifiOff className="h-4 w-4 shrink-0" />
              <span className="min-w-0 flex-1 truncate">{health.code === "certificate"
                ? tx("面板的证书变了，已拒绝连接。如果证书是你换的，核对后可以继续使用。", "The panel's certificate changed, so the connection is refused. If you replaced it, check it and carry on.")
                : health.lastOnline
                  ? tx("面板暂时连不上。页面显示的是 {time} 时的数据，恢复后继续更新。", "The panel cannot be reached right now. Pages show what they had at {time} and carry on when it is back.", { time: new Date(health.lastOnline).toLocaleTimeString() })
                  : native.lastKnown
                    ? tx("面板暂时连不上。上次连上是 {time}，恢复后继续。", "The panel cannot be reached right now. It was last reached at {time}; this carries on when it is back.", { time: new Date(native.lastKnown.at * 1000).toLocaleString() })
                    : tx("面板暂时连不上，打开的页面和标签都保留着，恢复后继续。", "The panel cannot be reached right now. Your pages and tabs stay as they are and carry on when it is back.")}
                {health.code !== "certificate" && native.settings.proxy && tx(" 客户端正经过代理连接，代理不通时也会这样。", " The client connects through a proxy; this also happens when the proxy is down.")}</span>
              {health.code === "certificate"
                ? <PlainButton type="button" className="dt-link shrink-0" onClick={() => setCheckingCert(true)}>{tx("核对新证书", "Check the new certificate")}</PlainButton>
                : <PlainButton type="button" className="dt-link shrink-0" onClick={() => void health.check()}>{tx("立即重试", "Try now")}</PlainButton>}
              {currentPanel && <PlainButton type="button" className="dt-link shrink-0" onClick={() => setEditingAddress(true)}>{tx("更改地址", "Change address")}</PlainButton>}
              {health.code !== "certificate" && native.settings.proxy && <PlainButton type="button" className="dt-link shrink-0" onClick={() => setSettingsOpen(true)}>{tx("代理设置", "Proxy settings")}</PlainButton>}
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
                  {disabledHost && <div role="status" className="mb-2 rounded border border-amber-500/40 bg-card p-2 text-sm">{tx("主机已停用，业务访问被拒绝。当前标签草稿保留。", "The host is disabled and access is refused. Drafts in this tab are kept.")}<PlainButton type="button" className="ml-2 underline" onClick={() => onNavigate("/hosts")}>{tx("前往主机管理", "Go to Hosts")}</PlainButton></div>}
                  <PageBarSlotContext.Provider value={visible && tab.path === activePath && !disabledHost ? barSlot : null}>
                    <WorkbenchVisibilityProvider path={tab.path} active={visible && !disabledHost && windowShown} focused={visible && !disabledHost && tab.path === activePath}><div className="h-full min-h-0" ref={(node) => { if (node) node.inert = disabledHost; }} aria-disabled={disabledHost}>{tab.content}</div></WorkbenchVisibilityProvider>
                  </PageBarSlotContext.Provider>
                </div>
              );
            })}
            {splitPath && <div role="separator" aria-label={tx("调整分屏大小", "Resize split")} aria-orientation={splitDirection === "columns" ? "vertical" : "horizontal"} aria-valuenow={Math.round(splitRatio * 100)} tabIndex={0} style={splitDirection === "columns" ? { gridColumn: "2", gridRow: "1" } : { gridColumn: "1", gridRow: "2" }} className={cn("z-10 bg-border hover:bg-primary/60", splitDirection === "columns" ? "cursor-col-resize" : "cursor-row-resize")} onPointerDown={beginDrag("split", splitRatio)} onKeyDown={(event) => { if (["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"].includes(event.key)) { event.preventDefault(); onSplitRatioChange(clampWorkbenchSplitRatio(splitRatio + (event.key === "ArrowLeft" || event.key === "ArrowUp" ? -0.03 : 0.03))); } }} />}
          </div>
          {dockOpen && (
            <section className="dt-dock" style={{ height: dockHeight }} aria-label={tx("任务与传输", "Tasks and transfers")}>
              <div role="separator" aria-orientation="horizontal" aria-label={tx("调整任务面板高度", "Resize task panel")} tabIndex={0} className="dt-sash-h" onPointerDown={beginDrag("dock", dockHeight)} onKeyDown={(event) => { if (event.key === "ArrowUp" || event.key === "ArrowDown") { event.preventDefault(); setDockHeight((value) => Math.min(480, Math.max(160, value + (event.key === "ArrowUp" ? 16 : -16)))); } }} />
              <div className="dt-dock-tabs">
                <PlainButton type="button" className={cn(dockTab === "tasks" && "dt-dock-tab-on")} onClick={() => setDockTab("tasks")}>{t("nav.tasks.label")}</PlainButton>
                <PlainButton type="button" className={cn(dockTab === "transfers" && "dt-dock-tab-on")} onClick={() => setDockTab("transfers")}>{t("nav.transfers.label")}</PlainButton>
                <span className="flex-1" />
                <PlainButton type="button" className="dt-bar-button" aria-label={tx("收起任务与传输", "Collapse tasks and transfers")} onClick={() => setDockOpen(false)}><X className="h-3.5 w-3.5" /></PlainButton>
              </div>
              <div className="workbench-bottom-content min-h-0 flex-1 overflow-auto px-3 pb-3"><Suspense fallback={null}>{dockTab === "tasks" ? <ProductTasksPage compact /> : <div className="space-y-3"><ClientDownloads /><ProductTransfersPage compact /></div>}</Suspense></div>
            </section>
          )}
        </main>
      </div>

      <CertificateChangeDialog panel={currentPanel} open={checkingCert} onClose={() => setCheckingCert(false)} onTrusted={() => void health.check()} />
      <PanelIdentityDialog panel={editingAddress && currentPanel ? currentPanel : null} onClose={() => setEditingAddress(false)} />
      <footer className="dt-statusbar">
        <span className="dt-status-item" title={health.online ? tx("与面板服务器的连接", "Connection to the panel server") : tx("连不上面板服务器", "Cannot reach the panel server")}>
          <span className="status-dot" data-status={!health.known ? "unknown" : health.online ? "online" : "offline"} />
          {!health.known ? tx("检测中", "Checking") : health.online ? tx("已连接", "Connected") : tx("未连接", "Disconnected")}
          {health.online && typeof health.latencyMs === "number" && <span className="opacity-70">{health.latencyMs} ms</span>}
          {(currentPanel?.addresses?.length ?? 0) > 1 && <span className="opacity-70">{currentPanel?.url.replace(/^https?:\/\//, "")}</span>}
        </span>
        {currentPanel && isPlainHttp(currentPanel.url) && <span className="dt-status-item text-amber-600 dark:text-amber-400" title={isPrivateAddress(currentPanel.url) ? tx("连接没有加密，操作内容在内网中以明文传输。", "The connection isn't encrypted: what you do travels in plain text on the local network.") : tx("连接没有加密且经过公网，操作内容可能被中途看到。建议给面板配置 HTTPS。", "The connection isn't encrypted and crosses the public internet, so what you do could be read on the way. Set up HTTPS for the panel.")}>{tx("未加密", "Not encrypted")}</span>}
        <PlainButton type="button" className="dt-status-item" title={tx("打开主机列表", "Open hosts")} onClick={() => onNavigate("/hosts")}>{hosts.length === 0 && !health.online && native.lastKnown?.hosts?.length
          ? tx("上次主机 {online}/{total} 在线", "Last known: {online}/{total} hosts online", { online: native.lastKnown.hosts.filter((host) => host.online).length, total: native.lastKnown.hosts.length })
          : tx("主机 {online}/{total} 在线", "Hosts {online}/{total} online", { online: onlineCount, total: hosts.length })}</PlainButton>
        <PlainButton type="button" className={cn("dt-status-item", alertCount > 0 && "dt-status-alert")} title={tx("打开告警", "Open alerts")} onClick={() => onNavigate("/alerts")}><Bell className="h-3 w-3" />{alertCount > 0 ? tx("{count} 条告警", "{count} alerts", { count: alertCount }) : tx("无告警", "No alerts")}</PlainButton>
        <span className="flex-1" />
        {native.update.state === "ready"
          ? <PlainButton type="button" className="dt-status-item dt-status-update" onClick={() => desktopPost({ t: "applyUpdate" })}><Download className="h-3 w-3" />{tx("重启以更新到 {version}", "Restart to update to {version}", { version: native.update.version || "" })}</PlainButton>
          : native.update.state === "available" || (native.update.state === "failed" && native.update.downloadFailed)
          ? <PlainButton type="button" className="dt-status-item dt-status-update" onClick={openUpdateDialog}><Download className="h-3 w-3" />{tx("新版本 {version}", "New version {version}", { version: native.update.version || "" })}</PlainButton>
          : native.update.state === "downloading" && <PlainButton type="button" className="dt-status-item" onClick={openUpdateDialog}>{updateText(native.update, tx)}</PlainButton>}
        {downloading.length > 0 && <PlainButton type="button" className="dt-status-item" title={downloading.map((item) => item.name).join(", ")} onClick={() => { setDockTab("transfers"); setDockOpen(true); }}><Download className="h-3 w-3" />{tx("下载 {n} 个 · {p}", "{n} downloading · {p}", { n: downloading.length, p: downloadPercent(downloading) })}</PlainButton>}
        <PlainButton type="button" className={cn("dt-status-item", dockOpen && "dt-status-on")} aria-pressed={dockOpen} data-testid="workbench-toggle-tasks" onClick={() => setDockOpen((value) => !value)}><ListTodo className="h-3 w-3" />{tx("任务与传输", "Tasks and transfers")}</PlainButton>
        <PlainButton type="button" className={cn("dt-status-item", aiOpen && "dt-status-on")} aria-pressed={aiOpen} onClick={() => setAiOpen((value) => !value)}><Sparkles className="h-3 w-3" />{tx("AI 助手", "AI assistant")}</PlainButton>
        <PlainButton type="button" className="dt-status-item" title={tx("客户端设置", "Client settings")} onClick={() => setSettingsOpen(true)}>v{boot?.version}</PlainButton>
      </footer>

      <PreferenceEffects alerts={firingAlerts} onNavigate={onNavigate} />
      <AIFloating open={aiOpen} onOpenChange={setAiOpen} context={aiContextFromPath(activePath, activeRoute)} source={activePath} onOpenPage={() => onNavigate("/ai")} hidden={activeRoute === "ai"} />
      {activeRoute !== "ai" && <SelectionAskAI hostId={pathHostId(activePath) || undefined} page={activeTab?.title || title} />}
      <SlowRequestIndicator /><UnsentNotice /><ContextMenuHost /><HostDropBar />
      <TaskTray onNavigate={onNavigate} className="bottom-9 max-md:bottom-9" />
      <ClientSettingsDialog open={settingsOpen} onOpenChange={setSettingsOpen} />
      <ShellExtras hostId={hostScoped ? activeHostId : undefined} hostName={hostScoped && activeHost ? activeHost.name || activeHost.address : undefined} />
      <ShortcutSheet open={shortcutsOpen} onOpenChange={setShortcutsOpen} />
      <UpdateDialog />
      <DropTerminal />
      <CloseAskDialog open={closeAsk} onOpenChange={setCloseAsk} />
      <div className="sr-only" aria-live="polite">{activeHost ? tx("当前主机 {name}", "Current host {name}", { name: activeHost.name || activeHost.address }) : tx("未选择主机", "No host selected")}</div>
    </div>
  );
}
