import { useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

const OPEN_DELAY = 350;
const CLOSE_DELAY = 150;

/** A small card that opens while the pointer rests on an element or it has
 * keyboard focus, and stays open while the pointer is on the card. */
export function useHoverCard<E extends HTMLElement>() {
  const trigger = useRef<E>(null);
  const timer = useRef<number | undefined>(undefined);
  const [anchor, setAnchor] = useState<DOMRect | null>(null);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  useEffect(() => {
    if (!anchor) return;
    const onKey = (event: KeyboardEvent) => { if (event.key === "Escape") setAnchor(null); };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [anchor]);
  const keep = () => window.clearTimeout(timer.current);
  const close = () => { keep(); setAnchor(null); };
  const show = () => {
    keep();
    // A modal dialog blocks the page around it, so there the name is just a name.
    if (trigger.current?.closest("[role=dialog]")) return;
    timer.current = window.setTimeout(() => setAnchor(trigger.current?.getBoundingClientRect() ?? null), OPEN_DELAY);
  };
  const hide = () => { keep(); timer.current = window.setTimeout(() => setAnchor(null), CLOSE_DELAY); };
  return { trigger, anchor, close, keep, hide, events: { onMouseEnter: show, onMouseLeave: hide, onFocus: show, onBlur: hide } };
}

/** The card itself, below its anchor or above it when there is no room. */
export function HoverCard({ anchor, label, onEnter, onLeave, height = 180, children }: { anchor: DOMRect; label: string; onEnter: () => void; onLeave: () => void; height?: number; children: ReactNode }) {
  const width = 260;
  const left = Math.max(8, Math.min(anchor.left, window.innerWidth - width - 8));
  const below = anchor.bottom + 6 + height < window.innerHeight;
  const style = below ? { left, top: anchor.bottom + 6, width } : { left, bottom: window.innerHeight - anchor.top + 6, width };
  return createPortal(
    // A click in the card must not count as one on the row it came from.
    <div role="dialog" aria-label={label} className="fixed z-[80] rounded-xl border bg-card p-3 text-left text-sm text-foreground shadow-elev3" style={style} onMouseEnter={onEnter} onMouseLeave={onLeave} onClick={(event) => event.stopPropagation()}>{children}</div>,
    document.body,
  );
}
