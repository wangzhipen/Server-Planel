import { forwardRef, type ButtonHTMLAttributes, type HTMLAttributes, type KeyboardEvent } from "react";
import { cn } from "@/lib/utils";
import { moveIndex } from "./keyboard";

/** A row of tabs that switch the view inside a card or dialog, for tabs whose
 * panels are plain conditionals (with TabsContent panels, use Tabs). The main
 * views of a whole page are ModuleTabs. Left and right arrows move and choose. */
export function TabBar({ className, onKeyDown, ...props }: HTMLAttributes<HTMLDivElement>) {
  const move = (event: KeyboardEvent<HTMLDivElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented) return;
    const tabs = Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="tab"]'));
    const key = event.key === "ArrowRight" ? "ArrowDown" : event.key === "ArrowLeft" ? "ArrowUp" : event.key === "Home" || event.key === "End" ? event.key : "";
    const next = key ? moveIndex(key, tabs.indexOf(document.activeElement as HTMLButtonElement), tabs.map((tab) => !tab.disabled)) : null;
    if (next === null) return;
    event.preventDefault();
    tabs[next]?.focus();
    tabs[next]?.click();
  };
  return <div role="tablist" onKeyDown={move} className={cn("no-scrollbar inline-flex max-w-full gap-0.5 overflow-x-auto rounded-lg bg-muted p-0.5", className)} {...props} />;
}

export const TabBarItem = forwardRef<HTMLButtonElement, ButtonHTMLAttributes<HTMLButtonElement> & { active?: boolean }>(({ active = false, className, ...props }, ref) => (
  <button
    ref={ref}
    type="button"
    role="tab"
    aria-selected={active}
    className={cn(
      "inline-flex h-8 min-h-0 shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-md px-3 text-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring disabled:opacity-50",
      active ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground",
      className,
    )}
    {...props}
  />
));
TabBarItem.displayName = "TabBarItem";
