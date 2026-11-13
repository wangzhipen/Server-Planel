// Copy for the light model setting and per-model usage (plan A10).
import { definePageMessages } from "@/i18n";

const zh = {
  light: {
    title: "轻量模型",
    hint: "对话摘要、向导和字段草稿这类轻活改用这个模型，省钱也更快；排查和修改仍用对话自己的模型。留空表示不单独设置。",
    provider: "轻量模型的接入",
    sameProvider: "与对话相同",
    model: "轻量模型",
    modelPlaceholder: "留空则不启用",
  },
  purpose: {
    title: "用途",
    chat: "对话",
    task: "自动任务",
    fanout: "并行子任务",
    summary: "摘要",
    draft: "草稿",
    case: "案例",
    probe: "能力检测",
    eval: "模型评测",
  },
  chip: {
    title: "本对话累计消耗的 token，点开按模型查看",
    heading: "按模型和用途",
    loading: "读取中…",
    failed: "读取失败",
    none: "还没有用量记录",
    row: "{requests} 次 · {tokens} tokens",
  },
};

const en = {
  light: {
    title: "Light model",
    hint: "Light work such as conversation summaries and wizard or field drafts goes to this model, which is cheaper and faster; troubleshooting and changes stay on the conversation's model. Leave it empty to not set one.",
    provider: "Light model provider",
    sameProvider: "Same as the conversation",
    model: "Light model",
    modelPlaceholder: "Empty = off",
  },
  purpose: {
    title: "Purpose",
    chat: "Chat",
    task: "Automated task",
    fanout: "Parallel sub-task",
    summary: "Summary",
    draft: "Draft",
    case: "Case",
    probe: "Capability check",
    eval: "Model evaluation",
  },
  chip: {
    title: "Tokens used by this conversation; open to see them by model",
    heading: "By model and purpose",
    loading: "Loading…",
    failed: "Could not load",
    none: "No usage recorded yet",
    row: "{requests} calls · {tokens} tokens",
  },
};

definePageMessages("aiModelUsage", zh, en);
