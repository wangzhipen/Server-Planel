import { forwardRef, useMemo, useRef, type ButtonHTMLAttributes, type ReactNode, type RefObject } from "react";
import { useSlidingIndicator } from "@/lib/use-sliding-indicator";
import { cn } from "@/lib/utils";

/** The row an underline sits in, read through the underline itself. The row's
 * own ref is not set yet when a child's layout effect runs, so a ref to the row
 * would find nothing on first paint and the underline would never show. */
export function rowOf(underline: RefObject<HTMLElement | null>): RefObject<HTMLElement | null> {
  return { get current() { return underline.current?.parentElement ?? null; } };
}

/** The current tab's underline as one line that slides to the tab you pick.
 * Put it first inside a positioned row of NavTab with the nav-sliding class. */
export function NavUnderline() {
  const own = useRef<HTMLSpanElement | null>(null);
  const row = useMemo(() => rowOf(own), []);
  const style = useSlidingIndicator(row, '[aria-current="page"]', null);
  return <span ref={own} aria-hidden="true" className="nav-underline" style={style} />;
}

/** A row of underlined tabs that switch the page or module shown (not a
 * tab panel inside a card: that is Tabs). The current one is announced as
 * the current page. */
export function NavTabs({ label, children, className }: { label: string; children: ReactNode; className?: string }) {
  return <nav aria-label={label} className={cn("nav-sliding relative flex min-w-0 gap-5 overflow-x-auto [scrollbar-width:none]", className)}><NavUnderline />{children}</nav>;
}

export const NavTab = forwardRef<HTMLButtonElement, ButtonHTMLAttributes<HTMLButtonElement> & { active?: boolean }>(({ active = false, className, children, ...props }, ref) => (
  <button
    ref={ref}
    type="button"
    aria-current={active ? "page" : undefined}
    className={cn(
      "-mb-px h-10 shrink-0 whitespace-nowrap border-b-2 text-body-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-40",
      active ? "border-primary font-semibold text-foreground" : "border-transparent text-muted-foreground hover:text-foreground",
      className,
    )}
    {...props}
  >
    {children}
  </button>
));
NavTab.displayName = "NavTab";

/** A card-sized button that leads somewhere: an icon, a title and a line of
 * description. For grids of entry points ("Services", "Cron", "Ports"). */
export const TileButton = forwardRef<HTMLButtonElement, ButtonHTMLAttributes<HTMLButtonElement>>(({ className, children, ...props }, ref) => (
  <button
    ref={ref}
    type="button"
    className={cn("group rounded-xl border p-4 text-left transition hover:border-primary/50 hover:bg-muted/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50", className)}
    {...props}
  >
    {children}
  </button>
));
TileButton.displayName = "TileButton";
