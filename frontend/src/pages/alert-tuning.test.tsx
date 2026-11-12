import { describe, expect, it } from "vitest";
import { describeSuggestion, levelsInOrder } from "./alert-tuning";

describe("alert tuning", () => {
  it("flags escalation levels that do not come after the one before", () => {
    expect(levelsInOrder(15, [{ minutes: 30, channels: ["a"] }, { minutes: 60, channels: ["b"] }])).toEqual([true, true]);
    expect(levelsInOrder(15, [{ minutes: 10, channels: ["a"] }, { minutes: 20, channels: ["b"] }])).toEqual([false, true]);
    expect(levelsInOrder(15, [{ minutes: 60, channels: ["a"] }, { minutes: 30, channels: ["b"] }])).toEqual([true, false]);
  });

  it("describes threshold and duration suggestions", () => {
    const t = (key: string, values?: Record<string, string | number>) => `${key.split(".").pop()} ${JSON.stringify(values)}`;
    const base = { ruleId: "r", ruleName: "CPU", metric: "cpu_percent", operator: ">", severity: "warning", threshold: 80, durationSeconds: 60, firings: 12, brief: 0, acknowledged: 0, averageMinutes: 20, hosts: ["h1"] };
    expect(describeSuggestion({ ...base, suggestion: { kind: "threshold", threshold: 86, durationSeconds: 60, p95: 85.3, avoided: 6 } }, t)).toBe(`threshold {"from":80,"to":86,"p95":85.3}`);
    expect(describeSuggestion({ ...base, suggestion: { kind: "duration", threshold: 80, durationSeconds: 300, avoided: 4 } }, t)).toBe(`durationChange {"from":60,"to":300}`);
    expect(describeSuggestion(base, t)).toBe("");
  });
});
