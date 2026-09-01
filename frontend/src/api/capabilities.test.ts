import { describe, expect, it } from "vitest";
import { hasCapability, hasCapabilityMatrix } from "@/api/capabilities";

describe("CapabilityFrontendContractTest", () => {
  it("accepts normalized business capabilities and Agent aliases", () => {
    expect(hasCapability(["monitor.realtime"], "monitoring")).toBe(true);
    expect(hasCapability(["docker_management"], "docker")).toBe(true);
    expect(hasCapability(["inventory"], "inventory")).toBe(true);
    expect(hasCapability(["inventory"], "software")).toBe(false);
  });

  it("does not infer a missing capability", () => {
    expect(hasCapability(["service.list"], "docker")).toBe(false);
    expect(hasCapability(["system.info"], "processes")).toBe(false);
  });

  it("requires an explicit server-supported matrix entry", () => {
    expect(
      hasCapabilityMatrix(
        [{ name: "terminal", status: "SUPPORTED" }],
        "terminal",
      ),
    ).toBe(true);
    expect(
      hasCapabilityMatrix(
        [{ name: "terminal", status: "NOT_SUPPORTED" }],
        "terminal",
      ),
    ).toBe(false);
    expect(hasCapabilityMatrix(undefined, "terminal")).toBe(false);
  });
});
