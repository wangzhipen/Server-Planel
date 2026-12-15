import { describe, expect, it } from "vitest";
import { runway } from "./data-usage";

describe("runway", () => {
  it("waits for samples, then grades the days left", () => {
    expect(runway({ sampleDays: 0, growthPerDay: 0, daysLeft: -1 }).key).toBe("dataUsage.growthUnknown");
    expect(runway({ sampleDays: 3, growthPerDay: -5, daysLeft: -1 }).key).toBe("dataUsage.growthNone");
    expect(runway({ sampleDays: 7, growthPerDay: 10, daysLeft: 20 })).toMatchObject({ n: 20, tone: "bad" });
    expect(runway({ sampleDays: 7, growthPerDay: 10, daysLeft: 60 }).tone).toBe("warn");
    expect(runway({ sampleDays: 7, growthPerDay: 10, daysLeft: 900 }).key).toBe("dataUsage.daysLeftLong");
  });
});
