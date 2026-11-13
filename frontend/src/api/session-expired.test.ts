import { afterEach, describe, expect, it, vi } from "vitest";
import { v8Api } from "@/api/v8";

function respond(status: number, body: unknown) {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })));
}

async function expiredAfter(status: number, body: unknown) {
  respond(status, body);
  const page = new EventTarget();
  vi.stubGlobal("window", page);
  const expired = vi.fn();
  page.addEventListener("server-panel:session-expired", expired);
  await v8Api.call("GET", "/api/v8/ai/providers/p1/models").catch(() => undefined);
  return expired.mock.calls.length;
}

describe("session expiry", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("a 401 from the panel ends the sign-in session", async () => {
    expect(await expiredAfter(401, { success: false, message: "authentication required" })).toBe(1);
  });

  it("an AI provider refusing its key does not send the page to sign-in", async () => {
    // Older panels answered a bad provider key with 401; the assistant page
    // then looped through the sign-in page.
    expect(await expiredAfter(401, { success: false, code: "AI_PROVIDER_AUTH", message: "AI provider authentication failed" })).toBe(0);
    expect(await expiredAfter(502, { success: false, code: "AI_PROVIDER_AUTH", message: "AI provider authentication failed" })).toBe(0);
  });

  it("keeps the server's message on the error", async () => {
    respond(502, { success: false, code: "AI_PROVIDER_AUTH", message: "AI provider authentication failed" });
    await expect(v8Api.call("GET", "/api/v8/ai/providers/p1/models")).rejects.toMatchObject({ status: 502, message: "AI provider authentication failed" });
  });
});
