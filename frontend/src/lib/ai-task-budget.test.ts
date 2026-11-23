import { describe, expect, it } from "vitest";
import { budgetShare, costText, parseBudgetEntry, parseCostRows, parseSpend, raisedBudget } from "./ai-task-budget";

describe("task budget", () => {
  it("reads usage rows and spend", () => {
    const rows = parseCostRows([{ model: "small", tokens: 10 }, { model: "big", tokens: 900, cost: 1.5, purpose: "agent" }]);
    expect(rows.map((row) => row.model)).toEqual(["big", "small"]);
    expect(rows[0].cost).toBe(1.5);
    expect(rows[1].cost).toBeUndefined();
    const spend = parseSpend({ maxTokens: 1000, maxCost: 2, tokens: 850, cost: 1.9, currency: "USD" });
    expect(budgetShare(spend)).toBeCloseTo(0.95);
    expect(budgetShare(parseSpend({}))).toBe(0);
  });

  it("formats cost and reads the transcript entry", () => {
    expect(costText(2.456, "USD")).toBe("2.46 USD");
    expect(costText(0.0123, "")).toBe("0.0123");
    expect(costText(0, "")).toBe("0.0");
    expect(parseBudgetEntry({ result: { level: "reached", percent: 101, tokens: 1010, maxTokens: 1000 } })?.level).toBe("reached");
    expect(parseBudgetEntry({ level: "nope" })).toBeNull();
  });

  it("raises by half from what was spent", () => {
    expect(raisedBudget(parseSpend({ maxTokens: 1000, tokens: 1200, maxCost: 0 }))).toEqual({ maxTokens: 1800, maxCost: 0 });
    expect(raisedBudget(parseSpend({ maxTokens: 0, maxCost: 2, cost: 1 }))).toEqual({ maxTokens: 0, maxCost: 3 });
  });
});
