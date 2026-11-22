// Copy for the list of AI changes in the assistant's sidebar.
import { definePageMessages } from "@/i18n";

const zh = {
  title: "AI 改动",
  description: "AI 为你做过的每一次修改：改动后的检查结果，以及能否撤销。撤销按记录在服务器上执行，会再次检查你对主机的权限。",
  time: "时间",
  change: "改动",
  status: "状态",
  undo: "撤销",
  done: "已执行",
  empty: "还没有 AI 改动",
  emptyHint: "AI 确认执行或自动执行的修改会记在这里，保留 90 天。",
  undoTitle: "撤销这次改动",
  undoConfirm: "将执行：{summary}",
  source: { confirmed: "确认后执行", auto: "自动执行", plan: "计划中的一步", mcp: "MCP 客户端", rule: "按权限规则执行" },
};

const en = {
  title: "AI changes",
  description: "Every change the AI made for you: what the check after it found, and whether it can be undone. An undo runs on the server from the record and checks your access to the host again.",
  time: "Time",
  change: "Change",
  status: "Status",
  undo: "Undo",
  done: "Done",
  empty: "No AI changes yet",
  emptyHint: "Changes the AI ran after approval or automatically are listed here for 90 days.",
  undoTitle: "Undo this change",
  undoConfirm: "This will run: {summary}",
  source: { confirmed: "Approved", auto: "Automatic", plan: "Plan step", mcp: "MCP client", rule: "By a permission rule" },
};

definePageMessages("aiChangeList", zh, en);
