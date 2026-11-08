import { describe, expect, it } from "vitest";
import { daysLeft, readExceptions } from "@/pages/security-exceptions";

describe("security exceptions", () => {
  it("counts whole days left, never below zero", () => {
    const now = Date.parse("2026-11-08T00:00:00Z");
    expect(daysLeft("2026-11-15T00:00:00Z", now)).toBe(7);
    expect(daysLeft("2026-11-08T01:00:00Z", now)).toBe(1);
    expect(daysLeft("2026-11-01T00:00:00Z", now)).toBe(0);
    expect(daysLeft("not a date", now)).toBe(0);
  });

  it("reads a malformed response as empty", () => {
    expect(readExceptions(null)).toEqual([]);
    expect(readExceptions({ exceptions: "x" })).toEqual([]);
  });
});
