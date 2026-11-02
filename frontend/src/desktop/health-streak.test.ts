import { describe, expect, it } from "vitest";
import { settleHealth, type HealthStreak } from "@/desktop/health-streak";

const run = (answers: boolean[], start: HealthStreak = { shown: true, known: false, against: 0 }) =>
  answers.reduce(settleHealth, start).shown;

describe("settleHealth", () => {
  it("takes the first answer as it is", () => {
    expect(run([false])).toBe(false);
  });
  it("ignores a single failed answer", () => {
    expect(run([true, false])).toBe(true);
  });
  it("goes offline after two failures in a row", () => {
    expect(run([true, false, false])).toBe(false);
  });
  it("does not add up failures split by a good answer", () => {
    expect(run([true, false, true, false])).toBe(true);
  });
  it("comes back after two good answers in a row", () => {
    expect(run([false, true])).toBe(false);
    expect(run([false, true, true])).toBe(true);
  });
});
