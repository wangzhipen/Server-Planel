import { describe, expect, it } from "vitest";
import { expiryFromInput, localInputValue } from "./user-expiry";

describe("temporary account expiry", () => {
  it("round-trips a local time through RFC 3339", () => {
    const iso = expiryFromInput("2099-03-04T05:06", Date.parse("2026-01-01T00:00:00Z"));
    expect(iso).toMatch(/^2099-03-0[34]T\d\d:06:00Z$/);
    expect(localInputValue(iso)).toBe("2099-03-04T05:06");
  });
  it("refuses empty, invalid and past times", () => {
    const now = Date.parse("2026-11-12T00:00:00Z");
    expect(expiryFromInput("", now)).toBe("");
    expect(expiryFromInput("not a date", now)).toBe("");
    expect(expiryFromInput("2020-01-01T00:00", now)).toBe("");
    expect(localInputValue("nonsense")).toBe("");
  });
});
