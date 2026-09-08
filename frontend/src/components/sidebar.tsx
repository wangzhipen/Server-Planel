import { motion } from "framer-motion";
import { Activity, ChevronRight, CircleHelp, Settings2, Sparkles } from "lucide-react";
import { APP_ROUTES, type RouteKey } from "@/app/routes";
import { cn } from "@/lib/utils";
import { useI18n } from "@/i18n";

export function Sidebar({ activeRoute, onNavigate }: { activeRoute: RouteKey; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  return (
    <aside className="hidden min-h-screen w-60 shrink-0 overflow-y-auto border-r bg-card/80 px-3 py-4 lg:flex lg:flex-col">
      <div className="flex items-center gap-3 px-2">
        <div className="grid h-10 w-10 place-items-center rounded-xl bg-primary text-primary-foreground shadow-lg shadow-primary/20">
          <Activity className="h-5 w-5" />
        </div>
        <div>
          <p className="text-sm font-semibold tracking-tight">{t("app.brand")}</p>
          <p className="text-xs text-muted-foreground">{t("app.version")}</p>
        </div>
      </div>

      <div className="mt-7 px-2 text-[11px] font-semibold tracking-[0.18em] text-muted-foreground">{t("app.workspace")}</div>
      <nav className="mt-3 space-y-1">
        {APP_ROUTES.filter((item) => !item.navHidden).map((item) => {
          const active = activeRoute === item.key;
          const Icon = item.icon;
          return (
            <button key={item.key} type="button" onClick={() => onNavigate(item.path)} className={cn("group flex min-h-10 w-full items-center gap-3 rounded-lg px-3 py-2 text-left transition-colors", active ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:bg-muted hover:text-foreground")}>
              <Icon className="h-4 w-4" />
              <span className="flex-1 text-sm font-medium">{t(item.labelKey)}</span>
              {active && <motion.span layoutId="active-nav" className="h-1.5 w-1.5 rounded-full bg-primary" />}
              {!active && <ChevronRight className="h-3.5 w-3.5 opacity-0 transition-opacity group-hover:opacity-50" />}
            </button>
          );
        })}
      </nav>

      <div className="mt-auto space-y-1 border-t pt-4">
        <button type="button" onClick={() => onNavigate("/settings")} className="flex w-full items-center gap-3 rounded-lg px-3 py-3 text-sm text-muted-foreground hover:bg-muted hover:text-foreground"><Settings2 className="h-4 w-4" />{t("app.settings")}</button>
        <button type="button" onClick={() => onNavigate("/mcp")} className="flex w-full items-center gap-3 rounded-lg px-3 py-3 text-sm text-muted-foreground hover:bg-muted hover:text-foreground"><CircleHelp className="h-4 w-4" />{t("app.help")}</button>
        <div className="mt-4 rounded-xl border bg-muted/30 p-4">
          <Sparkles className="h-4 w-4 text-primary" />
          <p className="mt-3 text-sm font-medium">{t("app.aiReady")}</p>
          <p className="mt-1 text-xs leading-5 text-muted-foreground">{t("app.aiReadyDescription")}</p>
        </div>
      </div>
    </aside>
  );
}

export function MobileSidebar({ activeRoute, onNavigate, onClose }: { activeRoute: RouteKey; onNavigate: (path: string) => void; onClose: () => void }) {
  const { t } = useI18n();
  return <div className="flex h-full flex-col overflow-y-auto bg-card px-4 py-5">
    <div className="flex items-center gap-3 px-2"><div className="grid h-10 w-10 place-items-center rounded-xl bg-primary text-primary-foreground"><Activity className="h-5 w-5" /></div><div><p className="text-sm font-semibold">{t("app.brand")}</p><p className="text-xs text-muted-foreground">{t("app.version")}</p></div></div>
    <nav aria-label={t("app.workspace")} className="mt-8 space-y-1">{APP_ROUTES.filter((item) => !item.navHidden).map((item) => { const Icon = item.icon; const active = activeRoute === item.key; return <button key={item.key} type="button" onClick={() => { onNavigate(item.path); onClose(); }} className={cn("flex min-h-11 w-full items-center gap-3 rounded-lg px-3 py-3 text-left", active ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:bg-muted hover:text-foreground")}><Icon className="h-4 w-4" /><span className="flex-1 text-sm font-medium">{t(item.labelKey)}</span>{active && <span className="h-1.5 w-1.5 rounded-full bg-primary" />}</button>; })}</nav>
    <button type="button" onClick={() => { onNavigate("/settings"); onClose(); }} className="mt-6 min-h-11 rounded-lg border px-3 text-left text-sm">{t("app.settings")}</button>
  </div>;
}
