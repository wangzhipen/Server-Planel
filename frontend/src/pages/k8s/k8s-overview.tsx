import { AlertTriangle, RefreshCw } from "lucide-react";

import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { useV8Query } from "@/hooks/use-v8-query";
import { SkeletonRows } from "@/components/ui/states";
import { localize, useI18n } from "@/i18n";
import "@/i18n/pages/k8s-glance";
import { cn } from "@/lib/utils";
import { age, bytes, cores, formatBytes, formatCores, type K8sCluster, type K8sObject } from "./k8s-format";
import { PlainButton } from "@/components/ui/plain-button";

type Node = { name: string; ready: boolean; unschedulable: boolean; roles: string[]; internalIp?: string; kubeletVersion: string; osImage: string; runtime: string; cpu: string; memory: string; pods: string; cpuUsage?: string; memoryUsage?: string; pressure?: string[] };
type Diagnosis = { code: string; severity: "error" | "warning"; zh: string; en: string; fixZh: string; fixEn: string; detail?: string };
type Problem = { namespace: string; pod: string; owner?: string; phase: string; reason?: string; message?: string; diagnoses: Diagnosis[] };
type Overview = {
  nodes: Node[];
  counts: { namespaces: number; pods: Record<string, number>; deployments: [number, number]; statefulSets: [number, number]; daemonSets: [number, number]; services: number; claims: Record<string, number>; volumes: number };
  capabilities: { metrics: boolean; certManager: boolean; prometheus?: string; ingressClasses?: string[]; storageClasses?: Array<{ name: string; provisioner: string; default: boolean; expandable: boolean; reclaimPolicy: string }>; defaultStorage?: string; podSecurity?: string[]; ephemeralDebug: boolean };
  warnings: K8sObject[];
  problems?: Problem[];
  errors?: string[];
};

function Stat({ label, value, detail, tone, onClick }: { label: string; value: string; detail?: string; tone?: "warning" | "danger"; onClick?: () => void }) {
  return (
    <PlainButton type="button" onClick={onClick} disabled={!onClick} className="rounded-xl border bg-card p-4 text-left shadow-elev1 transition-shadow enabled:hover:shadow-elev2">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className={cn("mt-1 text-2xl font-semibold tabular-nums", tone === "danger" && "text-destructive", tone === "warning" && "text-warning")}>{value}</p>
      {detail && <p className="mt-0.5 truncate text-xs text-muted-foreground">{detail}</p>}
    </PlainButton>
  );
}

function Meter({ used, total, label }: { used: number; total: number; label: string }) {
  const percent = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0;
  return (
    <div className="space-y-1">
      <div className="flex justify-between text-xs"><span className="text-muted-foreground">{label}</span><span className="tabular-nums">{percent}%</span></div>
      <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className={cn("h-full rounded-full", percent > 85 ? "bg-destructive" : percent > 70 ? "bg-warning" : "bg-primary")} style={{ width: `${percent}%` }} /></div>
    </div>
  );
}

