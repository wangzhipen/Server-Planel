// Copy for pages/ai/use-ai-state.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "useAiState",
  {
    today: "今天",
    yesterday: "昨天",
    previous7Days: "最近 7 天",
    previous30Days: "最近 30 天",
    older: "更早",
    switchedToItWrites: "已切换到 {model}（{provider}），之后的回答由它生成。不同模型的计费和速度不同，请留意用量。",
    contextCompressedWithThe: "已用 {model} 压缩上下文：前 {n} 条消息改用摘要，≈{before} → ≈{after} tokens",
    allHosts: "全部主机",
    switchedTo: "已切换到 {name}",
    couldNotSwitchHost: "切换主机失败",
  },
  {
    today: "Today",
    yesterday: "Yesterday",
    previous7Days: "Previous 7 days",
    previous30Days: "Previous 30 days",
    older: "Older",
    switchedToItWrites: "Switched to {model} ({provider}); it writes the answers from here. Models differ in price and speed, so keep an eye on usage.",
    contextCompressedWithThe: "Context compressed with {model}: the first {n} messages now go as a summary, ≈{before} → ≈{after} tokens",
    allHosts: "All hosts",
    switchedTo: "Switched to {name}",
    couldNotSwitchHost: "Could not switch host",
  },
);
