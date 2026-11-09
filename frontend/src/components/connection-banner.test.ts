import { describe, expect, it } from "vitest";
import { retryDelay } from "./connection-banner";

describe("connection banner", () => {
  it("checks quickly while down and backs off to the idle pace", () => {
    expect(retryDelay(0)).toBe(30_000);
    expect(retryDelay(1)).toBe(2_000);
    expect(retryDelay(2)).toBe(4_000);
    expect(retryDelay(4)).toBe(16_000);
    expect(retryDelay(5)).toBe(30_000);
    expect(retryDelay(50)).toBe(30_000);
  });
});
