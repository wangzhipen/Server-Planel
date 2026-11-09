import { describe, expect, it } from "vitest";
import { pageColour } from "./native";

describe("page colour", () => {
  it("is the body's colour, or the page's when a backdrop makes the body see-through", () => {
    expect(pageColour("rgb(243, 241, 236)", "rgba(0, 0, 0, 0)")).toEqual([243, 241, 236]);
    expect(pageColour("rgba(0, 0, 0, 0)", "rgb(25, 24, 22)")).toEqual([25, 24, 22]);
    expect(pageColour("rgba(0, 0, 0, 0)", "rgba(0, 0, 0, 0)")).toBeNull();
  });
});
