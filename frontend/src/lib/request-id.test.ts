import { describe, expect, it, vi } from "vitest";

import { createRequestId } from "./request-id";

describe("createRequestId", () => {
  it("uses the browser native UUID implementation when available", () => {
    const randomUUID = vi.fn(() => "native-id");
    const source = { randomUUID, getRandomValues: vi.fn() } as unknown as Crypto;

    expect(createRequestId(source)).toBe("native-id");
    expect(randomUUID).toHaveBeenCalledOnce();
  });

  it("creates an RFC 4122 v4 id when an HTTP origin has no randomUUID", () => {
    const source = {
      getRandomValues: (bytes: Uint8Array) => bytes.fill(0),
    } as unknown as Crypto;

    expect(createRequestId(source)).toBe("00000000-0000-4000-8000-000000000000");
  });

  it("fails explicitly when the browser has no secure random source", () => {
    expect(() => createRequestId(null)).toThrow("Secure request identifier generation is unavailable");
  });
});
