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
  const { language, setLanguage, t } = useI18n();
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
    const hostLabel = selectedHost?.name || selectedHost?.address;
    document.title = hostLabel
      ? `${title} · ${hostLabel} · ${t("app.brand")}`
      : `${title} · ${t("app.brand")}`;
  }, [selectedHost?.address, selectedHost?.name, t, title]);
  useEffect(() => {
    if (!selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, selectedHostId, setSelectedHostId]);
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
  const role = String(currentUser.role || t("header.roleUnavailable"));
  return (
    <header className="sticky top-0 z-40 flex min-h-16 items-center justify-between gap-3 border-b bg-background/90 px-4 backdrop-blur-xl md:px-5">
      <div className="flex min-w-0 items-center gap-3">
        {onOpenNavigation && (
          <Button
            variant="ghost"
            size="icon"
            className="lg:hidden"
            aria-label={t("header.openNavigation")}
            onClick={onOpenNavigation}
          >
            <Menu className="h-5 w-5" />
          </Button>
        )}
        <PageHeader title={title} description={description} level="h1" />
      </div>
      <div className="flex items-center gap-2">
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
        <Button
          variant="ghost"
          size="icon"
          aria-label={t("header.search")}
          onClick={() => onNavigate("/search")}
        >
          <Search className="h-4 w-4" />
        </Button>
        <Button
          variant="ghost"
          size="icon"
          aria-label={t("header.notifications")}
          onClick={() => onNavigate("/notifications")}
        >
          <Bell className="h-4 w-4" />
        </Button>
        {onToggleTasks && <Button data-testid="workbench-toggle-tasks" aria-pressed={tasksOpen} variant={tasksOpen ? "secondary" : "ghost"} size="icon" aria-label={t("nav.tasks.label")} title={t("nav.tasks.label")} onClick={onToggleTasks}><ListTodo className="h-4 w-4" /></Button>}
        {onToggleAI && <Button data-testid="workbench-toggle-ai" aria-pressed={aiOpen} variant={aiOpen ? "secondary" : "ghost"} size="icon" aria-label={t("ai.title")} title={t("ai.title")} onClick={onToggleAI}><Bot className="h-4 w-4" /></Button>}
        <Button
          variant="ghost"
          size="icon"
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
          className="hidden h-9 rounded-md border bg-background px-2 text-xs sm:block"
        >
          <option value="zh-CN">中文</option>
          <option value="en-US">EN</option>
        </select>
        <div className="relative ml-2">
          <button
            type="button"
            aria-label={t("header.userMenu")}
            aria-expanded={userMenuOpen}
            onClick={() => setUserMenuOpen((value) => !value)}
            className="grid h-9 w-9 place-items-center rounded-full bg-slate-900 text-xs font-semibold text-white dark:bg-white dark:text-slate-900"
          >
            {initials(username)}
          </button>
          {userMenuOpen && (
            <div className="absolute right-0 top-11 z-50 w-64 rounded-xl border bg-card p-3 shadow-xl">
              <div className="border-b pb-3">
                <p className="text-sm font-medium">{username}</p>
                <p className="mt-1 text-xs text-muted-foreground">
                  {t("header.role")}: {role}
                </p>
              </div>
              <div className="space-y-1 pt-2">
                <button
                  type="button"
                  className="min-h-11 w-full rounded-md px-3 text-left text-sm hover:bg-muted"
                  onClick={() => {
                    setUserMenuOpen(false);
                    onNavigate("/settings");
                  }}
                >
                  {t("header.personalSettings")}
                </button>
                <button
                  type="button"
                  className="min-h-11 w-full rounded-md px-3 text-left text-sm hover:bg-muted"
                  onClick={toggleTheme}
                >
                  {theme === "light"
                    ? t("header.switchToDark")
                    : t("header.switchToLight")}
                </button>
                <a
                  className="flex min-h-11 items-center rounded-md px-3 text-sm text-red-600 hover:bg-red-50 dark:hover:bg-red-950/30"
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
