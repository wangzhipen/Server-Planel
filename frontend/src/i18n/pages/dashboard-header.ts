// The overview header's one-line state.
import { definePageMessages } from "@/i18n";

definePageMessages(
  "dashboardHeader",
  { alerts: "{count} 条未恢复告警", risks: "{count} 项风险", attention: "{count} 项需要关注", allClear: "一切正常", agentNotConnected: "Agent 未连接" },
  { alerts: "{count} alerts", risks: "{count} risks", attention: "{count} items need attention", allClear: "All clear", agentNotConnected: "The Agent is not connected" },
);
