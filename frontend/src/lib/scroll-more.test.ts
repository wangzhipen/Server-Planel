import { describe, expect, it } from "vitest";
import { hasMoreBelow } from "./scroll-more";

describe("hasMoreBelow", () => {
  it("is true while items are hidden below", () => {
    expect(hasMoreBelow({ scrollTop: 0, clientHeight: 300, scrollHeight: 420 })).toBe(true);
  });
  it("is false at the bottom, when everything fits, or without a list", () => {
    expect(hasMoreBelow({ scrollTop: 120, clientHeight: 300, scrollHeight: 420 })).toBe(false);
    expect(hasMoreBelow({ scrollTop: 0, clientHeight: 300, scrollHeight: 300 })).toBe(false);
    expect(hasMoreBelow(null)).toBe(false);
  });
});
