import { describe, expect, it } from "vitest";
import { groupSections, settingsGroupOf, SETTINGS_GROUPS } from "./settings-groups";

describe("settings groups", () => {
  it("puts every section but members in exactly one group", () => {
    const all = SETTINGS_GROUPS.flatMap((group) => group.sections);
    expect(new Set(all).size).toBe(all.length);
    expect(all).not.toContain("members");
    expect(all).toHaveLength(11);
  });
  it("hides admin sections from others", () => {
    expect(groupSections("panel", false)).toEqual(["security", "about"]);
    expect(groupSections("integrations", false)).toEqual(["notifications", "credentials"]);
    expect(groupSections("panel", true)).toContain("system");
  });
  it("finds a section's group", () => {
    expect(settingsGroupOf("notifications")).toBe("integrations");
    expect(settingsGroupOf("about")).toBe("panel");
    expect(settingsGroupOf("runtime")).toBe("panel");
    expect(settingsGroupOf("members")).toBe("mine");
  });
});
