// Speaking up while the assistant works (DA7.5, internal/ai/interject.go).
import { definePageMessages } from "@/i18n";

const zh = {
  placeholder: "运行中也可以发消息：回车插话，Ctrl+Enter 打断并处理",
  send: "插话（Enter）；Ctrl+Enter 打断当前步骤并马上处理",
  queued: "排队中",
  urgent: "将打断",
  later: "这轮结束后发送",
  withdraw: "撤回",
  read: "运行中插话",
  failed: "插话没有发出",
  alreadyRead: "助手已经读到这条插话，不能撤回了",
  noImages: "插话不能带图片，等这轮结束再发，或先停止",
};

const en: typeof zh = {
  placeholder: "You can write while it works: Enter to add a message, Ctrl+Enter to interrupt and handle it now",
  send: "Add a message (Enter); Ctrl+Enter interrupts the current step and handles it now",
  queued: "Waiting",
  urgent: "Interrupting",
  later: "Sent when this turn ends",
  withdraw: "Withdraw",
  read: "Said while it worked",
  failed: "The message was not sent",
  alreadyRead: "The assistant has already read this message; it can no longer be withdrawn",
  noImages: "Messages added during a run cannot carry images; send it after this turn, or stop first",
};

definePageMessages("aiInterject", zh, en);
