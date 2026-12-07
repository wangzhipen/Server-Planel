// A right-click menu at the pointer, for the editor's tabs and the file tree,
// as desktop editors have. Arrows move, Enter runs, Escape or a click
// elsewhere closes.
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { MenuItem, MenuSeparator } from "@/components/ui/popover";
import { moveIndex } from "@/components/ui/keyboard";
import type { DropdownItem } from "@/components/ui/dropdown-menu";

type MenuState = { x: number; y: number; items: DropdownItem[] } | null;

export function useContextMenu(): [(event: MouseEvent, items: DropdownItem[]) => void, ReactNode] {
  const [state, setState] = useState<MenuState>(null);
  const panel = useRef<HTMLDivElement>(null);
  const [place, setPlace] = useState<{ left: number; top: number } | null>(null);
  const open = useCallback((event: MouseEvent, items: DropdownItem[]) => {
    event.preventDefault();
    event.stopPropagation();
    setPlace(null);
    setState({ x: event.clientX, y: event.clientY, items });
  }, []);
  const close = useCallback(() => setState(null), []);

  // Kept inside the window.
  useLayoutEffect(() => {
    if (!state || !panel.current) return;
    const box = panel.current.getBoundingClientRect();
    setPlace({ left: Math.max(4, Math.min(state.x, window.innerWidth - box.width - 4)), top: Math.max(4, Math.min(state.y, window.innerHeight - box.height - 4)) });
    panel.current.querySelector<HTMLElement>('[role="menuitem"]:not([disabled])')?.focus();
  }, [state]);

  useEffect(() => {
    if (!state) return;
    const away = (event: Event) => { if (!panel.current?.contains(event.target as Node)) close(); };
    window.addEventListener("mousedown", away, true);
    window.addEventListener("blur", close);
    window.addEventListener("resize", close);
    window.addEventListener("wheel", close, { passive: true });
    return () => {
      window.removeEventListener("mousedown", away, true);
      window.removeEventListener("blur", close);
      window.removeEventListener("resize", close);
      window.removeEventListener("wheel", close);
    };
  }, [state, close]);

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape" || event.key === "Tab") { event.preventDefault(); close(); return; }
    const elements = Array.from(panel.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? []);
    const next = moveIndex(event.key, elements.indexOf(document.activeElement as HTMLElement), elements.map((item) => !item.hasAttribute("disabled")));
    if (next === null || next === undefined) return;
    event.preventDefault();
    elements[next]?.focus();
  };

  const menu = state ? createPortal(
    <div
      ref={panel}
      role="menu"
      onKeyDown={onKeyDown}
      onContextMenu={(event) => event.preventDefault()}
      style={{ left: place?.left ?? state.x, top: place?.top ?? state.y, visibility: place ? "visible" : "hidden" }}
      className="fixed z-[80] min-w-[13rem] rounded-xl border border-border/80 bg-card p-1 text-sm shadow-elev3"
      data-testid="ide-context-menu"
    >
      {state.items.map((item, index) => {
        if ("separator" in item) return <MenuSeparator key={index} />;
        if ("heading" in item) return null;
        return <MenuItem key={index} icon={item.icon} hint={item.hint} destructive={item.destructive} disabled={item.disabled} onSelect={() => { close(); item.onSelect?.(); }}>{item.label}</MenuItem>;
      })}
    </div>,
    document.body,
  ) : null;
  return [open, menu];
}
