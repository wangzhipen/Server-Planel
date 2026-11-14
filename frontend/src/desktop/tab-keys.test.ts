import { describe, expect, it } from "vitest";
import { tabKeyAction } from "./tab-keys";

describe("tab strip keys", () => {
  it("moves with arrows, wrapping, and jumps with Home and End", () => {
    expect(tabKeyAction("ArrowRight", false, 1, 3)).toEqual({ kind: "move", index: 2 });
    expect(tabKeyAction("ArrowRight", false, 2, 3)).toEqual({ kind: "move", index: 0 });
    expect(tabKeyAction("ArrowLeft", false, 0, 3)).toEqual({ kind: "move", index: 2 });
    expect(tabKeyAction("Home", false, 2, 3)).toEqual({ kind: "move", index: 0 });
    expect(tabKeyAction("End", false, 0, 3)).toEqual({ kind: "move", index: 2 });
  });

  it("closes with Delete but never the last tab", () => {
    expect(tabKeyAction("Delete", false, 0, 2)).toEqual({ kind: "close" });
    expect(tabKeyAction("Delete", false, 0, 1)).toBeNull();
  });

  it("opens the menu with the menu key or Shift+F10 only", () => {
    expect(tabKeyAction("ContextMenu", false, 0, 1)).toEqual({ kind: "menu" });
    expect(tabKeyAction("F10", true, 0, 1)).toEqual({ kind: "menu" });
    expect(tabKeyAction("F10", false, 0, 1)).toBeNull();
  });

  it("ignores other keys and an unknown tab", () => {
    expect(tabKeyAction("a", false, 0, 3)).toBeNull();
    expect(tabKeyAction("ArrowRight", false, -1, 3)).toBeNull();
    expect(tabKeyAction("ArrowRight", false, 0, 0)).toBeNull();
  });
});
