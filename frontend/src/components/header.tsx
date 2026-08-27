import { Bell, Moon, Search, Sun } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useTheme } from "@/themes/theme-provider";
import { useI18n } from "@/i18n";

export function Header({ title, description }: { title: string; description: string }) {
  const { theme, toggleTheme } = useTheme();
  const { t } = useI18n();
  return (
    <header className="flex min-h-20 items-center justify-between gap-4 border-b bg-background/80 px-5 backdrop-blur-xl md:px-8">
      <div>
        <p className="text-lg font-semibold tracking-tight">{title}</p>
        <p className="mt-0.5 text-sm text-muted-foreground">{description}</p>
      </div>
      <div className="flex items-center gap-2">
        <Button variant="ghost" size="icon" aria-label={t("header.search")}><Search className="h-4 w-4" /></Button>
        <Button variant="ghost" size="icon" aria-label={t("header.notifications")}><Bell className="h-4 w-4" /></Button>
        <Button variant="ghost" size="icon" aria-label={theme === "light" ? t("header.switchToDark") : t("header.switchToLight")} onClick={toggleTheme}>{theme === "light" ? <Moon className="h-4 w-4" /> : <Sun className="h-4 w-4" />}</Button>
        <div className="ml-2 grid h-9 w-9 place-items-center rounded-full bg-slate-900 text-xs font-semibold text-white dark:bg-white dark:text-slate-900">SP</div>
      </div>
    </header>
  );
}
