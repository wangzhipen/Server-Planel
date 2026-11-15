// Settings → Security: sign-in and password policy (pages/security-settings).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "securitySettings",
  {
    adminEmailReset: "管理员不能通过邮件重置密码（只能在服务器上用面板管理工具重置）",
  },
  {
    adminEmailReset: "Administrators can't reset their password by email (only with the panel admin tool on the server)",
  },
);
