import { describe, expect, it } from "vitest";
import { blockable, findingSummary, toLocalInput } from "@/pages/audit-detect";
import { caseRange } from "@/pages/audit-add-to-case";

const t = (key: string) => key;

describe("audit detection helpers", () => {
  it("names a finding by its rule and what it is about", () => {
    expect(findingSummary(t, { rule: "brute_force", subject: "198.51.100.7", params: { origin: "198.51.100.7" } })).toBe("auditDetect.rule_brute_force · 198.51.100.7");
    expect(findingSummary(t, { rule: "agent_silent", subject: "", params: {} })).toBe("auditDetect.rule_agent_silent");
    expect(findingSummary(t, { rule: "new_origin", subject: "ops|2001:db8::/64", params: {} })).toBe("auditDetect.rule_new_origin · ops");
  });

  it("offers a block only for an address on a host", () => {
    expect(blockable({ rule: "web_attack", hostId: "h1", params: { client: "192.0.2.4" } })).toBe("192.0.2.4");
    expect(blockable({ rule: "brute_force", hostId: "h1", params: { origin: "2001:db8::1" } })).toBe("2001:db8::1");
    expect(blockable({ rule: "brute_force", hostId: "h1", params: { origin: "attacker.example" } })).toBe("");
    expect(blockable({ rule: "web_attack", hostId: "", params: { client: "192.0.2.4" } })).toBe("");
    expect(blockable({ rule: "log_cleared", hostId: "h1", params: { origin: "192.0.2.4" } })).toBe("");
  });

  it("formats times for datetime-local and makes a range around an event", () => {
    const at = new Date(2026, 10, 17, 8, 5);
    expect(toLocalInput(at.toISOString())).toBe("2026-11-17T08:05");
    expect(toLocalInput("nonsense")).toBe("");
    const range = caseRange(at.toISOString());
    expect(new Date(range.to).getTime() - new Date(range.from).getTime()).toBe(2 * 3600e3);
  });
});
