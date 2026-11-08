import { describe, expect, it } from "vitest";
import { healthSummary, type ComposeService } from "./compose-manage";

const service = (state: string, health?: string): ComposeService => ({ service: "s", name: `n-${state}-${health}`, image: "i", state, health, status: "" });

describe("compose health", () => {
  it("counts running, healthy, unhealthy and stopped services", () => {
    expect(healthSummary([service("running", "healthy"), service("running", "unhealthy"), service("running", "starting"), service("exited"), service("running")])).toEqual({ total: 5, running: 4, healthy: 1, unhealthy: 1, starting: 1, stopped: 1 });
  });
});
