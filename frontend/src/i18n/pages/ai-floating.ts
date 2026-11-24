// Copy for components/ai-floating.tsx.
import { definePageMessages } from "@/i18n";

const zh = {
  fleetAudit: "全盘巡检",
  runPanelAutomationPlan: "请调用 panel_automation_plan 对当前面板所有主机和告警做一次全盘健康与资源巡检，列出需要关注的风险项和建议操作。",
  incidentTriage: "故障自诊",
  runPanelAutomationPlan2: "请调用 panel_automation_plan 对当前页面关联的主机或集群做跨模块故障排查（指标、服务日志、近期改动与告警），给出根因和修复方案。",
  securityHarden: "安全加固",
  runPanelAutomationPlan3: "请调用 panel_automation_plan 扫描当前主机安全事件、防火墙暴露端口与 K8s 镜像漏洞/外改情况，给出可一键执行的加固清单。",
  k8sCheck: "K8s 体检",
  runPanelAutomationPlan4: "请调用 panel_automation_plan 检查 K8s 集群就绪度、资源规格优化建议、高可用评分与节点健康状态。",
  aiAssistantDragTo: "AI 助手（可拖动，Alt+A 快捷呼出）",
  aiAssistantAltA: "AI 助手 · Alt+A 呼出 · 可拖动",
  worldModelIncidentLoop: "环境世界模型与事件自愈",
  automate: "快捷编排：",
};

const en = {
  fleetAudit: "Fleet audit",
  runPanelAutomationPlan: "Run panel_automation_plan for a full fleet health & resource audit across hosts and alerts.",
  incidentTriage: "Incident triage",
  runPanelAutomationPlan2: "Run panel_automation_plan for cross-module incident triage on the active host or cluster.",
  securityHarden: "Security harden",
  runPanelAutomationPlan3: "Run panel_automation_plan to audit security events, firewall ports, and K8s image CVEs/drift.",
  k8sCheck: "K8s check",
  runPanelAutomationPlan4: "Run panel_automation_plan to inspect K8s readiness, right-sizing, availability score, and node health.",
  aiAssistantDragTo: "AI assistant (drag to move, Alt+A)",
  aiAssistantAltA: "AI assistant · Alt+A · drag to move",
  worldModelIncidentLoop: "World Model & Incident Loop",
  automate: "Automate:",
};

definePageMessages("ai-floating", zh, en);
