import { describe, expect, it } from "vitest";
import { rankPaletteMatches } from "./palette-rank";

// Searching 备份 listed the notification centre (whose description mentions
// backup reminders) above the page called 备份 (found in acceptance, r390).
describe("rankPaletteMatches", () => {
  const pages = [
    { label: "通知中心", group: "页面" },
    { label: "备份", group: "页面" },
    { label: "备份策略", group: "页面" },
  ];

  it("puts the exactly named entry first, then names that start with the term", () => {
    expect(rankPaletteMatches(pages, ["备份"]).map((item) => item.label)).toEqual(["备份", "备份策略", "通知中心"]);
  });

  it("keeps each group together and orders groups by their best entry", () => {
    const items = [
      { label: "通知中心", group: "页面" },
      { label: "立即备份", group: "快捷操作" },
      { label: "备份", group: "页面" },
    ];
    expect(rankPaletteMatches(items, ["备份"]).map((item) => `${item.group}:${item.label}`)).toEqual(["页面:备份", "页面:通知中心", "快捷操作:立即备份"]);
  });

  it("keeps the original order when nothing names the term", () => {
    const items = [{ label: "a", group: "x" }, { label: "b", group: "x" }];
    expect(rankPaletteMatches(items, ["zz"])).toEqual(items);
    expect(rankPaletteMatches(items, [])).toEqual(items);
  });
});