export function K8sOverview({ cluster, onOpen }: { cluster: K8sCluster; onOpen: (path: string) => void }) {
  const overview = useV8Query(`k8s-overview:${cluster.id}`, async (signal) => {
    const response = await v8Api.getK8sOverview(cluster.id, { signal });
    return response.overview as Overview;
  }, [cluster.id], { staleWhileRevalidate: true, timeoutMs: 30_000 });
  const data = overview.data;
  if (overview.error && !data) return <ErrorNotice error={overview.error} onRetry={overview.reload} />;
  if (!data) return <p className="p-4 text-sm text-muted-foreground">{localize("正在读取集群…", "Reading the cluster…")}</p>;
  const pods = data.counts.pods || {};
  const totalPods = Object.entries(pods).filter(([key]) => !["notReady", "restarting"].includes(key)).reduce((sum, [, count]) => sum + count, 0);
  const readyNodes = data.nodes.filter((node) => node.ready).length;
  const problems = (pods.Failed || 0) + (pods.restarting || 0) + (pods.Pending || 0);
  const workloads = [data.counts.deployments, data.counts.statefulSets, data.counts.daemonSets];
  const wTotal = workloads.reduce((sum, [total]) => sum + total, 0);
  const wReady = workloads.reduce((sum, [, ready]) => sum + ready, 0);
  const claims = data.counts.claims || {};
  const caps = data.capabilities;
  return (
    <div className="space-y-4">
      <div className="flex justify-end"><Button size="sm" variant="ghost" onClick={overview.reload}><RefreshCw className={cn("h-4 w-4", overview.loading && "animate-spin")} />{localize("刷新", "Refresh")}</Button></div>
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat label={localize("节点就绪", "Nodes ready")} value={`${readyNodes}/${data.nodes.length}`} tone={readyNodes < data.nodes.length ? "danger" : undefined} onClick={() => onOpen("cluster/nodes")} />
        <Stat label="Pod" value={String(totalPods)} detail={problems ? localize("{n} 个异常（等待、失败或反复重启）", "{n} with problems", { n: problems }) : localize("运行中 {n}", "{n} running", { n: pods.Running || 0 })} tone={problems ? "warning" : undefined} onClick={() => onOpen("workloads/pods")} />
        <Stat label={localize("负载就绪", "Workloads ready")} value={`${wReady}/${wTotal}`} detail={localize("{d} 无状态 · {s} 有状态 · {ds} 守护", "{d} deploy · {s} stateful · {ds} daemon", { d: data.counts.deployments[0], s: data.counts.statefulSets[0], ds: data.counts.daemonSets[0] })} tone={wReady < wTotal ? "warning" : undefined} onClick={() => onOpen("workloads/deployments")} />
        <Stat label={localize("存储申请", "Volume claims")} value={String(Object.values(claims).reduce((a, b) => a + b, 0))} detail={claims.Pending ? localize("{n} 个等待绑定", "{n} pending", { n: claims.Pending }) : localize("{n} 个存储卷", "{n} volumes", { n: data.counts.volumes })} tone={claims.Pending || claims.Lost ? "warning" : undefined} onClick={() => onOpen("storage/persistentvolumeclaims")} />
      </div>

      {data.problems?.length ? <ProblemList problems={data.problems} onOpen={onOpen} /> : null}

      <Card><CardContent className="space-y-3 pt-5">
        <p className="text-sm font-medium">{localize("节点", "Nodes")}</p>
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          {data.nodes.map((node) => (
            <div key={node.name} className="min-w-0 space-y-2 rounded-lg border p-3">
              <div className="flex items-center justify-between gap-2">
                <p className="truncate text-sm font-medium">{node.name}</p>
                <Badge variant={!node.ready ? "danger" : node.unschedulable ? "warning" : "success"}>{!node.ready ? "NotReady" : node.unschedulable ? localize("已停止调度", "Cordoned") : "Ready"}</Badge>
              </div>
              <p className="truncate text-xs text-muted-foreground">{[node.roles.join(", ") || localize("工作节点", "worker"), node.internalIp, node.kubeletVersion, node.osImage].filter(Boolean).join(" · ")}</p>
              {node.cpuUsage ? (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 [&>*]:min-w-0">
                  <Meter label={`CPU ${formatCores(cores(node.cpuUsage))} / ${formatCores(cores(node.cpu))}`} used={cores(node.cpuUsage)} total={cores(node.cpu)} />
                  <Meter label={`${localize("内存", "Memory")} ${formatBytes(bytes(node.memoryUsage))} / ${formatBytes(bytes(node.memory))}`} used={bytes(node.memoryUsage)} total={bytes(node.memory)} />
                </div>
              ) : <p className="text-xs text-muted-foreground">{localize("可分配 CPU {c} 核 · 内存 {m}（集群没有 metrics-server，看不到实时用量）", "Allocatable {c} CPU · {m} (no metrics-server, no live usage)", { c: formatCores(cores(node.cpu)), m: formatBytes(bytes(node.memory)) })}</p>}
              {node.pressure?.length ? <p className="flex items-center gap-1 text-xs text-warning"><AlertTriangle className="h-3.5 w-3.5" />{node.pressure.join(", ")}</p> : null}
            </div>
          ))}
        </div>
      </CardContent></Card>

      <Card><CardContent className="space-y-3 pt-5">
        <p className="text-sm font-medium">{localize("集群能力", "Capabilities")}</p>
        <div className="flex flex-wrap gap-1.5 text-xs">
          <Badge variant={caps.defaultStorage ? "success" : "warning"}>{caps.defaultStorage ? localize("默认存储：{s}", "Default storage: {s}", { s: caps.defaultStorage }) : localize("没有默认存储类型", "No default storage class")}</Badge>
          <Badge variant={caps.ingressClasses?.length ? "success" : "secondary"}>{caps.ingressClasses?.length ? `Ingress：${caps.ingressClasses.join(", ")}` : localize("没有 Ingress 控制器", "No ingress controller")}</Badge>
          <Badge variant={caps.metrics ? "success" : "secondary"}>{caps.metrics ? localize("实时用量可用", "Live usage") : localize("没有 metrics-server", "No metrics-server")}</Badge>
          <Badge variant={caps.prometheus ? "success" : "secondary"}>{caps.prometheus ? `Prometheus：${caps.prometheus}` : localize("集群里没有 Prometheus", "No Prometheus in the cluster")}</Badge>
          <Badge variant={caps.certManager ? "success" : "secondary"}>{caps.certManager ? "cert-manager" : localize("没有 cert-manager", "No cert-manager")}</Badge>
          {caps.podSecurity?.length ? <Badge variant="outline">{localize("Pod 安全策略：", "Pod security: ")}{caps.podSecurity.join(", ")}</Badge> : null}
        </div>
        {caps.storageClasses?.length ? (
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {caps.storageClasses.map((item) => (
              <div key={item.name} className="rounded-md bg-muted/50 px-3 py-2 text-xs">
                <p className="font-medium">{item.name}{item.default ? localize("（默认）", " (default)") : ""}</p>
                <p className="text-muted-foreground">{item.provisioner} · {item.expandable ? localize("可在线扩容", "expandable") : localize("不能扩容", "not expandable")} · {item.reclaimPolicy === "Delete" ? localize("删除申请会删除数据", "deleting a claim deletes data") : localize("删除申请后数据保留", "data kept after the claim is deleted")}</p>
              </div>
            ))}
          </div>
        ) : null}
      </CardContent></Card>

      <Card><CardContent className="space-y-2 pt-5">
        <div className="flex items-center justify-between">
          <p className="text-sm font-medium">{localize("最近的警告事件", "Recent warnings")}</p>
          <Button size="sm" variant="ghost" onClick={() => onOpen("cluster/events")}>{localize("全部事件", "All events")}</Button>
        </div>
        {data.warnings.length === 0 && <p className="text-sm text-muted-foreground">{localize("没有警告", "No warnings")}</p>}
        <ul className="divide-y">
          {data.warnings.map((event, index) => (
            <li key={event.metadata?.uid || index} className="space-y-0.5 py-2 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant="warning">{event.reason}</Badge>
                <span className="text-xs text-muted-foreground">{event.involvedObject?.kind}/{event.involvedObject?.name}{event.involvedObject?.namespace ? ` · ${event.involvedObject.namespace}` : ""}</span>
                <span className="ml-auto text-xs text-muted-foreground">{age(event.lastTimestamp || event.eventTime || event.metadata?.creationTimestamp)}{event.count > 1 ? ` · ×${event.count}` : ""}</span>
              </div>
              <p className="break-words text-xs">{event.message}</p>
            </li>
          ))}
        </ul>
      </CardContent></Card>
      {data.errors?.length ? <p className="text-xs text-muted-foreground">{localize("以下内容你在集群里没有权限读取或读取失败：", "Not readable with your cluster permissions: ")}{data.errors.join("；")}</p> : null}
    </div>
  );
}

