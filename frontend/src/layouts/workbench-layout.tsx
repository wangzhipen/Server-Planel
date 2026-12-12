import { Suspense, lazy, useEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { ChevronDown, ChevronLeft, ChevronRight, FolderTree, Plus, Search } from "lucide-react";
import { APP_ROUTES, PRIMARY_NAV_KEYS, aiContextFromPath, appRelativePath, hostIdFromPath, type RouteKey } from "@/app/routes";
import { Header } from "@/components/header";
import { NAV_GROUPS, Sidebar } from "@/components/sidebar";
import { RuntimeContractBanner } from "@/components/runtime-contract-banner";
import { ContextMenuHost } from "@/components/context-menu";
import { HostDropBar } from "@/components/host-drop-bar";
import { Button } from "@/components/ui/button";
import { useI18n, localize } from "@/i18n";
import { useAppStore } from "@/stores/app-store";
import { useV8Query } from "@/hooks/use-v8-query";
import { v8Api, type V8Host } from "@/api/v8";
import { PageBarSlotContext } from "@/components/page-bar-actions";
import { WorkbenchVisibilityProvider } from "@/layouts/workbench-context";
import { clampWorkbenchSplitRatio } from "@/layouts/workbench-state";
import { readHostStatus } from "@/lib/host-availability";
import { statusLabel } from "@/i18n/status";
import { onAskAI } from "@/lib/ask-ai";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/workbench-layout";
import { translate } from "@/i18n";
import { moduleSectionOf } from "@/layouts/host-module-section";

// The task and transfer lists open on demand in the bottom panel.
// The floating assistant and the mobile shell load on demand, not with the
// first page: the assistant brings its whole message renderer with it.
const AIFloating = lazy(() => import("@/components/ai-floating").then((module) => ({ default: module.AIFloating })));
const MobileShell = lazy(() => import("@/layouts/mobile-shell").then((module) => ({ default: module.MobileShell })));
const TaskTray = lazy(() => import("@/components/task-tray").then((module) => ({ default: module.TaskTray })));
const SlowRequestIndicator = lazy(() => import("@/components/slow-request-indicator").then((module) => ({ default: module.SlowRequestIndicator })));
const UnsentNotice = lazy(() => import("@/components/slow-request-indicator").then((module) => ({ default: module.UnsentNotice })));
const WhatsNew = lazy(() => import("@/components/whats-new").then((module) => ({ default: module.WhatsNew })));
const SelectionAskAI = lazy(() => import("@/components/selection-ask-ai").then((module) => ({ default: module.SelectionAskAI })));
const ProductTasksPage = lazy(() => import("@/pages/control-pages").then((module) => ({ default: module.ProductTasksPage })));
const ProductTransfersPage = lazy(() => import("@/pages/control-pages").then((module) => ({ default: module.ProductTransfersPage })));


const layoutStorageKey = "server-panel-workbench-layout-v1";
export const workspaceModules: Array<{ section: string; route: RouteKey }> = [
  { section: "overview", route: "hosts" },
  { section: "monitoring", route: "monitor" },
  { section: "terminal", route: "terminal" },
  { section: "files", route: "files" },
  { section: "services", route: "services" },
  { section: "accounts", route: "accounts" },
  { section: "processes", route: "processes" },
  { section: "cron", route: "cron" },
  { section: "ports", route: "ports" },
  { section: "network", route: "network" },
  { section: "storage", route: "storage" },
  // Server software, Compose and manifest deployments are tabs of 应用.
  { section: "apps", route: "apps" },
  { section: "docker", route: "docker" },
  { section: "websites", route: "websites" },
  { section: "database", route: "database" },
  { section: "backups", route: "backups" },
  { section: "remote-desktop", route: "desktop" },
];
const globalRouteKeys: RouteKey[] = ["ai", "search", "notifications", "k8s", "vmlab", "plugins", "diagnostic", "penetration", "audit", "users", "mcp"];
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

export function pathHostId(path: string) {
  const relative = appRelativePath(path).split("?", 1)[0];
  const match = relative.match(/^\/hosts\/([^/]+)/);
  return match?.[1] ? decodeURIComponent(match[1]) : hostIdFromPath(path);
}

export function hostStatus(host: V8Host, workspace?: { agent?: { status?: string }; connection?: { status?: string; enabled?: boolean } }) {
  const raw = String(readHostStatus(workspace?.connection) || workspace?.agent?.status || (host.enabled ? "unknown" : "disabled")).toLowerCase();
  if (["online", "ready", "connected", "active"].includes(raw)) return "online";
  if (["offline", "disconnected", "unreachable"].includes(raw)) return "offline";
  return raw;
}

export function connectionLabel(value: string, t: (key: string) => string) {
  if (value === "online") return statusLabel("online", t);
  if (value === "offline" || value === "disabled") return statusLabel(value, t);
  if (value === "checking") return translate("workbenchLayout.checking");
  if (value === "connecting") return translate("workbenchLayout.connecting");
  if (value === "degraded") return translate("workbenchLayout.degraded");
  if (value === "auth_failed") return translate("workbenchLayout.authenticationFailed");
  if (value === "host_key_failed") return translate("workbenchLayout.hostKeyMismatch");
  if (value === "timeout") return translate("workbenchLayout.timedOut");
  if (value === "permission_denied") return translate("workbenchLayout.accessDenied");
  return statusLabel(value, t);
}

export function HostResourceTree({
  hosts,
  activeHostId,
  activeHostStatus,
  hostStatuses,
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
  /** Every host's status from the fleet overview, by host ID. */
  hostStatuses: Record<string, string>;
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
        <div className="flex min-w-0 items-center gap-2.5 text-body-sm font-semibold"><span className="grid h-7 w-7 place-items-center rounded-lg bg-accent text-accent-foreground"><FolderTree className="h-4 w-4" /></span><span className="truncate">{translate("workbenchLayout.hostResources")}</span></div>
        <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={translate("workbenchLayout.collapseHostTree")} title={translate("workbenchLayout.collapseHostTree")} onClick={onCollapse}><ChevronLeft className="h-4 w-4" /></Button>
      </div>
      <label className="relative mx-3 mt-3 block">
        <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
        <Input value={query} onChange={(event) => onQuery(event.target.value)} placeholder={translate("workbenchLayout.searchHostsOrModules")} aria-label={translate("workbenchLayout.searchHostsOrModules")} className="h-9 w-full rounded-lg border bg-background/80 pl-8 pr-2 text-xs" />
      </label>
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-3 pt-3">
        <p className="flex items-center justify-between px-2 pb-1.5 text-micro font-semibold tracking-wider text-muted-foreground"><span>{translate("workbenchLayout.hosts")}</span><span className="rounded-full bg-muted px-1.5 text-micro font-medium">{hosts.length}</span></p>
        {visibleHosts.map((host) => {
          const isExpanded = expanded.has(host.id) || Boolean(needle);
          const selected = activeHostId === host.id;
          const hostMatches = `${host.name || ""} ${host.address || ""} ${host.id}`.toLowerCase().includes(needle);
          const sections = workspaceModules.filter((module) => {
            // Disks, LVM and mounts are Linux tools.
            if ((module.section === "storage" || module.section === "accounts") && /windows/i.test(String(host.os || ""))) return false;
            if (!needle || hostMatches) return true;
            const item = routeByKey.get(module.route);
            return `${module.section} ${item ? t(item.labelKey) : ""}`.toLowerCase().includes(needle);
          });
          return <div key={host.id} data-workbench-host={host.id} className="mb-1">
            <div className={`group flex min-w-0 items-center rounded-lg transition-colors ${selected ? "bg-accent/80 shadow-[inset_0_0_0_1px_hsl(var(--primary)/0.18)]" : "hover:bg-muted/80"}`}>
              <PlainButton type="button" aria-label={`${isExpanded ? translate("workbenchLayout.collapse") : translate("workbenchLayout.expand")} ${host.name || host.address}`} aria-expanded={isExpanded} className="grid h-9 w-7 shrink-0 place-items-center text-muted-foreground" onClick={() => setExpanded((current) => { const next = new Set(current); next.has(host.id) ? next.delete(host.id) : next.add(host.id); return next; })}><ChevronDown className={`h-3.5 w-3.5 transition-transform ${isExpanded ? "" : "-rotate-90"}`} /></PlainButton>
              <PlainButton type="button" onClick={() => host.enabled ? openHost(host.id, "overview") : onOpen("/hosts")} title={`${host.name || host.address} · ${host.address}`} className="flex h-9 min-w-0 flex-1 items-center gap-2 text-left">
                <span className="status-dot" data-status={(() => { const value = hostStatus(host, { connection: { status: host.id === activeHostId ? activeHostStatus : hostStatuses[host.id] } }); return value === "online" ? "online" : value === "offline" ? "offline" : "unknown"; })()} />
                <span className="min-w-0 flex-1 truncate text-body-sm font-medium">{host.name || host.address}</span>
                <span className="max-w-20 truncate pr-2 text-micro text-muted-foreground">{host.id === activeHostId ? connectionLabel(activeHostStatus, t) : !host.enabled ? statusLabel("disabled", t) : hostStatuses[host.id] ? connectionLabel(hostStatus(host, { connection: { status: hostStatuses[host.id] } }), t) : translate("workbenchLayout.notChecked")}</span>
              </PlainButton>
            </div>
            {isExpanded && <div className="mb-1 ml-[1.1rem] mt-0.5 border-l border-border/80 pl-2">
              {sections.map((module) => {
                const item = routeByKey.get(module.route);
                if (!item) return null;
                const path = `/hosts/${encodeURIComponent(host.id)}/${module.section}`;
                const isActive = pathHostId(activePath) === host.id && moduleSectionOf(appRelativePath(activePath).split("?", 1)[0].match(/^\/hosts\/[^/]+\/([^/]+)\/?$/)?.[1] || "") === module.section;
                const Icon = item.icon;
                return <PlainButton key={module.section} data-workbench-module={module.section} type="button" disabled={!host.enabled} title={host.enabled ? t(item.labelKey) : translate("workbenchLayout.hostIsDisabledRe")} aria-current={isActive ? "page" : undefined} onClick={() => openHost(host.id, module.section)} className={`relative flex h-8 w-full min-w-0 items-center gap-2.5 rounded-lg px-2 text-left text-xs transition-colors disabled:opacity-50 ${isActive ? "bg-primary/10 font-semibold text-primary before:absolute before:-left-[9px] before:top-1.5 before:h-5 before:w-[2px] before:rounded-full before:bg-primary" : "text-muted-foreground hover:bg-muted hover:text-foreground"}`}><Icon className="h-4 w-4 shrink-0" /><span className="truncate">{t(item.labelKey)}</span></PlainButton>;
              })}
            </div>}
          </div>;
        })}
        {loading && <p role="status" className="px-2 py-3 text-xs text-muted-foreground">{translate("workbenchLayout.loadingHosts")}</p>}
        {!loading && error && <div role="alert" className="mx-1 rounded-md border border-destructive/30 bg-destructive/5 p-2 text-xs"><p className="text-destructive">{translate("workbenchLayout.failedToLoadHosts", { message: error.message })}</p><PlainButton type="button" className="mt-1 text-primary underline" onClick={onRetry}>{translate("workbenchLayout.retry")}</PlainButton></div>}
        {!loading && !error && hosts.length === 0 && <p className="px-2 py-3 text-xs text-muted-foreground">{translate("workbenchLayout.noHostsYet")}<PlainButton className="ml-1 text-primary underline" onClick={() => onOpen("/hosts")}>{translate("workbenchLayout.addHost")}</PlainButton></p>}
        {!loading && !error && hosts.length > 0 && visibleHosts.length === 0 && <p className="px-2 py-3 text-xs text-muted-foreground">{translate("workbenchLayout.noMatchingHostsOr")}</p>}
        {!!hosts.length && <PlainButton type="button" onClick={() => onOpen("/hosts")} className="mt-1.5 flex h-9 w-full items-center gap-2 rounded-lg border border-dashed border-border px-2 text-xs text-muted-foreground transition-colors hover:border-primary/50 hover:bg-accent/50 hover:text-accent-foreground"><Plus className="h-4 w-4" />{translate("workbenchLayout.addOrManageHosts")}</PlainButton>}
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
  // An "Ask AI" button anywhere opens the floating assistant, which picks the request up.
  useEffect(() => onAskAI(() => setAiOpen(true)), []);
  const [navCollapsed, setNavCollapsed] = useState(layout.navCollapsed);
  const [viewportWidth, setViewportWidth] = useState(() => typeof window === "undefined" ? 1920 : window.innerWidth);
  const [bottomOpen, setBottomOpen] = useState(layout.bottomOpen);
  const [bottomHeight, setBottomHeight] = useState(layout.bottomHeight);
  const [bottomTab, setBottomTab] = useState<"tasks" | "transfers">("tasks");
  const [treeSearch, setTreeSearch] = useState("");
  const [mobileTreeOpen, setMobileTreeOpen] = useState(false);
  const [dragging, setDragging] = useState<"tree" | "bottom" | "split" | null>(null);
  const dragOrigin = useRef<{ x: number; y: number; value: number } | null>(null);
  const panesRef = useRef<HTMLDivElement>(null);
  // The shown page puts its everyday actions in the header, beside its title.
  const [barSlot, setBarSlot] = useState<HTMLDivElement | null>(null);
  const activeHostId = pathHostId(activePath) || selectedHostId;
  const activeHost = hosts.find((host) => host.id === activeHostId);
  const activeWorkspace = useV8Query(
    (signal) => activeHostId ? v8Api.getHostWorkspace(activeHostId, { signal }).then((result) => {
      if (result.success !== true) throw new Error(translate("workbenchLayout.unableToReadThe"));
      return result;
    }) : Promise.resolve(undefined),
    [activeHostId, activeHost?.enabled],
    { enabled: Boolean(activeHostId && activeHost?.enabled), passSignal: true, dedupKey: activeHostId ? `workspace:${activeHostId}` : undefined, cacheTtlMs: 10_000 },
  );
  // Every host's status for the tree, refreshed every 30 seconds; the
  // active host keeps its own, more detailed workspace status.
  const fleet = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, dedupKey: "dashboard-monitoring-overview", cacheTtlMs: 15_000 });
  useEffect(() => {
    const timer = window.setInterval(() => {
      if (!document.hidden) fleet.reload();
    }, 30_000);
    return () => window.clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const hostStatuses = useMemo(() => {
    const items = ((fleet.data as { overview?: { hosts?: { items?: Array<{ hostId?: string; status?: string }> } } } | undefined)?.overview?.hosts?.items) || [];
    return Object.fromEntries(items.filter((item) => item.hostId && item.status).map((item) => [item.hostId as string, item.status === "stale" ? "offline" : String(item.status)]));
  }, [fleet.data]);
  const fleetStatus = activeHostId ? hostStatuses[activeHostId] : undefined;
  const activeHostStatus = activeHost?.enabled === false ? "disabled"
    : activeWorkspace.data && activeHost ? hostStatus(activeHost, activeWorkspace.data)
    : fleetStatus && activeHost ? hostStatus(activeHost, { connection: { status: fleetStatus } })
    : activeWorkspace.error ? "unavailable" : "checking";
  // The active host's status is re-read too; a failed read (the panel restarting)
  // retries sooner, so the header does not stay on it after the panel is back.
  const reloadWorkspace = useRef(activeWorkspace.reload);
  reloadWorkspace.current = activeWorkspace.reload;
  const workspaceFailed = Boolean(activeWorkspace.error);
  useEffect(() => {
    if (!activeHostId || activeHost?.enabled === false) return;
    const timer = window.setInterval(() => {
      if (!document.hidden) reloadWorkspace.current();
    }, workspaceFailed ? 10_000 : 30_000);
    return () => window.clearInterval(timer);
  }, [activeHostId, activeHost?.enabled, workspaceFailed]);
  const activeTab = tabs.find((tab) => tab.path === activePath);
  // The tree keeps the last selected host, but only host-scoped pages are about
  // that host; global pages show their own title and description.
  const hostScoped = Boolean(pathHostId(activePath));
  // Host pages: the header names the host; the module tabs below it name the page.
  const activeLabel = activeHost && hostScoped ? activeHost.name || activeHost.address : activeTab?.title || title;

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
  // A host's terminal and files pages light up the matching top-level entry.
  const hostModule = appRelativePath(activePath).split(/[?#]/, 1)[0].match(/^\/hosts\/[^/]+\/(terminal|files)\/?$/)?.[1] as RouteKey | undefined;
  const activeGlobalRoute: RouteKey = hostModule || (!hostScoped && navKeys.includes(activeRoute) ? activeRoute : hostScoped || activeRoute === "hosts" ? "hosts" : activeRoute);
  // The host resource tree only matters inside host workspaces; global pages
  // (overview, apps, users, ...) get the full width.
  const showTree = hostScoped;

  // Phones get their own shell: a top bar, the host's modules as chips and a
  // bottom tab bar, with every page full width.
  if (viewportWidth < 768) {
    // Anything below the four tab roots gets a back arrow: browser history
    // when the panel has some, else the page it belongs to.
    const mobilePath = appRelativePath(activePath).split(/[?#]/, 1)[0].replace(/\/+$/, "") || "/";
    const mobileRoot = ["/", "/dashboard", "/hosts", "/apps", "/terminal"].includes(mobilePath);
    // A global page carrying ?hostId (settings, apps, ...) keeps the chosen
    // host for its own use but is not inside that host's workspace: on a phone
    // it gets no host strip, no "hosts" tab highlight and its own title.
    const mobileHostScoped = /^\/hosts\/[^/]+/.test(mobilePath);
    const mobileBack = mobileRoot ? undefined : () => {
      const position = Number((window.history.state as { panelPosition?: number } | null)?.panelPosition || 0);
      if (position > 0) window.history.back();
      else onNavigate(mobileHostScoped ? "/hosts" : /^\/apps\//.test(mobilePath) ? "/apps" : "/dashboard");
    };
    return <Suspense fallback={null}><MobileShell
      header={<Header title={activeTab?.title || title} description="" onNavigate={onNavigate} onBack={mobileBack} hideHostSelector onToggleAI={() => setAiOpen((value) => !value)} aiOpen={aiOpen} />}
      tabs={tabs}
      activePath={activePath}
      activeRoute={activeRoute}
      hosts={hosts}
      hostStatuses={hostStatuses}
      activeHostId={activeHostId}
      activeHostStatus={activeHostStatus}
      hostScoped={mobileHostScoped}
      modules={workspaceModules}
      onNavigate={onNavigate}
      floating={<><Suspense fallback={null}><AIFloating open={aiOpen} onOpenChange={setAiOpen} context={aiContextFromPath(activePath, activeRoute)} source={activePath} onOpenPage={() => onNavigate("/ai")} hidden={activeRoute === "ai"} /></Suspense><ContextMenuHost /><Suspense fallback={null}><WhatsNew onNavigate={onNavigate} /><SlowRequestIndicator /><UnsentNotice /><TaskTray onNavigate={onNavigate} className={activeRoute === "ai" ? "max-md:hidden" : undefined} />{activeRoute !== "ai" && <SelectionAskAI hostId={pathHostId(activePath) || undefined} page={activeLabel} />}</Suspense></>}
    /></Suspense>;
  }

  return (
    <div data-testid="workbench-shell" className="workbench-frame flex h-dvh min-h-[520px] w-full overflow-hidden bg-background text-foreground">
      <Sidebar compact={navCollapsed || viewportWidth < 768 || (showTree && !treeCollapsed && viewportWidth < 1680)} onToggleCompact={() => setNavCollapsed((value) => !value)} activeRoute={activeGlobalRoute} onNavigate={onNavigate} />
      <aside className={`workbench-tree relative z-20 shrink-0 border-r border-border/70 bg-card/50 transition-[width] duration-150 ${treeCollapsed || !showTree ? "w-0 overflow-hidden border-r-0" : ""}`} style={treeCollapsed || !showTree ? undefined : { width: treeWidth }}>
        <HostResourceTree hosts={hosts} hostStatuses={hostStatuses} activeHostId={activeHostId} activeHostStatus={activeHostStatus} activePath={activePath} query={treeSearch} loading={hostsQuery.loading} error={hostsQuery.error} onQuery={setTreeSearch} onRetry={hostsQuery.reload} onOpen={onNavigate} onCollapse={() => setTreeCollapsed(true)} />
        {!treeCollapsed && <div role="separator" aria-orientation="vertical" aria-label={translate("workbenchLayout.resizeHostTree")} tabIndex={0} className="absolute right-[-3px] top-0 z-30 h-full w-1.5 cursor-col-resize touch-none hover:bg-primary/30" onPointerDown={treeResizeStart} onKeyDown={(event) => { if (event.key === "ArrowLeft" || event.key === "ArrowRight") { event.preventDefault(); setTreeWidth((value) => Math.min(360, Math.max(190, value + (event.key === "ArrowRight" ? 12 : -12)))); } }} />}
      </aside>
      {treeCollapsed && showTree && <PlainButton type="button" className="hidden w-8 shrink-0 items-center justify-center border-r border-border/70 bg-card/60 text-muted-foreground transition-colors hover:bg-accent hover:text-accent-foreground md:flex" title={translate("workbenchLayout.expandHostTree")} aria-label={translate("workbenchLayout.expandHostTree")} onClick={() => setTreeCollapsed(false)}><ChevronRight className="h-4 w-4" /></PlainButton>}
      <div className="flex min-w-0 flex-1 flex-col">
        <Header actionsSlot={setBarSlot} title={activeLabel} description={activeHost && hostScoped ? `${activeHost.address} · ${activeHostStatus === "unavailable" ? translate("workbenchLayout.connectionStatusUnavailable") : connectionLabel(activeHostStatus, t)} · ${activeHost.connectionMode === "direct" ? translate("workbenchLayout.directSsh") : "Agent"}` : description} onNavigate={onNavigate} onOpenNavigation={() => setMobileTreeOpen((value) => !value)} hideHostSelector onToggleAI={() => setAiOpen((value) => !value)} aiOpen={aiOpen} onToggleTasks={() => setBottomOpen((value) => !value)} tasksOpen={bottomOpen} />
        {mobileTreeOpen && <div className="absolute inset-x-14 top-14 z-40 h-[70vh] max-h-[70vh] overflow-hidden rounded-2xl border bg-card shadow-elev3 md:hidden"><HostResourceTree hosts={hosts} hostStatuses={hostStatuses} activeHostId={activeHostId} activeHostStatus={activeHostStatus} activePath={activePath} query={treeSearch} loading={hostsQuery.loading} error={hostsQuery.error} onQuery={setTreeSearch} onRetry={hostsQuery.reload} onOpen={(path) => { onNavigate(path); setMobileTreeOpen(false); }} onCollapse={() => setMobileTreeOpen(false)} /></div>}
        <div className="min-h-0 flex-1">
          {/* The page area is the main landmark: screen readers jump to it. */}
          <main className="flex h-full min-h-0 flex-col overflow-hidden">
            <RuntimeContractBanner />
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
                  className={`workbench-page min-h-0 min-w-0 overflow-auto px-4 pb-8 pt-2 md:pl-6 md:pr-4 ${splitPath && tab.path === activePath ? "ring-1 ring-inset ring-primary/40" : ""}`}
                  onFocusCapture={() => visible && tab.path !== activePath && onActivateTab(tab.path)}
                  onPointerDown={() => visible && tab.path !== activePath && onActivateTab(tab.path)}
                >
                  {disabledHost && <div role="status" className="mb-2 rounded border border-amber-500/40 bg-card p-2 text-sm">{translate("workbenchLayout.theHostIsDisabled")}<PlainButton type="button" className="ml-2 underline" onClick={() => onNavigate("/hosts")}>{translate("workbenchLayout.goToHosts")}</PlainButton></div>}<PageBarSlotContext.Provider value={visible && tab.path === activePath && !disabledHost ? barSlot : null}><WorkbenchVisibilityProvider active={visible && !disabledHost} focused={visible && !disabledHost && tab.path === activePath}><div className="h-full min-h-0" ref={(node) => { if (node) node.inert = disabledHost; }} aria-disabled={disabledHost}>{tab.content}</div></WorkbenchVisibilityProvider></PageBarSlotContext.Provider>
                </div>;
              })}
              {splitPath && <div role="separator" aria-label={translate("workbenchLayout.resizeSplit")} aria-orientation={splitDirection === "columns" ? "vertical" : "horizontal"} aria-valuenow={Math.round(splitRatio * 100)} tabIndex={0} style={splitDirection === "columns" ? { gridColumn: "2", gridRow: "1" } : { gridColumn: "1", gridRow: "2" }} className={`z-10 bg-border hover:bg-primary/60 ${splitDirection === "columns" ? "cursor-col-resize" : "cursor-row-resize"}`} onPointerDown={splitResizeStart} onKeyDown={(event) => { if (["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"].includes(event.key)) { event.preventDefault(); const delta = event.key === "ArrowLeft" || event.key === "ArrowUp" ? -0.03 : 0.03; onSplitRatioChange(clampWorkbenchSplitRatio(splitRatio + delta)); } }} />}
            </div>
            {bottomOpen && <div className="mx-4 mb-4 shrink-0 overflow-hidden rounded-2xl border border-border/70 bg-card shadow-elev2 md:mx-8">
              <>
                <div role="separator" aria-label={translate("workbenchLayout.resizeTaskPanel")} aria-orientation="horizontal" tabIndex={0} className="h-1 cursor-row-resize bg-transparent hover:bg-primary/40" onPointerDown={bottomResizeStart} onKeyDown={(event) => { if (event.key === "ArrowUp" || event.key === "ArrowDown") { event.preventDefault(); setBottomHeight((value) => Math.min(420, Math.max(180, value + (event.key === "ArrowUp" ? 16 : -16)))); } }} />
                <div style={{ height: bottomHeight }} className="min-h-0 overflow-auto p-3">
                  <div className="mb-2 flex items-center gap-1"><PlainButton type="button" onClick={() => setBottomTab("tasks")} className={`rounded px-2.5 py-1 text-xs ${bottomTab === "tasks" ? "bg-accent font-medium text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`}>{t("nav.tasks.label")}</PlainButton><PlainButton type="button" onClick={() => setBottomTab("transfers")} className={`rounded px-2.5 py-1 text-xs ${bottomTab === "transfers" ? "bg-accent font-medium text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`}>{t("nav.transfers.label")}</PlainButton><PlainButton type="button" className="ml-auto grid h-7 w-7 place-items-center rounded text-muted-foreground hover:bg-muted" aria-label={translate("workbenchLayout.collapseTasksAndTransfers")} onClick={() => setBottomOpen(false)}><ChevronDown className="h-4 w-4" /></PlainButton></div>
                  <div className="workbench-bottom-content"><Suspense fallback={null}>{bottomTab === "tasks" ? <ProductTasksPage compact /> : <ProductTransfersPage compact />}</Suspense></div>
                </div>
              </>
            </div>}
          </main>
        </div>
      </div>
      <Suspense fallback={null}><AIFloating open={aiOpen} onOpenChange={setAiOpen} context={aiContextFromPath(activePath, activeRoute)} source={activePath} onOpenPage={() => onNavigate("/ai")} hidden={activeRoute === "ai"} /></Suspense>
      <Suspense fallback={null}><WhatsNew onNavigate={onNavigate} /></Suspense>
      <Suspense fallback={null}>{activeRoute !== "ai" && <SelectionAskAI hostId={pathHostId(activePath) || undefined} page={activeLabel} />}<SlowRequestIndicator /><UnsentNotice /></Suspense>
      <ContextMenuHost /><HostDropBar />
      <Suspense fallback={null}><TaskTray onNavigate={onNavigate} /></Suspense>
      <div className="sr-only" aria-live="polite">{activeHost ? translate("workbenchLayout.currentHost", { name: activeHost.name || activeHost.address }) : translate("workbenchLayout.noHostSelected")}</div>
    </div>
  );
}
