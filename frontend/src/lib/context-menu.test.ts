import { describe, expect, it, vi } from "vitest";
import { closeContextMenu, contextMenuState, openContextMenu, placeMenu, tidyItems, type ContextMenuItem } from "./context-menu";
import { HOST_DRAG_TYPE, draggedHost, hostMenuItems, isHostDrag } from "./entity-menus";

const item = (label: string): ContextMenuItem => ({ label, onSelect: () => undefined });
const pointer = (shiftKey = false) => ({ clientX: 10, clientY: 20, shiftKey, preventDefault: vi.fn(), stopPropagation: vi.fn() });

describe("context menu", () => {
  it("drops separators that separate nothing", () => {
    const items = tidyItems(["separator", item("a"), null, "separator", "separator", false, item("b"), "separator", undefined]);
    expect(items.map((value) => value === "separator" ? "-" : value.label)).toEqual(["a", "-", "b"]);
  });

  it("opens at the pointer and leaves Shift+right-click to the browser", () => {
    closeContextMenu();
    const plain = pointer(true);
    openContextMenu(plain, [item("a")]);
    expect(contextMenuState()).toBeNull();
    expect(plain.preventDefault).not.toHaveBeenCalled();

    const event = pointer();
    openContextMenu(event, [item("a")], "web01");
    expect(event.preventDefault).toHaveBeenCalled();
    expect(contextMenuState()).toMatchObject({ x: 10, y: 20, title: "web01" });
    closeContextMenu();
    expect(contextMenuState()).toBeNull();
  });

  it("does not open with nothing to show", () => {
    const event = pointer();
    openContextMenu(event, [null, "separator"]);
    expect(contextMenuState()).toBeNull();
    expect(event.preventDefault).not.toHaveBeenCalled();
  });

  it("stays inside the window", () => {
    expect(placeMenu(100, 100, 200, 300, 1000, 800)).toEqual({ left: 100, top: 100 });
    expect(placeMenu(900, 100, 200, 300, 1000, 800)).toEqual({ left: 700, top: 100 });
    expect(placeMenu(100, 700, 200, 300, 1000, 800)).toEqual({ left: 100, top: 400 });
    expect(placeMenu(100, 200, 200, 900, 1000, 800)).toEqual({ left: 100, top: 8 });
  });
});

describe("host menus and dragging", () => {
  it("offers the host's pages and copies only what is known", () => {
    const labels = tidyItems(hostMenuItems("host-1", "web01")).map((value) => value === "separator" ? "-" : value.label);
    expect(labels).toHaveLength(7);
    expect(labels.at(-2)).toBe("复制名称");
    expect(labels).not.toContain("复制地址");
  });

  it("reads a dragged host back", () => {
    const store: Record<string, string> = { [HOST_DRAG_TYPE]: JSON.stringify({ hostId: "host-1", name: "web01" }) };
    expect(draggedHost({ getData: (type) => store[type] || "" })).toEqual({ hostId: "host-1", name: "web01" });
    expect(draggedHost({ getData: () => "" })).toBeNull();
    expect(draggedHost({ getData: () => "{oops" })).toBeNull();
    expect(isHostDrag({ types: [HOST_DRAG_TYPE, "text/plain"] })).toBe(true);
    expect(isHostDrag({ types: ["Files"] })).toBe(false);
  });
});
