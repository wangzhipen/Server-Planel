// Copy for components/ai-workflow-bar.tsx.
import { definePageMessages } from "@/i18n";

const zh = {
  awaitingApproval: "待批准边界",
  running: "执行中",
  verifying: "后置验收中",
  paused: "已暂停",
  succeeded: "已完成",
  rolledBack: "已回滚",
  failed: "失败",
  approvedExecutionContractMax: "已批准本次任务执行边界（最高 L2 · 失败自动回滚）",
  workflowPaused: "已暂停 AI 工作流",
  workflowResumed: "已恢复 AI 工作流",
  workflowRolledBack: "已标记工作流回滚",
  exportedScrubbedRegressionEval: "已脱敏导出回归评测场景 JSON",
  refresh: "刷新",
  sandboxFirst: "沙箱预演优先",
  approveRun: "批准边界并继续",
  pause: "暂停",
  resume: "继续",
  exportEval: "导出评测",
  rollback: "整单回滚",
};

const en = {
  awaitingApproval: "Awaiting approval",
  running: "Running",
  verifying: "Verifying",
  paused: "Paused",
  succeeded: "Succeeded",
  rolledBack: "Rolled back",
  failed: "Failed",
  approvedExecutionContractMax: "Approved execution contract (max L2, auto-rollback)",
  workflowPaused: "Workflow paused",
  workflowResumed: "Workflow resumed",
  workflowRolledBack: "Workflow rolled back",
  exportedScrubbedRegressionEval: "Exported scrubbed regression eval JSON",
  refresh: "Refresh",
  sandboxFirst: "Sandbox first",
  approveRun: "Approve & run",
  pause: "Pause",
  resume: "Resume",
  exportEval: "Export eval",
  rollback: "Rollback",
};

definePageMessages("ai-workflow-bar", zh, en);
