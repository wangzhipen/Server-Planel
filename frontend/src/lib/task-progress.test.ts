import { describe, expect, it } from "vitest";
import { normalizeTaskProgress } from "./task-progress";

describe("normalizeTaskProgress", () => {
  it("does not invent progress when the backend omits it", () => {
    expect(normalizeTaskProgress(undefined)).toBeUndefined();
    expect(normalizeTaskProgress(null)).toBeUndefined();
    expect(normalizeTaskProgress("100")).toBeUndefined();
  });

  it("clamps and rounds a reported backend checkpoint", () => {
    expect(normalizeTaskProgress(42.6)).toBe(43);
    expect(normalizeTaskProgress(-1)).toBe(0);
    expect(normalizeTaskProgress(101)).toBe(100);
  });
});
