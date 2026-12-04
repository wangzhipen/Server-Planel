import { useContext, useState } from "react";
import { useNarrowScreen } from "@/lib/use-narrow-screen";
import { MoreHorizontal } from "lucide-react";
import "@/i18n/pages/module-tabs";
import { Button } from "@/components/ui/button";
import { Popover } from "@/components/ui/popover";
import { PageBarSlotContext } from "@/components/page-bar-actions";
import { useI18n } from "@/i18n";
import { Children, isValidElement, type ReactNode } from "react";
import { PageBarActions } from "@/components/page-bar-actions";
import { cn } from "@/lib/utils";

/** Secondary actions past the first few, behind one button. */
function MoreActions({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      className="p-1.5"
      trigger={<Button variant="outline" size="icon" aria-label={t("moduleTabs.moreActions")} title={t("moduleTabs.moreActions")} aria-haspopup="true" aria-expanded={open} onClick={() => setOpen(!open)}><MoreHorizontal className="h-4 w-4" /></Button>}
    >
      <div className="flex flex-col gap-1 [&_button]:justify-start" onClick={() => setOpen(false)}>{children}</div>
    </Popover>
  );
}

/**
 * A page's actions in the title bar (delivery plan 3.5): everyday and
 * secondary actions first, the page's one main action ("New site", "Add
 * host") last, on the right, where the eye ends. In the workbench they sit
 * in the title bar beside the page name, and of four or more secondary
 * actions only the first two stay there, so the name keeps its room;
 * elsewhere they stay inline.
 */
export function PageActions({ primary, children, className }: {
  /** The main action, usually a default (filled) Button. */
  primary?: ReactNode;
  /** Refresh, export and other secondary actions, as outline or ghost buttons. */
  children?: ReactNode;
  className?: string;
}) {
  const inBar = useContext(PageBarSlotContext) !== undefined;
  // toArray already drops null, undefined and booleans.
  const secondary = Children.toArray(children).filter((child) => isValidElement(child) || typeof child === "string");
  if (!secondary.length && !primary) return null;
  // A phone has no title bar to hold them: past two secondary actions the
  // rest fold into "More", so the row stays one line instead of 3 + 2.
  const narrow = useNarrowScreen();
  const shown = inBar && secondary.length > 3 ? secondary.slice(0, 2) : !inBar && narrow && secondary.length > 2 ? secondary.slice(0, 1) : secondary;
  const rest = secondary.slice(shown.length);
  return (
    <PageBarActions className={cn("flex flex-wrap items-center gap-2", className)}>
      {shown}
      {rest.length > 0 && <MoreActions>{rest}</MoreActions>}
      {primary}
    </PageBarActions>
  );
}

/**
 * The filters of a list, always in the same place: right under the page's
 * title bar, staying in view while the list scrolls (on wide screens). Put
 * choices and the time range first, the search box after them, and switches
 * (include system events…) in `end`.
 */
export function FilterBar({ children, search, end, label, className }: {
  children?: ReactNode;
  /** The search box; it takes the remaining width. */
  search?: ReactNode;
  /** Small switches or a count, at the right end. */
  end?: ReactNode;
  /** The group's accessible name, such as "Filters". */
  label?: string;
  className?: string;
}) {
  return (
    <div role="search" aria-label={label} className={cn("page-filter-bar flex flex-wrap items-center gap-2", className)}>
      {children}
      {search && <div className="min-w-[12rem] flex-1">{search}</div>}
      {end && <div className="ml-auto flex flex-wrap items-center gap-3">{end}</div>}
    </div>
  );
}
