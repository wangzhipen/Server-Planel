import { useCallback, useEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode, type UIEvent } from "react";
import { BarChart3, Bell, ChevronDown, Clock3, LayoutDashboard, MoreHorizontal, PackageCheck, Search, Server, TerminalSquare, X } from "lucide-react";
import { APP_ROUTES, appRelativePath, navKeyOf, type RouteKey } from "@/app/routes";
import { AUDITOR_NAV_GROUPS, useNavGroups } from "@/components/sidebar";
import type { V8Host } from "@/api/v8";
import { useI18n, localize } from "@/i18n";
import { cn } from "@/lib/utils";
import { useAppStore } from "@/stores/app-store";
import { WorkbenchVisibilityProvider } from "@/layouts/workbench-context";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/mobile-shell";
import { translate } from "@/i18n";
import { moduleSectionOf } from "@/layouts/host-module-section";

const routeByKey = new Map(APP_ROUTES.map((route) => [route.key, route]));

/** The phone layout's five thumb-reach destinations; everything else is
 * one tap away under "More". */
const bottomTabs: Array<{ key: RouteKey | "more"; icon: typeof Server; zh: string; en: string }> = [
  { key: "dashboard", icon: LayoutDashboard, zh: "概览", en: "Overview" },
  { key: "hosts", icon: Server, zh: "主机", en: "Hosts" },
  { key: "apps", icon: PackageCheck, zh: "应用", en: "Apps" },
  { key: "terminal", icon: TerminalSquare, zh: "终端", en: "Terminal" },
  { key: "more", icon: MoreHorizontal, zh: "更多", en: "More" },
];

const auditorTabs: typeof bottomTabs = [
  { key: "audit", icon: BarChart3, zh: "审计", en: "Audit" },
  { key: "notifications", icon: Bell, zh: "通知", en: "Notifications" },
];

const recentKey = "server-panel-mobile-recent";

function readRecent(): RouteKey[] {
  try {
    const value = JSON.parse(window.localStorage.getItem(recentKey) || "[]") as unknown;
    return Array.isArray(value) ? value.filter((key): key is RouteKey => typeof key === "string" && routeByKey.has(key as RouteKey)).slice(0, 4) : [];
  } catch {
    return [];
  }
}

function rememberRecent(key: RouteKey) {
  try {
    window.localStorage.setItem(recentKey, JSON.stringify([key, ...readRecent().filter((item) => item !== key)].slice(0, 4)));
  } catch {
    /* optional */
  }
}

/** A light tap on phones that support it. */
function tick() {
  try { navigator.vibrate?.(6); } catch { /* not supported */ }
}

/** A sheet that slides up from the bottom edge (phones); drag the handle
 * or the title bar down to close it. */
export function BottomSheet({ open, title, onClose, children }: { open: boolean; title: string; onClose: () => void; children: ReactNode }) {
  const [drag, setDrag] = useState(0);
  const start = useRef<number | null>(null);
  useEffect(() => {
    if (!open) return;
    setDrag(0);
    const close = (event: KeyboardEvent) => { if (event.key === "Escape") onClose(); };
    window.addEventListener("keydown", close);
    // The page behind must not scroll while the sheet is open.
    const overflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", close);
      document.body.style.overflow = overflow;
    };
  }, [open, onClose]);
  if (!open) return null;
  const down = (event: ReactPointerEvent<HTMLDivElement>) => {
    if ((event.target as HTMLElement).closest("button")) return;
    start.current = event.clientY;
    event.currentTarget.setPointerCapture(event.pointerId);
  };
  const move = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (start.current !== null) setDrag(Math.max(0, event.clientY - start.current));
  };
  const up = () => {
    if (start.current === null) return;
    start.current = null;
    if (drag > 90) onClose();
    else setDrag(0);
  };
  return (
    <div className="fixed inset-0 z-[70] flex flex-col justify-end" role="dialog" aria-modal="true" aria-label={title}>
      <PlainButton type="button" aria-label={translate("mobileShell.close")} className="absolute inset-0 bg-black/40 sheet-backdrop" style={drag ? { opacity: Math.max(0.2, 1 - drag / 400) } : undefined} onClick={onClose} />
      <div className="mobile-sheet relative max-h-[86dvh] overflow-hidden rounded-t-3xl border-t bg-card shadow-elev3" style={drag ? { transform: `translateY(${drag}px)`, transition: "none" } : { transition: "transform .2s cubic-bezier(.2,.8,.2,1)" }}>
        <div className="flex touch-none select-none items-center justify-between px-5 pb-2 pt-3" onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={up}>
          <span className="absolute left-1/2 top-1.5 h-1 w-10 -translate-x-1/2 rounded-full bg-muted-foreground/30" aria-hidden />
          <p className="pt-2 text-base font-semibold">{title}</p>
          <PlainButton type="button" onClick={onClose} className="mt-2 grid h-8 w-8 place-items-center rounded-full bg-muted text-muted-foreground" aria-label={translate("mobileShell.close")}><X className="h-4 w-4" /></PlainButton>
        </div>
        <div className="max-h-[calc(86dvh-3.5rem)] overflow-y-auto overscroll-contain px-4 pb-[calc(env(safe-area-inset-bottom)+1rem)]">{children}</div>
      </div>
    </div>
  );
}

