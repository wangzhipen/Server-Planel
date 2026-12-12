import { describe, expect, it } from "vitest";
import { phoneTabCount, splitTabs } from "./module-tabs";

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

describe("phoneTabCount", () => {
  const tabs = (...labels: string[]) => labels.map((label) => ({ value: label, label }));
  it("keeps four short tabs on a phone", () => {
    expect(phoneTabCount(tabs("系统", "安全", "高级", "关于"), "系统", 7)).toBe(4);
  });
  it("drops to three when long labels would push the current tab out of view", () => {
    const apps = tabs("Docker 应用", "一键部署环境", "服务器软件", "容器", "Compose", "部署");
    expect(phoneTabCount(apps, "容器", 7)).toBe(3);
    expect(splitTabs(apps, "容器", 3)[0].map((item) => item.value)).toContain("容器");
  });
});
