// Copy for components/ai-ops/host-access-tab.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "hostAccessTab",
  {
    loadFailed: "读取失败",
    saveFailed: "保存失败",
    limitTheAiPer: "按主机限制 AI：生产机建议设为「只读」或「关闭」。限制对 AI 助手、诊断、自动化和外部 MCP 客户端同样生效。",
    noHostsYet: "还没有主机",
    aiAccess: "AI 权限",
  },
  {
    loadFailed: "Load failed",
    saveFailed: "Save failed",
    limitTheAiPer: "Limit the AI per host; production hosts are best read-only or off. The limit applies to the assistant, diagnostics, automation and external MCP clients.",
    noHostsYet: "No hosts yet",
    aiAccess: "AI access",
  },
);
