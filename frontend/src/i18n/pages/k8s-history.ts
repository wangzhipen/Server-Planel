// An object's change history: changes made in the panel and, from the API
// audit log (log audit LA6), changes made outside it.
import { definePageMessages } from "@/i18n";

const zh = {
  changesTitle: "变更记录",
  outside: "面板外",
  verb_create: "创建",
  verb_update: "修改",
  verb_patch: "修改",
  verb_delete: "删除",
  outsideHint: "面板外的变更来自集群 API 审计日志（kubectl、CI 或其他工具），没有差异内容。",
  podLogs: "历史日志",
  podLogsHint: "在日志搜索中查看这个 Pod 保存下来的日志：可选时间范围，Pod 删除后仍在。需要先在日志采集里为节点添加该命名空间的「K8s Pod 日志」。",
};

const en: typeof zh = {
  changesTitle: "Change history",
  outside: "Outside the panel",
  verb_create: "created",
  verb_update: "changed",
  verb_patch: "changed",
  verb_delete: "deleted",
  outsideHint: "Changes outside the panel come from the cluster's API audit log (kubectl, CI or another tool) and carry no diff.",
  podLogs: "Stored logs",
  podLogsHint: "Open this Pod's stored lines in log search: any time range, still there after the Pod is deleted. Add the namespace as a \"K8s Pod logs\" source for the nodes in log collection first.",
};

definePageMessages("k8sHistory", zh, en);
