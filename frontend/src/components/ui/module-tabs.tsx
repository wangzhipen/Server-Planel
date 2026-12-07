import { ChevronDown } from "lucide-react";
import type { ReactNode } from "react";
import "@/i18n/pages/module-tabs";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { useNarrowScreen } from "@/lib/use-narrow-screen";
import { DropdownMenu } from "./dropdown-menu";
import { NavTab, NavTabs } from "./nav-tabs";

export type ModuleTab<T extends string> = { value: T; label: string; badge?: ReactNode };

/** What stays in the row and what goes into "More": the first max tabs, where
 * the chosen one takes the last place if it would otherwise be in the menu. */
export function splitTabs<T extends string>(items: ModuleTab<T>[], value: T, max: number): [ModuleTab<T>[], ModuleTab<T>[]] {
  if (items.length <= max) return [items, []];
  const row = items.slice(0, max);
  const chosen = items.slice(max).find((item) => item.value === value);
  if (chosen) row[max - 1] = chosen;
  return [row, items.filter((item) => !row.includes(item))];
}

/** Rough width of a tab at text-sm: wide (CJK) characters about 14px,
 * others about 7.5px, plus the tab's padding and the gap. */
const tabWidth = (label: string) => [...label].reduce((sum, char) => sum + (char.charCodeAt(0) > 0x2e7f ? 14 : 7.5), 0) + 28;

/** How many tabs a phone row holds: at most four, and fewer when the labels
 * are long, so the row never scrolls and hides the current tab. About 320px
 * are free beside "More" on a 390px phone. */
export function phoneTabCount<T extends string>(items: ModuleTab<T>[], value: T, max: number, room = 320): number {
  let count = Math.min(max, 4);
  while (count > 1) {
    const [row, rest] = splitTabs(items, value, count);
    if (row.reduce((sum, item) => sum + tabWidth(item.label), 0) <= (rest.length ? room : room + 46)) break;
    count -= 1;
  }
  return count;
}

/** The main views of a module, at the top of its page: one underlined row,
 * the same in every module. More than `max` tabs go into a "More" menu. */
export function ModuleTabs<T extends string>({ label, value, onValueChange, items, max = 7, className }: {
  label: string;
  value: T;
  onValueChange: (value: T) => void;
  items: ModuleTab<T>[];
  max?: number;
  className?: string;
}) {
  const { t } = useI18n();
  // A phone row fits about four short tabs before "More"; past that the row
  // scrolls, cuts the last label in half and can hide the current tab.
  const narrow = useNarrowScreen();
  const [row, rest] = splitTabs(items, value, narrow ? phoneTabCount(items, value, max) : max);
  return (
    <div className={cn("flex min-w-0 items-center border-b", className)}>
      <NavTabs label={label} className="gap-1">
        {row.map((item) => (
          <NavTab key={item.value} active={item.value === value} onClick={() => onValueChange(item.value)} className="px-3 text-sm">
            {item.label}{item.badge}
          </NavTab>
        ))}
      </NavTabs>
      {rest.length > 0 && (
        <span className="shrink-0 text-muted-foreground">
          <DropdownMenu
            label={t("moduleTabs.more")}
            trigger={<>{t("moduleTabs.more")}<ChevronDown className="h-3.5 w-3.5" aria-hidden="true" /></>}
            items={rest.map((item) => ({ label: item.label, hint: item.badge, onSelect: () => onValueChange(item.value) }))}
          />
        </span>
      )}
    </div>
  );
}
