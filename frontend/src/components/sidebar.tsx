import { motion } from "framer-motion";
import { Activity, PanelLeftClose, PanelLeftOpen } from "lucide-react";
import { APP_ROUTES, PRIMARY_NAV_KEYS, type RouteKey } from "@/app/routes";
import { cn } from "@/lib/utils";
import { useI18n, localize } from "@/i18n";

/** Global product areas grouped the way operators think about them. Host
 * modules (terminal, files, docker, ...) live in the host workspace instead. */
export const NAV_GROUPS: Array<{ title: string; en: string; keys: RouteKey[] }> = [
  { title: "概览", en: "Overview", keys: ["dashboard", "hosts", "monitor", "notifications"] },
  { title: "运维", en: "Operations", keys: ["apps", "deployments", "vmlab", "penetration", "tasks"] },
  { title: "数据", en: "Data", keys: ["backups"] },
  { title: "智能", en: "Intelligence", keys: ["ai", "diagnostic", "mcp", "plugins"] },
  { title: "系统", en: "System", keys: ["users", "audit", "settings"] },
];

const routeByKey = new Map(APP_ROUTES.map((route) => [route.key, route]));

function NavItem({ routeKey, active, compact, onNavigate }: { routeKey: RouteKey; active: boolean; compact: boolean; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const item = routeByKey.get(routeKey);
  if (!item) return null;
  const Icon = item.icon;
  const label = t(item.labelKey);
  return (
    <button
      type="button"
      title={compact ? label : undefined}
      aria-label={label}
      aria-current={active ? "page" : undefined}
      onClick={() => onNavigate(item.path)}
      className={cn(
        "group relative flex h-9 w-full items-center rounded-lg text-left text-[13px] transition-colors duration-150",
        compact ? "justify-center px-0" : "gap-3 px-3",
        active ? "bg-white/[0.10] font-semibold text-white" : "text-rail-foreground/80 hover:bg-white/[0.06] hover:text-white",
      )}
    >
      {active && <motion.span layoutId="active-nav-bar" className={cn("absolute rounded-full bg-primary", compact ? "-left-2 top-2 h-5 w-[3px]" : "left-0 top-2 h-5 w-[3px]")} />}
      <Icon className={cn("h-[17px] w-[17px] shrink-0", active && "text-white")} />
      {!compact && <span className="truncate">{label}</span>}
    </button>
  );
}

export function Sidebar({ activeRoute, onNavigate, compact = false, onToggleCompact }: { activeRoute: RouteKey; onNavigate: (path: string) => void; compact?: boolean; onToggleCompact?: () => void }) {
  const { t, tx } = useI18n();
  return (
    <aside className={cn("surface-rail relative z-30 flex h-full shrink-0 flex-col border-r border-white/5 py-4 transition-[width] duration-200", compact ? "w-[4.25rem] items-center px-2" : "w-60 px-3")}>
      <div className={cn("flex items-center", compact ? "justify-center" : "gap-3 px-2")}>
        <div className="grid h-9 w-9 shrink-0 place-items-center rounded-xl bg-primary text-white shadow-[0_8px_20px_-8px_hsl(var(--primary)/0.8)]">
          <Activity className="h-[18px] w-[18px]" strokeWidth={2.4} />
        </div>
        {!compact && <div className="min-w-0">
          <p className="truncate text-sm font-semibold tracking-tight text-white">{t("app.brand")}</p>
          <p className="truncate text-xs text-rail-foreground/60">{t("app.version")}</p>
        </div>}
      </div>

      <nav aria-label={t("app.workspace")} className={cn("mt-3 min-h-0 flex-1 overflow-y-auto", compact ? "w-full" : "")}>
        {NAV_GROUPS.map((group) => (
          <div key={group.title} className={compact ? "mt-3 border-t border-white/10 pt-3 first:border-t-0" : "mt-4"}>
            {!compact && <p className="px-3 pb-1.5 text-[11px] font-medium tracking-[0.14em] text-rail-foreground/50">{tx(group.title, group.en)}</p>}
            <div className="space-y-0.5">
              {group.keys.map((key) => <NavItem key={key} routeKey={key} active={activeRoute === key} compact={compact} onNavigate={onNavigate} />)}
            </div>
          </div>
        ))}
      </nav>

      {onToggleCompact && (
        <button
          type="button"
          onClick={onToggleCompact}
          aria-label={compact ? localize("展开导航", "Expand navigation") : localize("收起导航", "Collapse navigation")}
          title={compact ? localize("展开导航", "Expand navigation") : localize("收起导航", "Collapse navigation")}
          className={cn("mt-3 flex h-9 items-center rounded-lg text-[13px] text-rail-foreground/70 transition-colors hover:bg-white/[0.06] hover:text-white", compact ? "w-full justify-center" : "gap-3 px-3")}
        >
          {compact ? <PanelLeftOpen className="h-[17px] w-[17px]" /> : <><PanelLeftClose className="h-[17px] w-[17px]" />{localize("收起导航", "Collapse navigation")}</>}
        </button>
      )}
    </aside>
  );
}

export function MobileSidebar({ activeRoute, onNavigate, onClose }: { activeRoute: RouteKey; onNavigate: (path: string) => void; onClose: () => void }) {
  const { t } = useI18n();
  const keys = NAV_GROUPS.flatMap((group) => group.keys).filter((key) => (PRIMARY_NAV_KEYS as readonly RouteKey[]).includes(key) || routeByKey.has(key));
  return <div className="surface-rail flex h-full flex-col overflow-y-auto px-4 py-5">
    <div className="flex items-center gap-3 px-2"><div className="grid h-10 w-10 place-items-center rounded-xl bg-primary text-white"><Activity className="h-5 w-5" /></div><div><p className="text-sm font-semibold text-white">{t("app.brand")}</p><p className="text-xs text-rail-foreground/70">{t("app.version")}</p></div></div>
    <nav aria-label={t("app.workspace")} className="mt-6 space-y-1">{keys.map((key) => <NavItem key={key} routeKey={key} active={activeRoute === key} compact={false} onNavigate={(path) => { onNavigate(path); onClose(); }} />)}</nav>
  </div>;
}
