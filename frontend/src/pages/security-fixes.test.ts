import { describe, expect, it } from "vitest";
import { fixKindOf } from "@/pages/security-fixes";

describe("fixKindOf", () => {
  it("sends SSH settings to the SSH policy but not keys or failed logins", () => {
    expect(fixKindOf({ rule: "ssh.permitrootlogin", hostId: "h1", sourceIp: "", evidence: {} })).toBe("ssh");
    expect(fixKindOf({ rule: "ssh.weak_key", hostId: "h1", sourceIp: "", evidence: {} })).toBe("manual");
    expect(fixKindOf({ rule: "ssh.failed_logins", hostId: "h1", sourceIp: "203.0.113.9", evidence: {} })).toBe("block");
    expect(fixKindOf({ rule: "vuln.advisory", hostId: "h1", sourceIp: "", evidence: {} })).toBe("patch");
  });
});
