import { describe, expect, it } from "vitest";
import { credentialAgeDays, credentialRotationDays, credentialUseLabel, sortCredentials } from "./credentials-card";

const tx = (zh: string) => zh;
const now = Date.parse("2026-11-09T00:00:00Z");
const daysAgo = (days: number) => new Date(now - days * 86_400_000).toISOString();

describe("credentials card", () => {
  it("counts whole days since the last change", () => {
    expect(credentialAgeDays(daysAgo(3), now)).toBe(3);
    expect(credentialAgeDays(undefined, now)).toBeUndefined();
    expect(credentialAgeDays("not a date", now)).toBeUndefined();
    expect(credentialAgeDays(new Date(now + 60_000).toISOString(), now)).toBe(0);
  });

  it("lists the stalest first and can keep only those due", () => {
    const items = [
      { id: "b", displayName: "b", configured: true, hasPrivateKey: false, updatedAt: daysAgo(10) },
      { id: "a", displayName: "a", configured: true, hasPrivateKey: false, updatedAt: daysAgo(credentialRotationDays + 5) },
      { id: "c", displayName: "c", configured: true, hasPrivateKey: false },
    ];
    expect(sortCredentials(items, false, now).map((item) => item.id)).toEqual(["a", "b", "c"]);
    expect(sortCredentials(items, true, now).map((item) => item.id)).toEqual(["a"]);
  });

  it("names each kind of use", () => {
    expect(credentialUseLabel({ kind: "backup-policy", id: "p", name: "n" }, tx)).toBe("备份策略");
    expect(credentialUseLabel({ kind: "other", id: "p", name: "n" }, tx)).toBe("other");
  });
});
