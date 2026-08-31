import { describe, expect, it } from "vitest";
import { RUNTIME_CAPABILITY_KEYS, getCapabilityMetadata } from "./capability-labels";

const SERVER_RUNTIME_KEYS = [
  "monitoring", "terminal", "files", "transfer", "software", "services", "processes", "cron", "network", "docker", "compose", "apps", "website", "database", "backup", "plugins", "automation", "ai", "users", "settings", "diagnostics", "updates", "runtimeConsistency", "aiHealthInspector", "aiIncidentAnalysis", "aiKnowledge", "backupPolicies", "pluginFramework", "multiHost", "hostGroups", "batchOperations", "appMarketplace", "appLifecycle", "pluginMarketplace", "pluginContract", "notifications", "globalSearch", "quickActions", "aiMultiHost", "aiAppAssistant", "hostSSE", "mcpConnectors",
].sort();

describe("CapabilityMetadata", () => {
  it("covers every key in the server runtime manifest", () => {
    expect([...RUNTIME_CAPABILITY_KEYS].sort()).toEqual(SERVER_RUNTIME_KEYS);
    for (const key of SERVER_RUNTIME_KEYS) {
      const metadata = getCapabilityMetadata(key);
      expect(metadata?.key).toBe(key);
      expect(metadata?.displayName).toBeTruthy();
      expect(metadata?.description).toBeTruthy();
      expect(metadata?.category).toBeTruthy();
      expect(metadata?.statusLabel).toBeTruthy();
    }
  });

  it("does not expose unknown internal identifiers", () => {
    expect(getCapabilityMetadata("internal-only-key")).toBeUndefined();
  });
});
