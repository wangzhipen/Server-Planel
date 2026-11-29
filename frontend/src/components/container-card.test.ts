import { describe, expect, it } from "vitest";
import { findContainer } from "./container-card";

const items = [{ containerId: "0123456789abcdef", name: "/web" }, { containerId: "fedcba987654", name: "db" }];

describe("findContainer", () => {
  it("takes a name, a short ID or a full one", () => {
    expect(findContainer(items, "web")).toBe(items[0]);
    expect(findContainer(items, "0123456789ab")).toBe(items[0]);
    expect(findContainer(items, "fedcba9876543210")).toBe(items[1]);
  });
  it("does not guess from a fragment", () => {
    expect(findContainer(items, "0123")).toBeUndefined();
    expect(findContainer(undefined, "web")).toBeUndefined();
  });
});
