// Why an AI entry point is unavailable for a host (plan I12).
import { definePageMessages } from "@/i18n";

const zh = {
  denied: "你没有这台主机的权限，不能让 AI 处理它",
  off: "这台主机已关闭 AI 访问，可由管理员在 AI 助手 → AI 运维中心 → 主机权限 中开启",
  readonly: "这台主机的 AI 访问是只读的：AI 可以查看，但不能修改",
  view: "你在这台主机上只有查看权限：AI 可以查看，但不能修改",
};

const en = {
  denied: "You do not have access to this host, so the assistant cannot work on it",
  off: "AI access to this host is turned off; an administrator can turn it on under AI → AI operations → Host access",
  readonly: "AI access to this host is read-only: the assistant can look but not change anything",
  view: "You can only view this host: the assistant can look but not change anything",
};

definePageMessages("aiAccess", zh, en);
