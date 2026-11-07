import { describe, expect, it } from "vitest";
import { daysUntil } from "./host-profile";

describe("daysUntil", () => {
  const now = new Date(2026, 10, 8, 23, 59);
  it("counts calendar days from today", () => {
    expect(daysUntil("2026-11-08", now)).toBe(0);
    expect(daysUntil("2026-11-09", now)).toBe(1);
    expect(daysUntil("2026-12-08", now)).toBe(30);
    expect(daysUntil("2026-11-01", now)).toBe(-7);
  });
  it("ignores missing or malformed dates", () => {
    expect(daysUntil(undefined, now)).toBeUndefined();
    expect(daysUntil("2026/11/08", now)).toBeUndefined();
  });
});
