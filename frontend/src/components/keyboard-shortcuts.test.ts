import { describe, expect, it, vi } from "vitest";
import { effectiveGoKeys, goKeyConflicts, goKeys, isTypingTarget, openRow, readGoKeyOverrides, writeGoKeyOverrides } from "./keyboard-shortcuts";
import { paletteKindMatches } from "./command-palette";

const element = (tag: string, inside = false) => ({ tagName: tag, closest: () => (inside ? {} : null) }) as unknown as EventTarget;

function row(options: { link?: () => void; className?: string; role?: string }) {
  const click = vi.fn();
  const value = {
    className: options.className || "",
    click,
    getAttribute: (name: string) => (name === "role" ? options.role || null : null),
    hasAttribute: () => false,
    querySelector: () => (options.link ? { click: options.link } : null),
  };
  return { row: value as unknown as HTMLElement, click };
}

describe("keyboard shortcuts", () => {
  it("gives every g letter one module", () => {
    const letters = goKeys.map(([letter]) => letter);
    expect(new Set(letters).size).toBe(letters.length);
    expect(goKeys.find(([letter]) => letter === "h")?.[1]).toBe("/hosts");
  });

  it("leaves keys to fields, editors, terminals and dialogs", () => {
    expect(isTypingTarget(element("INPUT"))).toBe(true);
    expect(isTypingTarget(element("TEXTAREA"))).toBe(true);
    expect(isTypingTarget(element("SPAN", true))).toBe(true);
    expect(isTypingTarget(element("P"))).toBe(false);
    expect(isTypingTarget(null)).toBe(false);
  });

  it("opens a row by its link, or only when the row itself is clickable", () => {
    const link = vi.fn();
    const linked = row({ link });
    expect(openRow(linked.row)).toBe(true);
    expect(link).toHaveBeenCalledOnce();
    expect(linked.click).not.toHaveBeenCalled();
    const plain = row({});
    expect(openRow(plain.row)).toBe(false);
    expect(plain.click).not.toHaveBeenCalled();
    const clickable = row({ className: "flex cursor-pointer" });
    expect(openRow(clickable.row)).toBe(true);
    expect(clickable.click).toHaveBeenCalledOnce();
  });

  it("narrows search by kind", () => {
    expect(paletteKindMatches("page:hosts", "page")).toBe(true);
    expect(paletteKindMatches("host:h1:terminal", "host")).toBe(true);
    expect(paletteKindMatches("host:h1", "action")).toBe(false);
    expect(paletteKindMatches("new:site", "action")).toBe(true);
    expect(paletteKindMatches("service:h1:nginx:restart", "action")).toBe(true);
    expect(paletteKindMatches("ask-ai", "all")).toBe(true);
    expect(paletteKindMatches("ask-ai", "page")).toBe(false);
  });
});

describe("custom go keys", () => {
  it("applies a person's letters and turns one off", () => {
    const keys = effectiveGoKeys({ "/hosts": "x", "/docker": "" });
    expect(keys.find(([, path]) => path === "/hosts")?.[0]).toBe("x");
    expect(keys.find(([, path]) => path === "/docker")?.[0]).toBe("");
    expect(keys.find(([, path]) => path === "/monitor")?.[0]).toBe("m");
    expect(goKeyConflicts(keys)).toEqual([]);
    expect(goKeyConflicts(effectiveGoKeys({ "/hosts": "m" }))).toEqual(["m"]);
  });

  it("keeps only valid letters for known destinations", () => {
    const store = new Map<string, string>();
    const events: string[] = [];
    vi.stubGlobal("window", {
      localStorage: { getItem: (key: string) => store.get(key) ?? null, setItem: (key: string, value: string) => store.set(key, value), removeItem: (key: string) => store.delete(key) },
      dispatchEvent: (event: Event) => events.push(event.type),
    });
    try {
      store.set("sp.shortcuts.go", JSON.stringify({ "/hosts": "x", "/docker": "", "/nowhere": "q", "/monitor": "MM", "/alerts": 3 }));
      expect(readGoKeyOverrides()).toEqual({ "/hosts": "x", "/docker": "" });
      writeGoKeyOverrides({});
      expect(store.has("sp.shortcuts.go")).toBe(false);
      expect(events).toEqual(["server-panel:shortcuts-changed"]);
      store.set("sp.shortcuts.go", "{broken");
      expect(readGoKeyOverrides()).toEqual({});
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("starts with distinct letters", () => {
    expect(goKeyConflicts(goKeys)).toEqual([]);
  });
});
