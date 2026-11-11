import { cloneElement, isValidElement, useEffect, useId, useRef, useState, type ReactElement, type ReactNode } from "react";
import { cn } from "@/lib/utils";

/** A short explanation shown while the pointer is over the element or it
 * has keyboard focus; Escape hides it. The text is also the element's
 * description for screen readers. Not for anything the user must read to
 * finish a task: put that on the page. */
export function Tooltip({ content, children, side = "top", delay = 400, className }: {
  content: ReactNode;
  /** One element that can take focus (a button, a link, an input). */
  children: ReactElement<Record<string, unknown>>;
  side?: "top" | "bottom";
  delay?: number;
  className?: string;
}) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => { if (event.key === "Escape") setOpen(false); };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open]);
  if (!content || !isValidElement(children)) return children;
  const show = (now: boolean) => {
    window.clearTimeout(timer.current);
    if (now) setOpen(true);
    else timer.current = window.setTimeout(() => setOpen(true), delay);
  };
  const hide = () => { window.clearTimeout(timer.current); setOpen(false); };
  const describedBy = [children.props["aria-describedby"], id].filter(Boolean).join(" ");
  return (
    <span className="relative inline-flex" onPointerEnter={() => show(false)} onPointerLeave={hide} onFocus={() => show(true)} onBlur={hide}>
      {cloneElement(children, { "aria-describedby": describedBy })}
      <span
        id={id}
        role="tooltip"
        hidden={!open}
        className={cn(
          "pointer-events-none absolute left-1/2 z-50 w-max max-w-xs -translate-x-1/2 rounded-md bg-foreground px-2 py-1 text-xs text-background shadow-elev2",
          side === "top" ? "bottom-[calc(100%+0.375rem)]" : "top-[calc(100%+0.375rem)]",
          className,
        )}
      >
        {content}
      </span>
    </span>
  );
}
