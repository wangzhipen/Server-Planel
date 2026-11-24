import { describe, expect, it } from "vitest";
import { computeVirtualRange } from "./virtual-list";

describe("computeVirtualRange", () => {
  it("handles empty list", () => {
    expect(computeVirtualRange(0, 20, 0, 400)).toEqual({
      start: 0,
      end: 0,
      paddingTop: 0,
      paddingBottom: 0,
    });
  });

  it("clamps start and end with overscan at top", () => {
    const range = computeVirtualRange(5000, 20, 0, 400, 10);
    expect(range.start).toBe(0);
    expect(range.end).toBe(40);
    expect(range.paddingTop).toBe(0);
    expect(range.paddingBottom).toBe((5000 - 40) * 20);
  });

  it("computes middle window and symmetric spacers", () => {
    const range = computeVirtualRange(5000, 20, 2000, 400, 5);
    expect(range.start).toBe(95);
    expect(range.end).toBe(125);
    expect(range.paddingTop).toBe(95 * 20);
    expect(range.paddingBottom).toBe((5000 - 125) * 20);
  });

  it("clamps end at total near the bottom", () => {
    const range = computeVirtualRange(500, 20, 9800, 400, 10);
    expect(range.end).toBe(500);
    expect(range.paddingBottom).toBe(0);
  });
});
