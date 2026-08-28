import { useEffect } from "react";
import { Bell, Moon, Search, Sun } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useAppStore } from "@/stores/app-store";
import { Button } from "@/components/ui/button";
import { useTheme } from "@/themes/theme-provider";
import { useI18n } from "@/i18n";

export function Header({ title, description, onNavigate }: { title: string; description: string; onNavigate: (path: string) => void }) {
  const { theme, toggleTheme } = useTheme();
  const { language, setLanguage, t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useAsync(v8Api.listHosts, []);
  useEffect(() => { if (!selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id); }, [hosts.data, selectedHostId, setSelectedHostId]);
  return (
    <header className="flex min-h-20 items-center justify-between gap-4 border-b bg-background/80 px-5 backdrop-blur-xl md:px-8">
      <div>
        <p className="text-lg font-semibold tracking-tight">{title}</p>
        <p className="mt-0.5 text-sm text-muted-foreground">{description}</p>
      </div>
      <div className="flex items-center gap-2">
        <select aria-label={t("common.selectHost")} value={selectedHostId} onChange={(event) => setSelectedHostId(event.target.value)} className="hidden h-9 max-w-44 rounded-md border bg-background px-2 text-xs md:block"><option value="">{t("common.selectHost")}</option>{hosts.data?.hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</select>
        <Button variant="ghost" size="icon" aria-label={t("header.search")} onClick={() => onNavigate("/hosts")}><Search className="h-4 w-4" /></Button>
        <Button variant="ghost" size="icon" aria-label={t("header.notifications")} onClick={() => onNavigate("/tasks")}><Bell className="h-4 w-4" /></Button>
        <Button variant="ghost" size="icon" aria-label={theme === "light" ? t("header.switchToDark") : t("header.switchToLight")} onClick={toggleTheme}>{theme === "light" ? <Moon className="h-4 w-4" /> : <Sun className="h-4 w-4" />}</Button>
        <select aria-label={t("header.language")} value={language} onChange={(event) => setLanguage(event.target.value as "zh-CN" | "en-US")} className="hidden h-9 rounded-md border bg-background px-2 text-xs sm:block"><option value="zh-CN">中文</option><option value="en-US">EN</option></select>
        <button type="button" aria-label={t("header.userMenu")} onClick={() => onNavigate("/settings")} className="ml-2 grid h-9 w-9 place-items-center rounded-full bg-slate-900 text-xs font-semibold text-white dark:bg-white dark:text-slate-900">SP</button>
      </div>
    </header>
  );
}
