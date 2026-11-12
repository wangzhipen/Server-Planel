import { Children, isValidElement, type ReactNode } from "react";
import { PageBarActions } from "@/components/page-bar-actions";
import { cn } from "@/lib/utils";

/**
 * A page's actions in the title bar (delivery plan 3.5): everyday and
 * secondary actions first, the page's one main action ("New site", "Add
 * host") last, on the right, where the eye ends. In the workbench they sit
 * in the title bar beside the page name; elsewhere they stay inline.
 */
export function PageActions({ primary, children, className }: {
  /** The main action, usually a default (filled) Button. */
  primary?: ReactNode;
  /** Refresh, export and other secondary actions, as outline or ghost buttons. */
  children?: ReactNode;
  className?: string;
}) {
  // toArray already drops null, undefined and booleans.
  const secondary = Children.toArray(children).filter((child) => isValidElement(child) || typeof child === "string");
  if (!secondary.length && !primary) return null;
  return (
    <PageBarActions className={cn("flex flex-wrap items-center gap-2", className)}>
      {secondary}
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
