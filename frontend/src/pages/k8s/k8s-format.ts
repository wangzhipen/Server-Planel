import { localize } from "@/i18n";
import "@/i18n/pages/k8s-format";
import { translate } from "@/i18n";

export type K8sObject = Record<string, any>;
export type K8sResource = { name: string; kind: string; group: string; version: string; namespaced: boolean; category: string; zh: string; en: string };
export type K8sCluster = {
  id: string; name: string; mode: "agent" | "direct"; hostId?: string; relayHostId?: string; server: string;
  version?: string; platform?: string; status: string; message?: string; checkedAt?: string; createdAt: string;
  caExpires?: string; serverCertExpires?: string; tokenExpires?: string; tokenIssued?: string;
};

export const CATEGORIES: Array<{ id: string; zh: string; en: string }> = [
  { id: "workloads", zh: "负载", en: "Workloads" },
  { id: "network", zh: "网络", en: "Network" },
  { id: "config", zh: "配置", en: "Config" },
  { id: "storage", zh: "存储", en: "Storage" },
  { id: "cluster", zh: "集群", en: "Cluster" },
  { id: "access", zh: "权限", en: "Access" },
];

export const meta = (object: K8sObject) => (object?.metadata || {}) as { name?: string; namespace?: string; uid?: string; creationTimestamp?: string; labels?: Record<string, string>; annotations?: Record<string, string>; ownerReferences?: Array<{ kind: string; name: string }>; deletionTimestamp?: string };

/** "3d", "5h", "12m", "40s" like kubectl. */
export function age(timestamp?: string, now = Date.now()) {
  if (!timestamp) return "";
  const seconds = Math.max(0, Math.floor((now - new Date(timestamp).getTime()) / 1000));
  if (!Number.isFinite(seconds)) return "";
  if (seconds < 120) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 120) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 48) return `${hours}h`;
  const days = Math.floor(hours / 24);
  return days < 730 ? `${days}d` : `${Math.floor(days / 365)}y`;
}

const binary: Record<string, number> = { Ki: 1024, Mi: 1024 ** 2, Gi: 1024 ** 3, Ti: 1024 ** 4, Pi: 1024 ** 5 };
const decimal: Record<string, number> = { k: 1e3, M: 1e6, G: 1e9, T: 1e12, P: 1e15 };

/** Parses a quantity ("512Mi", "1.5Gi", "2G") into bytes or units. */
export function bytes(quantity?: string) {
  if (!quantity) return 0;
  const match = String(quantity).match(/^([0-9.]+)([A-Za-z]*)$/);
  if (!match) return 0;
  const value = parseFloat(match[1]);
  const suffix = match[2];
  return value * (binary[suffix] ?? decimal[suffix] ?? 1);
}

/** Parses CPU ("250m", "2", "1500000n") into cores. */
export function cores(quantity?: string) {
  if (!quantity) return 0;
  const text = String(quantity);
  if (text.endsWith("n")) return parseFloat(text) / 1e9;
  if (text.endsWith("u")) return parseFloat(text) / 1e6;
  if (text.endsWith("m")) return parseFloat(text) / 1000;
  return parseFloat(text) || 0;
}

export function formatBytes(value: number) {
  if (!value) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let index = 0;
  while (value >= 1024 && index < units.length - 1) { value /= 1024; index++; }
  return `${value >= 10 || index === 0 ? Math.round(value) : value.toFixed(1)} ${units[index]}`;
}

export function formatCores(value: number) {
  if (value < 1) return `${Math.round(value * 1000)}m`;
  return `${Number(value.toFixed(2))}`;
}

export type Tone = "success" | "warning" | "danger" | "secondary";
export type Status = { text: string; tone: Tone };

/** Pod status the way kubectl prints it (waiting reasons win). */
export function podStatus(pod: K8sObject): Status {
  if (meta(pod).deletionTimestamp) return { text: "Terminating", tone: "warning" };
  const status = pod.status || {};
  const containers: any[] = [...(status.initContainerStatuses || []), ...(status.containerStatuses || [])];
  for (const container of containers) {
    const reason = container.state?.waiting?.reason || (container.state?.terminated?.exitCode ? container.state.terminated.reason : "");
    if (reason && reason !== "PodInitializing" && reason !== "Completed") return { text: reason, tone: "danger" };
  }
  const phase = status.phase || "Unknown";
  if (phase === "Running") {
    const ready = (status.containerStatuses || []).every((item: any) => item.ready);
    return ready ? { text: "Running", tone: "success" } : { text: translate("k8sFormat.runningNotReady"), tone: "warning" };
  }
  if (phase === "Succeeded") return { text: "Completed", tone: "secondary" };
  if (phase === "Pending") return { text: status.reason || "Pending", tone: "warning" };
  if (phase === "Failed") return { text: status.reason || "Failed", tone: "danger" };
  return { text: phase, tone: "secondary" };
}

