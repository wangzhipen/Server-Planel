// Copy for components/ai-agent-insights.tsx.
import { definePageMessages } from "@/i18n";

const zh = {
  worldModelIncidentLoop: "环境世界模型与事件自愈",
  assetsEdges: "{n} 资产 · {e} 依赖",
  refresh: "刷新",
  blastRadiusFocus: "影响半径分析",
  selectAssetForBlast: "选择资产评估变更影响半径…",
  recentInvestigations: "最近事件调查 ({n})",
};

const en = {
  worldModelIncidentLoop: "World Model & Incident Loop",
  assetsEdges: "{n} assets · {e} edges",
  refresh: "Refresh",
  blastRadiusFocus: "Blast radius focus",
  selectAssetForBlast: "Select asset for blast-radius impact…",
  recentInvestigations: "Recent investigations ({n})",
};

definePageMessages("ai-agent-insights", zh, en);
