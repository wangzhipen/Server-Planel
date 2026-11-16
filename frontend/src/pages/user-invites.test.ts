import { describe, expect, it } from "vitest";
import { inviteRequest, inviteStatusTone, type InviteForm } from "./user-invites";

const base: InviteForm = { email: "  new@example.com ", role: "member", level: "manage", hostIds: ["web01"], days: 3, send: true };

describe("invitation requests", () => {
  it("keeps hosts and the level for members", () => {
    expect(inviteRequest(base, "zh-CN")).toEqual({ email: "new@example.com", role: "member", level: "manage", hostIds: ["web01"], days: 3, send: true, language: "zh-CN" });
  });
  it("gives administrators no hosts and read-only members only view access", () => {
    expect(inviteRequest({ ...base, role: "admin" }, "en-US")).toMatchObject({ level: "", hostIds: [] });
    expect(inviteRequest({ ...base, role: "readonly" }, "en-US")).toMatchObject({ level: "view", hostIds: ["web01"] });
  });
  it("keeps the link lifetime within 1 to 7 days", () => {
    expect(inviteRequest({ ...base, days: 0 }, "en-US").days).toBe(2);
    expect(inviteRequest({ ...base, days: 30 }, "en-US").days).toBe(7);
    expect(inviteRequest({ ...base, days: -4 }, "en-US").days).toBe(1);
    expect(inviteRequest({ ...base, days: Number.NaN }, "en-US").days).toBe(2);
  });
  it("has a tone for every status", () => {
    expect(Object.keys(inviteStatusTone).sort()).toEqual(["expired", "pending", "revoked", "used"]);
  });
});
