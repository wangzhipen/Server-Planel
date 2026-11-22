// Sub-agents (DA5): the agent_task result card, the work panel's live list,
// and the running-conversations limit in the AI settings.
import { definePageMessages } from "@/i18n";

const zh = {
  title: "{total} 个子 Agent",
  section: "子 Agent",
  tokens: "共 {tokens} Token",
  agent: "Agent",
  task: "任务",
  status: "结果",
  conclusion: "结论",
  showAnswer: "看结论",
  hideAnswer: "收起",
  noAnswer: "没有结论",
  steps: "{n} 步",
  doing: "正在：{tool}",
  writes: "改文件",
  stop: "停止",
  stopTitle: "停止这个子 Agent（主任务会继续）",
  stopped: "已停止子 Agent",
  stopFailed: "没能停止子 Agent",
  elapsed: "用时 {time}",
  statuses: { queued: "排队中", running: "进行中", done: "完成", failed: "失败", stopped: "已停止", over_budget: "超出预算", timeout: "超时" },
  maxRuns: "每个用户同时运行的对话",
  maxRunsHint: "同时在后台运行的对话数（1–8，默认 3）。子 Agent 不占这个数。",
};

const en = {
  title: "{total} sub-agents",
  section: "Sub-agents",
  tokens: "{tokens} tokens in all",
  agent: "Agent",
  task: "Task",
  status: "Result",
  conclusion: "Conclusion",
  showAnswer: "Show conclusion",
  hideAnswer: "Hide",
  noAnswer: "No conclusion",
  steps: "{n} steps",
  doing: "Now: {tool}",
  writes: "Edits files",
  stop: "Stop",
  stopTitle: "Stop this sub-agent (the main task carries on)",
  stopped: "Sub-agent stopped",
  stopFailed: "Couldn't stop the sub-agent",
  elapsed: "Took {time}",
  statuses: { queued: "Queued", running: "Running", done: "Done", failed: "Failed", stopped: "Stopped", over_budget: "Over budget", timeout: "Timed out" },
  maxRuns: "Conversations running at once per user",
  maxRunsHint: "How many conversations can run in the background at the same time (1–8, default 3). Sub-agents don't count.",
};

definePageMessages("aiAgents", zh, en);
