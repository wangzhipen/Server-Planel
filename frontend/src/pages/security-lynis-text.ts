// Lynis warnings in the reader's language. The fix list showed Lynis's
// English in the Chinese page ("All jails in Fail2ban are disabled"; found in
// acceptance, r390). Known warnings are put into words; the raw text stays in
// the detail, and unknown ones show as they came.
import { definePageMessages } from "@/i18n";

definePageMessages(
  "lynisText",
  {
    prefix: "加固检查警告：{text}",
    fail2banJails: "fail2ban 的所有防护规则（jail）都没有启用",
    smtpBanner: "SMTP 欢迎信息暴露了系统或软件名称",
    vulnerablePackages: "发现有漏洞的软件包",
    reboot: "系统很可能需要重启（内核已更新）",
    iptablesNoRules: "已加载 iptables 模块，但没有任何规则",
    nameservers: "找不到两个可用的 DNS 服务器",
    promiscuous: "发现处于混杂模式的网卡",
  },
  {
    prefix: "Hardening warning: {text}",
    fail2banJails: "Every fail2ban jail is disabled",
    smtpBanner: "The SMTP banner gives away the OS or software name",
    vulnerablePackages: "Vulnerable packages were found",
    reboot: "The system most likely needs a reboot (the kernel was updated)",
    iptablesNoRules: "iptables modules are loaded but there are no rules",
    nameservers: "Two responsive name servers could not be found",
    promiscuous: "A network interface is in promiscuous mode",
  },
);

const KNOWN: Array<[RegExp, string]> = [
  [/^All jails in Fail2ban are disabled/i, "lynisText.fail2banJails"],
  [/^Found some information disclosure in SMTP banner/i, "lynisText.smtpBanner"],
  [/^Found one or more vulnerable packages/i, "lynisText.vulnerablePackages"],
  [/^Reboot of system is most likely needed/i, "lynisText.reboot"],
  [/^iptables module\(s\) loaded, but no rules active/i, "lynisText.iptablesNoRules"],
  [/^Couldn't find 2 responsive nameservers/i, "lynisText.nameservers"],
  [/^Found promiscuous interface/i, "lynisText.promiscuous"],
];

const PREFIX = "加固检查警告：";

/** A security event's title; a known Lynis warning is put into words. */
export function securityEventTitle(event: { rule?: string; title: string }, t: (key: string, values?: Record<string, string>) => string) {
  if (!String(event.rule || "").startsWith("lynis.") || !event.title.startsWith(PREFIX)) return event.title;
  const raw = event.title.slice(PREFIX.length);
  const known = KNOWN.find(([pattern]) => pattern.test(raw));
  return t("lynisText.prefix", { text: known ? t(known[1]) : raw });
}
