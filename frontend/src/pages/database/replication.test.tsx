import { describe, expect, it } from "vitest";
import { replicaHealthy } from "./replication";

describe("replica health", () => {
  it("matches the watcher: stopped is unhealthy, lag only over the threshold", () => {
    expect(replicaHealthy(undefined, 300)).toBe(true);
    expect(replicaHealthy({ sourceHost: "10.0.0.5", ioRunning: true, sqlRunning: true, lagSeconds: 12 }, 300)).toBe(true);
    expect(replicaHealthy({ sourceHost: "10.0.0.5", ioRunning: true, sqlRunning: true }, 300)).toBe(true);
    expect(replicaHealthy({ sourceHost: "10.0.0.5", ioRunning: true, sqlRunning: true, lagSeconds: 301 }, 300)).toBe(false);
    expect(replicaHealthy({ sourceHost: "10.0.0.5", ioRunning: false, sqlRunning: true }, 300)).toBe(false);
  });
});
