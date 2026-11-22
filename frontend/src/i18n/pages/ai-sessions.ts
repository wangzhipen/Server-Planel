// Several conversations at once (DA5): the chat list's run states, the
// client's conversation tabs, and the notices when one waits or finishes.
import { definePageMessages } from "@/i18n";

const zh = {
  states: { running: "运行中", waiting: "等你确认", done: "已完成，还没看", failed: "出了问题，还没看" },
  tabs: "打开的对话",
  closeTab: "关闭标签（对话继续在后台运行）",
  newTab: "新对话",
  untitled: "新对话",
  waitingTitle: "AI 等你确认：{name}",
  waitingBody: "打开这个对话确认或拒绝",
  doneTitle: "AI 完成了：{name}",
  failedTitle: "AI 没能完成：{name}",
};

const en = {
  states: { running: "Running", waiting: "Waiting for you", done: "Finished, not opened yet", failed: "Ran into a problem, not opened yet" },
  tabs: "Open conversations",
  closeTab: "Close the tab (the conversation keeps running in the background)",
  newTab: "New chat",
  untitled: "New chat",
  waitingTitle: "The AI is waiting for you: {name}",
  waitingBody: "Open the conversation to approve or decline",
  doneTitle: "The AI finished: {name}",
  failedTitle: "The AI couldn't finish: {name}",
};

definePageMessages("aiSessions", zh, en);
