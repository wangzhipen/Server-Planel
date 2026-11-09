import { useEffect, useLayoutEffect, useRef, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { closeContextMenu, contextMenuState, placeMenu, subscribeContextMenu } from "@/lib/context-menu";
import { MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/popover";

/** Draws the app's right-click menu (see lib/context-menu) at the pointer. */
export function ContextMenuHost() {
  const menu = useSyncExternalStore(subscribeContextMenu, contextMenuState);
  const panel = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const element = panel.current;
    if (!menu || !element) return;
    const rect = element.getBoundingClientRect();
    const { left, top } = placeMenu(menu.x, menu.y, rect.width, rect.height, window.innerWidth, window.innerHeight);
    element.style.left = `${left}px`;
    element.style.top = `${top}px`;
    element.style.visibility = "visible";
    element.querySelector<HTMLElement>("[role=menuitem]:not([disabled])")?.focus();
  }, [menu]);

  useEffect(() => {
    if (!menu) return;
    const onPointer = (event: MouseEvent) => { if (!panel.current?.contains(event.target as Node)) closeContextMenu(); };
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") { event.preventDefault(); closeContextMenu(); return; }
      if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
      event.preventDefault();
      const items = [...(panel.current?.querySelectorAll<HTMLElement>("[role=menuitem]:not([disabled])") || [])];
      if (!items.length) return;
      const index = items.indexOf(document.activeElement as HTMLElement);
      const next = event.key === "ArrowDown" ? (index + 1) % items.length : (index - 1 + items.length) % items.length;
      items[next].focus();
    };
    const close = () => closeContextMenu();
    document.addEventListener("mousedown", onPointer, true);
    document.addEventListener("keydown", onKey, true);
    window.addEventListener("blur", close);
    window.addEventListener("resize", close);
    window.addEventListener("scroll", close, true);
    return () => {
      document.removeEventListener("mousedown", onPointer, true);
      document.removeEventListener("keydown", onKey, true);
      window.removeEventListener("blur", close);
      window.removeEventListener("resize", close);
      window.removeEventListener("scroll", close, true);
    };
  }, [menu]);

  if (!menu) return null;
  return createPortal(
    <div
      ref={panel}
      role="menu"
      aria-label={menu.title}
      className="fixed z-[300] min-w-48 max-w-72 rounded-2xl border bg-card p-1.5 shadow-elev3"
      style={{ left: menu.x, top: menu.y, visibility: "hidden" }}
      onContextMenu={(event) => { event.preventDefault(); closeContextMenu(); }}
    >
      {menu.title && <MenuLabel>{menu.title}</MenuLabel>}
      {menu.items.map((item, index) =>
        item === "separator"
          ? <MenuSeparator key={`separator-${index}`} />
          : <MenuItem key={`${item.label}-${index}`} icon={item.icon} hint={item.hint} destructive={item.destructive} disabled={item.disabled} onSelect={() => { closeContextMenu(); item.onSelect(); }}>{item.label}</MenuItem>,
      )}
    </div>,
    document.body,
  );
}
