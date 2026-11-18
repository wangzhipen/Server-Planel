// The cluster's API Server audit log (log audit LA6).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "API 审计日志",
  intro: "记录谁通过 API 改了什么：所有写操作、Secret 和权限的读取、进入 Pod。只记元数据，不记 Secret 内容；各服务器的 Agent 读取后进入审计，保留 7 天、最多 5 个 100 MB 文件。",
  imported: "导入的集群由你自己的控制面管理，面板不改它的配置。要审计，请在 kube-apiserver 上配置 --audit-policy-file 和 --audit-log-path，并在控制面主机上安装 Agent。",
  check: "查看状态",
  loading: "正在读取各服务器…",
  on: "已开启",
  off: "未开启",
  partly: "部分开启",
  logSize: "当前日志 {size}",
  enable: "开启审计日志",
  disable: "关闭审计日志",
  confirmEnableTitle: "开启 API 审计日志？",
  confirmEnable: "逐台写入审计策略并重启 {n} 台服务器的 K3s。运行中的 Pod 不受影响；某台重启后 API 没有就绪会自动恢复原配置。",
  confirmDisableTitle: "关闭 API 审计日志？",
  confirmDisable: "逐台去掉审计配置并重启 {n} 台服务器的 K3s。已有的审计日志保留。",
  start: "开始",
  started: "已开始",
  failed: "操作失败",
  newInstalls: "面板新装的 K3s 集群和新加入的服务器默认开启。",
};

const en: typeof zh = {
  title: "API audit log",
  intro: "Records who changed what through the API: every write, Secret and RBAC reads, and exec into Pods. Metadata only, never Secret values; each server's Agent ships it to the audit log. Kept 7 days, at most 5 files of 100 MB.",
  imported: "An imported cluster's control plane is yours to configure; the panel does not change it. To audit it, set --audit-policy-file and --audit-log-path on kube-apiserver and install the Agent on the control-plane hosts.",
  check: "Check",
  loading: "Reading the servers…",
  on: "On",
  off: "Off",
  partly: "Partly on",
  logSize: "Log now {size}",
  enable: "Turn on",
  disable: "Turn off",
  confirmEnableTitle: "Turn on the API audit log?",
  confirmEnable: "Writes the audit policy and restarts K3s on {n} servers, one at a time. Running Pods are not affected; a server whose API does not come back gets its old settings back.",
  confirmDisableTitle: "Turn off the API audit log?",
  confirmDisable: "Takes the audit settings out and restarts K3s on {n} servers, one at a time. Existing audit logs are kept.",
  start: "Start",
  started: "Started",
  failed: "Failed",
  newInstalls: "On by default for K3s clusters the panel installs and servers it adds.",
};

definePageMessages("k8sApiAudit", zh, en);
