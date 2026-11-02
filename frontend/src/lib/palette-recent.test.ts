import { beforeEach, describe, expect, it, vi } from "vitest";
import { readRecentChoices, recentFirst, rememberChoice } from "./palette-recent";

function memoryStorage() {
  const items = new Map<string, string>();
  return {
    getItem: (key: string) => items.get(key) ?? null,
    setItem: (key: string, value: string) => { items.set(key, value); },
  };
}

const items = [{ id: "a", group: "Pages" }, { id: "b", group: "Pages" }, { id: "t", group: "Servers" }];

describe("palette recents", () => {
  beforeEach(() => { vi.stubGlobal("window", { localStorage: memoryStorage() }); });

  it("keeps the newest first, without repeats, within the limit", () => {
    ["1", "2", "3", "1", "4", "5", "6"].forEach(rememberChoice);
    expect(readRecentChoices()).toEqual(["6", "5", "4", "1", "3"]);
  });

  it("survives a damaged entry", () => {
    window.localStorage.setItem("server-panel-palette-recent", "{not json");
    expect(readRecentChoices()).toEqual([]);
    window.localStorage.setItem("server-panel-palette-recent", '{"a":1}');
    expect(readRecentChoices()).toEqual([]);
  });

  it("lists recent items first and only once, even ones normally left out", () => {
    const listed = (item: { id: string }) => item.id !== "t";
    expect(recentFirst(items, ["t", "b", "gone"], "Recent", listed)).toEqual([
      { id: "t", group: "Recent" }, { id: "b", group: "Recent" }, { id: "a", group: "Pages" },
    ]);
  });
});
