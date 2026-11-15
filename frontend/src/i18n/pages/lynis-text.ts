// Lynis warnings in words (pages/security-lynis-text).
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

/** How the server starts a Lynis warning's title (internal/security/lynis.go). */
export const LYNIS_TITLE_PREFIX = "加固检查警告：";
