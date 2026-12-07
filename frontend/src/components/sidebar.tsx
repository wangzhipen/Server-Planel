import { useMemo, useState } from "react";
import { ChevronDown, Layers, PanelLeftClose, PanelLeftOpen } from "lucide-react";
import { APP_ROUTES, navKeyOf, type RouteKey } from "@/app/routes";
import { cn } from "@/lib/utils";
import { useI18n, localize } from "@/i18n";
import { PlainButton } from "@/components/ui/plain-button";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { AUDITOR_NAV_KEYS } from "@/lib/auditor";
import { filterNavGroups, usePanelModules } from "@/lib/panel-modules";
import "@/i18n/pages/sidebar";
import { translate } from "@/i18n";

/** Pages left out of the groups (deployments, plugins, diagnostics, AI
 * capabilities) still answer their URLs, and the AI assistant floats on
 * every page. */
/** The six areas of the panel. Alerts, notifications and tasks are one entry
 * (待处理) with tabs; probes sit with monitoring under hosts; penetration and
 * audit with the security center; users with settings. */
export const NAV_GROUPS: Array<{ title: string; en: string; keys: RouteKey[]; folded?: boolean }> = [
  { title: "总览", en: "Overview", keys: ["ai", "dashboard", "inbox"] },
  { title: "主机", en: "Hosts", keys: ["hosts", "terminal", "files", "monitor", "probe"] },
  { title: "开发", en: "Develop", keys: ["ide"] },
  { title: "应用与网站", en: "Apps & sites", keys: ["websites", "apps", "database", "k8s", "vmlab"] },
  { title: "数据保护", en: "Data protection", keys: ["backups"] },
  { title: "安全", en: "Security", keys: ["security", "penetration", "audit"] },
  { title: "设置", en: "Settings", keys: ["users", "settings"] },
];

/** Entries the narrow desktop rail keeps behind its More button. */
export const NAV_SECONDARY: readonly RouteKey[] = ["probe", "vmlab", "penetration", "audit", "users"];

const routeByKey = new Map(APP_ROUTES.map((route) => [route.key, route]));

type NavGroup = (typeof NAV_GROUPS)[number];

/** What an auditor's navigation holds: the audit pages only. */
export const AUDITOR_NAV_GROUPS: NavGroup[] = [{ title: "", en: "", keys: AUDITOR_NAV_KEYS }];

/** useNavGroups is what a role sees: an auditor gets the audit pages only;
 * everyone else the groups without the optional modules that are turned off
 * (Kubernetes, VM lab, MCP, plugins; lib/panel-modules.ts). */
export function useNavGroups(): NavGroup[] {
  const session = useV8Query(() => v8Api.getCurrentSession(), [], { dedupKey: "current-session" });
  const { modules } = usePanelModules();
  const auditor = session.data?.user?.role === "auditor";
  return useMemo(() => (auditor ? AUDITOR_NAV_GROUPS : filterNavGroups(NAV_GROUPS, modules)), [auditor, modules]);
}
const moreStorageKey = "server-panel-nav-more-open";

function readMoreOpen() {
  try { return window.localStorage.getItem(moreStorageKey) === "1"; } catch { return false; }
}

