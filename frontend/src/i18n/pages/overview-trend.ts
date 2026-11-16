// The overview: the health-score trend tile and the K8s removal note for a
// cluster that cannot be reached.
import { definePageMessages } from "@/i18n";

const zh = {
  title: "健康分趋势（{n} 天）",
  range: "从 {a} 到 {b}",
  lowHigh: "最低 {a} · 最高 {b}",
  today: "今天",
  waiting: "每小时记录一次，明天起显示趋势",
  k8sOfflineRemove: "集群现在连不上：移除只是让面板忘掉它，集群里的面板账号会留着，等它恢复后可以手动删除 server-panel-system 命名空间。",
};

const en = {
  title: "Health score ({n} days)",
  range: "From {a} to {b}",
  lowHigh: "low {a} · high {b}",
  today: "Today",
  waiting: "Recorded hourly; the trend shows from tomorrow",
  k8sOfflineRemove: "The cluster cannot be reached now: removing only makes the panel forget it. The panel's account stays in the cluster; delete the server-panel-system namespace by hand once it is back.",
};

definePageMessages("overviewTrend", zh, en);
