import { describe, expect, it } from "vitest";
import { auditorPath } from "@/lib/auditor";

describe("auditorPath", () => {
  it("keeps auditors on the audit pages, notifications and their account", () => {
    expect(auditorPath("/audit")).toBe(true);
    expect(auditorPath("/audit/?view=detect")).toBe(true);
    expect(auditorPath("/notifications")).toBe(true);
    expect(auditorPath("/settings/account")).toBe(true);
  });
  it("sends them away from everything else", () => {
    expect(auditorPath("/")).toBe(false);
    expect(auditorPath("/hosts/host-1")).toBe(false);
    expect(auditorPath("/settings/general")).toBe(false);
    expect(auditorPath("/auditx")).toBe(false);
  });
});
