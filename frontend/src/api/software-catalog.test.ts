import { describe, expect, it, vi } from "vitest";
import { v8Api } from "@/api/v8";

describe("generated software catalog queries", () => {
  it("sends search and pagination instead of silently using the first page", async () => {
    const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ success: true, software: [] })));
    vi.stubGlobal("fetch", fetch);
    try {
      await v8Api.listSoftwareCatalog({ query: { q: "docker-compose", page: 1, pageSize: 100 } });
      expect(fetch.mock.calls[0][0]).toBe("/api/v8/software/catalog?q=docker-compose&page=1&pageSize=100");
    } finally { vi.unstubAllGlobals(); }
  });
});
