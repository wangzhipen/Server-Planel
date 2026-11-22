import { describe, expect, it } from "vitest";
import { parseSystemRules, systemRulesText } from "@/pages/system/ai-permission-rules";

describe("system permission rules", () => {
  it("reads one rule and action per line", () => {
    expect(parseSystemRules("run_command(rm -rf *) deny\n\n# note\nweb_fetch ASK\ncode_edit(deploy/*) allow")).toEqual({
      rules: [
        { rule: "run_command(rm -rf *)", action: "deny" },
        { rule: "web_fetch", action: "ask" },
        { rule: "code_edit(deploy/*)", action: "allow" },
      ],
    });
  });

  it("names the first bad line", () => {
    expect(parseSystemRules("web_fetch deny\nrun command(x) deny").badLine).toBe(2);
    expect(parseSystemRules("web_fetch maybe").badLine).toBe(1);
  });

  it("writes rules back as text", () => {
    const rules = [{ rule: "web_fetch", action: "deny" as const }, { rule: "run_command(npm run *)", action: "allow" as const }];
    expect(parseSystemRules(systemRulesText(rules)).rules).toEqual(rules);
  });
});
