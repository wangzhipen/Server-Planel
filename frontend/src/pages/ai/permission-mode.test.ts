import { describe, expect, it } from "vitest";
import { availablePermissionModes, nextPermissionMode, permissionPayload, storedPermissionMode } from "@/pages/ai/permission-mode";

describe("permission modes", () => {
  it("reads the stored choice and the old auto switch", () => {
    expect(storedPermissionMode({})).toBe("default");
    expect(storedPermissionMode({ permissionMode: "plan" })).toBe("plan");
    expect(storedPermissionMode({ permissionMode: "bogus" })).toBe("default");
    expect(storedPermissionMode({ autonomy: "auto" })).toBe("auto");
    expect(storedPermissionMode({ permissionMode: "acceptEdits", autonomy: "auto" })).toBe("acceptEdits");
  });

  it("drops auto when the administrator turned it off", () => {
    expect(storedPermissionMode({ permissionMode: "auto" }, true)).toBe("default");
    expect(availablePermissionModes(true)).toEqual(["default", "acceptEdits", "plan"]);
  });

  it("cycles with Shift+Tab", () => {
    expect(nextPermissionMode("default", false)).toBe("acceptEdits");
    expect(nextPermissionMode("plan", false)).toBe("auto");
    expect(nextPermissionMode("auto", false)).toBe("default");
    expect(nextPermissionMode("plan", true)).toBe("default");
    expect(nextPermissionMode("auto", true)).toBe("default");
  });

  it("sends the mode, and autonomy for auto", () => {
    expect(permissionPayload("default")).toEqual({});
    expect(permissionPayload("plan")).toEqual({ permissionMode: "plan" });
    expect(permissionPayload("auto")).toEqual({ permissionMode: "auto", autonomy: "auto" });
  });
});
