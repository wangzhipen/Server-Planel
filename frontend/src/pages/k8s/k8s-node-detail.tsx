import { uiLocale } from "@/lib/formatters";
import { Badge } from "@/components/ui/badge";
import { localize } from "@/i18n";
import { cn } from "@/lib/utils";
import { age, bytes, cores, formatBytes, formatCores, meta, podStatus, restarts, type K8sObject } from "./k8s-format";

export type NodeUsage = { cpu: string; memory: string };

const conditionText: Record<string, [string, string]> = {
  Ready: ["就绪", "Ready"],
  MemoryPressure: ["内存压力", "Memory pressure"],
  DiskPressure: ["磁盘压力", "Disk pressure"],
  PIDPressure: ["进程数压力", "PID pressure"],
  NetworkUnavailable: ["网络不可用", "Network unavailable"],
};

/** Sums the CPU and memory requests of the pods that still hold resources. */
export function requested(pods: K8sObject[]) {
  let cpu = 0;
  let memory = 0;
  for (const pod of pods) {
    const phase = pod.status?.phase;
    if (phase === "Succeeded" || phase === "Failed") continue;
    for (const container of pod.spec?.containers || []) {
      cpu += cores(container.resources?.requests?.cpu);
      memory += bytes(container.resources?.requests?.memory);
    }
  }
  return { cpu, memory };
}

function Meter({ label, used, total, format, hint }: { label: string; used: number; total: number; format: (value: number) => string; hint?: string }) {
  const percent = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0;
  const tone = percent >= 90 ? "bg-destructive" : percent >= 75 ? "bg-warning" : "bg-primary";
  return (
    <div className="space-y-1">
      <div className="flex items-baseline justify-between gap-2 text-xs">
        <span className="text-muted-foreground">{label}</span>
        <span className="tabular-nums">{format(used)} / {format(total)} <span className="text-muted-foreground">({percent}%)</span></span>
      </div>
      <div className="h-2 overflow-hidden rounded-full bg-muted" role="meter" aria-valuenow={percent} aria-valuemin={0} aria-valuemax={100} aria-label={label}>
        <div className={cn("h-full rounded-full transition-[width]", tone)} style={{ width: `${percent}%` }} />
      </div>
      {hint && <p className="text-[11px] text-muted-foreground">{hint}</p>}
    </div>
  );
}

