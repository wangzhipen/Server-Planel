import { describe, expect, it } from "vitest";
import { reconcileHostSelection } from "./app-store";

describe("central host context reconciliation", () => {
  it("keeps an accessible URL or storage selection", () => {
    expect(reconcileHostSelection("host-2", ["host-1", "host-2"])).toBe("host-2");
  });

  it("falls back when a selected host is no longer accessible", () => {
    expect(reconcileHostSelection("revoked", ["host-1", "host-2"])).toBe("host-1");
    expect(reconcileHostSelection("revoked", [])).toBe("");
  });
});
