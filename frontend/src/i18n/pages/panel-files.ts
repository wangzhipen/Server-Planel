// Copy of the recordings and stored backups part of the panel backup (pages/system/panel-backup.tsx).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "panelFiles",
  {
    title: "会话录像和保存在本机的备份",
    have: "最新一份：{time}，{size}。每周打包一次，只留最新一份；保存到电脑时一起下载。",
    none: "还没有打包。下一次每日备份或点「立即备份」时打包，之后每周一次。",
    restore: "会话录像和保存在服务器上的备份在单独的 panel-files 文件里：面板恢复完成后，用同一条命令再恢复它，已有的文件不会被覆盖。",
    failed: "{time} 没有打包：{reason}",
  },
  {
    title: "Session recordings and backups stored on this server",
    have: "Newest: {time}, {size}. Packed once a week, only the newest is kept; computers that keep copies download it too.",
    none: "Not packed yet. The next daily backup or “Back up now” packs them, then once a week.",
    restore: "Session recordings and backups stored on the server are in a panel-files file of their own: once the panel is restored, run the same command with it. Files that exist are not overwritten.",
    failed: "Not packed at {time}: {reason}",
  },
);
