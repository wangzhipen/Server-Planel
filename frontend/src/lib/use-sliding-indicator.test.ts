import { describe, expect, it } from "vitest";
import { indicatorBox, indicatorStyle } from "./use-sliding-indicator";

describe("sliding indicator", () => {
  it("moves to the selected item's box and slides once placed", () => {
    const box = { left: 4, top: 52, width: 40, height: 40 };
    expect(indicatorStyle(box, true)).toEqual({ width: 40, height: 40, transform: "translate3d(4px, 52px, 0)", opacity: 1, transition: undefined });
    // The first placement does not fly in from the corner.
    expect(indicatorStyle(box, false).transition).toBe("none");
  });
  it("hides when nothing is selected or the list is gone", () => {
    expect(indicatorStyle(null, true).opacity).toBe(0);
    expect(indicatorBox(null, ".x")).toBeNull();
  });
});
