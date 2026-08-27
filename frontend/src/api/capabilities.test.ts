import { describe, expect, it } from "vitest";
import { hasCapability } from "@/api/capabilities";

describe("CapabilityFrontendContractTest", () => {
  it("accepts normalized business capabilities and legacy Agent names", () => {
    expect(hasCapability(["monitor.realtime"], "monitoring")).toBe(true);
    expect(hasCapability(["docker_management"], "docker")).toBe(true);
    expect(hasCapability(["inventory"], "software")).toBe(true);
  });

  it("does not infer a missing capability", () => {
    expect(hasCapability(["service.list"], "docker")).toBe(false);
    expect(hasCapability(["system.info"], "processes")).toBe(false);
  });
});
