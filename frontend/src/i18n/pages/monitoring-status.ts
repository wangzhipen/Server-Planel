// A host's connection and monitoring state on the monitoring page, in words
// instead of the codes the server sends (online, stale, READY, DEGRADED).
import { definePageMessages } from "@/i18n";

const zh = {
  online: "在线",
  offline: "离线",
  stale: "数据过期",
  unknown: "未知",
  ready: "正常",
  degraded: "异常",
  pending: "准备中",
  staleHint: "很久没有收到这台主机的数据，Agent 可能已离线",
  firingTile: "主机监控告警",
  historyOffTitle: "监控历史暂不可用",
  historyOffHint: "面板的历史存储（Prometheus）没有在运行，所以画不出历史曲线；主机的实时数据不受影响。可以在「诊断」里查看它为什么没有启动。",
};

const en = {
  online: "Online",
  offline: "Offline",
  stale: "Stale",
  unknown: "Unknown",
  ready: "Ready",
  degraded: "Degraded",
  pending: "Preparing",
  staleHint: "No data from this host for a while; its Agent may be offline",
  firingTile: "Host monitoring alerts",
  historyOffTitle: "Monitoring history is unavailable",
  historyOffHint: "The panel's history store (Prometheus) isn't running, so there are no history charts; live data from the hosts is unaffected. Diagnostics shows why it didn't start.",
};

definePageMessages("monitoringStatus", zh, en);
