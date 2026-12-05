import { describe, expect, it } from "vitest";
import { safeChangelogPath, whatsNewItems } from "./whats-new";

const entries = [
  { release: 12, date: "2026-12-05", items: [{ area: "panel", zh: "新面板功能", en: "panel", path: "/websites" }, { area: "client", zh: "客户端", en: "client" }] },
  { release: 11, date: "2026-12-04", items: [{ area: "agent", zh: "agent", en: "agent" }] },
  { release: 10, date: "2026-12-01", items: [{ area: "panel", zh: "旧功能", en: "old", path: "https://evil.example" }] },
  { release: 9, date: "2026-11-20", items: [{ area: "panel", zh: "更早", en: "older" }] },
];

describe("whats new", () => {
  it("lists panel items after the release seen, newest first", () => {
    expect(whatsNewItems(entries, 12, 9).map((item) => item.zh)).toEqual(["新面板功能", "旧功能"]);
    expect(whatsNewItems(entries, 12, 12)).toEqual([]);
    expect(whatsNewItems(entries, 0, 0)).toEqual([]);
  });
  it("shows the last week to a browser that has seen nothing", () => {
    expect(whatsNewItems(entries, 12, 0).map((item) => item.release)).toEqual([12, 10]);
  });
  it("keeps only in-panel addresses", () => {
    expect(whatsNewItems(entries, 12, 9).map((item) => item.path)).toEqual(["/websites", undefined]);
    expect(safeChangelogPath("//evil")).toBe("");
    expect(safeChangelogPath("/settings/advanced")).toBe("/settings/advanced");
  });
});
