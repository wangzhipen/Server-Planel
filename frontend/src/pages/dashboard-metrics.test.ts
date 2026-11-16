import { describe, expect, it } from "vitest";
import { scoreTrend } from "@/pages/dashboard-metrics";

describe("scoreTrend", () => {
  it("needs two days to draw a trend", () => {
    expect(scoreTrend([{ date: "a", score: 100 }], 120, 32)).toBeNull();
  });
  it("scales to its own range, so a few points of change show", () => {
    const trend = scoreTrend([{ date: "a", score: 90 }, { date: "b", score: 94 }], 100, 40, 0)!;
    const [first, last] = trend.line.split(" ").map((point) => Number(point.split(",")[1]));
    expect(first - last).toBeGreaterThan(10); // over a quarter of the height, not 4%
    expect(trend.low).toBe(90);
    expect(trend.high).toBe(94);
  });
  it("clamps scores outside 0–100", () => {
    const trend = scoreTrend([{ date: "a", score: -20 }, { date: "b", score: 150 }], 100, 40)!;
    expect(trend.low).toBe(0);
    expect(trend.high).toBe(100);
  });
});