function NavItem({ routeKey, active, compact, onNavigate }: { routeKey: RouteKey; active: boolean; compact: boolean; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const item = routeByKey.get(routeKey);
  if (!item) return null;
  const Icon = item.icon;
  const label = t(item.labelKey);
  return (
    <PlainButton
      type="button"
      title={compact ? label : undefined}
      aria-label={label}
      aria-current={active ? "page" : undefined}
      onClick={() => onNavigate(item.path)}
      className={cn(
        "group relative flex h-9 w-full items-center rounded-[10px] text-left text-body-sm transition-colors duration-150",
        compact ? "justify-center px-0" : "gap-3 px-3",
        active ? "bg-card font-semibold text-foreground shadow-elev1" : "text-rail-foreground hover:bg-foreground/[0.05] hover:text-foreground",
      )}
    >
      <Icon className={cn("h-[17px] w-[17px] shrink-0", active ? "text-primary" : "opacity-80")} />
      {!compact && <span className="truncate">{label}</span>}
    </PlainButton>
  );
}

export function Sidebar({ activeRoute, onNavigate, compact = false, onToggleCompact }: { activeRoute: RouteKey; onNavigate: (path: string) => void; compact?: boolean; onToggleCompact?: () => void }) {
  const { t, tx } = useI18n();
  const [moreOpen, setMoreOpen] = useState(readMoreOpen);
  const groups = useNavGroups();
  const toggleMore = () => setMoreOpen((value) => {
    try { window.localStorage.setItem(moreStorageKey, value ? "0" : "1"); } catch { /* preference only */ }
    return !value;
  });
  return (
    <aside className={cn("surface-rail relative z-30 flex h-full shrink-0 flex-col border-r py-4 transition-[width] duration-200", compact ? "w-[4.25rem] items-center px-2" : "w-56 px-3")}>
      <div className={cn("flex items-center", compact ? "justify-center" : "gap-3 px-2")}>
        <div className="grid h-9 w-9 shrink-0 place-items-center rounded-[11px] bg-primary text-primary-foreground">
          <Layers className="h-[18px] w-[18px]" strokeWidth={2.2} />
        </div>
        {!compact && <div className="min-w-0">
          <p className="truncate text-sm font-semibold tracking-tight text-foreground">{t("app.brand")}</p>
          <p className="truncate text-xs text-rail-foreground">{t("app.version")}</p>
        </div>}
      </div>

      <nav aria-label={t("app.workspace")} className={cn("mt-5 min-h-0 flex-1 overflow-y-auto", compact ? "w-full" : "")}>
        {groups.filter((group) => group.keys.length).map((group, index) => {
          const containsActive = group.keys.includes(navKeyOf(activeRoute));
          const open = !group.folded || moreOpen || containsActive;
          const heading = tx(group.title, group.en);
          return (
            <div key={group.en || "main"} className={index === 0 ? "" : compact ? "mt-2 border-t pt-2" : "mt-4"}>
              {!group.folded && group.title && !compact && <p className="mb-1 px-3 text-xs font-medium text-rail-foreground/80">{heading}</p>}
              {group.folded && !compact && (
                <PlainButton type="button" onClick={toggleMore} aria-expanded={open} className="mb-1 flex w-full items-center gap-1 px-3 text-xs text-rail-foreground transition-colors hover:text-foreground">
                  {heading}
                  <ChevronDown className={cn("h-3.5 w-3.5 transition-transform", open ? "rotate-0" : "-rotate-90")} />
                </PlainButton>
              )}
              {open && <div className="space-y-0.5">
                {group.keys.map((key) => <NavItem key={key} routeKey={key} active={navKeyOf(activeRoute) === key} compact={compact} onNavigate={onNavigate} />)}
              </div>}
            </div>
          );
        })}
      </nav>

      {onToggleCompact && (
        <PlainButton
          type="button"
          onClick={onToggleCompact}
          aria-label={compact ? translate("sidebar.expandNavigation") : translate("sidebar.collapseNavigation")}
          title={compact ? translate("sidebar.expandNavigation") : translate("sidebar.collapseNavigation")}
          className={cn("mt-3 flex h-9 items-center rounded-[10px] text-body-sm text-rail-foreground transition-colors hover:bg-foreground/[0.05] hover:text-foreground", compact ? "w-full justify-center" : "gap-3 px-3")}
        >
          {compact ? <PanelLeftOpen className="h-[17px] w-[17px]" /> : <><PanelLeftClose className="h-[17px] w-[17px]" />{translate("sidebar.collapseNavigation")}</>}
        </PlainButton>
      )}
    </aside>
  );
}

export function MobileSidebar({ activeRoute, onNavigate, onClose }: { activeRoute: RouteKey; onNavigate: (path: string) => void; onClose: () => void }) {
  const { t } = useI18n();
  const groups = useNavGroups();
  const keys = groups.flatMap((group) => group.keys).filter((key) => routeByKey.has(key));
  return <div className="surface-rail flex h-full flex-col overflow-y-auto px-4 py-5">
    <div className="flex items-center gap-3 px-2"><div className="grid h-10 w-10 place-items-center rounded-xl bg-primary text-primary-foreground"><Layers className="h-5 w-5" /></div><div><p className="text-sm font-semibold text-foreground">{t("app.brand")}</p><p className="text-xs text-rail-foreground">{t("app.version")}</p></div></div>
    <nav aria-label={t("app.workspace")} className="mt-6 space-y-1">{keys.map((key) => <NavItem key={key} routeKey={key} active={navKeyOf(activeRoute) === key} compact={false} onNavigate={(path) => { onNavigate(path); onClose(); }} />)}</nav>
  </div>;
}
