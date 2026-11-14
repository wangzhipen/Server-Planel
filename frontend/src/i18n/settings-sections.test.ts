import { describe, expect, it } from "vitest";
import { enUS } from "./en-US";
import { zhCN } from "./zh-CN";

// The settings page shows these section names as tabs next to two written
// inline ("Terminal", "System"). English once named "general" System too, so
// two tabs read the same (found in acceptance, r389).
describe("settings tab names", () => {
  const inline = { "en-US": ["Terminal", "System"], "zh-CN": ["终端", "系统"] };
  for (const [language, tree] of [["en-US", enUS], ["zh-CN", zhCN]] as const) {
    it(`are all different in ${language}`, () => {
      const sections = (tree as unknown as { settings: { sections: Record<string, string> } }).settings.sections;
      const tabs = ["general", "appearance", "members", "credentials", "notifications", "security", "ai", "advanced", "about"].map((key) => sections[key]);
      const names = [...tabs, ...inline[language]];
      expect(new Set(names).size).toBe(names.length);
    });
  }
});
