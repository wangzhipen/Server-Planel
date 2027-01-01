// How full the model's context is in a long run (AG2,
// internal/ai/model_window.go and context_run.go).
import { definePageMessages } from "@/i18n";

const zh = {
  incompleteResponse: "回复数据不完整，请重新打开会话",
  chip: "上下文 {percent}%",
  title: "本轮请求约 {tokens} tokens，可用 {working}（模型窗口 {window}）。超过一半时折叠较早的工具结果，超过四分之三时把较早的步骤整理成工作摘要。",
  compactions: "已整理 {n} 次",
  notes: "记下 {n} 条事实",
  compacting: "正在整理上下文",
  compacted: "已整理上下文：较早的步骤改为工作摘要，≈{before} → ≈{after} tokens（第 {n} 次）",
  windowLabel: "上下文 K",
  windowAuto: "自动",
  windowTitle: "模型的上下文窗口（千 tokens）。留空按模型名称自动判断；网关改了窗口或判断不准时再填。",
  size: "上下文",
  sizeTitle: "上下文大小",
  sizeDefault: "默认",
  sizeAutoHint: "按模型列表和模型名称判断，单次请求最多带 16 万 tokens",
  sizeCustom: "自定义，单位千 tokens",
  sizeCustomNow: "自定义",
  sizeApply: "应用",
  sizeHint: "对当前对话和新对话都生效。越大越能记住前面的内容，但每轮请求更贵、更慢；超过模型实际窗口时请求会失败。",
};

const en = {
  incompleteResponse: "Incomplete response. Reopen the conversation.",
  chip: "Context {percent}%",
  title: "This request is about {tokens} tokens of {working} usable ({window} model window). Past half, earlier tool results are folded; past three quarters, earlier steps are written up as a work summary.",
  compactions: "Compacted {n} times",
  notes: "{n} facts noted",
  compacting: "Compacting the context",
  compacted: "Context compacted: earlier steps are now a work summary, ≈{before} → ≈{after} tokens (time {n})",
  windowLabel: "Context K",
  windowAuto: "Auto",
  windowTitle: "The model's context window in thousands of tokens. Leave empty to judge from the model name; fill in when a gateway changed it or the guess is wrong.",
  size: "Context",
  sizeTitle: "Context size",
  sizeDefault: "Default",
  sizeAutoHint: "From the model list and the model's name; at most 160K tokens a request",
  sizeCustom: "Custom, in thousands of tokens",
  sizeCustomNow: "Custom",
  sizeApply: "Apply",
  sizeHint: "Applies to this conversation and new ones. Larger keeps more of what came before, but each round costs more and answers slower; past the model's real window requests fail.",
};

definePageMessages("aiContext", zh, en);
