import { describe, expect, it, vi } from "vitest";
import { goKeys, isTypingTarget, openRow } from "./keyboard-shortcuts";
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
