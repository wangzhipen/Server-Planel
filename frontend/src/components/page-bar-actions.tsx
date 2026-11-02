import { createContext, useContext, type ReactNode } from "react";
import { createPortal } from "react-dom";

/**
 * Where a page's everyday actions (host picker, refresh, "new …") go. The
 * workbench (desktop client and web) hands each tab its title bar while the
 * tab is the one shown, so the actions sit beside the title instead of on a
 * row of their own; a hidden tab gets null. Without a provider (phones,
 * embedded views) they stay inline.
 */
export const PageBarSlotContext = createContext<HTMLElement | null | undefined>(undefined);

export function PageBarActions({ children, className = "flex flex-wrap gap-2" }: { children: ReactNode; className?: string }) {
  const slot = useContext(PageBarSlotContext);
  if (slot === undefined) return <div className={className}>{children}</div>;
  if (!slot) return null;
  return createPortal(<div className="page-bar-actions">{children}</div>, slot);
}
