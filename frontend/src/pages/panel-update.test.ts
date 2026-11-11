import { describe, expect, it } from "vitest";
import { updatePhase, type PanelUpdate } from "./panel-update";

const base: PanelUpdate = { config: { channel: "stable", feedUrl: "https://u.example" }, current: "v1.0.0-a-r1", available: false, pending: false, installed: true };

describe("updatePhase", () => {
  it("is idle with nothing going on", () => {
    expect(updatePhase(base)).toBe("idle");
  });
  it("follows a download until it ends", () => {
    expect(updatePhase({ ...base, download: { version: "v", bytes: 1, size: 2, done: false } })).toBe("downloading");
    expect(updatePhase({ ...base, download: { version: "v", bytes: 2, size: 2, done: false, error: "does not match" } })).toBe("idle");
  });
  it("waits for the install once the request is written or the unit runs", () => {
    expect(updatePhase({ ...base, pending: true, download: { version: "v", bytes: 2, size: 2, done: true } })).toBe("installing");
    expect(updatePhase({ ...base, last: { state: "running", at: "2026-11-12T00:00:00Z" } })).toBe("installing");
  });
  it("is idle again after a failed upgrade", () => {
    expect(updatePhase({ ...base, last: { state: "failed", message: "rolled back", at: "2026-11-12T00:00:00Z" } })).toBe("idle");
  });
});
