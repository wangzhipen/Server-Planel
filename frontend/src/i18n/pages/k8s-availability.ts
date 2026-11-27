// Copy for pages/k8s/k8s-availability.tsx.
import { definePageMessages } from "@/i18n";

const zh = {
  hardenNow: "一键加固",
  availabilityAuditHardening: "高可用巡检与一键加固",
  score100: "可用性评分 {s}/100",
  nodesIssues: "{n} 个节点 · 发现 {i} 项风险",
  filterNamespace: "筛选命名空间…",
  refresh: "刷新",
  auditingWorkloadHighAvailability: "正在巡检工作负载高可用配置…",
  noHighAvailabilityRisks: "未发现单点故障或探针缺失等高可用风险。",
  harden: "高可用加固：{name}",
  appliedAvailabilityFixFor: "已应用 {name} 高可用加固",
  sevHigh: "高危",
  sevMedium: "中危",
  sevLow: "低危",
};

const en = {
  hardenNow: "Harden",
  availabilityAuditHardening: "Availability audit & hardening",
  score100: "Score {s}/100",
  nodesIssues: "{n} nodes · {i} issues",
  filterNamespace: "Filter namespace…",
  refresh: "Refresh",
  auditingWorkloadHighAvailability: "Auditing workload high availability…",
  noHighAvailabilityRisks: "No high-availability risks detected.",
  harden: "Harden {name}",
  appliedAvailabilityFixFor: "Applied availability fix for {name}",
  sevHigh: "High",
  sevMedium: "Medium",
  sevLow: "Low",
};

definePageMessages("k8s-availability", zh, en);
