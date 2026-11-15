import { describe, expect, it } from "vitest";
import { fixKindOf } from "@/pages/security-fixes";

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
