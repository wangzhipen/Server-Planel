import { describe, expect, it } from "vitest";
import { sparkPoints } from "@/pages/dashboard-metrics";

describe("sparkPoints", () => {
  it("maps scores 0–100 onto the box, clamping out-of-range values", () => {
    expect(sparkPoints([{ date: "a", score: 100 }], 120, 32)).toBe("");
    expect(sparkPoints([{ date: "a", score: 100 }, { date: "b", score: 0 }, { date: "c", score: 150 }], 120, 32)).toBe("0.0,0.0 60.0,32.0 120.0,0.0");
  });
});
