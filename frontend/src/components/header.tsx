import { useEffect, useState } from "react";
import { Bell, ChevronLeft, Languages, ListTodo, LogOut, Menu, Moon, Search, Sun, UserRound } from "lucide-react";
import { MenuItem, MenuSeparator, Popover } from "@/components/ui/popover";
import { v8Api } from "@/api/v8";
import { setAsyncCacheNamespace, useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { Button } from "@/components/ui/button";
import { useTheme } from "@/themes/theme-provider";
import { useI18n } from "@/i18n";
import { PageHeader } from "@/components/page-header";
import { PreferenceEffects, useFiringAlerts } from "@/components/preference-effects";
import { setPanelPalette } from "@/lib/preferences";

function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function initials(value: string) {
  const parts = value.trim().split(/\s+/).filter(Boolean);
  return (
    (parts.length > 1
      ? parts[0][0] + parts[parts.length - 1][0]
      : value.slice(0, 2)
    ).toUpperCase() || "SP"
  );
}

export function Header({
  title,
  description,
  onNavigate,
  onOpenNavigation,
  onBack,
  hideHostSelector = false,
  onToggleAI,
  aiOpen = false,
  onToggleTasks,
  tasksOpen = false,
}: {
  title: string;
  description: string;
  onNavigate: (path: string) => void;
  onOpenNavigation?: () => void;
  onBack?: () => void;
  hideHostSelector?: boolean;
  onToggleAI?: () => void;
  aiOpen?: boolean;
  onToggleTasks?: () => void;
  tasksOpen?: boolean;
}) {
  const { theme, toggleTheme } = useTheme();
  const { language, setLanguage, t, tx } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const [userMenuOpen, setUserMenuOpen] = useState(false);
  const firingAlerts = useFiringAlerts();
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const session = useV8Query(
    (signal) =>
      v8Api
        .getCurrentSession({ signal })
        .then((response) =>
          requireSuccess(response, t("header.sessionUnavailable")),
        ),
    [],
    { passSignal: true, dedupKey: "current-session" },
  );
  // The administrator's default theme applies wherever the user has not picked one.
  useEffect(() => {
    const theme = (session.data as { panel?: { theme?: string } } | undefined)?.panel?.theme;
    if (typeof theme === "string") setPanelPalette(theme || "stone");
  }, [session.data]);
  const selectedHost = hosts.data?.hosts.find((host) => host.id === selectedHostId);
  useEffect(() => {
    const userId = String(session.data?.user?.id || "").trim();
    // Do not switch back to the anonymous namespace while the session request
    // is being refreshed after a namespace reset. Doing so would cancel the
    // replacement request in a loop and keep every page in loading state.
    if (userId) setAsyncCacheNamespace(userId);
  }, [session.data?.user?.id]);
  useEffect(() => {
    // Only host workspace pages are about the selected host; global pages
    // (tunnels, settings, fleet monitoring) must not inherit its name.
    const hostScoped = window.location.pathname.includes("/hosts/");
    const hostLabel = hostScoped ? selectedHost?.name || selectedHost?.address : "";
    document.title = hostLabel && hostLabel !== title
      ? `${title} · ${hostLabel} · ${t("app.brand")}`
      : `${title} · ${t("app.brand")}`;
  }, [selectedHost?.address, selectedHost?.name, t, title]);
  useEffect(() => {
    if (!selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, selectedHostId, setSelectedHostId]);
  useEffect(() => {
    // "/" opens global search unless the user is typing somewhere.
    const openSearch = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.ctrlKey || event.metaKey || event.altKey) return;
      const target = event.target as HTMLElement | null;
      if (target && (target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName) || target.closest(".xterm"))) return;
      event.preventDefault();
      onNavigate("/search");
    };
    window.addEventListener("keydown", openSearch);
    return () => window.removeEventListener("keydown", openSearch);
  }, [onNavigate]);
  const currentUser = session.data?.user || {};
  const username = String(
    currentUser.username || currentUser.name || t("header.currentSession"),
  );
  const rawRole = String(currentUser.role || "");
  const role = rawRole === "admin" ? tx("管理员", "Administrator") : rawRole === "member" ? tx("运维人员", "Operator") : rawRole === "user" ? tx("普通用户", "User") : rawRole === "readonly" ? tx("只读审计员", "Read-only auditor") : rawRole || t("header.roleUnavailable");
  return (
    <header className="sticky top-0 z-40 flex h-14 shrink-0 items-center justify-between gap-3 bg-background/85 px-4 backdrop-blur supports-[backdrop-filter]:bg-background/70 md:px-8">
      <div className="flex min-w-0 items-center gap-3 max-md:gap-1">
        {onBack && (
          <Button
            variant="ghost"
            size="icon"
            className="-ml-2 shrink-0"
            aria-label={tx("返回", "Back")}
            onClick={onBack}
          >
            <ChevronLeft className="h-6 w-6" />
          </Button>
        )}
        {onOpenNavigation && (
          <Button
            variant="ghost"
            size="icon"
            className="shrink-0 lg:hidden"
            aria-label={t("header.openNavigation")}
            onClick={onOpenNavigation}
          >
            <Menu className="h-5 w-5" />
          </Button>
        )}
        <PageHeader title={title} description={description} level="h1" />
      </div>
      <div className="flex items-center gap-1.5">
        {!hideHostSelector && <select
          aria-label={t("common.selectHost")}
          value={selectedHostId}
          onChange={(event) => setSelectedHostId(event.target.value)}
          className="hidden h-9 max-w-44 rounded-md border bg-background px-2 text-xs md:block"
        >
          <option value="">{t("common.selectHost")}</option>
          {hosts.data?.hosts.map((host) => (
            <option key={host.id} value={host.id}>
              {host.name || host.address}
            </option>
          ))}
        </select>}
        <button
          type="button"
          aria-label={t("header.search")}
          onClick={() => onNavigate("/search")}
          className="group mr-1 flex h-9 items-center gap-2 rounded-full border border-border/80 bg-card px-3 text-xs text-muted-foreground transition-colors hover:border-primary/40 hover:text-foreground lg:w-52"
        >
          <Search className="h-4 w-4 shrink-0" />
          <span className="hidden flex-1 text-left lg:inline">{t("header.search")}…</span>
          <kbd className="hidden rounded border border-border bg-muted px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground lg:inline">/</kbd>
        </button>
        <PreferenceEffects alerts={firingAlerts} onNavigate={onNavigate} />
        <Button
          variant="ghost"
          size="icon"
          className="relative"
          aria-label={firingAlerts.length ? tx("通知（{n} 条告警正在触发）", "Notifications ({n} alerts firing)", { n: firingAlerts.length }) : t("header.notifications")}
          title={firingAlerts.length ? tx("{n} 条告警正在触发", "{n} alerts firing", { n: firingAlerts.length }) : undefined}
          onClick={() => onNavigate("/notifications")}
        >
          <Bell className="h-4 w-4" />
          {firingAlerts.length > 0 && <span className="absolute right-1 top-1 grid h-4 min-w-4 place-items-center rounded-full bg-destructive px-1 text-[10px] font-semibold leading-none text-destructive-foreground">{firingAlerts.length > 99 ? "99+" : firingAlerts.length}</span>}
        </Button>
        {onToggleTasks && <Button data-testid="workbench-toggle-tasks" aria-pressed={tasksOpen} variant={tasksOpen ? "secondary" : "ghost"} size="icon" className="hidden sm:inline-flex" aria-label={t("nav.tasks.label")} title={t("nav.tasks.label")} onClick={onToggleTasks}><ListTodo className="h-4 w-4" /></Button>}
        <Button
          variant="ghost"
          size="icon"
          className="hidden sm:inline-flex"
          aria-label={
            theme === "light"
              ? t("header.switchToDark")
              : t("header.switchToLight")
          }
          onClick={toggleTheme}
        >
          {theme === "light" ? (
            <Moon className="h-4 w-4" />
          ) : (
            <Sun className="h-4 w-4" />
          )}
        </Button>
        <div className="ml-1 shrink-0">
          <Popover
            open={userMenuOpen}
            onOpenChange={setUserMenuOpen}
            className="w-64"
            trigger={
              <button
                type="button"
                aria-label={t("header.userMenu")}
                aria-expanded={userMenuOpen}
                onClick={() => setUserMenuOpen((value) => !value)}
                className="grid h-9 w-9 place-items-center rounded-full bg-primary text-xs font-semibold text-primary-foreground transition-opacity hover:opacity-90"
              >
                {initials(username)}
              </button>
            }
          >
            <div className="flex items-center gap-3 px-2.5 pb-2.5 pt-2">
              <span className="grid h-9 w-9 shrink-0 place-items-center rounded-full bg-primary text-xs font-semibold text-primary-foreground">{initials(username)}</span>
              <div className="min-w-0">
                <p className="truncate text-sm font-medium">{username}</p>
                <p className="mt-0.5 truncate text-xs text-muted-foreground">{role}</p>
              </div>
            </div>
            <MenuSeparator />
            <MenuItem icon={<UserRound />} onSelect={() => { setUserMenuOpen(false); onNavigate("/settings/account"); }}>
              {t("header.personalSettings")}
            </MenuItem>
            <MenuItem icon={theme === "light" ? <Moon /> : <Sun />} onSelect={toggleTheme}>
              {theme === "light" ? t("header.switchToDark") : t("header.switchToLight")}
            </MenuItem>
            <MenuItem icon={<Languages />} onSelect={() => setLanguage(language === "zh-CN" ? "en-US" : "zh-CN")} hint={language === "zh-CN" ? "EN" : "ZH"}>
              {language === "zh-CN" ? "English" : "中文"}
            </MenuItem>
            <MenuSeparator />
            <MenuItem icon={<LogOut />} href="/logout" destructive>
              {t("header.logout")}
            </MenuItem>
          </Popover>
        </div>
      </div>
    </header>
  );
}