/** A node at a glance: health, capacity in use, taints and its pods. */
export function NodeSummary({ node, pods, usage }: { node: K8sObject; pods?: K8sObject[]; usage?: NodeUsage }) {
  const info = node.status?.nodeInfo || {};
  const allocatable = node.status?.allocatable || {};
  const capacity = node.status?.capacity || {};
  const conditions: K8sObject[] = node.status?.conditions || [];
  const taints: K8sObject[] = node.spec?.taints || [];
  const addresses: K8sObject[] = node.status?.addresses || [];
  const live = (pods || []).filter((pod) => pod.status?.phase !== "Succeeded" && pod.status?.phase !== "Failed");
  const asked = requested(pods || []);
  const cpuTotal = cores(allocatable.cpu);
  const memoryTotal = bytes(allocatable.memory);
  const podTotal = Number(allocatable.pods || capacity.pods || 0);
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap gap-1.5">
        {conditions.map((condition) => {
          const healthy = condition.type === "Ready" ? condition.status === "True" : condition.status !== "True";
          const [zh, en] = conditionText[condition.type] || [condition.type, condition.type];
          return <Badge key={condition.type} variant={healthy ? (condition.type === "Ready" ? "success" : "secondary") : "danger"} title={condition.message}>{localize(zh, en)}{condition.type !== "Ready" && (healthy ? localize("：正常", ": OK") : localize("：异常", ": problem"))}</Badge>;
        })}
        {node.spec?.unschedulable && <Badge variant="warning">{localize("已停止调度", "Cordoned")}</Badge>}
      </div>
      <div className="space-y-3 rounded-lg border p-3">
        {usage ? <>
          <Meter label={localize("CPU 实际使用", "CPU in use")} used={cores(usage.cpu)} total={cpuTotal} format={formatCores} />
          <Meter label={localize("内存实际使用", "Memory in use")} used={bytes(usage.memory)} total={memoryTotal} format={formatBytes} />
        </> : <p className="text-xs text-muted-foreground">{localize("没有实时用量（集群里的 metrics-server 不可用）", "No live usage (metrics-server is not available)")}</p>}
        {pods && <>
          <Meter label={localize("CPU 已预留（Pod 请求）", "CPU reserved (pod requests)")} used={asked.cpu} total={cpuTotal} format={formatCores} hint={localize("调度器按预留量判断节点还能放多少 Pod；预留满了即使实际用得少也放不下新 Pod。", "The scheduler places pods by reservations; a fully reserved node takes no new pods even when it is idle.")} />
          <Meter label={localize("内存已预留（Pod 请求）", "Memory reserved (pod requests)")} used={asked.memory} total={memoryTotal} format={formatBytes} />
          <Meter label={localize("Pod 数量", "Pods")} used={live.length} total={podTotal} format={(value) => String(Math.round(value))} />
        </>}
      </div>
      <div className="divide-y rounded-lg border px-3 text-sm">
        {[
          [localize("地址", "Addresses"), addresses.map((item) => `${item.address}（${item.type}）`).join("，")],
          [localize("系统", "OS"), [info.osImage, info.kernelVersion, info.architecture].filter(Boolean).join(" · ")],
          [localize("运行时", "Runtime"), [info.containerRuntimeVersion, info.kubeletVersion && `kubelet ${info.kubeletVersion}`].filter(Boolean).join(" · ")],
          [localize("创建时间", "Created"), meta(node).creationTimestamp ? `${new Date(meta(node).creationTimestamp!).toLocaleString(uiLocale())}（${age(meta(node).creationTimestamp)}）` : "—"],
        ].map(([label, value]) => (
          <div key={label} className="grid grid-cols-[6rem_1fr] gap-2 py-1.5"><span className="text-muted-foreground">{label}</span><span className="min-w-0 break-words">{value || "—"}</span></div>
        ))}
        <div className="grid grid-cols-[6rem_1fr] gap-2 py-1.5">
          <span className="text-muted-foreground">{localize("污点", "Taints")}</span>
          <span className="flex min-w-0 flex-wrap gap-1">
            {taints.length ? taints.map((taint, index) => <span key={index} className="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]" title={localize("没有对应容忍的 Pod 不会被调度到这里", "Pods without a matching toleration are not scheduled here")}>{taint.key}{taint.value ? `=${taint.value}` : ""}:{taint.effect}</span>) : <span className="text-muted-foreground">{localize("无（所有 Pod 都可以调度到这里）", "None (any pod may be scheduled here)")}</span>}
          </span>
        </div>
      </div>
      {pods && (
        <div className="space-y-2">
          <p className="text-sm font-medium">{localize("节点上的 Pod（{n}）", "Pods on this node ({n})", { n: pods.length })}</p>
          <ul className="divide-y rounded-lg border">
            {[...pods].sort((a, b) => `${meta(a).namespace}/${meta(a).name}`.localeCompare(`${meta(b).namespace}/${meta(b).name}`)).map((pod) => {
              const status = podStatus(pod);
              const own = requested([pod]);
              return (
                <li key={meta(pod).uid || meta(pod).name} className="flex flex-wrap items-center gap-x-2 gap-y-0.5 px-3 py-2 text-xs">
                  <span className="min-w-0 flex-1 truncate"><span className="text-muted-foreground">{meta(pod).namespace}/</span><span className="font-medium">{meta(pod).name}</span></span>
                  <Badge variant={status.tone}>{status.text}</Badge>
                  <span className="tabular-nums text-muted-foreground">{own.cpu ? formatCores(own.cpu) : "—"} CPU · {own.memory ? formatBytes(own.memory) : "—"}{restarts(pod) ? ` · ${localize("重启 {n}", "{n} restarts", { n: restarts(pod) })}` : ""}</span>
                </li>
              );
            })}
            {pods.length === 0 && <li className="px-3 py-2 text-xs text-muted-foreground">{localize("这个节点上没有 Pod", "No pods on this node")}</li>}
          </ul>
        </div>
      )}
    </div>
  );
}
