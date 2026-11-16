// Settings → Security: sign-in and password policy (pages/security-settings).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "securitySettings",
  {
    adminEmailReset: "管理员不能通过邮件重置密码（只能在服务器上用面板管理工具重置）",
    passkeySignIn: "只允许把 Passkey 用作两步验证（不能只用 Passkey 登录，必须先输入密码）",
  },
  {
    adminEmailReset: "Administrators can't reset their password by email (only with the panel admin tool on the server)",
    passkeySignIn: "Use passkeys only as the second step (no sign-in with a passkey alone; the password comes first)",
  },
);
