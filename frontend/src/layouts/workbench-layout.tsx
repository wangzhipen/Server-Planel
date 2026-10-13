import { lazy, Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { Bot, ChevronDown, ChevronLeft, ChevronRight, Columns2, FolderTree, ListTodo, Plus, Rows2, Search, Server, X } from "lucide-react";
import { APP_ROUTES, PRIMARY_NAV_KEYS, aiContextFromPath, appRelativePath, hostIdFromPath, type RouteKey } from "@/app/routes";
import { Header } from "@/components/header";
import { NAV_GROUPS, Sidebar } from "@/components/sidebar";
import { RuntimeContractBanner } from "@/components/runtime-contract-banner";
import { Button } from "@/components/ui/button";
import { useI18n, localize } from "@/i18n";
import { useAppStore } from "@/stores/app-store";
import { useV8Query } from "@/hooks/use-v8-query";
import { v8Api, type V8Host } from "@/api/v8";
import { WorkbenchVisibilityProvider } from "@/layouts/workbench-context";
import { clampWorkbenchSplitRatio } from "@/layouts/workbench-state";
import { readHostStatus } from "@/lib/host-availability";
import { statusLabel } from "@/i18n/status";
import { ProductTasksPage, ProductTransfersPage } from "@/pages/control-pages";

const AIAssistantPage = lazy(() => import("@/pages/ai-assistant-page").then((module) => ({ default: module.AIAssistantPage })));

const layoutStorageKey = "server-panel-workbench-layout-v1";
const workspaceModules: Array<{ section: string; route: RouteKey }> = [
  { section: "overview", route: "hosts" },
  { section: "monitoring", route: "monitor" },
  { section: "terminal", route: "terminal" },
  { section: "files", route: "files" },
  { section: "services", route: "services" },
  { section: "processes", route: "processes" },
  { section: "cron", route: "cron" },
  { section: "ports", route: "ports" },
  { section: "network", route: "network" },
  { section: "software", route: "software" },
  { section: "docker", route: "docker" },
  { section: "compose", route: "compose" },
  { section: "apps", route: "apps" },
  { section: "websites", route: "websites" },
  { section: "database", route: "database" },
  { section: "backups", route: "backups" },
  { section: "remote-desktop", route: "desktop" },
];
const globalRouteKeys: RouteKey[] = ["ai", "search", "notifications", "deployments", "vmlab", "plugins", "diagnostic", "penetration", "audit", "users", "mcp"];
const routeByKey = new Map(APP_ROUTES.map((route) => [route.key, route]));

export interface WorkbenchTab {
  path: string;
  route: RouteKey;
  title: string;
  hostId?: string;
  content: ReactNode;
}

function readLayout() {
  const defaults = { treeWidth: 256, treeCollapsed: false, aiOpen: typeof window === "undefined" || window.innerWidth >= 1600, bottomHeight: 270, bottomOpen: false, navCollapsed: typeof window !== "undefined" && window.innerWidth < 1280 };
  if (typeof window === "undefined") return defaults;
  try {
    const value = JSON.parse(window.localStorage.getItem(layoutStorageKey) || "{}") as Partial<typeof defaults>;
    return {
      treeWidth: Math.min(360, Math.max(190, Number(value.treeWidth) || defaults.treeWidth)),
      treeCollapsed: value.treeCollapsed === true,
      aiOpen: window.innerWidth > 900 && (value.aiOpen === undefined ? defaults.aiOpen : value.aiOpen !== false),
      bottomHeight: Math.min(420, Math.max(180, Number(value.bottomHeight) || defaults.bottomHeight)),
      bottomOpen: value.bottomOpen === true,
      navCollapsed: typeof value.navCollapsed === "boolean" ? value.navCollapsed : defaults.navCollapsed,
    };
  } catch {
    return defaults;
  }
}

function pathHostId(path: string) {
  const relative = appRelativePath(path).split("?", 1)[0];
  const match = relative.match(/^\/hosts\/([^/]+)/);
  return match?.[1] ? decodeURIComponent(match[1]) : hostIdFromPath(path);
}

function hostStatus(host: V8Host, workspace?: { agent?: { status?: string }; connection?: { status?: string; enabled?: boolean } }) {
  const raw = String(readHostStatus(workspace?.connection) || workspace?.agent?.status || (host.enabled ? "unknown" : "disabled")).toLowerCase();
  if (["online", "ready", "connected", "active"].includes(raw)) return "online";
  if (["offline", "disconnected", "unreachable"].includes(raw)) return "offline";
  return raw;
}

function connectionLabel(value: string, t: (key: string) => string) {
  if (value === "online") return statusLabel("online", t);
  if (value === "offline" || value === "disabled") return statusLabel(value, t);
  if (value === "connecting") return localize("连接中", "Connecting");
  if (value === "degraded") return localize("部分可用", "Degraded");
  if (value === "auth_failed") return localize("认证失败", "Authentication failed");
  if (value === "host_key_failed") return localize("主机密钥异常", "Host key mismatch");
  if (value === "timeout") return localize("连接超时", "Timed out");
  if (value === "permission_denied") return localize("无权访问", "Access denied");
  return statusLabel(value, t);
}

function HostResourceTree({
  hosts,
  activeHostId,
  activeHostStatus,
  activePath,
  query,
  loading,
  error,
  onQuery,
  onRetry,
  onOpen,
  onCollapse,
}: {
  hosts: V8Host[];
  activeHostId: string;
  activeHostStatus: string;
  activePath: string;
  query: string;
  loading: boolean;
  error?: Error;
  onQuery: (value: string) => void;
  onRetry: () => void;
  onOpen: (path: string) => void;
  onCollapse: () => void;
}) {
  const { t } = useI18n();
  const { setSelectedHostId } = useAppStore();
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(activeHostId ? [activeHostId] : []));
  useEffect(() => {
    if (activeHostId) setExpanded((current) => new Set(current).add(activeHostId));
  }, [activeHostId]);
  const needle = query.trim().toLowerCase();
  const visibleHosts = hosts.filter((host) => `${host.name || ""} ${host.address || ""} ${host.id}`.toLowerCase().includes(needle) || workspaceModules.some((module) => { const item = routeByKey.get(module.route); return `${module.section} ${item ? t(item.labelKey) : ""}`.toLowerCase().includes(needle); }));
  const openHost = (hostId: string, section: string) => {
    setSelectedHostId(hostId, { syncUrl: false });
    onOpen(`/hosts/${encodeURIComponent(hostId)}/${section}`);
  };
  return (
    <div data-testid="workbench-host-tree" className="flex h-full min-h-0 flex-col">
      <div className="flex h-[3.75rem] shrink-0 items-center justify-between border-b border-border/70 px-3">
        <div className="flex min-w-0 items-center gap-2.5 text-[13px] font-semibold"><span className="grid h-7 w-7 place-items-center rounded-lg bg-accent text-accent-foreground"><FolderTree className="h-4 w-4" /></span><span className="truncate">{localize("主机资源", "Host resources")}</span></div>
        <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={localize("收起主机资源树", "Collapse host tree")} title={localize("收起主机资源树", "Collapse host tree")} onClick={onCollapse}><ChevronLeft className="h-4 w-4" /></Button>
      </div>
      <label className="relative mx-3 mt-3 block">
        <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
        <input value={query} onChange={(event) => onQuery(event.target.value)} placeholder={localize("搜索主机或模块", "Search hosts or modules")} aria-label={localize("搜索主机或模块", "Search hosts or modules")} className="h-9 w-full rounded-lg border bg-background/80 pl-8 pr-2 text-xs" />
      </label>
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-3 pt-3">
        <p className="flex items-center justify-between px-2 pb-1.5 text-[11px] font-semibold tracking-wider text-muted-foreground"><span>{localize("主机", "Hosts")}</span><span className="rounded-full bg-muted px-1.5 text-[10px] font-medium">{hosts.length}</span></p>
        {visibleHosts.map((host) => {
          const isExpanded = expanded.has(host.id) || Boolean(needle);
          const selected = activeHostId === host.id;
          const hostMatches = `${host.name || ""} ${host.address || ""} ${host.id}`.toLowerCase().includes(needle);
          const sections = workspaceModules.filter((module) => {
            if (!needle || hostMatches) return true;
            const item = routeByKey.get(module.route);
            return `${module.section} ${item ? t(item.labelKey) : ""}`.toLowerCase().includes(needle);
          });
          return <div key={host.id} data-workbench-host={host.id} className="mb-1">
            <div className={`group flex min-w-0 items-center rounded-lg transition-colors ${selected ? "bg-accent/80 shadow-[inset_0_0_0_1px_hsl(var(--primary)/0.18)]" : "hover:bg-muted/80"}`}>
              <button type="button" aria-label={`${isExpanded ? localize("折叠", "Collapse") : localize("展开", "Expand")} ${host.name || host.address}`} aria-expanded={isExpanded} className="grid h-9 w-7 shrink-0 place-items-center text-muted-foreground" onClick={() => setExpanded((current) => { const next = new Set(current); next.has(host.id) ? next.delete(host.id) : next.add(host.id); return next; })}><ChevronDown className={`h-3.5 w-3.5 transition-transform ${isExpanded ? "" : "-rotate-90"}`} /></button>
              <button type="button" onClick={() => host.enabled ? openHost(host.id, "overview") : onOpen("/hosts")} title={`${host.name || host.address} · ${host.address}`} className="flex h-9 min-w-0 flex-1 items-center gap-2 text-left">
                <span className="status-dot" data-status={(() => { const value = hostStatus(host, host.id === activeHostId ? { connection: { status: activeHostStatus } } : undefined); return value === "online" ? "online" : value === "offline" ? "offline" : "unknown"; })()} />
                <span className="min-w-0 flex-1 truncate text-[13px] font-medium">{host.name || host.address}</span>
                <span className="max-w-20 truncate pr-2 text-[11px] text-muted-foreground">{host.id === activeHostId ? connectionLabel(activeHostStatus, t) : host.enabled ? localize("未检测", "Not checked") : statusLabel("disabled", t)}</span>
              </button>
            </div>
            {isExpanded && <div className="mb-1 ml-[1.1rem] mt-0.5 border-l border-border/80 pl-2">
              {sections.map((module) => {
                const item = routeByKey.get(module.route);
                if (!item) return null;
                const path = `/hosts/${encodeURIComponent(host.id)}/${module.section}`;
                const isActive = pathHostId(activePath) === host.id && appRelativePath(activePath).split("?", 1)[0].endsWith(`/${module.section}`);
                const Icon = item.icon;
                return <button key={module.section} data-workbench-module={module.section} type="button" disabled={!host.enabled} title={host.enabled ? t(item.labelKey) : localize("主机已停用，请在主机管理重新启用", "Host is disabled; re-enable it in Hosts")} aria-current={isActive ? "page" : undefined} onClick={() => openHost(host.id, module.section)} className={`relative flex h-8 w-full min-w-0 items-center gap-2.5 rounded-lg px-2 text-left text-xs transition-colors disabled:opacity-50 ${isActive ? "bg-primary/10 font-semibold text-primary before:absolute before:-left-[9px] before:top-1.5 before:h-5 before:w-[2px] before:rounded-full before:bg-primary" : "text-muted-foreground hover:bg-muted hover:text-foreground"}`}><Icon className="h-4 w-4 shrink-0" /><span className="truncate">{t(item.labelKey)}</span></button>;
              })}
            </div>}
          </div>;
        })}
        {loading && <p role="status" className="px-2 py-3 text-xs text-muted-foreground">{localize("正在加载主机…", "Loading hosts…")}</p>}
        {!loading && error && <div role="alert" className="mx-1 rounded-md border border-destructive/30 bg-destructive/5 p-2 text-xs"><p className="text-destructive">{localize("主机列表加载失败：{message}", "Failed to load hosts: {message}", { message: error.message })}</p><button type="button" className="mt-1 text-primary underline" onClick={onRetry}>{localize("重试", "Retry")}</button></div>}
        {!loading && !error && hosts.length === 0 && <p className="px-2 py-3 text-xs text-muted-foreground">{localize("尚未添加主机。", "No hosts yet.")}<button className="ml-1 text-primary underline" onClick={() => onOpen("/hosts")}>{localize("添加主机", "Add host")}</button></p>}
        {!loading && !error && hosts.length > 0 && visibleHosts.length === 0 && <p className="px-2 py-3 text-xs text-muted-foreground">{localize("没有匹配的主机或模块。", "No matching hosts or modules.")}</p>}
        {!!hosts.length && <button type="button" onClick={() => onOpen("/hosts")} className="mt-1.5 flex h-9 w-full items-center gap-2 rounded-lg border border-dashed border-border px-2 text-xs text-muted-foreground transition-colors hover:border-primary/50 hover:bg-accent/50 hover:text-accent-foreground"><Plus className="h-4 w-4" />{localize("添加或管理主机", "Add or manage hosts")}</button>}
      </div>
    </div>
  );
}

