// Security policy apply (pages/security-policy).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "securityPolicy",
  {
    nothingTitle: "没有可以下发的主机",
    nothingHint: "下面每台主机都被跳过了，处理完原因后再预览。",
    dismiss: "关闭",
  },
  {
    nothingTitle: "No host can take this policy",
    nothingHint: "Every host below was skipped; deal with the reasons, then preview again.",
    dismiss: "Dismiss",
  },
);
