import { beforeEach, describe, expect, it, vi } from "vitest";
import { diffStats, foldDiff, folderLabel, lineDiff, loadFavourites, permissionsError, toggleFavourite } from "./file-tools";

describe("lineDiff", () => {
  it("marks added and removed lines with their numbers", () => {
    const lines = lineDiff("a\nb\nc\nd", "a\nB\nc\nd\ne");
    expect(lines.map((line) => `${line.kind}:${line.text}`)).toEqual(["same:a", "add:B", "remove:b", "same:c", "same:d", "add:e"]);
    expect(lines.find((line) => line.text === "e")?.newLine).toBe(5);
    expect(lines.find((line) => line.text === "b")?.oldLine).toBe(2);
    expect(diffStats(lines)).toEqual({ added: 2, removed: 1 });
  });
  it("returns only unchanged lines for equal text", () => {
    expect(diffStats(lineDiff("x\ny", "x\ny"))).toEqual({ added: 0, removed: 0 });
  });
  it("folds long unchanged runs", () => {
    const before = Array.from({ length: 20 }, (_, i) => `l${i}`).join("\n");
    const after = before.replace("l10", "L10");
    const folded = foldDiff(lineDiff(before, after), 2);
    expect(folded[0]).toBeNull();
    expect(folded.filter(Boolean).length).toBe(6);
    expect(folded[folded.length - 1]).toBeNull();
  });
});

describe("permissionsError", () => {
  it("accepts octal, symbolic and account names", () => {
    expect(permissionsError("755", "www-data", "")).toBe("");
    expect(permissionsError("u+x,g-w", "", "")).toBe("");
    expect(permissionsError("", "1000", "1000")).toBe("");
  });
  it("rejects bad input", () => {
    expect(permissionsError("", "", "")).toBe("empty");
    expect(permissionsError("999", "", "")).toBe("mode");
    expect(permissionsError("", "root;rm", "")).toBe("owner");
    expect(permissionsError("", "", "A B")).toBe("group");
  });
});

describe("favourites", () => {
  beforeEach(() => {
    const items = new Map<string, string>();
    vi.stubGlobal("localStorage", { getItem: (key: string) => items.get(key) ?? null, setItem: (key: string, value: string) => { items.set(key, value); } });
  });
  it("toggles per host", () => {
    expect(toggleFavourite("h1", "/var/www")).toEqual(["/var/www"]);
    toggleFavourite("h2", "/etc");
    expect(loadFavourites("h1")).toEqual(["/var/www"]);
    expect(toggleFavourite("h1", "/var/www")).toEqual([]);
    expect(loadFavourites("h2")).toEqual(["/etc"]);
  });
  it("labels folders by their last part", () => {
    expect(folderLabel("/var/www/")).toBe("www");
    expect(folderLabel("/")).toBe("/");
    expect(folderLabel("C:\\inetpub")).toBe("inetpub");
  });
});
