// Copy for components/header.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "headerCopy",
  {
    theHostListCould: "主机列表读取失败，各页的主机下拉框可能是空的，这不代表没有主机；请刷新页面重试。",
    back: "返回",
    downloadWindowsClient: "下载 Windows 客户端",
    downloadOfflinePackageWith: "下载离线安装包（含 QEMU）",
  },
  {
    theHostListCould: "The host list could not be read, so host menus may look empty even though hosts exist; refresh to retry.",
    back: "Back",
    downloadWindowsClient: "Download Windows client",
    downloadOfflinePackageWith: "Download offline package (with QEMU)",
  },
);
