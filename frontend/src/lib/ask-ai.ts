import { localize } from "@/i18n";

// "Ask AI" from anywhere: an alert, a failed task, a log line, the terminal
// or the file editor hands its context to the floating assistant, which
// opens a new conversation scoped to the host and sends the question.

export interface AskAIRequest {
  prompt: string;
  hostId?: string;
}

const EVENT = "panel:ask-ai";
let pending: AskAIRequest | null = null;

export function askAI(request: AskAIRequest) {
  const prompt = request.prompt.trim();
  if (!prompt) return;
  pending = { prompt, hostId: request.hostId || undefined };
  window.dispatchEvent(new CustomEvent(EVENT));
}

/** The assistant takes the request once; a lazily mounted one finds it on mount. */
export function takeAskAI(): AskAIRequest | null {
  const value = pending;
  pending = null;
  return value;
}

export function onAskAI(listener: () => void) {
  window.addEventListener(EVENT, listener);
  return () => window.removeEventListener(EVENT, listener);
}

/** Keeps pasted context bounded so a long log does not swamp the prompt. */
export function clip(text: string, limit = 4000) {
  const value = text.trim();
  return value.length > limit ? `${value.slice(0, limit)}\n${localize("…（已截断）", "… (truncated)")}` : value;
}

function block(text: string, limit?: number) {
  return "\n```\n" + clip(text, limit) + "\n```";
}

export const askPrompts = {
  task: (name: string, detail: string) =>
    localize("这个任务失败了：{name}。请找出失败原因，并给出修复办法（需要改动主机时直接生成待确认操作）。任务详情与日志：", "This task failed: {name}. Find the cause and how to fix it (propose confirmed actions if the host needs changes). Task details and logs:", { name }) + block(detail, 6000),
  alert: (summary: string) =>
    localize("收到这条告警，请排查原因、判断影响并给出处理建议：", "Investigate this alert: find the cause, judge the impact and suggest what to do:") + block(summary, 2000),
  log: (source: string, text: string) =>
    localize("请分析这段日志（{source}）：找出错误与异常、可能的原因和下一步排查方向。", "Analyse this log ({source}): errors and anomalies, likely causes and what to check next.", { source }) + block(text),
  terminal: (text: string) =>
    localize("这是终端里最近的输出，请解释发生了什么；如果有报错，说明原因和修复办法：", "This is recent terminal output. Explain what happened; for errors, give the cause and the fix:") + block(text),
  runbook: (name: string, steps: string) =>
    localize("请在这台主机上按预案「{name}」执行：先用只读工具确认现状并说明发现；需要变更时把这些步骤用 plan_submit 合成一次确认；执行后验证结果并总结。预案步骤：", "Run the runbook \"{name}\" on this host: check the current state with read-only tools and report what you find; batch the changes into one plan_submit confirmation; verify and summarise afterwards. Steps:", { name }) + "\n\n" + clip(steps, 8000),
  file: (path: string, text: string) =>
    localize("请检查这个文件 {path}：解释它的作用，指出错误或有风险的配置，并给出修改建议（需要修改时用 config_edit 生成待确认操作）。", "Review the file {path}: explain what it does, point out errors or risky settings and suggest changes (use config_edit for a confirmed change).", { path }) + block(text, 8000),
};
