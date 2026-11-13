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
  runs: {
    title: "运行",
    show: "显示运行列表",
    hide: "收起运行列表",
    active: "进行中 {n}",
    waiting: "等待确认 {n}",
    done: "已完成",
    empty: "这里没有运行",
    open: "打开：{title}",
    background: "运行在面板上进行，关掉窗口或收到托盘后也会继续",
  },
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
  runs: {
    title: "Runs",
    show: "Show the run list",
    hide: "Hide the run list",
    active: "Running {n}",
    waiting: "To confirm {n}",
    done: "Finished",
    empty: "No runs here",
    open: "Open: {title}",
    background: "Runs happen on the panel and continue when the window is closed or in the tray",
  },
};

definePageMessages("agentDock", zh, en);
