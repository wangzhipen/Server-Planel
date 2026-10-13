import { useEffect, useRef, type ReactNode } from "react";
import { cn } from "@/lib/utils";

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
    <button role="menuitem" type="button" disabled={disabled} onClick={onSelect} className={classes}>{body}</button>
  );
}

export function MenuSeparator() {
  return <div role="separator" className="my-1 h-px bg-border/70" />;
}

export function MenuLabel({ children }: { children: ReactNode }) {
  return <p className="px-2.5 pb-1 pt-1.5 text-[11px] font-medium text-muted-foreground">{children}</p>;
}
