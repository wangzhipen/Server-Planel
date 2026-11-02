import { describe, expect, it } from "vitest";
import { hotkeyFromEvent } from "./hotkey";

const press = (code: string, mods: Partial<Record<"ctrlKey" | "altKey" | "shiftKey" | "metaKey", boolean>> = {}) => ({ code, ctrlKey: false, altKey: false, shiftKey: false, metaKey: false, ...mods });

describe("hotkeyFromEvent", () => {
  it("spells a usable shortcut", () => {
    expect(hotkeyFromEvent(press("KeyK", { ctrlKey: true, altKey: true }))).toBe("Ctrl+Alt+K");
    expect(hotkeyFromEvent(press("KeyF", { ctrlKey: true, altKey: true }))).toBe("Ctrl+Alt+F");
    expect(hotkeyFromEvent(press("Space", { ctrlKey: true, shiftKey: true }))).toBe("Ctrl+Shift+Space");
    expect(hotkeyFromEvent(press("Digit7", { altKey: true, metaKey: true }))).toBe("Alt+Win+7");
    expect(hotkeyFromEvent(press("F12", { ctrlKey: true }))).toBe("Ctrl+F12");
  });

  it("waits while only modifiers are down", () => {
    expect(hotkeyFromEvent(press("ControlLeft", { ctrlKey: true }))).toBe("");
    expect(hotkeyFromEvent(press("AltRight", { altKey: true }))).toBe("");
  });

  it("refuses what would take keys from other programs", () => {
    expect(hotkeyFromEvent(press("KeyC", { ctrlKey: true }))).toBeNull();
    expect(hotkeyFromEvent(press("KeyF", { ctrlKey: true }))).toBeNull();
    expect(hotkeyFromEvent(press("F5"))).toBeNull();
    expect(hotkeyFromEvent(press("Enter", { ctrlKey: true, altKey: true }))).toBeNull();
    expect(hotkeyFromEvent(press("F25", { ctrlKey: true }))).toBeNull();
  });
});
