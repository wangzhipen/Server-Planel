import { describe, expect, it } from "vitest";
import { averageMs } from "./probe-parts";

describe("probe average latency", () => {
  it("shows a dash when no sample succeeded instead of 0.0 ms", () => {
    expect(averageMs(0)).toBe("—");
    expect(averageMs(undefined)).toBe("—");
    expect(averageMs(-1)).toBe("—");
  });
  it("formats a real average", () => {
    expect(averageMs(24)).toBe("24 ms");
    expect(averageMs(1500)).toBe("1.50 s");
  });
});
