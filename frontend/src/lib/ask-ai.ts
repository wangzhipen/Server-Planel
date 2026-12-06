import { localize } from "@/i18n";

// "Ask AI" from anywhere: an alert, a failed task, a log line, the terminal
// or the file editor hands its context to the floating assistant, which
// opens a new conversation scoped to the host and sends the question.

export interface AskAIRequest {
  prompt: string;
  hostId?: string;
  /** Open this conversation instead of asking (a run in the task tray). */
  conversationId?: string;
  /** Put the prompt in the composer of the open conversation, unsent (plan CA5). */
  draft?: boolean;
  /** Pictures for the composer (a screenshot from the quick-ask window). */
  images?: string[];
  /** The project folder the new conversation works in (the code editor). */
  workspace?: { id: string; root: string };
}

const EVENT = "panel:ask-ai";
let pending: AskAIRequest | null = null;

export function askAI(request: AskAIRequest) {
  const prompt = request.prompt.trim();
  if (!prompt) return;
  pending = { prompt, hostId: request.hostId || undefined, ...(request.workspace?.id ? { workspace: request.workspace } : {}) };
  window.dispatchEvent(new CustomEvent(EVENT));
}

/** "Hand to Agent" (plan CA5): what the user selected in a terminal or the
 * file manager goes into the composer of the open conversation, quoted, for
 * them to ask about; nothing is sent until they do. */
export function handToAgent(source: string, text: string) {
  const value = text.trim();
  if (!value) return;
  pending = { prompt: askPrompts.handed(source, value), draft: true };
  window.dispatchEvent(new CustomEvent(EVENT));
}

/** Puts a picture in the composer of the open conversation, unsent. */
export function attachToAgent(image: string) {
  if (!/^data:image\/(png|jpeg);base64,/.test(image)) return;
  pending = { prompt: "", draft: true, images: [image] };
  window.dispatchEvent(new CustomEvent(EVENT));
}

/** Opens the assistant with a sentence in its composer, unsent, for the
 * user to finish (the overview's "launch your first site"). */
export function draftForAI(prompt: string) {
  if (!prompt.trim()) return;
  pending = { prompt, draft: true };
  window.dispatchEvent(new CustomEvent(EVENT));
}

/** Opens the assistant on an existing conversation. */
export function openAIConversation(conversationId: string) {
  if (!conversationId) return;
  pending = { prompt: "", conversationId };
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
  handed: (source: string, text: string) =>
    `${source}:` + block(text, 8000) + "\n",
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
  postmortem: (title: string, timeline: string) =>
    localize("请为这次告警「{title}」做事件复盘：根据下面的时间线（告警前 30 分钟的变更、同主机的其他告警），必要时用只读工具补充证据，输出 Markdown：**影响**、**时间线**、**根因**（说明证据）、**触发因素**（是否与某次变更有关）、**处理过程**、**后续改进**（监控、预案、配置）。时间线：", "Write a postmortem for the alert \"{title}\": from the timeline below (changes in the 30 minutes before, other alerts on the host), adding evidence with read-only tools if needed, give Markdown: **Impact**, **Timeline**, **Root cause** (with evidence), **Trigger** (related to a change?), **Response**, **Follow-ups** (monitoring, runbooks, configuration). Timeline:", { title }) + block(timeline, 8000),
  logClusters: (host: string, text: string) =>
    localize("这是主机 {host} 最近的错误日志按消息聚类后的结果（次数、首末时间、样例）。请判断哪些是真正的问题、可能的原因和处理优先级，哪些可以忽略：", "These are the recent error logs of {host}, grouped by message (count, first and last time, a sample). Say which are real problems, their likely causes and priority, and which can be ignored:", { host }) + block(text, 8000),
  clipboard: (text: string) =>
    localize("请分析这段内容（来自剪贴板，可能是日志、报错或配置）：说明它是什么、有没有错误或异常、可能的原因和下一步怎么做。", "Analyse this text from the clipboard (a log, an error or a configuration, perhaps): what it is, any errors or anomalies, likely causes and what to do next.") + block(text, 8000),
  file: (path: string, text: string) =>
    localize("请检查这个文件 {path}：解释它的作用，指出错误或有风险的配置，并给出修改建议（需要修改时用 config_edit 生成待确认操作）。", "Review the file {path}: explain what it does, point out errors or risky settings and suggest changes (use config_edit for a confirmed change).", { path }) + block(text, 8000),
};

/** Whether an assistant takes an "ask AI" request now. The floating or
 * docked copy leaves it to the AI page while that page is open; a page in a
 * background tab of the client leaves it to what the user can see, and picks
 * it up itself once its tab comes forward. */
export function askTaker(docked: boolean, shown: boolean, route: string) {
  if (docked) return route !== "ai";
  return shown;
}
