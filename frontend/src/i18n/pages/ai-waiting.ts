// The "waiting for me" list in the inbox (plan A2).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "待我确认 · {n}",
  approve: "确认执行",
  reject: "拒绝",
  expiresIn: "{time}后自动取消",
  hours: "{n} 小时",
  minutes: "{n} 分钟",
  l3: "高危",
  l3Title: "确认高危修改",
  l3Message: "这项修改风险高，可能无法撤销：\n{summary}",
  l3Consequence: "执行后无法自动恢复的部分需要你手动处理",
  openConversation: "打开对话",
  done: "已执行",
  failed: "执行失败：{error}",
  rejected: "已拒绝",
  inChat: "已在对话里确认，助手会接着做",
  gone: "这项修改已处理或已过期",
  noUndo: "不可撤销：{reason}",
  canUndo: "执行后可以撤销",
  more: "另外 {n} 项",
};

const en = {
  title: "Waiting for me · {n}",
  approve: "Confirm",
  reject: "Decline",
  expiresIn: "Cancelled automatically in {time}",
  hours: "{n} h",
  minutes: "{n} min",
  l3: "High risk",
  l3Title: "Confirm a high-risk change",
  l3Message: "This change is high risk and may not be undoable:\n{summary}",
  l3Consequence: "Whatever cannot be undone automatically is yours to restore",
  openConversation: "Open the conversation",
  done: "Done",
  failed: "Failed: {error}",
  rejected: "Declined",
  inChat: "Confirmed in the conversation; the assistant carries on",
  gone: "This change was already handled or has expired",
  noUndo: "Cannot be undone: {reason}",
  canUndo: "Can be undone afterwards",
  more: "{n} more",
};

definePageMessages("aiWaiting", zh, en);
