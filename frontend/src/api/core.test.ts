import { describe, expect, it, vi } from "vitest";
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

  it("normalizes the legacy Go host envelope at the bridge boundary", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ Hosts: [{ ID: "host-1", Name: "测试主机", Address: "192.0.2.10", ConnectionMode: "agent", Enabled: true }] }), { status: 200, headers: { "Content-Type": "application/json" } }));
    try {
      const response = await coreApi.listHosts();
      expect(response.hosts[0]).toMatchObject({ id: "host-1", name: "测试主机", address: "192.0.2.10", connectionMode: "agent", enabled: true });
    } finally {
      fetchMock.mockRestore();
    }
  });
});
