// Copy for AI changes announced in the client's notification card (plan CA7).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "AI 等你确认：{tool}",
  titleHigh: "AI 等你确认高危修改：{tool}",
  onHost: "主机：{host}",
  approve: "批准",
  reject: "拒绝",
  view: "查看",
  openMain: "在主窗口确认",
  highHint: "高危修改需要在主窗口里二次确认。",
  working: "正在处理…",
  done: "已执行",
  failed: "执行失败：{error}",
  rejected: "已拒绝",
  gone: "这项修改已处理或已过期",
  inChat: "已在对话里继续",
  dismiss: "关闭",
  snooze: "1 小时内不再提醒",
  ack: "确认",
  pause: "暂停所有通知 1 小时",
};

const en = {
  title: "The AI is waiting for you: {tool}",
  titleHigh: "The AI is waiting for you on a high-risk change: {tool}",
  onHost: "Host: {host}",
  approve: "Approve",
  reject: "Decline",
  view: "View",
  openMain: "Confirm in the main window",
  highHint: "A high-risk change is confirmed twice, in the main window.",
  working: "Working…",
  done: "Done",
  failed: "Failed: {error}",
  rejected: "Declined",
  gone: "This change was already handled or has expired",
  inChat: "Carried on in the conversation",
  dismiss: "Dismiss",
  snooze: "Not again for an hour",
  ack: "Acknowledge",
  pause: "Pause all notifications for an hour",
};

definePageMessages("aiNotice", zh, en);