export function restarts(pod: K8sObject) {
  return (pod.status?.containerStatuses || []).reduce((sum: number, item: any) => sum + (item.restartCount || 0), 0);
}

export function readyCount(pod: K8sObject) {
  const list = pod.status?.containerStatuses || [];
  return `${list.filter((item: any) => item.ready).length}/${(pod.spec?.containers || []).length}`;
}

/** Desired vs ready for a workload. */
export function replicas(object: K8sObject): { ready: number; desired: number } {
  const status = object.status || {};
  switch (object.kind) {
    case "DaemonSet": return { ready: status.numberReady || 0, desired: status.desiredNumberScheduled || 0 };
    case "Job": return { ready: status.succeeded || 0, desired: object.spec?.completions ?? 1 };
    default: return { ready: status.readyReplicas || 0, desired: object.spec?.replicas ?? 1 };
  }
}

export function workloadStatus(object: K8sObject): Status {
  if (object.kind === "CronJob") return object.spec?.suspend ? { text: translate("k8sFormat.suspended"), tone: "secondary" } : { text: translate("k8sFormat.active"), tone: "success" };
  if (object.kind === "Job") {
    const failed = (object.status?.conditions || []).some((c: any) => c.type === "Failed" && c.status === "True");
    if (failed) return { text: "Failed", tone: "danger" };
    const done = (object.status?.conditions || []).some((c: any) => c.type === "Complete" && c.status === "True");
    return done ? { text: "Complete", tone: "secondary" } : { text: "Running", tone: "warning" };
  }
  const { ready, desired } = replicas(object);
  if (desired === 0) return { text: translate("k8sFormat.scaledTo0"), tone: "secondary" };
  if (ready >= desired) return { text: translate("k8sFormat.ready"), tone: "success" };
  return ready === 0 ? { text: translate("k8sFormat.unavailable"), tone: "danger" } : { text: translate("k8sFormat.degraded"), tone: "warning" };
}

export function nodeReady(node: K8sObject): Status {
  const ready = (node.status?.conditions || []).find((c: any) => c.type === "Ready");
  if (node.spec?.unschedulable) return { text: translate("k8sFormat.cordoned"), tone: "warning" };
  return ready?.status === "True" ? { text: "Ready", tone: "success" } : { text: "NotReady", tone: "danger" };
}

export function images(object: K8sObject) {
  const spec = object.kind === "Pod" ? object.spec : object.kind === "CronJob" ? object.spec?.jobTemplate?.spec?.template?.spec : object.spec?.template?.spec;
  return (spec?.containers || []).map((c: any) => c.image).filter(Boolean) as string[];
}

export type Column = { key: string; zh: string; en: string; value: (object: K8sObject, now: number) => string | number | Status; mobile?: boolean };

const nameColumn: Column = { key: "name", zh: "名称", en: "Name", value: (o) => meta(o).name || "", mobile: true };
const namespaceColumn: Column = { key: "namespace", zh: "命名空间", en: "Namespace", value: (o) => meta(o).namespace || "" };
const ageColumn: Column = { key: "age", zh: "已创建", en: "Age", value: (o, now) => age(meta(o).creationTimestamp, now) };