function statusTone(status: string) {
  return status === "online" ? "online" : status === "offline" || status === "disabled" ? "offline" : "unknown";
}

export function MobileShell({
  header, tabs, activePath, activeRoute, hosts, hostStatuses, activeHostId, activeHostStatus, hostScoped, modules, onNavigate, floating,
}: {
  header: ReactNode;
  tabs: Array<{ path: string; content: ReactNode }>;
  activePath: string;
  activeRoute: RouteKey;
  hosts: V8Host[];
  hostStatuses: Record<string, string>;
  activeHostId: string;
  activeHostStatus: string;
  hostScoped: boolean;
  modules: Array<{ section: string; route: RouteKey }>;
  onNavigate: (path: string) => void;
  floating: ReactNode;
}) {
  const { t, tx } = useI18n();
  const { setSelectedHostId } = useAppStore();
  // An auditor's bar holds the audit pages only (log audit LA5).
  const navGroups = useNavGroups();
  const auditor = navGroups === AUDITOR_NAV_GROUPS;
  const barTabs = auditor ? auditorTabs : bottomTabs;
  const [moreOpen, setMoreOpen] = useState(false);
  const [hostSheet, setHostSheet] = useState(false);
  const [query, setQuery] = useState("");
  const [hostQuery, setHostQuery] = useState("");
  const [barHidden, setBarHidden] = useState(false);
  const moduleBar = useRef<HTMLDivElement>(null);
  const mainRef = useRef<HTMLElement>(null);
  const lastScroll = useRef(0);
  const relative = appRelativePath(activePath).split(/[?#]/, 1)[0];
  const activeSection = relative.match(/^\/hosts\/[^/]+\/([^/]+)/)?.[1] || "";
  const activeHost = hosts.find((host) => host.id === activeHostId);
  const hostModule = relative.match(/^\/hosts\/[^/]+\/(terminal|files)\/?$/)?.[1];
  const current: RouteKey | "more" = hostModule === "terminal" ? "terminal" : hostScoped ? "hosts" : barTabs.some((tab) => tab.key === activeRoute) ? activeRoute : "more";
  useEffect(() => {
    // Keep the active module chip in view.
    const chip = moduleBar.current?.querySelector<HTMLElement>("[aria-current=page]");
    chip?.scrollIntoView({ block: "nearest", inline: "center", behavior: "smooth" });
  }, [activeSection]);
  useEffect(() => {
    setMoreOpen(false);
    setHostSheet(false);
    setBarHidden(false);
    lastScroll.current = 0;
    if (!hostScoped && routeByKey.has(activeRoute)) rememberRecent(activeRoute);
  }, [activePath]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (!moreOpen) setQuery(""); }, [moreOpen]);
  useEffect(() => { if (!hostSheet) setHostQuery(""); }, [hostSheet]);
  const openHost = (hostId: string, section = activeSection || "overview") => {
    setSelectedHostId(hostId, { syncUrl: false });
    onNavigate(`/hosts/${encodeURIComponent(hostId)}/${section}`);
  };
  const activePage = useCallback(() => mainRef.current?.querySelector<HTMLElement>("[data-active=true]") || null, []);
  // The tab bar slides away while reading down a page and returns on the
  // way back up, giving the content the whole screen.
  // The phone's back button closes whatever sheet or dialog is open instead
  // of leaving the page: an open overlay owns one history entry (same URL).
  useEffect(() => {
    const sheetSelector = "[role=dialog][data-state=open]:not([data-testid=ai-floating-window]), [role=alertdialog][data-state=open], .mobile-sheet";
    const aiSelector = "[data-testid=ai-floating-window][data-state=open]";
    const isOpen = () => Boolean(document.querySelector(sheetSelector) || document.querySelector(aiSelector));
    const overlayEntry = () => Boolean((window.history.state as { spOverlay?: boolean } | null)?.spOverlay);
    let open = false;
    const sync = () => {
      const now = isOpen();
      if (now === open) return;
      open = now;
      if (now) { if (!overlayEntry()) window.history.pushState({ ...(window.history.state || {}), spOverlay: true }, ""); }
      else if (overlayEntry()) window.history.back();
    };
    const onPop = () => {
      if (!open || overlayEntry()) return;
      open = false;
      if (document.querySelector(sheetSelector)) document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
      else window.dispatchEvent(new Event("server-panel:dismiss-ai"));
      // An overlay that refused to close claims a new entry.
      window.setTimeout(sync, 120);
    };
    const observer = new MutationObserver(sync);
    observer.observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ["data-state", "class"] });
    window.addEventListener("popstate", onPop);
    sync();
    return () => { observer.disconnect(); window.removeEventListener("popstate", onPop); };
  }, []);
  const onScroll = (event: UIEvent<HTMLElement>) => {
    const target = event.target as HTMLElement;
    if (!target.classList?.contains("mobile-page")) return;
    const top = target.scrollTop;
    const delta = top - lastScroll.current;
    if (Math.abs(delta) < 6) return;
    lastScroll.current = top;
    setBarHidden(top > 80 && delta > 0 && target.scrollHeight - target.clientHeight - top > 40);
  };
  const moreKeys = navGroups.flatMap((group) => group.keys).filter((key) => !barTabs.some((tab) => tab.key === key) && routeByKey.has(key));
  const recent = useMemo(() => (moreOpen ? readRecent().filter((key) => moreKeys.includes(key)) : []), [moreOpen]); // eslint-disable-line react-hooks/exhaustive-deps
  const needle = query.trim().toLowerCase();
  const matches = (key: RouteKey) => {
    if (!needle) return true;
    const item = routeByKey.get(key)!;
    return `${t(item.labelKey)} ${item.path} ${key}`.toLowerCase().includes(needle);
  };
  const groups = navGroups.map((group) => ({ ...group, keys: group.keys.filter((key) => moreKeys.includes(key) && matches(key)) })).filter((group) => group.keys.length);
  const hostNeedle = hostQuery.trim().toLowerCase();
  const visibleHosts = hostNeedle ? hosts.filter((host) => `${host.name} ${host.address}`.toLowerCase().includes(hostNeedle)) : hosts;
  const tile = (key: RouteKey) => {
    const item = routeByKey.get(key)!;
    const Icon = item.icon;
    const active = navKeyOf(activeRoute) === key && !hostScoped;
    return <PlainButton key={key} type="button" onClick={() => { tick(); onNavigate(item.path); }} className={cn("press flex flex-col items-center gap-1.5 rounded-2xl p-2.5 text-center text-xs", active ? "bg-primary/10 text-primary" : "text-foreground active:bg-muted")}>
      <span className={cn("grid h-11 w-11 place-items-center rounded-2xl", active ? "bg-primary text-primary-foreground" : "bg-muted")}><Icon className="h-5 w-5" /></span>
      <span className="line-clamp-2 leading-tight">{t(item.labelKey)}</span>
    </PlainButton>;
  };

  return (
    <div data-testid="mobile-shell" data-bar-hidden={barHidden} className="mobile-shell flex h-dvh w-full flex-col overflow-hidden bg-background text-foreground">
      {header}
      {hostScoped && activeHost && <div className="shrink-0 border-b border-border/70 bg-background/95">
        <PlainButton type="button" onClick={() => setHostSheet(true)} className="press flex w-full items-center gap-2 px-4 pb-1.5 pt-0.5 text-left text-xs text-muted-foreground">
          <span className="status-dot" data-status={statusTone(activeHostStatus)} />
          <span className="min-w-0 truncate"><span className="font-medium text-foreground">{activeHost.name || activeHost.address}</span> · {activeHost.address}</span>
          <span className="ml-auto inline-flex shrink-0 items-center gap-0.5 text-primary">{t("mobileShell.switch")}<ChevronDown className="h-3.5 w-3.5" /></span>
        </PlainButton>
        <div ref={moduleBar} className="no-scrollbar flex snap-x gap-1.5 overflow-x-auto scroll-smooth px-3 pb-2" role="tablist" aria-label={t("mobileShell.hostModules")}>
          {modules.map((module) => {
            const item = routeByKey.get(module.route);
            if (!item) return null;
            const Icon = item.icon;
            const active = moduleSectionOf(activeSection) === module.section;
            return <PlainButton key={module.section} type="button" role="tab" aria-selected={active} aria-current={active ? "page" : undefined} onClick={() => { tick(); openHost(activeHost.id, module.section); }} className={cn("press inline-flex h-8 shrink-0 snap-start items-center gap-1.5 rounded-full border px-3 text-xs transition-colors", active ? "border-primary bg-primary text-primary-foreground" : "bg-card text-muted-foreground")}>
              <Icon className="h-3.5 w-3.5" />{t(item.labelKey)}
            </PlainButton>;
          })}
        </div>
      </div>}
      <main ref={mainRef} className="relative min-h-0 flex-1" onScrollCapture={onScroll}>
        {tabs.map((tab) => {
          const visible = tab.path === activePath;
          return <div key={tab.path} data-active={visible} aria-hidden={!visible} ref={(node) => { if (node) node.inert = !visible; }} style={visible ? undefined : { visibility: "hidden", pointerEvents: "none" }}
            className="workbench-page mobile-page absolute inset-0 overflow-y-auto overflow-x-hidden px-3 pb-[calc(env(safe-area-inset-bottom)+5rem)] pt-3">
            <WorkbenchVisibilityProvider active={visible}>{tab.content}</WorkbenchVisibilityProvider>
          </div>;
        })}
      </main>
      <nav aria-label={t("mobileShell.mainNavigation")} data-hidden={barHidden} className={cn("mobile-tabbar fixed inset-x-0 bottom-0 z-50 grid border-t border-border/70 bg-card pb-[env(safe-area-inset-bottom)] shadow-[0_-1px_8px_rgba(0,0,0,0.04)]", auditor ? "grid-cols-2" : "grid-cols-5")}>
        {barTabs.map((tab) => {
          const Icon = tab.icon;
          const active = tab.key === current || (tab.key === "more" && moreOpen);
          return <PlainButton key={tab.key} type="button" aria-current={active ? "page" : undefined} onClick={() => {
            tick();
            if (tab.key === "more") { setMoreOpen(true); return; }
            // Tapping the tab you are on scrolls back to the top.
            if (tab.key === current && !moreOpen) { activePage()?.scrollTo({ top: 0, behavior: "smooth" }); return; }
            if (tab.key === "terminal" && activeHostId) { openHost(activeHostId, "terminal"); return; }
            const route = routeByKey.get(tab.key);
            if (route) onNavigate(route.path);
          }} className={cn("press relative flex h-14 flex-col items-center justify-center gap-0.5 text-micro transition-colors", active ? "font-semibold text-primary" : "text-muted-foreground")}>
            <span className={cn("grid h-7 w-12 place-items-center rounded-full transition-colors duration-200", active && "bg-primary/10")}><Icon className={cn("h-[21px] w-[21px]", active && "stroke-[2.4]")} /></span>{tx(tab.zh, tab.en)}
          </PlainButton>;
        })}
      </nav>
      <BottomSheet open={moreOpen} title={t("mobileShell.everything")} onClose={() => setMoreOpen(false)}>
        <label className="sticky top-0 z-10 mb-3 flex h-10 items-center gap-2 rounded-xl border bg-background px-3 text-sm">
          <Search className="h-4 w-4 shrink-0 text-muted-foreground" />
          <Input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={t("mobileShell.findAFeature")} aria-label={t("mobileShell.findAFeature")} className="min-w-0 flex-1 bg-transparent outline-none" enterKeyHint="search" />
          {query && <PlainButton type="button" onClick={() => setQuery("")} aria-label={t("mobileShell.clear")} className="text-muted-foreground"><X className="h-4 w-4" /></PlainButton>}
        </label>
        {!needle && recent.length > 0 && <section className="mb-3">
          <p className="mb-1.5 flex items-center gap-1 px-1 text-xs font-medium text-muted-foreground"><Clock3 className="h-3.5 w-3.5" />{t("mobileShell.recent")}</p>
          <div className="grid grid-cols-4 gap-2">{recent.map(tile)}</div>
        </section>}
        {groups.map((group) => <section key={group.en || "main"} className="mb-3">
          <p className="mb-1.5 px-1 text-xs font-medium text-muted-foreground">{group.title ? (group.en === "More" ? t("mobileShell.operationsAdmin") : tx(group.title, group.en)) : t("mobileShell.main")}</p>
          <div className="grid grid-cols-4 gap-2">{group.keys.map(tile)}</div>
        </section>)}
        {!groups.length && <p className="py-8 text-center text-sm text-muted-foreground">{t("mobileShell.noMatchingFeature")}</p>}
      </BottomSheet>
      <BottomSheet open={hostSheet} title={t("mobileShell.chooseAHost")} onClose={() => setHostSheet(false)}>
        {hosts.length > 6 && <label className="sticky top-0 z-10 mb-2 flex h-10 items-center gap-2 rounded-xl border bg-background px-3 text-sm">
          <Search className="h-4 w-4 shrink-0 text-muted-foreground" />
          <Input value={hostQuery} onChange={(event) => setHostQuery(event.target.value)} placeholder={t("mobileShell.searchNameOrAddress")} aria-label={t("mobileShell.searchHosts")} className="min-w-0 flex-1 bg-transparent outline-none" enterKeyHint="search" />
        </label>}
        <div className="space-y-1.5 pb-2">
          {visibleHosts.map((host) => {
            const status = host.id === activeHostId ? activeHostStatus : hostStatuses[host.id] || (host.enabled ? "unknown" : "disabled");
            return <PlainButton key={host.id} type="button" disabled={!host.enabled} onClick={() => { tick(); openHost(host.id); }} className={cn("press flex w-full items-center gap-3 rounded-2xl border p-3 text-left disabled:opacity-50", host.id === activeHostId ? "border-primary bg-primary/5" : "bg-card")}>
              <span className="status-dot" data-status={statusTone(status === "stale" ? "offline" : status)} />
              <span className="min-w-0 flex-1"><span className="block truncate text-sm font-medium">{host.name || host.address}</span><span className="block truncate text-xs text-muted-foreground">{host.address} · {host.connectionMode === "direct" ? t("mobileShell.directSsh") : "Agent"}</span></span>
            </PlainButton>;
          })}
          <PlainButton type="button" onClick={() => onNavigate("/hosts")} className="press w-full rounded-2xl border border-dashed p-3 text-sm text-muted-foreground">{t("mobileShell.addOrManageHosts")}</PlainButton>
        </div>
      </BottomSheet>
      {floating}
    </div>
  );
}
