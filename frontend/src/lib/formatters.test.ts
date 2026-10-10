import { describe, expect, it } from "vitest";
import { formatRate, formatBytes, formatDuration, formatPercent, validateNumberInput } from "./formatters";

describe("product formatters", () => {
  it("uses stable units and precision", () => {
    expect(formatBytes(1024 * 1024)).toBe("1 MB");
    expect(formatPercent(12.345)).toBe("12.3%");
    expect(formatDuration(3661)).toBe("1h 1m");
  });

  it("distinguishes unset from zero and enforces bounds", () => {
    expect(validateNumberInput("", { nullable: true })).toEqual({ valid: true, value: undefined });
    expect(validateNumberInput("0", { min: 0 })).toEqual({ valid: true, value: 0 });
    expect(validateNumberInput("101", { min: 0, max: 100 }).valid).toBe(false);
  });
});

// Missing samples must never become healthy-looking zero values.
it("keeps absent measurements distinct from a confirmed zero", () => { for (const value of [null,undefined,""]) { expect(formatRate(value)).toBe("—");expect(formatPercent(value)).toBe("—");expect(formatBytes(value)).toBe("—"); } expect(formatPercent(0)).toBe("0.0%"); });
