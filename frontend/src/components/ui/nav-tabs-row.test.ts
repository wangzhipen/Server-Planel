import { describe, expect, it } from "vitest";
import { rowOf } from "./nav-tabs";

describe("rowOf", () => {
  it("finds the row through the underline, whenever it is read", () => {
    const row = { id: "row" } as unknown as HTMLElement;
    const underline: { current: HTMLElement | null } = { current: null };
    const list = rowOf(underline);
    // Before the underline is mounted there is no row yet...
    expect(list.current).toBeNull();
    // ...and once it is, the same ref object finds it (no stale capture).
    underline.current = { parentElement: row } as unknown as HTMLElement;
    expect(list.current).toBe(row);
  });
  it("is empty when the underline has no parent", () => {
    expect(rowOf({ current: { parentElement: null } as unknown as HTMLElement }).current).toBeNull();
  });
});
