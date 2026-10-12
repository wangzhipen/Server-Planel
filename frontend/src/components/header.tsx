import { useEffect, useState } from "react";
import { Bot, Bell, ListTodo, Menu, Moon, Search, Sun } from "lucide-react";
import { v8Api } from "@/api/v8";
import { setAsyncCacheNamespace, useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { Button } from "@/components/ui/button";
import { useTheme } from "@/themes/theme-provider";
import { useI18n } from "@/i18n";
import { PageHeader } from "@/components/page-header";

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
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "header-hosts" },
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
    document.title = hostLabel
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
  useEffect(() => {
    if (!userMenuOpen) return;
    const close = (event: KeyboardEvent) =>
      event.key === "Escape" && setUserMenuOpen(false);
    window.addEventListener("keydown", close);
    return () => window.removeEventListener("keydown", close);
  }, [userMenuOpen]);
  const currentUser = session.data?.user || {};
  const username = String(
    currentUser.username || currentUser.name || t("header.currentSession"),
  );
  const rawRole = String(currentUser.role || "");
  const role = rawRole === "admin" ? tx("管理员", "Administrator") : rawRole === "member" ? tx("运维成员", "Operator") : rawRole === "readonly" ? tx("只读", "Read-only") : rawRole || t("header.roleUnavailable");
  return (
    <header className="sticky top-0 z-40 flex min-h-[3.75rem] items-center justify-between gap-3 border-b border-border/70 bg-card/70 px-4 backdrop-blur-xl supports-[backdrop-filter]:bg-card/60 md:px-5">
      <div className="flex min-w-0 items-center gap-3">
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
          className="group mr-1 flex h-9 items-center gap-2 rounded-lg border border-input bg-background/70 px-2.5 text-xs text-muted-foreground shadow-elev1 transition-colors hover:border-primary/40 hover:text-foreground lg:w-56"
        >
          <Search className="h-4 w-4 shrink-0" />
          <span className="hidden flex-1 text-left lg:inline">{t("header.search")}…</span>
          <kbd className="hidden rounded border border-border bg-muted px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground lg:inline">/</kbd>
        </button>
        <Button
          variant="ghost"
          size="icon"
          aria-label={t("header.notifications")}
          onClick={() => onNavigate("/notifications")}
        >
          <Bell className="h-4 w-4" />
        </Button>
        {onToggleTasks && <Button data-testid="workbench-toggle-tasks" aria-pressed={tasksOpen} variant={tasksOpen ? "secondary" : "ghost"} size="icon" className="hidden sm:inline-flex" aria-label={t("nav.tasks.label")} title={t("nav.tasks.label")} onClick={onToggleTasks}><ListTodo className="h-4 w-4" /></Button>}
        {onToggleAI && <Button data-testid="workbench-toggle-ai" aria-pressed={aiOpen} variant={aiOpen ? "secondary" : "ghost"} size="icon" aria-label={t("ai.title")} title={t("ai.title")} onClick={onToggleAI}><Bot className="h-4 w-4" /></Button>}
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
        <select
          aria-label={t("header.language")}
          value={language}
          onChange={(event) =>
            setLanguage(event.target.value as "zh-CN" | "en-US")
          }
          className="hidden h-9 rounded-lg border bg-background/70 px-2 text-xs sm:block"
        >
          <option value="zh-CN">中文</option>
          <option value="en-US">EN</option>
        </select>
        <div className="relative ml-1 shrink-0 border-l border-border/70 pl-2 sm:ml-1.5 sm:pl-3">
          <button
            type="button"
            aria-label={t("header.userMenu")}
            aria-expanded={userMenuOpen}
            onClick={() => setUserMenuOpen((value) => !value)}
            className="brand-gradient grid h-9 w-9 place-items-center rounded-full text-xs font-semibold text-white shadow-[0_4px_12px_-4px_hsl(var(--primary)/0.7)] ring-2 ring-card transition-transform hover:scale-105"
          >
            {initials(username)}
          </button>
          {userMenuOpen && (
            <div className="absolute right-0 top-12 z-50 w-64 rounded-2xl border border-border/80 bg-card p-2 shadow-elev3">
              <div className="mb-1 flex items-center gap-3 rounded-xl bg-muted/60 p-3"><span className="brand-gradient grid h-9 w-9 shrink-0 place-items-center rounded-full text-xs font-semibold text-white">{initials(username)}</span><div className="min-w-0">
                <p className="text-sm font-medium">{username}</p>
                <p className="mt-0.5 truncate text-xs text-muted-foreground">
                  {t("header.role")}: {role}
                </p>
              </div></div>
              <div className="space-y-0.5">
                <button
                  type="button"
                  className="min-h-10 w-full rounded-lg px-3 text-left text-sm hover:bg-accent hover:text-accent-foreground"
                  onClick={() => {
                    setUserMenuOpen(false);
                    onNavigate("/settings/account");
                  }}
                >
                  {t("header.personalSettings")}
                </button>
                <button
                  type="button"
                  className="min-h-10 w-full rounded-lg px-3 text-left text-sm hover:bg-accent hover:text-accent-foreground"
                  onClick={toggleTheme}
                >
                  {theme === "light"
                    ? t("header.switchToDark")
                    : t("header.switchToLight")}
                </button>
                <a
                  className="flex min-h-10 items-center rounded-lg px-3 text-sm text-destructive hover:bg-destructive/10"
                  href="/logout"
                >
                  {t("header.logout")}
                </a>
              </div>
            </div>
          )}
        </div>
      </div>
    </header>
  );
}
