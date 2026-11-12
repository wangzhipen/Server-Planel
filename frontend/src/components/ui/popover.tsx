import { useEffect, useLayoutEffect, useRef, type ReactNode } from "react";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";

/** A small anchored panel: closes on an outside click or Escape. Used for the
 * user menu, the AI model picker and other lightweight menus so they share one
 * look (card surface, rounded-2xl, elev3 shadow). */
export function Popover({
  open,
  onOpenChange,
  trigger,
  children,
  align = "end",
  side = "bottom",
  className,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  trigger: ReactNode;
  children: ReactNode;
  align?: "start" | "end";
  side?: "top" | "bottom";
  className?: string;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  // Keep the panel inside the viewport and any scrolling or clipping parent,
  // such as the floating assistant window.
  useLayoutEffect(() => {
    const panel = panelRef.current;
    if (!open || !panel) return;
    let left = 0;
    let right = window.innerWidth;
    let top = 0;
    let bottom = window.innerHeight;
    for (let parent = panel.parentElement; parent; parent = parent.parentElement) {
      const style = window.getComputedStyle(parent);
      if (style.overflowX === "visible" && style.overflowY === "visible") continue;
      const box = parent.getBoundingClientRect();
      left = Math.max(left, box.left);
      right = Math.min(right, box.right);
      top = Math.max(top, box.top);
      bottom = Math.min(bottom, box.bottom);
    }
    const margin = 8;
    panel.style.translate = "";
    panel.style.maxHeight = "";
    const rect = panel.getBoundingClientRect();
    const shift = rect.right > right - margin ? right - margin - rect.right : rect.left < left + margin ? left + margin - rect.left : 0;
    if (shift) panel.style.translate = `${Math.round(shift)}px 0`;
    const room = side === "top" ? rect.bottom - top - margin : bottom - rect.top - margin;
    if (rect.height > room && room > 0) {
      panel.style.maxHeight = `${Math.round(room)}px`;
      panel.style.overflowY = "auto";
    }
  }, [open, side]);
  useEffect(() => {
    if (!open) return;
    const onPointer = (event: MouseEvent) => {
      if (ref.current && !ref.current.contains(event.target as Node)) onOpenChange(false);
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") onOpenChange(false);
    };
    document.addEventListener("mousedown", onPointer);
    window.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onPointer);
      window.removeEventListener("keydown", onKey);
    };
  }, [open, onOpenChange]);
  return (
    <div ref={ref} className="relative">
      {trigger}
      {open && (
        <div
          ref={panelRef}
          role="menu"
          className={cn(
            "absolute z-50 min-w-[14rem] rounded-2xl border border-border/80 bg-card p-1.5 shadow-elev3 animate-in fade-in-0 zoom-in-95",
            align === "end" ? "right-0" : "left-0",
            side === "bottom" ? "top-[calc(100%+0.5rem)]" : "bottom-[calc(100%+0.5rem)]",
            className,
          )}
        >
          {children}
        </div>
      )}
    </div>
  );
}

export function MenuItem({
  icon,
  children,
  hint,
  onSelect,
  href,
  destructive = false,
  active = false,
  disabled = false,
}: {
  icon?: ReactNode;
  children: ReactNode;
  hint?: ReactNode;
  onSelect?: () => void;
  href?: string;
  destructive?: boolean;
  active?: boolean;
  disabled?: boolean;
}) {
  const classes = cn(
    "flex min-h-9 w-full items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors disabled:pointer-events-none disabled:opacity-50",
    destructive ? "text-destructive hover:bg-destructive/10" : active ? "bg-primary/10 text-foreground" : "hover:bg-muted",
  );
  const body = (
    <>
      {icon && <span className={cn("grid h-4 w-4 shrink-0 place-items-center [&>svg]:h-4 [&>svg]:w-4", destructive ? "" : "text-muted-foreground")}>{icon}</span>}
      <span className="min-w-0 flex-1 truncate">{children}</span>
      {hint && <span className="shrink-0 text-xs text-muted-foreground">{hint}</span>}
    </>
  );
  return href ? (
    <a role="menuitem" href={href} className={classes}>{body}</a>
  ) : (
    <PlainButton role="menuitem" type="button" disabled={disabled} onClick={onSelect} className={classes}>{body}</PlainButton>
  );
}

export function MenuSeparator() {
  return <div role="separator" className="my-1 h-px bg-border/70" />;
}

export function MenuLabel({ children }: { children: ReactNode }) {
  return <p className="px-2.5 pb-1 pt-1.5 text-micro font-medium text-muted-foreground">{children}</p>;
}
