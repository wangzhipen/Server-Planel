import { describe, expect, it } from "vitest";
import { deriveHostConnection, resolveHostAvailability } from "./host-availability";

describe("HostAvailabilityState", () => {
  it("distinguishes empty inventory and missing selection", () => {
    expect(resolveHostAvailability({ hostsLoaded: true, hostsCount: 0 })).toBe("NO_HOSTS");
    expect(resolveHostAvailability({ hostsLoaded: true, hostsCount: 2 })).toBe("NO_HOST_SELECTED");
  });

  it("distinguishes agent, direct and capability failures", () => {
    expect(resolveHostAvailability({ hostsLoaded: true, hostsCount: 1, selectedHostId: "h", connectionMode: "agent", agentStatus: "offline", capabilityReady: false, capabilityKnown: true })).toBe("AGENT_OFFLINE");
    expect(resolveHostAvailability({ hostsLoaded: true, hostsCount: 1, selectedHostId: "h", connectionMode: "direct", capabilityReady: false, capabilityKnown: false })).toBe("DIRECT_SSH_UNAVAILABLE");
    expect(resolveHostAvailability({ hostsLoaded: true, hostsCount: 1, selectedHostId: "h", connectionMode: "agent", agentStatus: "online", capabilityReady: false, capabilityKnown: false })).toBe("CAPABILITY_UNAVAILABLE");
  });

  it("never reports ready without a known successful capability check", () => {
    expect(resolveHostAvailability({ hostsLoaded: true, hostsCount: 1, selectedHostId: "h", connectionMode: "agent", agentStatus: "online", capabilityReady: true, capabilityKnown: true })).toBe("READY");
    expect(resolveHostAvailability({ hostsLoaded: true, hostsCount: 1, selectedHostId: "h", connectionMode: "agent", agentStatus: "online" })).toBe("CAPABILITY_UNAVAILABLE");
  });

  it("normalizes transport failures for all host pages", () => {
    expect(deriveHostConnection({ hostsLoaded: true, hostsCount: 1, selectedHostId: "h", selectedHostExists: true, connectionMode: "agent", agentStatus: "online", capabilityReady: true, capabilityKnown: true }).status).toBe("ONLINE");
    expect(deriveHostConnection({ hostsLoaded: true, hostsCount: 1, selectedHostId: "h", selectedHostExists: true, connectionMode: "direct", capabilityKnown: false, capabilityReady: false, error: new Error("SSH host key verification failed") }).status).toBe("HOST_KEY_FAILED");
    expect(deriveHostConnection({ hostsLoaded: true, hostsCount: 1, selectedHostId: "h", selectedHostExists: true, connectionMode: "agent", agentStatus: "offline", capabilityKnown: true, capabilityReady: false }).status).toBe("AGENT_OFFLINE");
  });
});
