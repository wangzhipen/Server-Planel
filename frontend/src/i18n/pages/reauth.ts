// The identity check before sensitive actions (components/reauth-dialog).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "reauth",
  {
    title: "确认是你本人",
    description: "这个操作会改动账号、成员或安全设置。请输入密码确认身份，10 分钟内不再询问。",
    password: "密码",
    code: "两步验证码",
    codeHint: "验证器里的 6 位数字，或一个恢复码",
    confirm: "确认",
    cancel: "取消",
  },
  {
    title: "Confirm it's you",
    description: "This action changes your account, members or security settings. Enter your password to confirm; you won't be asked again for 10 minutes.",
    password: "Password",
    code: "Two-factor code",
    codeHint: "The 6 digits in your authenticator app, or a recovery code",
    confirm: "Confirm",
    cancel: "Cancel",
  },
);
