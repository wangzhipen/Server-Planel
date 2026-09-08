import { describe, expect, it, vi } from "vitest";
import { coreApi, CORE_CONTRACT_VERSION } from "@/api/core";
import { v8Api } from "@/api/v8";

describe("V8 core API client", () => {
  it("exposes the V8 contract version", () => {
    expect(CORE_CONTRACT_VERSION).toBe("v8");
  });

  it("builds host-scoped WebSocket URLs without credentials", () => {
    const terminal = coreApi.terminalURL("host/one", "agent");
    const files = coreApi.fileURL("host/one", "direct");
    expect(terminal).toContain("host%2Fone");
    expect(terminal).toContain("purpose=shell");
    expect(files).toContain("host%2Fone");
    expect(files).not.toMatch(/password|token|secret|credential|api[_-]?key/i);
  });

  it("reads the typed V8 host envelope", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ success: true, hosts: [{ id: "host-1", name: "测试主机", address: "192.0.2.10", connectionMode: "agent", enabled: true }] }), { status: 200, headers: { "Content-Type": "application/json" } }));
    try {
      const response = await coreApi.listHosts();
      expect(response.hosts[0]).toMatchObject({ id: "host-1", name: "测试主机", address: "192.0.2.10", connectionMode: "agent", enabled: true });
    } finally {
      fetchMock.mockRestore();
    }
  });

  it("keeps transfer lifecycle actions on the canonical V8 paths", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({ success: true, task: { id: "transfer-1", status: "running" } }), { status: 200, headers: { "Content-Type": "application/json" } }));
    try {
      await coreApi.getTransfer("transfer-1");
      await coreApi.startTransfer("transfer-1");
      await coreApi.resumeTransfer("transfer-1");
      await coreApi.cancelTransfer("transfer-1");
      expect(fetchMock).toHaveBeenNthCalledWith(1, "/api/v8/transfers/transfer-1", expect.anything());
      expect(fetchMock).toHaveBeenNthCalledWith(2, "/api/v8/transfers/transfer-1/start", expect.objectContaining({ method: "POST" }));
      expect(fetchMock).toHaveBeenNthCalledWith(3, "/api/v8/transfers/transfer-1/resume", expect.objectContaining({ method: "POST" }));
      expect(fetchMock).toHaveBeenNthCalledWith(4, "/api/v8/transfers/transfer-1/cancel", expect.objectContaining({ method: "POST" }));
    } finally {
      fetchMock.mockRestore();
    }
  });

  it("serializes object query options on generated V8 list endpoints", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ success: true, tasks: [] }), { status: 200, headers: { "Content-Type": "application/json" } }));
    try {
      await v8Api.listTasks({ query: { source: "backup", limit: 100, offset: 0 } });
      expect(fetchMock).toHaveBeenCalledWith(
        "/api/v8/tasks?source=backup&limit=100&offset=0",
        expect.objectContaining({ credentials: "include" }),
      );
    } finally {
      fetchMock.mockRestore();
    }
  });
});
