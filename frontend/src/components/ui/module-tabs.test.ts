import { describe, expect, it } from "vitest";
import { splitTabs } from "./module-tabs";

const items = ["a", "b", "c", "d"].map((value) => ({ value, label: value }));
const names = (list: { value: string }[]) => list.map((item) => item.value).join("");

describe("splitTabs", () => {
  it("keeps every tab in the row when they fit", () => {
    expect(splitTabs(items, "d", 4).map(names)).toEqual(["abcd", ""]);
  });
  it("puts the rest into the menu, and the chosen one always in the row", () => {
    expect(splitTabs(items, "a", 3).map(names)).toEqual(["abc", "d"]);
    expect(splitTabs(items, "d", 3).map(names)).toEqual(["abd", "c"]);
  });
});
