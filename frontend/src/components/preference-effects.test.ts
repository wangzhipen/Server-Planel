import { describe, expect, it } from "vitest";
import { monitorAlertKey } from "./preference-effects";

describe("monitor alert key", () => {
  it("matches the alert center's key", () => {
    expect(monitorAlertKey({ ID: "1", RuleID: "r", HostID: "h", MountPoint: "/data" })).toBe("r:h:/data");
    expect(monitorAlertKey({ ID: "1", RuleID: "r", HostID: "h" })).toBe("r:h:");
    expect(monitorAlertKey({ ID: "1" })).toBe("");
  });
});
