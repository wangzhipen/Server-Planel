import { describe, expect, it, vi } from "vitest";

vi.mock("@/i18n", () => ({ definePageMessages: () => undefined, localize: (_zh: string, en: string) => en, useI18n: () => ({ t: (key: string) => key, tx: (_zh: string, en: string) => en }) }));

import { verifyState } from "./alert-loop";

describe("alert loop verify step", () => {
  it("follows the fix first, then the alert", () => {
    expect(verifyState({ state: "resolved", remediation: { status: "verified" } }).key).toBe("verified");
    expect(verifyState({ state: "firing", remediation: { status: "unresolved" } })).toEqual({ key: "unresolved", tone: "danger" });
    expect(verifyState({ state: "firing", remediation: { status: "cancelled" } }).key).toBe("failed");
    expect(verifyState({ state: "resolved", resolvedAt: "2026-11-13T09:00:00Z" }).key).toBe("resolvedAlone");
    // A dry run changed nothing, so it never counts as verified.
    expect(verifyState({ state: "firing", remediation: { status: "dryrun" } }).key).toBe("dryrun");
    expect(verifyState({ state: "firing", remediation: { status: "skipped" } }).tone).toBe("warning");
    expect(verifyState({ state: "firing" }).key).toBe("stillFiring");
    expect(verifyState({ state: "closed" }).key).toBe("none");
  });
});
