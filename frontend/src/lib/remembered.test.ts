import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { readRemembered, writeRemembered } from "@/lib/remembered";

function stubWindow(desktop: boolean) {
  const items = new Map<string, string>();
  vi.stubGlobal("window", {
    __SP_DESKTOP__: desktop ? { version: "t", windowId: "main", platform: "windows" } : undefined,
    localStorage: { getItem: (key: string) => items.get(key) ?? null, setItem: (key: string, value: string) => { items.set(key, value); } },
  });
}

describe("remembered values", () => {
  beforeEach(() => stubWindow(true));
  afterEach(() => vi.unstubAllGlobals());

  it("comes back as written", () => {
    writeRemembered("alerts.query", "nginx");
    writeRemembered("audit.system", true);
    expect(readRemembered("alerts.query", "")).toBe("nginx");
    expect(readRemembered("audit.system", false)).toBe(true);
  });

  it("falls back when nothing or something else is stored", () => {
    expect(readRemembered("unknown", "firing")).toBe("firing");
    writeRemembered("alerts.level", 3);
    expect(readRemembered("alerts.level", "")).toBe("");
  });

  it("does not remember without a name", () => {
    writeRemembered("", "x");
    expect(readRemembered("", "fallback")).toBe("fallback");
  });

  it("does nothing in a browser", () => {
    stubWindow(false);
    writeRemembered("alerts.query", "nginx");
    expect(readRemembered("alerts.query", "")).toBe("");
  });
});
