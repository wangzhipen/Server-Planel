// The "本次更新" dialog shown once after the panel is upgraded (components/whats-new.tsx).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "面板已更新到 r{release}",
  titleRecent: "最近一周的更新",
  description: "这次新增和改进的功能，点「去看看」直接打开它所在的页面。",
  open: "去看看",
  more: "还有 {count} 项，可在「设置 → 关于」里随时再打开这份列表。",
  done: "知道了",
  aboutButton: "查看最近更新",
  empty: "最近一周面板没有新的功能更新。",
};

const en: typeof zh = {
  title: "The panel is now on r{release}",
  titleRecent: "Changes in the last week",
  description: "What is new or better this time. Open takes you to the page where it lives.",
  open: "Open",
  more: "{count} more. You can open this list again under Settings → About.",
  done: "Got it",
  aboutButton: "See recent changes",
  empty: "No panel changes in the last week.",
};

definePageMessages("whatsNew", zh, en);
