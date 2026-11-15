import { afterEach, describe, expect, it, vi } from "vitest";
import { v8Api } from "@/api/v8";
import { lazyOpener, reauthRequest } from "@/components/reauth-host";

function replies(...answers: Array<[number, unknown]>) {
  const fetch = vi.fn(async () => {
    const [status, body] = answers.shift() ?? [500, {}];
    return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

describe("identity check before sensitive actions", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("asks once and sends the request again", async () => {
    const fetch = replies([403, { success: false, code: "REAUTH_REQUIRED", message: "请先确认身份" }], [200, { success: true, token: "spk_x" }]);
    const ask = vi.fn(async () => true);
    vi.stubGlobal("window", Object.assign(new EventTarget(), { serverPanelReauth: ask }));
    await expect(v8Api.call("POST", "/api/v8/account/api-tokens", { name: "ci" })).resolves.toMatchObject({ token: "spk_x" });
    expect(ask).toHaveBeenCalledTimes(1);
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it("a cancelled prompt keeps the refusal", async () => {
    replies([403, { success: false, code: "REAUTH_REQUIRED", message: "请先确认身份" }]);
    vi.stubGlobal("window", Object.assign(new EventTarget(), { serverPanelReauth: async () => false }));
    await expect(v8Api.call("POST", "/api/v8/account/api-tokens", { name: "ci" })).rejects.toMatchObject({ status: 403 });
  });

  it("does not ask twice for the same request", async () => {
    const fetch = replies([403, { code: "REAUTH_REQUIRED" }], [403, { code: "REAUTH_REQUIRED" }]);
    const ask = vi.fn(async () => true);
    vi.stubGlobal("window", Object.assign(new EventTarget(), { serverPanelReauth: ask }));
    await expect(v8Api.call("DELETE", "/api/v8/hosts/h1")).rejects.toMatchObject({ status: 403 });
    expect(ask).toHaveBeenCalledTimes(1);
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it("other refusals do not ask", async () => {
    replies([403, { success: false, message: "permission denied" }]);
    const ask = vi.fn(async () => true);
    vi.stubGlobal("window", Object.assign(new EventTarget(), { serverPanelReauth: ask }));
    await expect(v8Api.call("POST", "/api/v8/users", {})).rejects.toMatchObject({ status: 403 });
    expect(ask).not.toHaveBeenCalled();
  });

  it("concurrent requests share one prompt", async () => {
    let release: (ok: boolean) => void = () => undefined;
    const open = vi.fn(() => new Promise<boolean>((resolve) => { release = resolve; }));
    const ask = reauthRequest(open);
    const first = ask();
    const second = ask();
    release(true);
    await expect(Promise.all([first, second])).resolves.toEqual([true, true]);
    expect(open).toHaveBeenCalledTimes(1);
    void ask();
    expect(open).toHaveBeenCalledTimes(2);
  });
});

describe("lazyOpener", () => {
  it("opens the dialog once it has loaded and mounted, and reuses it", async () => {
    const lazy = lazyOpener(async () => { setTimeout(() => lazy.ready(async () => true), 0); });
    await expect(lazy.open()).resolves.toBe(true);
    let loads = 0;
    const again = lazyOpener(async () => { loads += 1; setTimeout(() => again.ready(async () => true), 0); });
    await Promise.all([again.open(), again.open()]);
    await again.open();
    expect(loads).toBe(1);
  });

  it("answers false when the dialog chunk cannot load", async () => {
    const lazy = lazyOpener(() => Promise.reject(new Error("offline")));
    await expect(lazy.open()).resolves.toBe(false);
  });

  it("answers false for prompts waiting when the dialog goes away", async () => {
    const lazy = lazyOpener(async () => { setTimeout(() => lazy.ready(null), 0); });
    await expect(lazy.open()).resolves.toBe(false);
  });
});
