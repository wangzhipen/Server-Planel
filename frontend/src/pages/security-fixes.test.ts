import { describe, expect, it } from "vitest";
import { fixKindOf, policyCovers } from "@/pages/security-fixes";

describe("fixKindOf", () => {
  it("sends SSH settings to the SSH policy but not keys or failed logins", () => {
    expect(fixKindOf({ rule: "ssh.permitrootlogin", hostId: "h1", sourceIp: "", evidence: {} })).toBe("ssh");
    expect(fixKindOf({ rule: "ssh.weak_key", hostId: "h1", sourceIp: "", evidence: {} })).toBe("manual");
    expect(fixKindOf({ rule: "ssh.failed_logins", hostId: "h1", sourceIp: "203.0.113.9", evidence: {} })).toBe("block");
    expect(fixKindOf({ rule: "vuln.advisory", hostId: "h1", sourceIp: "", evidence: {} })).toBe("patch");
  });

  // The owner's own SSH logins from new addresses sat under 攻击来源 IP, one
  // click from being banned (found in acceptance, r390).
  it("never offers successful logins for a bulk ban", () => {
    for (const rule of ["host.ssh.newip", "panel.new_ip", "panel.new_device_and_ip", "panel.login_after_failures"]) {
      expect(fixKindOf({ rule, hostId: "h1", sourceIp: "125.45.172.246", evidence: {} })).toBe("manual");
    }
    expect(fixKindOf({ rule: "web.attack", hostId: "h1", sourceIp: "203.0.113.9", evidence: {} })).toBe("block");
  });
});

describe("policyCovers", () => {
  it("keeps only what the latest policy would change under its button", () => {
    const policies = { ssh: { permitRootLogin: "yes", passwordAuthentication: true, maxAuthTries: 4, x11Forwarding: false }, hardening: { items: ["dmesg_restrict"] } };
    expect(policyCovers({ rule: "ssh.permitrootlogin" }, "ssh", policies)).toBe(false);
    expect(policyCovers({ rule: "ssh.x11forwarding" }, "ssh", policies)).toBe(true);
    expect(policyCovers({ rule: "hardening.dmesg_restrict" }, "hardening", policies)).toBe(true);
    expect(policyCovers({ rule: "hardening.kptr_restrict" }, "hardening", policies)).toBe(false);
    expect(policyCovers({ rule: "lynis.AUTH-9286" }, "hardening", policies)).toBe(false);
    expect(policyCovers({ rule: "hardening.kptr_restrict" }, "hardening", undefined)).toBe(true);
  });
});
