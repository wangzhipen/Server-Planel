import { beforeAll, describe, expect, it, vi } from "vitest";
import { asyncCacheKeysForTests, cacheResponseForTests, createRequestGate, invalidateAsyncCache, isRateLimitedError, runBounded, readFailureState, setAsyncCacheNamespace } from "./use-async";

describe("request gate", () => {
  it("invalidates an older request when a newer request starts", () => {
    const gate = createRequestGate();
    const first = gate.begin();
    const second = gate.begin();
    expect(first.signal.aborted).toBe(true);
    expect(gate.isCurrent(first.token)).toBe(false);
    expect(gate.isCurrent(second.token)).toBe(true);
  });

  it("invalidates requests after cancellation", () => {
    const gate = createRequestGate();
    const request = gate.begin();
    gate.cancel();
    expect(request.signal.aborted).toBe(true);
    expect(gate.isCurrent(request.token)).toBe(false);
  });

  it("recognizes rate limits without treating unrelated server errors as limits", () => {
    expect(isRateLimitedError({ status: 429 })).toBe(true);
    expect(isRateLimitedError(new Error("rate limit exceeded"))).toBe(true);
    expect(isRateLimitedError({ status: 500, message: "server error" })).toBe(false);
  });
});

// The hook's timers and cache events go through window; node has none.
const events: string[] = [];
beforeAll(() => {
  (globalThis as unknown as { window: unknown }).window = {
    setTimeout: globalThis.setTimeout.bind(globalThis),
    clearTimeout: globalThis.clearTimeout.bind(globalThis),
    dispatchEvent: (event: Event) => { events.push(event.type); return true; },
  };
  (globalThis as unknown as { CustomEvent: unknown }).CustomEvent ??= class extends Event { detail: unknown; constructor(type: string, init?: { detail?: unknown }) { super(type); this.detail = init?.detail; } };
});

describe("bounded requests", () => {
  it("retries a failing read and returns the later answer", async () => {
    const factory = vi.fn().mockRejectedValueOnce(new Error("network")).mockRejectedValueOnce(new Error("network")).mockResolvedValue("ok");
    const controller = new AbortController();
    await expect(runBounded(factory, false, controller.signal, () => controller.abort(), 0, 3, 0)).resolves.toBe("ok");
    expect(factory).toHaveBeenCalledTimes(3);
  });

  it("gives up after the retry budget", async () => {
    const factory = vi.fn().mockRejectedValue(new Error("down"));
    const controller = new AbortController();
    await expect(runBounded(factory, false, controller.signal, () => controller.abort(), 0, 2, 0)).rejects.toThrow("down");
    expect(factory).toHaveBeenCalledTimes(3);
  });

  it("does not retry a rate limit", async () => {
    const factory = vi.fn().mockRejectedValue({ status: 429, message: "slow down" });
    const controller = new AbortController();
    await expect(runBounded(factory, false, controller.signal, () => controller.abort(), 0, 3, 0)).rejects.toEqual({ status: 429, message: "slow down" });
    expect(factory).toHaveBeenCalledTimes(1);
  });

  it("times out a hung request and cancels it", async () => {
    const controller = new AbortController();
    const cancel = vi.fn(() => controller.abort());
    const hung = (signal: AbortSignal) => new Promise<string>((_, reject) => signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError"))));
    await expect(runBounded(hung, true, controller.signal, cancel, 20, 0, 0)).rejects.toMatchObject({ name: "TimeoutError" });
    expect(cancel).toHaveBeenCalled();
  });

  it("stops when the request was cancelled before it started", async () => {
    const controller = new AbortController();
    controller.abort();
    const factory = vi.fn().mockResolvedValue("never");
    await expect(runBounded(factory, false, controller.signal, () => undefined, 0, 3, 0)).rejects.toMatchObject({ name: "AbortError" });
    expect(factory).not.toHaveBeenCalled();
  });
});

describe("response cache", () => {
  it("hands anonymous reads to the first signed-in user, and clears them for the next user", () => {
    cacheResponseForTests("hosts-list", [1]);
    setAsyncCacheNamespace("alice");
    expect(asyncCacheKeysForTests().cached).toContain("alice:hosts-list");
    expect(asyncCacheKeysForTests().cached).not.toContain("anonymous:hosts-list");
    setAsyncCacheNamespace("bob");
    expect(asyncCacheKeysForTests().cached).toEqual([]);
    expect(events).toContain("server-panel:async-cache-reset");
  });

  it("invalidates only the matching keys", () => {
    cacheResponseForTests("docker-h1", 1);
    cacheResponseForTests("hosts-list", 2);
    invalidateAsyncCache("docker-");
    expect(asyncCacheKeysForTests().cached).toEqual(["bob:hosts-list"]);
    expect(events).toContain("server-panel:async-cache-invalidated");
  });
});

it("keeps same-user host data through a failed background refresh",()=>{
 const data={hosts:[{id:"host-a"}]};const error=new Error("network timeout");
 const state=readFailureState({data,status:"refreshing",loading:false,refreshing:true},error);
 expect(state.data).toBe(data);expect(state.error).toBe(error);expect(state.refreshing).toBe(false);
 expect(readFailureState({status:"loading",loading:true,refreshing:false},error).status).toBe("error");
});
