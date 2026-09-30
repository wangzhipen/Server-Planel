import { describe, expect, it } from "vitest";
import { hasCapability, hasCapabilityMatrix, hostCapabilityReady } from "@/api/capabilities";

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

describe("AI host tools share the server capability decision", () => {
  const supported = [{name:"monitoring",status:"SUPPORTED",source:"direct-ssh"}];
  it("accepts supported Direct SSH without an Agent list", () => {
    expect(hostCapabilityReady("direct",{agent:{status:"offline"},capabilityMatrix:supported},"monitoring")).toBe(true);
  });
  it("rejects unknown/denied Direct SSH and disconnected Agent instead of guessing", () => {
    expect(hostCapabilityReady("direct",undefined,"monitoring")).toBe(false);
    expect(hostCapabilityReady("direct",{agent:{status:"online"},capabilityMatrix:[{name:"monitoring",status:"PERMISSION_DENIED"}]},"monitoring")).toBe(false);
    expect(hostCapabilityReady("agent",{agent:{status:"offline"},capabilityMatrix:supported},"monitoring")).toBe(false);
    expect(hostCapabilityReady("agent",{agent:{status:"online"},capabilityMatrix:supported},"monitoring")).toBe(true);
  });
});
