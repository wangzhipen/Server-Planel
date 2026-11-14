// Settings sync to the panel account in the desktop client (plan C9).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "clientSync",
  {
    section: "同步",
    label: "同步到面板账号",
    hint: "工作区、快捷键、命令片段和外观保存在你的面板账号里（面板加密存储），换电脑登录后自动恢复。照片背景不同步。",
    on: "已开启，正在同步…",
    syncedAt: "已开启，上次同步 {time}",
    manage: "同步",
    now: "立即同步",
    remove: "从面板删除",
    removed: "面板上的副本已删除，这台电脑停止同步。",
    pulled: "已取回另一台电脑保存的设置，马上重新载入。",
    failed: "同步失败，稍后自动重试。",
  },
  {
    section: "Sync",
    label: "Sync to the panel account",
    hint: "Workspaces, shortcuts, snippets and appearance are kept with your panel account (encrypted by the panel) and come back when you sign in on another computer. Photo backgrounds stay here.",
    on: "On; syncing…",
    syncedAt: "On; last synced {time}",
    manage: "Sync",
    now: "Sync now",
    remove: "Remove from the panel",
    removed: "The panel's copy is removed and this computer stopped syncing.",
    pulled: "Took the settings saved on another computer; reloading.",
    failed: "Sync failed; it tries again later.",
  },
);
