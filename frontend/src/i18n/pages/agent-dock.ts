// Copy for the Agent panel docked at the right of the Windows client.
import { definePageMessages } from "@/i18n";

const zh = {
  title: "Agent",
  label: "Agent 面板",
  following: "跟随：{label}",
  followingNothing: "跟随当前标签",
  pinnedTo: "已钉住：{label}",
  pin: "钉住当前内容，切换标签时不变",
  unpin: "取消钉住，跟随当前标签",
  detach: "移到独立窗口",
  openPage: "在标签页中打开",
  close: "收起 Agent 面板",
  resize: "调整 Agent 面板宽度",
  loading: "加载中…",
};

const en = {
  title: "Agent",
  label: "Agent panel",
  following: "Following: {label}",
  followingNothing: "Following the current tab",
  pinnedTo: "Pinned: {label}",
  pin: "Pin what is shown now, so it stays when you switch tabs",
  unpin: "Unpin and follow the current tab",
  detach: "Move to its own window",
  openPage: "Open in a tab",
  close: "Close the Agent panel",
  resize: "Resize the Agent panel",
  loading: "Loading…",
};

definePageMessages("agentDock", zh, en);
