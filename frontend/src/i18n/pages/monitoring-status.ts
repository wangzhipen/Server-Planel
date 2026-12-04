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
};

definePageMessages("monitoringStatus", zh, en);
