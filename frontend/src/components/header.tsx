import { Suspense, lazy, useState } from "react";
import { Bell, ChevronLeft, Languages, ListTodo, LogOut, Menu, MonitorDown, Moon, Search, Sparkles, Sun, UserRound } from "lucide-react";
import { MenuItem, MenuSeparator, Popover } from "@/components/ui/popover";
import { initials, useShellSession } from "@/hooks/use-shell-session";
import { useAppStore } from "@/stores/app-store";
import { Button } from "@/components/ui/button";
import { useTheme } from "@/themes/theme-provider";
import { useI18n } from "@/i18n";
import "@/i18n/pages/install-client";
import { isDesktop } from "@/lib/desktop";
import { OFFLINE_PACKAGE_PATH, useOfflinePackage } from "@/lib/desktop-offline";
import { PageHeader } from "@/components/page-header";
// The inbox and preference effects load right after the first page.
const PreferenceEffectsHost = lazy(() => import("@/components/preference-effects").then((module) => ({ default: module.HeaderPreferenceEffects })));
const InboxBell = lazy(() => import("@/components/inbox-bell").then((module) => ({ default: module.InboxBell })));
const InstallClientDialog = lazy(() => import("@/components/install-client-dialog").then((module) => ({ default: module.InstallClientDialog })));
import { HelpButton } from "@/components/help-drawer";
import { openGuideTour } from "@/lib/guide-events";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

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
  actionsSlot,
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
  /** Receives the element the shown page puts its own actions in. */
  actionsSlot?: (node: HTMLDivElement | null) => void;
}) {
  const { theme, toggleTheme } = useTheme();
  const { language, setLanguage, t, tx } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const [userMenuOpen, setUserMenuOpen] = useState(false);
  // Asked when the menu first opens; the answer is kept for the session.
  const offlinePackage = useOfflinePackage(userMenuOpen && !isDesktop());
  const [installOpen, setInstallOpen] = useState(false);
  const { hosts, username, role } = useShellSession(title, onNavigate);
  return (
    <>
    {hosts.error && !hosts.data ? <div role="alert" className="bg-destructive/10 px-4 py-1.5 text-center text-xs text-destructive">{tx("主机列表读取失败，各页的主机下拉框可能是空的，这不代表没有主机；请刷新页面重试。", "The host list could not be read, so host menus may look empty even though hosts exist; refresh to retry.")}</div> : null}
    <header data-workbench-header className="sticky top-0 z-40 flex h-14 shrink-0 items-center justify-between gap-3 bg-background/85 px-4 backdrop-blur supports-[backdrop-filter]:bg-background/70 md:px-8">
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
        {actionsSlot && <div ref={actionsSlot} className="page-bar-slot" />}
        {!hideHostSelector && <Select
          aria-label={t("common.selectHost")}
          value={selectedHostId}
          onChange={(event) => setSelectedHostId(event.target.value)}
          className="header-host-select hidden h-9 max-w-44 rounded-md border bg-background px-2 text-xs md:block"
        >
          <option value="">{t("common.selectHost")}</option>
          {hosts.data?.hosts.map((host) => (
            <option key={host.id} value={host.id}>
              {host.name || host.address}
            </option>
          ))}
        </Select>}
        <PlainButton
          type="button"
          aria-label={t("header.search")}
          onClick={() => onNavigate("/search")}
          className="header-search group mr-1 flex h-9 items-center gap-2 rounded-full border border-border/80 bg-card px-3 text-xs text-muted-foreground transition-colors hover:border-primary/40 hover:text-foreground lg:w-52"
        >
          <Search className="h-4 w-4 shrink-0" />
          <span className="hidden flex-1 text-left lg:inline">{t("header.search")}…</span>
          <kbd className="hidden rounded border border-border bg-muted px-1.5 py-0.5 text-micro font-medium text-muted-foreground lg:inline">/</kbd>
        </PlainButton>
        <Suspense fallback={null}><PreferenceEffectsHost onNavigate={onNavigate} /></Suspense>
        {!isDesktop() && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="header-install hidden h-9 gap-1.5 sm:inline-flex"
            aria-label={t("installClient.button")}
            title={t("installClient.button")}
            onClick={() => setInstallOpen(true)}
          >
            <MonitorDown className="h-4 w-4 text-primary" />
            <span className="hidden xl:inline">{t("installClient.button")}</span>
          </Button>
        )}
        <Suspense fallback={<span aria-hidden className="inline-block h-9 w-9" />}><InboxBell onNavigate={onNavigate} /></Suspense>
        <HelpButton />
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
              <PlainButton
                type="button"
                aria-label={t("header.userMenu")}
                aria-expanded={userMenuOpen}
                onClick={() => setUserMenuOpen((value) => !value)}
                className="grid h-9 w-9 place-items-center rounded-full bg-primary text-xs font-semibold text-primary-foreground transition-opacity hover:opacity-90"
              >
                {initials(username)}
              </PlainButton>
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
            <MenuItem icon={<Sparkles />} onSelect={() => { setUserMenuOpen(false); openGuideTour(); }}>
              {t("header.guide")}
            </MenuItem>
            <MenuItem icon={theme === "light" ? <Moon /> : <Sun />} onSelect={toggleTheme}>
              {theme === "light" ? t("header.switchToDark") : t("header.switchToLight")}
            </MenuItem>
            <MenuItem icon={<Languages />} onSelect={() => setLanguage(language === "zh-CN" ? "en-US" : "zh-CN")} hint={language === "zh-CN" ? "EN" : "ZH"}>
              {language === "zh-CN" ? "English" : "中文"}
            </MenuItem>
            {!isDesktop() && <MenuItem icon={<MonitorDown />} href="/desktop/ServerPanel.exe">{tx("下载 Windows 客户端", "Download Windows client")}</MenuItem>}
            {!isDesktop() && offlinePackage && <MenuItem icon={<MonitorDown />} href={OFFLINE_PACKAGE_PATH}>{tx("下载离线安装包（含 QEMU）", "Download offline package (with QEMU)")}</MenuItem>}
            <MenuSeparator />
            <MenuItem icon={<LogOut />} href="/logout" destructive>
              {t("header.logout")}
            </MenuItem>
          </Popover>
        </div>
      </div>
    </header>
    {installOpen && (
      <Suspense fallback={null}>
        <InstallClientDialog open={installOpen} onOpenChange={setInstallOpen} />
      </Suspense>
    )}
    </>
  );
}
