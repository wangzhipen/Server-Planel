import { describe, expect, it } from "vitest";
import { findGlance, percent } from "./host-link";

describe("host link card data", () => {
  const overview = { overview: { hosts: { items: [{ hostId: "h1", name: "web01", address: "10.0.0.1", status: "online", metrics: { cpu: { available: true, value: 12.4 } } }] } } };
  it("finds the host in the monitoring overview", () => {
    expect(findGlance(overview, "h1")?.name).toBe("web01");
    expect(findGlance(overview, "h2")).toBeUndefined();
    expect(findGlance(undefined, "h1")).toBeUndefined();
    expect(findGlance({}, "h1")).toBeUndefined();
  });
  it("shows only available, finite percentages, clamped", () => {
    expect(percent({ available: true, value: 12.4 })).toBe(12.4);
    expect(percent({ available: false, value: 50 })).toBeUndefined();
    expect(percent({ available: true, value: Number.NaN })).toBeUndefined();
    expect(percent({ available: true, value: 140 })).toBe(100);
    expect(percent(undefined)).toBeUndefined();
  });
});
