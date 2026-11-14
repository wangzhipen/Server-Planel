import { describe, expect, it } from "vitest";
import {
  preservesGlobalHostContextRoute,
  reconcileHostSelection,
  resolveRequestedHostRoute,
} from "./app-store";

describe("central host context reconciliation", () => {
  it("keeps an accessible URL or storage selection", () => {
    expect(reconcileHostSelection("host-2", ["host-1", "host-2"])).toBe("host-2");
  });

  it("falls back when a selected host is no longer accessible", () => {
    expect(reconcileHostSelection("revoked", ["host-1", "host-2"])).toBe("host-1");
    expect(reconcileHostSelection("revoked", [])).toBe("");
  });

  it("chooses the preferred online host instead of an offline one listed first", () => {
    expect(reconcileHostSelection("", ["web01", "web02"], "web02")).toBe("web02");
    expect(reconcileHostSelection("web01", ["web01", "web02"], "web02")).toBe("web01");
    expect(reconcileHostSelection("", ["web01"], "gone")).toBe("web01");
  });

  it("keeps global VM Lab and remote desktop pages mounted when host context initializes", () => {
    expect(preservesGlobalHostContextRoute("/app/vmlab")).toBe(true);
    expect(preservesGlobalHostContextRoute("/app/remote-desktop")).toBe(true);
    expect(preservesGlobalHostContextRoute("/app/settings/ai")).toBe(true);
    expect(preservesGlobalHostContextRoute("/app/settings/security")).toBe(true);
    expect(preservesGlobalHostContextRoute("/app/apps/containers")).toBe(true);
    expect(preservesGlobalHostContextRoute("/app/apps/compose")).toBe(true);
    expect(preservesGlobalHostContextRoute("/app/docker")).toBe(false);
    expect(preservesGlobalHostContextRoute("/app/settings")).toBe(true);
    expect(preservesGlobalHostContextRoute("/app/apps")).toBe(true);
    expect(preservesGlobalHostContextRoute("/app/ai")).toBe(true);
    expect(preservesGlobalHostContextRoute("/app/files")).toBe(false);
    expect(preservesGlobalHostContextRoute("/app/hosts/host-1/overview")).toBe(false);
  });

  it("trusts an authorized deep-linked host probe while the cached host list is stale", () => {
    expect(
      resolveRequestedHostRoute("host-vm", [], false, "host-vm", undefined),
    ).toBe("accessible");
  });

  it("waits for an in-flight host probe instead of invalidating its deep link", () => {
    expect(resolveRequestedHostRoute("host-vm", [], true, "", undefined)).toBe(
      "loading",
    );
  });

  it("invalidates only after the requested host probe confirms denial or absence", () => {
    expect(
      resolveRequestedHostRoute("host-vm", [], false, "", 403),
    ).toBe("denied");
    expect(
      resolveRequestedHostRoute("host-vm", [], false, "", undefined),
    ).toBe("missing");
  });
});