/** Every pod that is not running as it should, with the diagnosed cause and
 * what to do — why a workload shows as unavailable. */
function ProblemList({ problems, onOpen }: { problems: Problem[]; onOpen: (path: string) => void }) {
  const system = problems.filter((item) => item.namespace === "kube-system").length;
  return (
    <Card className="border-warning/40"><CardContent className="space-y-3 pt-5">
      <div className="flex flex-wrap items-center gap-2">
        <AlertTriangle className="h-4 w-4 text-warning" />
        <p className="text-sm font-medium">{localize("需要处理的 Pod（{n}）", "Pods that need attention ({n})", { n: problems.length })}</p>
        {system > 0 && <Badge variant="danger">{localize("{n} 个系统组件异常", "{n} system components", { n: system })}</Badge>}
        <Button size="sm" variant="ghost" className="ml-auto" onClick={() => onOpen("workloads/pods")}>{localize("全部 Pod", "All pods")}</Button>
      </div>
      {system > 0 && <p className="text-xs text-muted-foreground">{localize("kube-system 里的组件（coredns、metrics-server、local-path、traefik）不正常时，集群里的负载会显示「不可用」。按下面的原因处理后，组件会自动恢复。", "When kube-system components are unhealthy, workloads show as unavailable; fix the causes below and they recover by themselves.")}</p>}
      <ul className="divide-y">
        {problems.map((item) => {
          const first = item.diagnoses[0];
          return (
            <li key={item.namespace + "/" + item.pod} className="space-y-1 py-2.5 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant={first?.severity === "error" ? "danger" : "warning"}>{item.reason || item.phase}</Badge>
                <span className="min-w-0 break-all font-medium">{item.pod}</span>
                <span className="text-xs text-muted-foreground">{item.namespace}{item.owner ? " · " + item.owner : ""}</span>
              </div>
              {first ? (
                <>
                  <p className="text-xs">{localize(first.zh, first.en)}</p>
                  <p className="text-xs text-muted-foreground">{localize("处理：", "Fix: ")}{localize(first.fixZh, first.fixEn)}</p>
                  {first.detail && <p className="break-words rounded bg-muted/60 px-2 py-1 font-mono text-micro text-muted-foreground">{first.detail}</p>}
                </>
              ) : item.message ? <p className="break-words text-xs text-muted-foreground">{item.message}</p> : <p className="text-xs text-muted-foreground">{localize("容器还没有就绪，打开 Pod 查看事件和日志。", "Not ready yet; open the pod for events and logs.")}</p>}
            </li>
          );
        })}
      </ul>
    </CardContent></Card>
  );
}

