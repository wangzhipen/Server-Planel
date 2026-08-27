import { describe, expect, it } from "vitest";
import { coreApi, CORE_CONTRACT_VERSION } from "@/api/core";

describe("V8.6 compatibility API client", () => {
  it("exposes the frontend bridge contract version", () => {
    expect(CORE_CONTRACT_VERSION).toBe("v8.6");
  });

  it("builds host-scoped WebSocket URLs without credentials", () => {
    const terminal = coreApi.terminalURL("host/one", "agent");
    const files = coreApi.fileURL("host/one", "direct");
    expect(terminal).toContain("host%2Fone");
    expect(terminal).toContain("purpose=shell");
    expect(files).toContain("host%2Fone");
    expect(files).not.toMatch(/password|token|secret|credential|api[_-]?key/i);
  });
});
