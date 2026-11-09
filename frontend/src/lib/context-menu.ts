import type { ReactNode } from "react";

// One right-click menu for the whole app: hosts, containers, files and
// alerts open it with their own items, and a single host (mounted in the
// layouts) draws it at the pointer.

export type ContextMenuItem = { label: string; icon?: ReactNode; hint?: string; onSelect: () => void; destructive?: boolean; disabled?: boolean } | "separator";
export type ContextMenuState = { x: number; y: number; title?: string; items: ContextMenuItem[] };

let current: ContextMenuState | null = null;
const listeners = new Set<() => void>();

function changed() {
  listeners.forEach((listener) => listener());
}

export function subscribeContextMenu(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function contextMenuState() {
  return current;
}

/** Drops separators at either end and doubled ones, left by items that do not apply. */
export function tidyItems(items: Array<ContextMenuItem | null | undefined | false>): ContextMenuItem[] {
  const out: ContextMenuItem[] = [];
  for (const item of items) {
    if (!item) continue;
    if (item === "separator" && (!out.length || out[out.length - 1] === "separator")) continue;
    out.push(item);
  }
  while (out[out.length - 1] === "separator") out.pop();
  return out;
}

type PointerLike = { clientX: number; clientY: number; preventDefault: () => void; stopPropagation: () => void; shiftKey?: boolean };

/**
 * Opens the menu at the pointer. Shift+right-click keeps the browser's own
 * menu (inspect, copy link) for those who need it.
 */
export function openContextMenu(event: PointerLike, items: Array<ContextMenuItem | null | undefined | false>, title?: string) {
  if (event.shiftKey) return;
  const tidy = tidyItems(items);
  if (!tidy.length) return;
  event.preventDefault();
  event.stopPropagation();
  current = { x: event.clientX, y: event.clientY, title, items: tidy };
  changed();
}

export function closeContextMenu() {
  if (!current) return;
  current = null;
  changed();
}

/** Where the menu goes so it stays inside the window: flipped left or up near an edge. */
export function placeMenu(x: number, y: number, width: number, height: number, viewWidth: number, viewHeight: number, margin = 8) {
  const left = x + width + margin > viewWidth ? Math.max(margin, x - width) : x;
  const top = y + height + margin > viewHeight ? Math.max(margin, Math.min(y - height, viewHeight - height - margin)) : y;
  return { left, top };
}
