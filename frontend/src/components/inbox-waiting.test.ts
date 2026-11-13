import { describe, expect, it } from "vitest";
import { isHighRisk, waitingTimeLeft } from "@/components/inbox-waiting";

describe("waiting AI changes", () => {
  it("shows the time left coarsely and never negative", () => {
    const now = Date.parse("2026-11-13T00:00:00Z");
    expect(waitingTimeLeft("2026-11-13T23:40:00Z", now)).toEqual({ unit: "hours", n: 24 });
    expect(waitingTimeLeft("2026-11-13T00:25:00Z", now)).toEqual({ unit: "minutes", n: 25 });
    expect(waitingTimeLeft("2026-11-12T23:00:00Z", now)).toEqual({ unit: "minutes", n: 0 });
  });
  it("asks a second time only for L3", () => {
    expect(isHighRisk({ risk: "L3" })).toBe(true);
    expect(isHighRisk({ risk: " l3 " })).toBe(true);
    expect(isHighRisk({ risk: "L2" })).toBe(false);
  });
});
