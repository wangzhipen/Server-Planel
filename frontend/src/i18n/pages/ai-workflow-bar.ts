// Copy for components/ai-workflow-bar.tsx.
import { definePageMessages } from "@/i18n";

const zh = {
  awaitingApproval: "待批准计划",
  running: "执行中",
  verifying: "后置验收中",
  paused: "已暂停",
  succeeded: "已完成",
  rolledBack: "已关闭",
  failed: "失败",
  planApproved: "已批准计划，变更仍按权限确认",
  workflowPaused: "已暂停 AI 工作流",
  workflowResumed: "已恢复 AI 工作流",
  workflowRolledBack: "已关闭工作流，已执行的变更仍保留",
  exportedScrubbedRegressionEval: "已脱敏导出回归评测场景 JSON",
  refresh: "刷新",
  approveRun: "批准计划",
  pause: "暂停",
  resume: "继续",
  exportEval: "导出评测",
  rollback: "关闭工作流",
};

const en = {
  awaitingApproval: "Awaiting approval",
  running: "Running",
  verifying: "Verifying",
  paused: "Paused",
  succeeded: "Succeeded",
  rolledBack: "Closed",
  failed: "Failed",
  planApproved: "Plan approved. Changes still follow your approval settings.",
  workflowPaused: "Workflow paused",
  workflowResumed: "Workflow resumed",
  workflowRolledBack: "Workflow closed. Existing changes remain in place.",
  exportedScrubbedRegressionEval: "Exported scrubbed regression eval JSON",
  refresh: "Refresh",
  approveRun: "Approve plan",
  pause: "Pause",
  resume: "Resume",
  exportEval: "Export eval",
  rollback: "Close workflow",
};

definePageMessages("ai-workflow-bar", zh, en);
