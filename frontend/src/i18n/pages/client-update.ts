// The client's own update: waiting on downloads, and an update the panel requires.
import { definePageMessages } from "@/i18n";

definePageMessages(
  "clientUpdate",
  {
    waiting: "新版本已下载。还有 {count} 个下载没完成，完成后自动切换，不会打断它们。",
    required: "这个面板要求客户端至少是 {min}（当前 {current}），正在自动更新。",
  },
  {
    waiting: "The new version is downloaded. {count} downloads are still running; it switches once they finish, without cutting them off.",
    required: "This panel needs client {min} or later (this is {current}), so the client is updating itself.",
  },
);
