import { describe, expect, it } from "vitest";
import { createTranslator } from "@/i18n";
import { securityEventTitle } from "@/pages/security-lynis-text";

// Lynis warnings showed in English in the Chinese fix list (found in
// acceptance, r390).
describe("Lynis warning titles", () => {
  const t = createTranslator("zh-CN");
  it("puts known warnings into words and keeps the rest", () => {
    expect(securityEventTitle({ rule: "lynis.DEB-0880", title: "加固检查警告：All jails in Fail2ban are disabled" }, t)).toBe("加固检查警告：fail2ban 的所有防护规则（jail）都没有启用");
    expect(securityEventTitle({ rule: "lynis.MAIL-8818", title: "加固检查警告：Found some information disclosure in SMTP banner (OS or software name)" }, t)).toContain("SMTP 欢迎信息");
    expect(securityEventTitle({ rule: "lynis.X-1", title: "加固检查警告：Something new" }, t)).toBe("加固检查警告：Something new");
    expect(securityEventTitle({ rule: "host.ssh.newip", title: "SSH 新地址登录" }, t)).toBe("SSH 新地址登录");
  });
  it("speaks English in the English page", () => {
    expect(securityEventTitle({ rule: "lynis.DEB-0880", title: "加固检查警告：All jails in Fail2ban are disabled" }, createTranslator("en-US"))).toBe("Hardening warning: Every fail2ban jail is disabled");
  });
});
