import { test } from "node:test";
import assert from "node:assert/strict";
import { browserBudget, budgetViolations } from "./performance-budget.mjs";
test("every measured budget rejects an actual overrun", () => {
  for (const [key, limit] of Object.entries(browserBudget)) {
    assert.deepEqual(budgetViolations({ ...browserBudget, [key]: limit + 1 }), [key]);
    for (const invalid of [undefined, null, NaN, Infinity, -1]) {
      assert.deepEqual(budgetViolations({ ...browserBudget, [key]: invalid }), [key]);
    }
  }
  assert.deepEqual(budgetViolations(browserBudget), []);
});
