import { describe, expect, it } from "vitest";
import { pathFor } from "@/components/monitoring-trend-chart";

describe("monitoring trend line", () => {
  it("breaks where samples stopped and places points by time (B6-02)", () => {
    const minute = 60_000;
    // Five samples a minute apart, then a ten-minute outage, then two more.
    const times = [0, 1, 2, 3, 4, 14, 15].map((value) => value * minute);
    const path = pathFor([1, 2, 3, 2, 1, 2, 3], times, 0, 4, 150, 100);
    expect(path.match(/M/g)?.length).toBe(2);
    // The first point after the outage sits at 14/15 of the width, not 5/6.
    expect(path).toContain("M140.00,");
  });

  it("joins evenly spaced samples into one line", () => {
    const times = [0, 1, 2, 3].map((value) => value * 60_000);
    expect(pathFor([1, 2, 3, 4], times, 0, 4, 300, 100).match(/M/g)?.length).toBe(1);
  });
});