export function WorkbenchLayout({
  activeRoute,
  activePath,
  title,
  description,
  tabs,
  splitPath,
  splitDirection,
  splitRatio,
  onNavigate,
  onActivateTab,
  onCloseTab,
  onReorderTabs,
  onToggleSplit,
  onSplitRatioChange,
  onSplitDirectionChange,
  onSplitPathChange,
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
}) {
  const { t } = useI18n();
  const { selectedHostId } = useAppStore();
  const hostsQuery = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list", cacheTtlMs: 5000 });
  const hosts = hostsQuery.data?.hosts || [];
  const layout = useMemo(readLayout, []);
  const [treeWidth, setTreeWidth] = useState(layout.treeWidth);
  const [treeCollapsed, setTreeCollapsed] = useState(layout.treeCollapsed);
  const [aiOpen, setAiOpen] = useState(layout.aiOpen);
  const [navCollapsed, setNavCollapsed] = useState(layout.navCollapsed);
  const [viewportWidth, setViewportWidth] = useState(() => typeof window === "undefined" ? 1920 : window.innerWidth);
  const [bottomOpen, setBottomOpen] = useState(layout.bottomOpen);
  const [bottomHeight, setBottomHeight] = useState(layout.bottomHeight);
  const [bottomTab, setBottomTab] = useState<"tasks" | "transfers">("tasks");
  const [treeSearch, setTreeSearch] = useState("");
  const [mobileTreeOpen, setMobileTreeOpen] = useState(false);
  const [dragging, setDragging] = useState<"tree" | "bottom" | "split" | null>(null);
  const dragOrigin = useRef<{ x: number; y: number; value: number } | null>(null);
  const aiDockRef = useRef<HTMLElement>(null);
  const panesRef = useRef<HTMLDivElement>(null);
  const activeHostId = pathHostId(activePath) || selectedHostId;
  const activeHost = hosts.find((host) => host.id === activeHostId);
  const activeWorkspace = useV8Query(
    (signal) => activeHostId ? v8Api.getHostWorkspace(activeHostId, { signal }).then((result) => {
      if (result.success !== true) throw new Error(localize("无法读取主机连接状态", "Unable to read the host connection status"));
      return result;
    }) : Promise.resolve(undefined),
    [activeHostId, activeHost?.enabled],
    { enabled: Boolean(activeHostId && activeHost?.enabled), passSignal: true, dedupKey: activeHostId ? `workspace:${activeHostId}` : undefined, cacheTtlMs: 10_000 },
  );
  const activeHostStatus = activeHost?.enabled === false ? "disabled" : activeWorkspace.error
    ? "unavailable"
    : activeHost ? hostStatus(activeHost, activeWorkspace.data) : "unknown";
  const activeTab = tabs.find((tab) => tab.path === activePath);
  // The tree keeps the last selected host, but only host-scoped pages are about
  // that host; global pages show their own title and description.
  const hostScoped = Boolean(pathHostId(activePath));
  const activeLabel = activeHost && hostScoped ? `${activeHost.name || activeHost.address} · ${activeTab?.title || title}` : title;

  useEffect(() => {
    try { window.localStorage.setItem(layoutStorageKey, JSON.stringify({ treeWidth, treeCollapsed, aiOpen, bottomHeight, bottomOpen, navCollapsed })); } catch { /* Layout preference storage is optional. */ }
  }, [treeWidth, treeCollapsed, aiOpen, bottomHeight, bottomOpen, navCollapsed]);
  useEffect(() => {
    let previousWidth = window.innerWidth;
    const resize = () => {
      setViewportWidth(window.innerWidth);
      if (previousWidth > 900 && window.innerWidth <= 900) {
        setAiOpen(false);
        setBottomOpen(false);
      }
      previousWidth = window.innerWidth;
    };
    window.addEventListener("resize", resize);
    return () => window.removeEventListener("resize", resize);
  }, []);
  useLayoutEffect(() => {
    if (aiDockRef.current) aiDockRef.current.inert = !aiOpen;
  }, [aiOpen]);
  useEffect(() => {
    if (!dragging) return;
    const move = (event: PointerEvent) => {
      const origin = dragOrigin.current;
      if (!origin) return;
      if (dragging === "tree") setTreeWidth(Math.min(360, Math.max(190, origin.value + event.clientX - origin.x)));
      if (dragging === "bottom") setBottomHeight(Math.min(420, Math.max(180, origin.value - (event.clientY - origin.y))));
      if (dragging === "split") onSplitRatioChange(clampWorkbenchSplitRatio(origin.value + (splitDirection === "columns" ? event.clientX - origin.x : event.clientY - origin.y) / Math.max(1, splitDirection === "columns" ? (panesRef.current?.clientWidth || 1) : (panesRef.current?.clientHeight || 1))));
    };
    const stop = () => { setDragging(null); dragOrigin.current = null; };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", stop, { once: true });
    window.addEventListener("pointercancel", stop, { once: true });
    return () => { window.removeEventListener("pointermove", move); window.removeEventListener("pointerup", stop); window.removeEventListener("pointercancel", stop); };
  }, [dragging, onSplitRatioChange, splitDirection]);

  const splitResizeStart = (event: ReactPointerEvent<HTMLDivElement>) => {
    event.preventDefault();
    setDragging("split");
    dragOrigin.current = { x: event.clientX, y: event.clientY, value: splitRatio };
  };
  const treeResizeStart = (event: ReactPointerEvent<HTMLDivElement>) => {
    event.preventDefault(); setDragging("tree"); dragOrigin.current = { x: event.clientX, y: event.clientY, value: treeWidth };
  };
  const bottomResizeStart = (event: ReactPointerEvent<HTMLDivElement>) => {
    event.preventDefault(); setDragging("bottom"); dragOrigin.current = { x: event.clientX, y: event.clientY, value: bottomHeight };
  };
  const visiblePaths = splitPath && splitPath !== activePath ? [activePath, splitPath] : [activePath];
  const navKeys = NAV_GROUPS.flatMap((group) => group.keys);
  const activeGlobalRoute: RouteKey = !hostScoped && navKeys.includes(activeRoute) ? activeRoute : hostScoped || activeRoute === "hosts" ? "hosts" : activeRoute;
  // The host resource tree only matters inside host workspaces; global pages
  // (overview, apps, users, ...) get the full width.
  const showTree = hostScoped || activeRoute === "hosts";
  const openDefaultTerminal = () => activeHostId && onNavigate(`/hosts/${encodeURIComponent(activeHostId)}/terminal`);

  return (
    <div data-testid="workbench-shell" className="workbench-frame flex h-dvh min-h-[520px] w-full overflow-hidden bg-background text-foreground">
      <Sidebar compact={navCollapsed || (showTree && !treeCollapsed && viewportWidth < 1680)} onToggleCompact={() => setNavCollapsed((value) => !value)} activeRoute={activeGlobalRoute} onNavigate={onNavigate} />
      <aside className={`workbench-tree relative z-20 shrink-0 border-r border-border/70 bg-card/80 backdrop-blur transition-[width] duration-150 ${treeCollapsed || !showTree ? "w-0 overflow-hidden border-r-0" : ""}`} style={treeCollapsed || !showTree ? undefined : { width: treeWidth }}>
        <HostResourceTree hosts={hosts} activeHostId={activeHostId} activeHostStatus={activeHostStatus} activePath={activePath} query={treeSearch} loading={hostsQuery.loading} error={hostsQuery.error} onQuery={setTreeSearch} onRetry={hostsQuery.reload} onOpen={onNavigate} onCollapse={() => setTreeCollapsed(true)} />
        {!treeCollapsed && <div role="separator" aria-orientation="vertical" aria-label={localize("调整主机资源树宽度", "Resize host tree")} tabIndex={0} className="absolute right-[-3px] top-0 z-30 h-full w-1.5 cursor-col-resize touch-none hover:bg-primary/30" onPointerDown={treeResizeStart} onKeyDown={(event) => { if (event.key === "ArrowLeft" || event.key === "ArrowRight") { event.preventDefault(); setTreeWidth((value) => Math.min(360, Math.max(190, value + (event.key === "ArrowRight" ? 12 : -12)))); } }} />}
      </aside>
      {treeCollapsed && showTree && <button type="button" className="hidden w-8 shrink-0 items-center justify-center border-r border-border/70 bg-card/60 text-muted-foreground transition-colors hover:bg-accent hover:text-accent-foreground md:flex" title={localize("展开主机资源树", "Expand host tree")} aria-label={localize("展开主机资源树", "Expand host tree")} onClick={() => setTreeCollapsed(false)}><ChevronRight className="h-4 w-4" /></button>}
      <div className="flex min-w-0 flex-1 flex-col">
        <Header title={activeLabel} description={activeHost && hostScoped ? `${activeHost.address}${activeHost.sshPort ? `:${activeHost.sshPort}` : ""} · ${activeWorkspace.error ? localize("连接状态获取失败", "Connection status unavailable") : connectionLabel(activeHostStatus, t)}` : description} onNavigate={onNavigate} onOpenNavigation={() => setMobileTreeOpen((value) => !value)} hideHostSelector onToggleAI={() => setAiOpen((value) => !value)} aiOpen={aiOpen} onToggleTasks={() => setBottomOpen((value) => !value)} tasksOpen={bottomOpen} />
        {mobileTreeOpen && <div className="absolute inset-x-14 top-14 z-40 h-[70vh] max-h-[70vh] overflow-hidden rounded-2xl border bg-card shadow-elev3 md:hidden"><HostResourceTree hosts={hosts} activeHostId={activeHostId} activeHostStatus={activeHostStatus} activePath={activePath} query={treeSearch} loading={hostsQuery.loading} error={hostsQuery.error} onQuery={setTreeSearch} onRetry={hostsQuery.reload} onOpen={(path) => { onNavigate(path); setMobileTreeOpen(false); }} onCollapse={() => setMobileTreeOpen(false)} /></div>}
        <div className="min-h-0 flex-1 p-2 md:p-3">
          <div className="flex h-full min-h-0 flex-col overflow-hidden rounded-xl border border-border/80 bg-card/50 shadow-elev2">
            <RuntimeContractBanner />
            <div className="flex h-11 shrink-0 items-end gap-1 overflow-x-auto border-b border-border/70 bg-muted/40 px-1.5 pt-1.5">
              {tabs.map((tab) => {
                const active = activePath === tab.path;
                const Icon = routeByKey.get(tab.route)?.icon || Server;
                const host = tab.hostId ? hosts.find((item) => item.id === tab.hostId) : undefined;
                const label = host ? `${host.name || host.address} · ${tab.title}` : tab.title;
                return <div key={tab.path} data-workbench-tab={tab.path} data-active={active} onDragStart={(event) => event.dataTransfer.setData("text/workbench-tab", tab.path)} onDragOver={(event) => event.preventDefault()} onDrop={(event) => { event.preventDefault(); const source = event.dataTransfer.getData("text/workbench-tab"); if (source) onReorderTabs(source, tab.path); }} className={`group relative flex h-full max-w-60 min-w-32 shrink-0 items-center rounded-t-lg border border-b-0 transition-colors ${active ? "border-border/80 bg-card text-foreground after:absolute after:inset-x-3 after:top-0 after:h-[2px] after:rounded-b-full after:bg-primary" : "border-transparent text-muted-foreground hover:bg-card/60 hover:text-foreground"}`}>
                  <button type="button" draggable onClick={() => onActivateTab(tab.path)} onKeyDown={(event) => { const index = tabs.indexOf(tab); if (event.altKey && ["ArrowLeft", "ArrowRight"].includes(event.key)) { event.preventDefault(); const target = tabs[index + (event.key === "ArrowLeft" ? -1 : 1)]; if (target) onReorderTabs(tab.path, target.path); } }} title={`${label} · ${localize("Alt+方向键排序", "Alt+arrow keys to reorder")}`} className="flex h-full min-w-0 flex-1 cursor-grab items-center gap-2 px-3 text-left text-xs font-medium active:cursor-grabbing"><Icon className="h-4 w-4 shrink-0" /><span className="truncate">{label}</span></button>
                  {tabs.length > 1 && <button type="button" className="mr-1 grid h-6 w-6 shrink-0 place-items-center rounded text-muted-foreground opacity-70 hover:bg-muted hover:text-foreground" aria-label={localize("关闭 {label}", "Close {label}", { label })} title={localize("关闭 {label}", "Close {label}", { label })} onClick={() => onCloseTab(tab.path)}><X className="h-3 w-3" /></button>}
                </div>;
              })}
              <Button type="button" size="icon" variant="ghost" className="mb-1.5 h-7 w-7 shrink-0 self-center" aria-label={localize("打开当前主机终端", "Open a terminal on the current host")} title={localize("打开当前主机终端", "Open a terminal on the current host")} disabled={!activeHostId || activeHost?.enabled === false} onClick={openDefaultTerminal}><Plus className="h-4 w-4" /></Button>
              <div className="mb-1.5 ml-auto flex shrink-0 items-center gap-1 self-center border-l border-border/70 pl-1.5">
                {splitPath && <select aria-label={localize("分屏标签", "Split tab")} value={splitPath} onChange={(event) => onSplitPathChange(event.target.value)} className="h-7 max-w-40 rounded border bg-background px-1 text-[10px]">{tabs.filter((tab) => tab.path !== activePath).map((tab) => <option key={tab.path} value={tab.path}>{tab.title}</option>)}</select>}
                <Button type="button" size="icon" variant={splitPath ? "secondary" : "ghost"} className="h-7 w-7" title={splitPath ? localize("关闭分屏", "Close split") : localize("左右分屏", "Split view")} aria-label={splitPath ? localize("关闭分屏", "Close split") : localize("左右分屏", "Split view")} disabled={!splitPath && tabs.length < 2} onClick={onToggleSplit}><Columns2 className="h-3.5 w-3.5" /></Button>
                <Button type="button" size="icon" variant="ghost" className="h-7 w-7" title={localize("切换分屏方向", "Toggle split direction")} aria-label={localize("切换分屏方向", "Toggle split direction")} disabled={!splitPath} onClick={() => onSplitDirectionChange(splitDirection === "columns" ? "rows" : "columns")}>{splitDirection === "columns" ? <Rows2 className="h-3.5 w-3.5" /> : <Columns2 className="h-3.5 w-3.5" />}</Button>
              </div>
            </div>
            <div ref={panesRef} className={`relative min-h-0 flex-1 ${splitPath ? "grid" : "block"}`} style={splitPath ? splitDirection === "columns" ? { gridTemplateColumns: `${splitRatio}fr 6px ${1 - splitRatio}fr` } : { gridTemplateRows: `${splitRatio}fr 6px ${1 - splitRatio}fr` } : undefined}>
              {tabs.map((tab) => {
                const index = visiblePaths.indexOf(tab.path);
                const visible = index >= 0;
                const splitPlacement = splitPath
                  ? splitDirection === "columns"
                    ? { gridColumn: index === 0 ? "1" : "3", gridRow: "1" }
                    : { gridColumn: "1", gridRow: index === 0 ? "1" : "3" }
                  : { position: "absolute" as const, inset: 0 };
                const disabledHost = hosts.find((host) => host.id === pathHostId(tab.path))?.enabled === false;
                return <div
                  key={tab.path}
                  data-workbench-page={tab.path}
                  data-workbench-pane={visible ? tab.path : undefined}
                  aria-hidden={!visible}
                  ref={(node) => { if (node) node.inert = !visible; }}
                  data-active-pane={visible && tab.path === activePath}
                  style={visible ? splitPlacement : { position: "absolute", inset: 0, visibility: "hidden", pointerEvents: "none" }}
                  className={`workbench-page min-h-0 min-w-0 overflow-auto bg-card/60 p-3 md:p-5 ${splitPath && tab.path === activePath ? "ring-1 ring-inset ring-primary/40" : ""}`}
                  onFocusCapture={() => visible && tab.path !== activePath && onActivateTab(tab.path)}
                  onPointerDown={() => visible && tab.path !== activePath && onActivateTab(tab.path)}
                >
                  {disabledHost && <div role="status" className="mb-2 rounded border border-amber-500/40 bg-card p-2 text-sm">{localize("主机已停用，业务访问被拒绝。当前标签草稿保留。", "The host is disabled and access is refused. Drafts in this tab are kept.")}<button type="button" className="ml-2 underline" onClick={() => onNavigate("/hosts")}>{localize("前往主机管理", "Go to Hosts")}</button></div>}<WorkbenchVisibilityProvider active={visible && !disabledHost} focused={visible && !disabledHost && tab.path === activePath}><div className="h-full min-h-0" ref={(node) => { if (node) node.inert = disabledHost; }} aria-disabled={disabledHost}>{tab.content}</div></WorkbenchVisibilityProvider>
                </div>;
              })}
              {splitPath && <div role="separator" aria-label={localize("调整分屏大小", "Resize split")} aria-orientation={splitDirection === "columns" ? "vertical" : "horizontal"} aria-valuenow={Math.round(splitRatio * 100)} tabIndex={0} style={splitDirection === "columns" ? { gridColumn: "2", gridRow: "1" } : { gridColumn: "1", gridRow: "2" }} className={`z-10 bg-border hover:bg-primary/60 ${splitDirection === "columns" ? "cursor-col-resize" : "cursor-row-resize"}`} onPointerDown={splitResizeStart} onKeyDown={(event) => { if (["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"].includes(event.key)) { event.preventDefault(); const delta = event.key === "ArrowLeft" || event.key === "ArrowUp" ? -0.03 : 0.03; onSplitRatioChange(clampWorkbenchSplitRatio(splitRatio + delta)); } }} />}
            </div>
            <div className="shrink-0 border-t border-border/70 bg-card/90">
              {bottomOpen && <>
                <div role="separator" aria-label={localize("调整任务面板高度", "Resize task panel")} aria-orientation="horizontal" tabIndex={0} className="h-1 cursor-row-resize bg-transparent hover:bg-primary/40" onPointerDown={bottomResizeStart} onKeyDown={(event) => { if (event.key === "ArrowUp" || event.key === "ArrowDown") { event.preventDefault(); setBottomHeight((value) => Math.min(420, Math.max(180, value + (event.key === "ArrowUp" ? 16 : -16)))); } }} />
                <div style={{ height: bottomHeight }} className="min-h-0 overflow-auto border-b p-3">
                  <div className="mb-2 flex items-center gap-1"><button type="button" onClick={() => setBottomTab("tasks")} className={`rounded px-2.5 py-1 text-xs ${bottomTab === "tasks" ? "bg-accent font-medium text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`}>{t("nav.tasks.label")}</button><button type="button" onClick={() => setBottomTab("transfers")} className={`rounded px-2.5 py-1 text-xs ${bottomTab === "transfers" ? "bg-accent font-medium text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`}>{t("nav.transfers.label")}</button><button type="button" className="ml-auto grid h-7 w-7 place-items-center rounded text-muted-foreground hover:bg-muted" aria-label={localize("收起任务与传输", "Collapse tasks and transfers")} onClick={() => setBottomOpen(false)}><ChevronDown className="h-4 w-4" /></button></div>
                  <div className="workbench-bottom-content">{bottomTab === "tasks" ? <ProductTasksPage compact /> : <ProductTransfersPage compact />}</div>
                </div>
              </>}
                <div className="flex h-9 items-center gap-2 px-3 text-xs text-muted-foreground">
                <ListTodo className="h-4 w-4 text-primary" /><button type="button" className="font-medium hover:text-primary" onClick={() => { if (bottomOpen && bottomTab === "tasks") setBottomOpen(false); else { setBottomTab("tasks"); setBottomOpen(true); } }}>{t("nav.tasks.label")}</button><span className="text-muted-foreground">·</span><button type="button" className="hover:text-primary" onClick={() => { if (bottomOpen && bottomTab === "transfers") setBottomOpen(false); else { setBottomTab("transfers"); setBottomOpen(true); } }}>{t("nav.transfers.label")}</button><span className="ml-auto text-[10px] text-muted-foreground">{bottomOpen ? localize("展开中", "expanded") : localize("点击查看", "click to view")}</span>
              </div>
            </div>
          </div>
        </div>
      </div>
      <aside ref={aiDockRef} data-open={aiOpen} className={`workbench-ai relative z-10 shrink-0 overflow-hidden border-l border-border/70 bg-card/80 backdrop-blur transition-[width] duration-200 ${aiOpen ? "w-[min(360px,30vw)] min-w-[300px]" : "w-0 border-l-0"}`} aria-hidden={!aiOpen}>
        <WorkbenchVisibilityProvider active={aiOpen}><div className="h-full min-w-[290px] p-2"><Suspense fallback={<div className="p-4 text-xs text-muted-foreground">{t("core.loading")}</div>}><AIAssistantPage mode="docked" initialContext={aiContextFromPath(activePath, activeRoute)} initialSource={activePath} onClose={() => setAiOpen(false)} /></Suspense></div></WorkbenchVisibilityProvider>
      </aside>
      {!aiOpen && <button type="button" className="hidden w-10 shrink-0 place-items-center border-l border-border/70 bg-card/60 text-primary transition-colors hover:bg-accent xl:grid" title={localize("展开 AI 助手", "Expand AI assistant")} aria-label={localize("展开 AI 助手", "Expand AI assistant")} onClick={() => setAiOpen(true)}><Bot className="h-4 w-4" /></button>}
      <div className="sr-only" aria-live="polite">{activeHost ? localize("当前主机 {name}", "Current host {name}", { name: activeHost.name || activeHost.address }) : localize("未选择主机", "No host selected")}</div>
    </div>
  );
}
