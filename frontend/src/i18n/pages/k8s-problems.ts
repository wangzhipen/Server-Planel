// Why a cluster cannot be reached, in words people read instead of the
// connection error underneath (kept as a tooltip and detail).
import { definePageMessages } from "@/i18n";

const zh = {
  denied: "连接集群的主机不允许这次访问：请在集群设置里确认连接用的主机和它的 Agent",
  offline: "连接集群用的主机 Agent 离线",
  target: "连接用的主机连不上集群 API 地址",
  refused: "集群 API 拒绝连接，k3s/Kubernetes 可能没有运行",
  timeout: "连接集群 API 超时",
  certificate: "集群证书校验失败",
  credentials: "集群凭据无效或已过期",
  detail: "原始错误：{message}",
};

const en = {
  denied: "The host that connects to the cluster refused this access; check the connecting host and its Agent in the cluster settings",
  offline: "The Agent on the host that connects to the cluster is offline",
  target: "The connecting host cannot reach the cluster API address",
  refused: "The cluster API refused the connection; k3s/Kubernetes may not be running",
  timeout: "The cluster API timed out",
  certificate: "The cluster certificate could not be verified",
  credentials: "The cluster credentials are invalid or expired",
  detail: "Original error: {message}",
};

definePageMessages("k8sProblems", zh, en);
