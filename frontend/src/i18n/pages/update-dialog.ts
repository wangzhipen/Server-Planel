// Copy for desktop/update-dialog.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "updateDialog",
  {
    newClientVersion: "客户端新版本 {version}",
    youHaveAfterThe: "当前 {current}。下载后自动切换到新版本，窗口会在几秒内回来，不需要手动退出和重新打开。",
    thisVersionCameWithout: "这个版本没有附带更新说明。",
    client: "客户端",
    theDownloadOrIts: "下载或校验没有成功，可以重试。",
    later: "稍后",
    switchingToTheNew: "正在切换到新版本…",
    downloadingAndVerifying: "正在下载并校验…",
    retry: "重试",
    downloadAndUpdate: "下载并更新",
  },
  {
    newClientVersion: "New client version {version}",
    youHaveAfterThe: "You have {current}. After the download the client switches to it by itself and its window is back in a few seconds; no need to quit and reopen it.",
    thisVersionCameWithout: "This version came without release notes.",
    client: "Client",
    theDownloadOrIts: "The download or its verification failed; you can retry.",
    later: "Later",
    switchingToTheNew: "Switching to the new version…",
    downloadingAndVerifying: "Downloading and verifying…",
    retry: "Retry",
    downloadAndUpdate: "Download and update",
  },
);
