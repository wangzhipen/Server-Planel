import { describe, expect, it } from "vitest";
import { guideStepForPath } from "@/lib/guide";
import { guideStepsFor } from "@/components/guide/getting-started";

describe("getting-started guide", () => {
  it("counts the pages that teach something", () => {
    expect(guideStepForPath("/hosts/web01")).toBe("host");
    expect(guideStepForPath("/hosts/web01/files?path=/etc")).toBe("host");
    expect(guideStepForPath("/hosts")).toBeNull();
    expect(guideStepForPath("/ai")).toBe("ai");
    expect(guideStepForPath("/alerts#rules")).toBe("alerts");
    expect(guideStepForPath("/users")).toBe("members");
    expect(guideStepForPath("/aiops")).toBeNull();
    expect(guideStepForPath("/")).toBeNull();
  });

  it("fits the steps to the role", () => {
    const admin = guideStepsFor("admin", true);
    expect(admin).toEqual(expect.arrayContaining(["setup", "addHost", "members", "email", "mfa"]));
    const readonly = guideStepsFor("readonly", true);
    expect(readonly).not.toContain("ai");
    expect(readonly).not.toContain("members");
    expect(readonly).not.toContain("setup");
    const member = guideStepsFor("member", false);
    // Without system mail an address cannot be verified, so it is not asked for.
    expect(member).not.toContain("email");
    expect(member).not.toContain("addHost");
    for (const role of ["admin", "member", "user", "readonly"]) {
      const steps = guideStepsFor(role, true);
      expect(steps[0]).toBe("tour");
      expect(new Set(steps).size).toBe(steps.length);
    }
  });
});
