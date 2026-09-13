import { describe, expect, it } from "vitest";
import { createRequestGate, isRateLimitedError } from "./use-async";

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
