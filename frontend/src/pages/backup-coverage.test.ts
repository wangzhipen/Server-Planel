import { describe, expect, it } from "vitest";
import { needsOffsite, type Coverage } from "./backup-coverage";

const base: Coverage = { policyId: "p", name: "site", copies: 2, media: ["disk"], offsite: false, pending: 0, targets: [], state: "local" };

describe("3-2-1 check", () => {
  it("offers the offsite button only where nothing will fix it by itself", () => {
    expect(needsOffsite(base)).toBe(true);
    expect(needsOffsite({ ...base, state: "ok", copies: 3, offsite: true })).toBe(false);
    expect(needsOffsite({ ...base, state: "none" })).toBe(false);
    // An older copy is offsite and a target copies the policy: the next run catches up.
    expect(needsOffsite({ ...base, state: "stale", targets: ["cos"] })).toBe(false);
    // Uploading now.
    expect(needsOffsite({ ...base, state: "stale", pending: 1 })).toBe(false);
    // An older copy was sent by hand and no target copies it any more.
    expect(needsOffsite({ ...base, state: "stale", offsiteAt: "2026-11-01T00:00:00Z" })).toBe(true);
  });
});
