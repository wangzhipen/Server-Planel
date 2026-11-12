import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Check } from "lucide-react";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";

export type MenuEntry =
  | { separator: true }
  | { label: string; sub?: string; hint?: string; icon?: ReactNode; checked?: boolean; disabled?: boolean; danger?: boolean; onSelect: () => void };

/**
 * The client's menu: opens at a point, stays inside the window, closes on a
 * click elsewhere or Esc and follows the arrow keys the way a native menu does.
 */
export function Menu({ x, y, width = 232, entries, onClose, header }: { x: number; y: number; width?: number; entries: MenuEntry[]; onClose: () => void; header?: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState({ left: x, top: y, visible: false });
  useLayoutEffect(() => {
    const box = ref.current?.getBoundingClientRect();
    if (!box) return;
    setPosition({
      left: Math.max(6, Math.min(x, window.innerWidth - box.width - 6)),
      top: Math.max(6, Math.min(y, window.innerHeight - box.height - 6)),
      visible: true,
    });
  }, [x, y]);
  useEffect(() => {
    const items = () => Array.from(ref.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") || []);
    items()[0]?.focus({ preventScroll: true });
    const onPointer = (event: PointerEvent) => { if (!ref.current?.contains(event.target as Node)) onClose(); };
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); onClose(); return; }
      if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
      event.preventDefault();
      const list = items();
      const index = list.indexOf(document.activeElement as HTMLButtonElement);
      list[(index + (event.key === "ArrowDown" ? 1 : -1) + list.length) % list.length]?.focus();
    };
    window.addEventListener("pointerdown", onPointer, true);
    window.addEventListener("keydown", onKey, true);
    window.addEventListener("blur", onClose);
    return () => {
      window.removeEventListener("pointerdown", onPointer, true);
      window.removeEventListener("keydown", onKey, true);
      window.removeEventListener("blur", onClose);
    };
  }, [onClose]);
  return createPortal(
    <div ref={ref} role="menu" className="dt-menu" style={{ left: position.left, top: position.top, width, visibility: position.visible ? "visible" : "hidden" }}>
      {header}
      {entries.map((entry, index) => "separator" in entry
        ? <div key={index} role="separator" className="dt-menu-separator" />
        : (
          <PlainButton
            key={index}
            type="button"
            role="menuitem"
            disabled={entry.disabled}
            className={cn("dt-menu-item", entry.danger && "dt-menu-danger")}
            onClick={() => { onClose(); entry.onSelect(); }}
          >
            <span className="dt-menu-icon">{entry.checked ? <Check className="h-3.5 w-3.5" /> : entry.icon}</span>
            <span className="min-w-0 flex-1 truncate">
              {entry.label}
              {entry.sub && <span className="dt-menu-sub">{entry.sub}</span>}
            </span>
            {entry.hint && <span className="dt-menu-hint">{entry.hint}</span>}
          </PlainButton>
        ))}
    </div>,
    document.body,
  );
}
