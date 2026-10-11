import { motion } from "framer-motion";
import { Activity, ChevronRight } from "lucide-react";
import { APP_ROUTES, PRIMARY_NAV_KEYS, type RouteKey } from "@/app/routes";
import { cn } from "@/lib/utils";
import { useI18n } from "@/i18n";

export function Sidebar({ activeRoute, onNavigate, compact = false }: { activeRoute: RouteKey; onNavigate: (path: string) => void; compact?: boolean }) {
  const { t } = useI18n();
  const primaryRoutes = PRIMARY_NAV_KEYS.map((key) => APP_ROUTES.find((item) => item.key === key)).filter(Boolean);
  return (
    <aside className={cn("surface-rail relative z-30 flex h-full shrink-0 flex-col overflow-y-auto border-r border-white/5 py-3", compact ? "w-[3.75rem] items-center px-2" : "w-60 px-3 py-4")}>
      <div className={cn("flex items-center", compact ? "justify-center" : "gap-3 px-2")}>
        <div className={cn("brand-gradient grid place-items-center rounded-xl text-white shadow-[0_8px_20px_-6px_hsl(var(--primary)/0.75)] ring-1 ring-white/20", compact ? "h-9 w-9" : "h-10 w-10")}>
          <Activity className="h-[18px] w-[18px]" strokeWidth={2.4} />
        </div>
        {!compact && <div>
          <p className="text-sm font-semibold tracking-tight text-white">{t("app.brand")}</p>
          <p className="text-xs text-rail-foreground/70">{t("app.version")}</p>
        </div>}
      </div>

      {compact && <div className="mx-auto mt-4 h-px w-6 bg-white/10" />}
      {!compact && <div className="mt-7 px-2 text-[11px] font-semibold tracking-[0.18em] text-rail-foreground/60">{t("app.workspace")}</div>}
      <nav aria-label={t("app.workspace")} className={cn("space-y-1.5", compact ? "mt-4 w-full" : "mt-3")}>
        {primaryRoutes.map((item) => {
          if (!item) return null;
          const active = activeRoute === item.key;
          const Icon = item.icon;
          return (
            <button key={item.key} type="button" title={compact ? t(item.labelKey) : undefined} aria-label={t(item.labelKey)} aria-current={active ? "page" : undefined} onClick={() => onNavigate(item.path)} className={cn("group relative flex min-h-10 w-full items-center rounded-xl py-2 text-left transition-all duration-150", compact ? "justify-center px-1" : "gap-3 px-3", active ? "bg-white/[0.10] text-white shadow-[inset_0_0_0_1px_hsl(0_0%_100%/0.08)]" : "text-rail-foreground/75 hover:bg-white/[0.06] hover:text-white")}>
              {active && <motion.span layoutId="active-nav-bar" className={cn("absolute rounded-full brand-gradient", compact ? "-left-2 top-2 h-6 w-[3px]" : "left-0 top-2.5 h-5 w-[3px]")} />}
              <Icon className={cn("h-[18px] w-[18px] transition-transform duration-150 group-hover:scale-110", active && "text-white drop-shadow-[0_0_8px_hsl(var(--primary)/0.8)]")} />
              {!compact && <><span className="flex-1 text-sm font-medium">{t(item.labelKey)}</span>
              {!active && <ChevronRight className="h-3.5 w-3.5 opacity-0 transition-opacity group-hover:opacity-50" />}</>}
            </button>
          );
        })}
      </nav>

      <div className={cn("mt-auto", compact ? "pt-3" : "border-t border-white/10 pt-4")} />
    </aside>
  );
}

export function MobileSidebar({ activeRoute, onNavigate, onClose }: { activeRoute: RouteKey; onNavigate: (path: string) => void; onClose: () => void }) {
  const { t } = useI18n();
  const primaryRoutes = PRIMARY_NAV_KEYS.map((key) => APP_ROUTES.find((item) => item.key === key)).filter(Boolean);
  return <div className="surface-rail flex h-full flex-col overflow-y-auto px-4 py-5">
    <div className="flex items-center gap-3 px-2"><div className="brand-gradient grid h-10 w-10 place-items-center rounded-xl text-white ring-1 ring-white/20"><Activity className="h-5 w-5" /></div><div><p className="text-sm font-semibold text-white">{t("app.brand")}</p><p className="text-xs text-rail-foreground/70">{t("app.version")}</p></div></div>
    <nav aria-label={t("app.workspace")} className="mt-8 space-y-1">{primaryRoutes.map((item) => { if (!item) return null; const Icon = item.icon; const active = activeRoute === item.key; return <button key={item.key} type="button" onClick={() => { onNavigate(item.path); onClose(); }} className={cn("flex min-h-11 w-full items-center gap-3 rounded-lg px-3 py-3 text-left", active ? "bg-white/10 text-white" : "text-rail-foreground/75 hover:bg-white/5 hover:text-white")}><Icon className="h-4 w-4" /><span className="flex-1 text-sm font-medium">{t(item.labelKey)}</span>{active && <span className="h-1.5 w-1.5 rounded-full bg-primary" />}</button>; })}</nav>
  </div>;
}
