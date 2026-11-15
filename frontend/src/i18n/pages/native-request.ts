// A request to the Windows client that it never acknowledged (lib/desktop-request).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "nativeRequest",
  {
    noAnswer: "客户端没有响应",
    noAnswerHint: "本机程序 10 秒内没有回应。请重试；仍不行的话，请从托盘退出客户端后重新打开。",
  },
  {
    noAnswer: "The client did not answer",
    noAnswerHint: "The program on this computer did not answer within 10 seconds. Try again; if it still fails, quit the client from the tray and open it again.",
  },
);
