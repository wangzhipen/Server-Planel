import { motion } from "framer-motion";
import { Activity, ChevronRight } from "lucide-react";
import { APP_ROUTES, PRIMARY_NAV_KEYS, type RouteKey } from "@/app/routes";
import { cn } from "@/lib/utils";
import { useI18n } from "@/i18n";

export function Sidebar({ activeRoute, onNavigate, compact = false }: { activeRoute: RouteKey; onNavigate: (path: string) => void; compact?: boolean }) {
  const { t } = useI18n();
  const primaryRoutes = PRIMARY_NAV_KEYS.map((key) => APP_ROUTES.find((item) => item.key === key)).filter(Boolean);
  return (
    <aside className={cn("flex h-full shrink-0 flex-col overflow-y-auto border-r bg-card/80 py-3", compact ? "w-14 items-center px-1.5" : "w-60 px-3 py-4")}>
      <div className={cn("flex items-center", compact ? "justify-center" : "gap-3 px-2")}>
        <div className={cn("grid place-items-center rounded-xl bg-primary text-primary-foreground", compact ? "h-9 w-9" : "h-10 w-10 shadow-lg shadow-primary/20")}>
          <Activity className="h-5 w-5" />
        </div>
        {!compact && <div>
          <p className="text-sm font-semibold tracking-tight">{t("app.brand")}</p>
          <p className="text-xs text-muted-foreground">{t("app.version")}</p>
        </div>}
      </div>

      {!compact && <div className="mt-7 px-2 text-[11px] font-semibold tracking-[0.18em] text-muted-foreground">{t("app.workspace")}</div>}
      <nav aria-label={t("app.workspace")} className={cn("space-y-1", compact ? "mt-4 w-full" : "mt-3")}>
        {primaryRoutes.map((item) => {
          if (!item) return null;
          const active = activeRoute === item.key;
          const Icon = item.icon;
          return (
            <button key={item.key} type="button" title={compact ? t(item.labelKey) : undefined} aria-label={t(item.labelKey)} onClick={() => onNavigate(item.path)} className={cn("group flex min-h-10 w-full items-center rounded-lg py-2 text-left transition-colors", compact ? "justify-center px-1" : "gap-3 px-3", active ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:bg-muted hover:text-foreground")}>
              <Icon className="h-4 w-4" />
              {!compact && <><span className="flex-1 text-sm font-medium">{t(item.labelKey)}</span>
              {active && <motion.span layoutId="active-nav" className="h-1.5 w-1.5 rounded-full bg-primary" />}
              {!active && <ChevronRight className="h-3.5 w-3.5 opacity-0 transition-opacity group-hover:opacity-50" />}</>}
            </button>
          );
        })}
      </nav>

      <div className={cn("mt-auto", compact ? "pt-3" : "border-t pt-4")} />
    </aside>
  );
}

export function MobileSidebar({ activeRoute, onNavigate, onClose }: { activeRoute: RouteKey; onNavigate: (path: string) => void; onClose: () => void }) {
  const { t } = useI18n();
  const primaryRoutes = PRIMARY_NAV_KEYS.map((key) => APP_ROUTES.find((item) => item.key === key)).filter(Boolean);
  return <div className="flex h-full flex-col overflow-y-auto bg-card px-4 py-5">
    <div className="flex items-center gap-3 px-2"><div className="grid h-10 w-10 place-items-center rounded-xl bg-primary text-primary-foreground"><Activity className="h-5 w-5" /></div><div><p className="text-sm font-semibold">{t("app.brand")}</p><p className="text-xs text-muted-foreground">{t("app.version")}</p></div></div>
    <nav aria-label={t("app.workspace")} className="mt-8 space-y-1">{primaryRoutes.map((item) => { if (!item) return null; const Icon = item.icon; const active = activeRoute === item.key; return <button key={item.key} type="button" onClick={() => { onNavigate(item.path); onClose(); }} className={cn("flex min-h-11 w-full items-center gap-3 rounded-lg px-3 py-3 text-left", active ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:bg-muted hover:text-foreground")}><Icon className="h-4 w-4" /><span className="flex-1 text-sm font-medium">{t(item.labelKey)}</span>{active && <span className="h-1.5 w-1.5 rounded-full bg-primary" />}</button>; })}</nav>
  </div>;
}
