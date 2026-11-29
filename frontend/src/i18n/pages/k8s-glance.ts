// The cluster cards on the Kubernetes home (pages/k8s/k8s-overview).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "k8sGlance",
  { nodes: "节点就绪", workloads: "负载就绪", pods: "Pod", troubled: "异常 Pod", memory: "内存", checked: "检查于 {time}" },
  { nodes: "Nodes ready", workloads: "Workloads ready", pods: "Pods", troubled: "Pods in trouble", memory: "Memory", checked: "Checked {time}" },
);