/** One cluster's nodes, pods and use in a few numbers, for the cluster list. */
export function ClusterGlance({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const overview = useV8Query(async (signal) => (await v8Api.getK8sOverview(cluster.id, { signal })).overview as Overview, [cluster.id], { passSignal: true, staleWhileRevalidate: true, dedupKey: `k8s-overview:${cluster.id}`, timeoutMs: 30_000 });
  const data = overview.data;
  if (!data) return overview.error ? null : <SkeletonRows rows={1} className="py-0" />;
  const pods = data.counts.pods || {};
  const total = Object.entries(pods).filter(([key]) => !["notReady", "restarting"].includes(key)).reduce((sum, [, count]) => sum + count, 0);
  const troubled = data.problems?.length ?? (pods.Failed || 0) + (pods.restarting || 0) + (pods.Pending || 0);
  const workloads = [data.counts.deployments, data.counts.statefulSets, data.counts.daemonSets];
  const ready = data.nodes.filter((node) => node.ready).length;
  const measured = data.nodes.filter((node) => node.cpuUsage);
  const sum = (pick: (node: Node) => number) => measured.reduce((value, node) => value + pick(node), 0);
  const items: Array<[string, string, boolean]> = [
    [t("k8sGlance.nodes"), `${ready}/${data.nodes.length}`, ready < data.nodes.length],
    [t("k8sGlance.workloads"), `${workloads.reduce((value, [, count]) => value + count, 0)}/${workloads.reduce((value, [count]) => value + count, 0)}`, false],
    [t("k8sGlance.pods"), String(total), false],
    [t("k8sGlance.troubled"), String(troubled), troubled > 0],
  ];
  return (
    <div className="space-y-3">
      <dl className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        {items.map(([label, value, bad]) => (
          <div key={label} className="rounded-lg bg-muted/40 px-3 py-2">
            <dt className="truncate text-xs text-muted-foreground">{label}</dt>
            <dd className={cn("text-lg font-semibold tabular-nums", bad && "text-destructive")}>{value}</dd>
          </div>
        ))}
      </dl>
      {measured.length > 0 && (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 [&>*]:min-w-0">
          <Meter label={`CPU ${formatCores(sum((node) => cores(node.cpuUsage)))} / ${formatCores(sum((node) => cores(node.cpu)))}`} used={sum((node) => cores(node.cpuUsage))} total={sum((node) => cores(node.cpu))} />
          <Meter label={`${t("k8sGlance.memory")} ${formatBytes(sum((node) => bytes(node.memoryUsage)))} / ${formatBytes(sum((node) => bytes(node.memory)))}`} used={sum((node) => bytes(node.memoryUsage))} total={sum((node) => bytes(node.memory))} />
        </div>
      )}
      {data.problems?.length ? <ul className="space-y-1 text-xs">
        {data.problems.slice(0, 3).map((item) => (
          <li key={`${item.namespace}/${item.pod}`} className="flex min-w-0 items-center gap-2">
            <Badge variant={item.diagnoses[0]?.severity === "error" ? "danger" : "warning"}>{item.reason || item.phase}</Badge>
            <span className="min-w-0 truncate" title={`${item.namespace}/${item.pod}`}>{item.namespace}/{item.pod}</span>
          </li>
        ))}
      </ul> : null}
    </div>
  );
}