/** Columns per kind; unknown kinds get name/namespace/age. */
export function columnsFor(resource: K8sResource): Column[] {
  const base = resource.namespaced ? [nameColumn, namespaceColumn] : [nameColumn];
  const extra: Column[] = (() => {
    switch (resource.kind) {
      case "Pod": return [
        { key: "status", zh: "状态", en: "Status", value: (o) => podStatus(o), mobile: true },
        { key: "ready", zh: "就绪", en: "Ready", value: (o) => readyCount(o) },
        { key: "restarts", zh: "重启", en: "Restarts", value: (o) => restarts(o) },
        { key: "node", zh: "节点", en: "Node", value: (o) => o.spec?.nodeName || "" },
        { key: "ip", zh: "IP", en: "IP", value: (o) => o.status?.podIP || "" },
      ];
      case "Deployment": case "StatefulSet": case "DaemonSet": case "ReplicaSet": return [
        { key: "status", zh: "状态", en: "Status", value: (o) => workloadStatus(o), mobile: true },
        { key: "replicas", zh: "副本", en: "Replicas", value: (o) => { const r = replicas(o); return `${r.ready}/${r.desired}`; }, mobile: true },
        { key: "images", zh: "镜像", en: "Images", value: (o) => images(o).join(", ") },
      ];
      case "Job": return [
        { key: "status", zh: "状态", en: "Status", value: (o) => workloadStatus(o), mobile: true },
        { key: "completions", zh: "完成", en: "Completions", value: (o) => { const r = replicas(o); return `${r.ready}/${r.desired}`; } },
      ];
      case "CronJob": return [
        { key: "schedule", zh: "计划", en: "Schedule", value: (o) => o.spec?.schedule || "", mobile: true },
        { key: "status", zh: "状态", en: "Status", value: (o) => workloadStatus(o) },
        { key: "last", zh: "上次运行", en: "Last run", value: (o, now) => age(o.status?.lastScheduleTime, now) },
      ];
      case "HorizontalPodAutoscaler": return [
        { key: "target", zh: "目标", en: "Target", value: (o) => `${o.spec?.scaleTargetRef?.kind || ""}/${o.spec?.scaleTargetRef?.name || ""}` },
        { key: "range", zh: "副本范围", en: "Range", value: (o) => `${o.spec?.minReplicas ?? 1}–${o.spec?.maxReplicas ?? ""}`, mobile: true },
        { key: "current", zh: "当前", en: "Current", value: (o) => o.status?.currentReplicas ?? "" },
      ];
      case "Service": return [
        { key: "type", zh: "类型", en: "Type", value: (o) => o.spec?.type || "", mobile: true },
        { key: "clusterIP", zh: "集群 IP", en: "Cluster IP", value: (o) => o.spec?.clusterIP || "" },
        { key: "ports", zh: "端口", en: "Ports", value: (o) => (o.spec?.ports || []).map((p: any) => `${p.port}${p.nodePort ? ":" + p.nodePort : ""}/${p.protocol || "TCP"}`).join(", "), mobile: true },
      ];
      case "Ingress": return [
        { key: "class", zh: "类型", en: "Class", value: (o) => o.spec?.ingressClassName || "" },
        { key: "hosts", zh: "域名", en: "Hosts", value: (o) => (o.spec?.rules || []).map((r: any) => r.host || "*").join(", "), mobile: true },
        { key: "tls", zh: "HTTPS", en: "TLS", value: (o) => (o.spec?.tls?.length ? translate("k8sFormat.yes") : "") },
      ];
      case "ConfigMap": case "Secret": return [
        ...(resource.kind === "Secret" ? [{ key: "type", zh: "类型", en: "Type", value: (o: K8sObject) => o.type || "" } as Column] : []),
        { key: "keys", zh: "键", en: "Keys", value: (o) => Object.keys({ ...(o.data || {}), ...(o.binaryData || {}) }).length, mobile: true },
      ];
      case "PersistentVolumeClaim": return [
        // A claim being deleted stays Bound until the pods using it stop.
        { key: "status", zh: "状态", en: "Status", value: (o) => meta(o).deletionTimestamp ? { text: translate("k8sFormat.deletingWaitingForPods"), tone: "warning" } : ({ text: o.status?.phase || "", tone: o.status?.phase === "Bound" ? "success" : o.status?.phase === "Lost" ? "danger" : "warning" }), mobile: true },
        { key: "size", zh: "容量", en: "Size", value: (o) => o.status?.capacity?.storage || o.spec?.resources?.requests?.storage || "", mobile: true },
        { key: "class", zh: "存储类型", en: "Class", value: (o) => o.spec?.storageClassName || "" },
        { key: "mode", zh: "访问模式", en: "Access", value: (o) => (o.spec?.accessModes || []).join(", ") },
        { key: "volume", zh: "存储卷", en: "Volume", value: (o) => o.spec?.volumeName || "" },
      ];
      case "PersistentVolume": return [
        { key: "status", zh: "状态", en: "Status", value: (o) => ({ text: o.status?.phase || "", tone: o.status?.phase === "Bound" ? "success" : o.status?.phase === "Available" ? "secondary" : o.status?.phase === "Failed" ? "danger" : "warning" }), mobile: true },
        { key: "size", zh: "容量", en: "Size", value: (o) => o.spec?.capacity?.storage || "", mobile: true },
        { key: "reclaim", zh: "回收策略", en: "Reclaim", value: (o) => o.spec?.persistentVolumeReclaimPolicy || "" },
        { key: "claim", zh: "存储申请", en: "Claim", value: (o) => (o.spec?.claimRef ? `${o.spec.claimRef.namespace}/${o.spec.claimRef.name}` : "") },
        { key: "class", zh: "存储类型", en: "Class", value: (o) => o.spec?.storageClassName || "" },
      ];
      case "StorageClass": return [
        { key: "provisioner", zh: "驱动", en: "Provisioner", value: (o) => o.provisioner || "", mobile: true },
        { key: "default", zh: "默认", en: "Default", value: (o) => (o.metadata?.annotations?.["storageclass.kubernetes.io/is-default-class"] === "true" ? translate("k8sFormat.default") : ""), mobile: true },
        { key: "expand", zh: "可扩容", en: "Expandable", value: (o) => (o.allowVolumeExpansion ? translate("k8sFormat.yes") : translate("k8sFormat.no")) },
        { key: "reclaim", zh: "回收策略", en: "Reclaim", value: (o) => ((o.reclaimPolicy || "Delete") === "Delete" ? { text: translate("k8sFormat.deleteDataGoesWith"), tone: "warning" } : o.reclaimPolicy), mobile: true },
      ];
      case "Node": return [
        { key: "status", zh: "状态", en: "Status", value: (o) => nodeReady(o), mobile: true },
        { key: "roles", zh: "角色", en: "Roles", value: (o) => Object.keys(o.metadata?.labels || {}).filter((k) => k.startsWith("node-role.kubernetes.io/")).map((k) => k.split("/")[1]).join(", ") },
        { key: "version", zh: "版本", en: "Version", value: (o) => o.status?.nodeInfo?.kubeletVersion || "" },
        { key: "ip", zh: "IP", en: "IP", value: (o) => (o.status?.addresses || []).find((a: any) => a.type === "InternalIP")?.address || "", mobile: true },
      ];
      case "Namespace": return [
        { key: "status", zh: "状态", en: "Status", value: (o) => ({ text: o.status?.phase || "", tone: o.status?.phase === "Active" ? "success" : "warning" }), mobile: true },
      ];
      case "Event": return [
        { key: "type", zh: "类型", en: "Type", value: (o) => ({ text: o.type || "", tone: o.type === "Warning" ? "warning" : "secondary" }), mobile: true },
        { key: "reason", zh: "原因", en: "Reason", value: (o) => o.reason || "", mobile: true },
        { key: "object", zh: "对象", en: "Object", value: (o) => `${o.involvedObject?.kind || ""}/${o.involvedObject?.name || ""}` },
        { key: "message", zh: "说明", en: "Message", value: (o) => o.message || "" },
      ];
      default: return [];
    }
  })();
  return [...base, ...extra, ageColumn];
}

/** Lowercase text a row is searched by. */
export function searchText(object: K8sObject) {
  const m = meta(object);
  return [m.name, m.namespace, ...Object.entries(m.labels || {}).map(([k, v]) => `${k}=${v}`), ...images(object), object.reason, object.message].filter(Boolean).join(" ").toLowerCase();
}

export function sortObjects(items: K8sObject[]) {
  return [...items].sort((a, b) => (meta(a).namespace || "").localeCompare(meta(b).namespace || "") || (meta(a).name || "").localeCompare(meta(b).name || ""));
}

export function clusterStatus(cluster: K8sCluster): Status {
  if (cluster.status === "online") return { text: translate("k8sFormat.online"), tone: "success" };
  if (cluster.status === "error") return { text: translate("k8sFormat.credentialRejected"), tone: "danger" };
  if (cluster.status === "offline") return { text: translate("k8sFormat.unreachable"), tone: "danger" };
  return { text: translate("k8sFormat.unknown"), tone: "secondary" };
}
