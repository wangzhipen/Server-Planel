// The client's offline copy of the main pages (plan C7).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "offlineData",
  {
    since: "面板暂时连不上。页面显示的是本机保存的数据（最早读取于 {time}），恢复后自动刷新。",
  },
  {
    since: "The panel cannot be reached right now. Pages show the copy kept on this computer (read as early as {time}) and refresh by themselves once it is back.",
  },
);
