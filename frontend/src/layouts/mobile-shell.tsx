import { useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronDown, LayoutDashboard, MoreHorizontal, PackageCheck, Server, TerminalSquare, X } from "lucide-react";
import { APP_ROUTES, appRelativePath, type RouteKey } from "@/app/routes";
import { NAV_GROUPS } from "@/components/sidebar";
import type { V8Host } from "@/api/v8";
import { useI18n, localize } from "@/i18n";
import { cn } from "@/lib/utils";
import { useAppStore } from "@/stores/app-store";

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

/** A sheet that slides up from the bottom edge (phones). */
export function BottomSheet({ open, title, onClose, children }: { open: boolean; title: string; onClose: () => void; children: ReactNode }) {
  useEffect(() => {
    if (!open) return;
    const close = (event: KeyboardEvent) => { if (event.key === "Escape") onClose(); };
    window.addEventListener("keydown", close);
    return () => window.removeEventListener("keydown", close);
  }, [open, onClose]);
  if (!open) return null;
  return (
    <div className="fixed inset-0 z-[70] flex flex-col justify-end" role="dialog" aria-modal="true" aria-label={title}>
      <button type="button" aria-label={localize("关闭", "Close")} className="absolute inset-0 bg-black/40 sheet-backdrop" onClick={onClose} />
      <div className="mobile-sheet relative max-h-[82dvh] overflow-hidden rounded-t-3xl border-t bg-card shadow-elev3">
        <div className="flex items-center justify-between px-5 pb-2 pt-3">
          <span className="absolute left-1/2 top-1.5 h-1 w-10 -translate-x-1/2 rounded-full bg-muted-foreground/30" aria-hidden />
          <p className="pt-2 text-base font-semibold">{title}</p>
          <button type="button" onClick={onClose} className="mt-2 grid h-8 w-8 place-items-center rounded-full bg-muted text-muted-foreground" aria-label={localize("关闭", "Close")}><X className="h-4 w-4" /></button>
        </div>
        <div className="max-h-[calc(82dvh-3.5rem)] overflow-y-auto px-4 pb-[calc(env(safe-area-inset-bottom)+1rem)]">{children}</div>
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
  const [moreOpen, setMoreOpen] = useState(false);
  const [hostSheet, setHostSheet] = useState(false);
  const moduleBar = useRef<HTMLDivElement>(null);
  const relative = appRelativePath(activePath).split(/[?#]/, 1)[0];
  const activeSection = relative.match(/^\/hosts\/[^/]+\/([^/]+)/)?.[1] || "";
  const activeHost = hosts.find((host) => host.id === activeHostId);
  const hostModule = relative.match(/^\/hosts\/[^/]+\/(terminal|files)\/?$/)?.[1];
  const current: RouteKey | "more" = hostModule === "terminal" ? "terminal" : hostScoped ? "hosts" : bottomTabs.some((tab) => tab.key === activeRoute) ? activeRoute : "more";
  useEffect(() => {
    // Keep the active module chip in view.
    const chip = moduleBar.current?.querySelector<HTMLElement>("[aria-current=page]");
    chip?.scrollIntoView({ block: "nearest", inline: "center" });
  }, [activeSection]);
  useEffect(() => { setMoreOpen(false); setHostSheet(false); }, [activePath]);
  const openHost = (hostId: string, section = activeSection || "overview") => {
    setSelectedHostId(hostId, { syncUrl: false });
    onNavigate(`/hosts/${encodeURIComponent(hostId)}/${section}`);
  };
  const moreKeys = NAV_GROUPS.flatMap((group) => group.keys).filter((key) => !bottomTabs.some((tab) => tab.key === key) && routeByKey.has(key));

  return (
    <div data-testid="mobile-shell" className="mobile-shell flex h-dvh w-full flex-col overflow-hidden bg-background text-foreground">
      {header}
      {hostScoped && activeHost && <div className="shrink-0 border-b border-border/70 bg-background/95">
        <button type="button" onClick={() => setHostSheet(true)} className="flex w-full items-center gap-2 px-4 pb-1.5 pt-0.5 text-left text-xs text-muted-foreground">
          <span className="status-dot" data-status={statusTone(activeHostStatus)} />
          <span className="min-w-0 truncate"><span className="font-medium text-foreground">{activeHost.name || activeHost.address}</span> · {activeHost.address}</span>
          <span className="ml-auto inline-flex shrink-0 items-center gap-0.5 text-primary">{tx("切换主机", "Switch")}<ChevronDown className="h-3.5 w-3.5" /></span>
        </button>
        <div ref={moduleBar} className="no-scrollbar flex gap-1.5 overflow-x-auto px-3 pb-2" role="tablist" aria-label={tx("主机模块", "Host modules")}>
          {modules.map((module) => {
            const item = routeByKey.get(module.route);
            if (!item) return null;
            const Icon = item.icon;
            const active = activeSection === module.section;
            return <button key={module.section} type="button" role="tab" aria-selected={active} aria-current={active ? "page" : undefined} onClick={() => openHost(activeHost.id, module.section)} className={cn("inline-flex h-8 shrink-0 items-center gap-1.5 rounded-full border px-3 text-xs transition-colors", active ? "border-primary bg-primary text-primary-foreground" : "bg-card text-muted-foreground")}>
              <Icon className="h-3.5 w-3.5" />{t(item.labelKey)}
            </button>;
          })}
        </div>
      </div>}
      <main className="relative min-h-0 flex-1">
        {tabs.map((tab) => {
          const visible = tab.path === activePath;
          return <div key={tab.path} aria-hidden={!visible} ref={(node) => { if (node) node.inert = !visible; }} style={visible ? undefined : { visibility: "hidden", pointerEvents: "none" }}
            className="workbench-page mobile-page absolute inset-0 overflow-y-auto overflow-x-hidden px-3 pb-[calc(env(safe-area-inset-bottom)+5rem)] pt-3">
            {tab.content}
          </div>;
        })}
      </main>
      <nav aria-label={tx("主导航", "Main navigation")} className="mobile-tabbar fixed inset-x-0 bottom-0 z-50 grid grid-cols-5 border-t border-border/70 bg-card/95 pb-[env(safe-area-inset-bottom)] backdrop-blur supports-[backdrop-filter]:bg-card/80">
        {bottomTabs.map((tab) => {
          const Icon = tab.icon;
          const active = tab.key === current || (tab.key === "more" && moreOpen);
          return <button key={tab.key} type="button" aria-current={active ? "page" : undefined} onClick={() => {
            if (tab.key === "more") { setMoreOpen(true); return; }
            if (tab.key === "terminal" && activeHostId) { openHost(activeHostId, "terminal"); return; }
            const route = routeByKey.get(tab.key);
            if (route) onNavigate(route.path);
          }} className={cn("flex h-14 flex-col items-center justify-center gap-0.5 text-[11px] transition-colors", active ? "font-semibold text-primary" : "text-muted-foreground")}>
            <Icon className={cn("h-[21px] w-[21px]", active && "stroke-[2.4]")} />{tx(tab.zh, tab.en)}
          </button>;
        })}
      </nav>
      <BottomSheet open={moreOpen} title={tx("全部功能", "Everything")} onClose={() => setMoreOpen(false)}>
        <div className="grid grid-cols-4 gap-2 pb-2">
          {moreKeys.map((key) => {
            const item = routeByKey.get(key)!;
            const Icon = item.icon;
            const active = activeRoute === key && !hostScoped;
            return <button key={key} type="button" onClick={() => onNavigate(item.path)} className={cn("flex flex-col items-center gap-1.5 rounded-2xl p-2.5 text-center text-xs", active ? "bg-primary/10 text-primary" : "text-foreground active:bg-muted")}>
              <span className={cn("grid h-11 w-11 place-items-center rounded-2xl", active ? "bg-primary text-primary-foreground" : "bg-muted")}><Icon className="h-5 w-5" /></span>
              <span className="line-clamp-2 leading-tight">{t(item.labelKey)}</span>
            </button>;
          })}
        </div>
      </BottomSheet>
      <BottomSheet open={hostSheet} title={tx("选择主机", "Choose a host")} onClose={() => setHostSheet(false)}>
        <div className="space-y-1.5 pb-2">
          {hosts.map((host) => {
            const status = host.id === activeHostId ? activeHostStatus : hostStatuses[host.id] || (host.enabled ? "unknown" : "disabled");
            return <button key={host.id} type="button" disabled={!host.enabled} onClick={() => openHost(host.id)} className={cn("flex w-full items-center gap-3 rounded-2xl border p-3 text-left disabled:opacity-50", host.id === activeHostId ? "border-primary bg-primary/5" : "bg-card")}>
              <span className="status-dot" data-status={statusTone(status === "stale" ? "offline" : status)} />
              <span className="min-w-0 flex-1"><span className="block truncate text-sm font-medium">{host.name || host.address}</span><span className="block truncate text-xs text-muted-foreground">{host.address} · {host.connectionMode === "direct" ? tx("SSH 直连", "Direct SSH") : "Agent"}</span></span>
            </button>;
          })}
          <button type="button" onClick={() => onNavigate("/hosts")} className="w-full rounded-2xl border border-dashed p-3 text-sm text-muted-foreground">{tx("添加或管理主机", "Add or manage hosts")}</button>
        </div>
      </BottomSheet>
      {floating}
    </div>
  );
}
