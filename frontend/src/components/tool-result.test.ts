import { describe, expect, it } from "vitest";
import { redactSensitive, toToolResultViewModel } from "./tool-result";

describe("tool result view model", () => {
  it("normalizes structured output and redacts sensitive fields", () => {
    const model = toToolResultViewModel({
      toolName: "docker.snapshot",
      status: "success",
      response: { summary: "ready", metrics: { containers: 2 }, apiKey: "secret", warnings: ["slow"] },
    });
    expect(model.title).toBe("docker.snapshot");
    expect(model.metrics).toEqual([["containers", "2"]]);
    expect(model.warnings).toEqual(["slow"]);
    expect(model.raw).toContain("[redacted]");
    expect(model.raw).not.toContain("secret");
  });

  it("redacts nested credentials before raw rendering", () => {
    expect(redactSensitive({ auth: { password: "p", value: "ok" } })).toEqual({ auth: { password: "[redacted]", value: "ok" } });
    const model = toToolResultViewModel({ detail: "{\"password\":\"p\",\"status\":\"ok\"}" });
    expect(model.raw).not.toContain("\"p\"");
    expect(model.raw).toContain("[redacted]");
  });

  it("keeps a server confirmation capability available to the action card", () => {
    const model = toToolResultViewModel({
      toolName: "service.restart",
      status: "confirmation_required",
      result: { confirmationToken: "opaque-plan", risk: "L2", hostId: "host-1" },
    });
    expect(model.confirmationToken).toBe("opaque-plan");
    expect(model.risk).toBe("L2");
    expect(model.raw).not.toContain("opaque-plan");
  });
});
