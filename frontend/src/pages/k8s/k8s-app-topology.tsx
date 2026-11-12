import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { Boxes, Globe, Network, RefreshCw } from "lucide-react";

import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize } from "@/i18n";
import { cn } from "@/lib/utils";
import { meta, podStatus, workloadStatus, type K8sCluster, type K8sObject, type Tone } from "./k8s-format";
import { PodSheet } from "./k8s-topology";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

const tile: Record<Tone, string> = {
  success: "bg-success/80",
  warning: "bg-warning/80",
  danger: "bg-destructive/80",
  secondary: "bg-muted-foreground/40",
};

type Edge = { from: string; to: string };

/** Whether every key of a selector has the same value in labels. */
export function selects(selector: Record<string, string> | undefined, labels: Record<string, string> | undefined) {
  const entries = Object.entries(selector || {});
  return entries.length > 0 && entries.every(([key, value]) => labels?.[key] === value);
}

/** The Services an Ingress sends traffic to. */
export function ingressBackends(ingress: K8sObject): string[] {
  const names = new Set<string>();
  const add = (backend: K8sObject | undefined) => { const name = backend?.service?.name || backend?.serviceName; if (name) names.add(name); };
  add(ingress.spec?.defaultBackend || ingress.spec?.backend);
  for (const rule of ingress.spec?.rules || []) for (const path of rule.http?.paths || []) add(path.backend);
  return [...names];
}

/** The workload that owns a pod (a Deployment through its ReplicaSet). */
function podOwner(pod: K8sObject, workloads: K8sObject[]) {
  const owner = meta(pod).ownerReferences?.[0];
  if (!owner) return "";
  const name = owner.kind === "ReplicaSet" ? owner.name.replace(/-[a-z0-9]{6,10}$/, "") : owner.name;
  const match = workloads.find((item) => meta(item).name === name && (owner.kind === "ReplicaSet" ? item.kind === "Deployment" : item.kind === owner.kind));
  return match ? `${match.kind}/${name}` : "";
}

/** How an application is wired in one namespace: entry points (Ingress),
 * Services, and the workloads with their pods, joined by lines. */
export function AppTopology({ cluster }: { cluster: K8sCluster }) {
  const [namespace, setNamespace] = useState("default");
  const [tick, setTick] = useState(0);
  const [pod, setPod] = useState<K8sObject | null>(null);
  const namespaces = useV8Query(`k8s-namespaces:${cluster.id}`, async (signal) => ((await v8Api.listK8sResources(cluster.id, "namespaces", { signal })).items || []) as K8sObject[], [cluster.id], { staleWhileRevalidate: true });
  const data = useV8Query(`k8s-app-topology:${cluster.id}:${namespace}`, async (signal) => {
    const list = async (resource: string) => {
      const response = await v8Api.listK8sResources(cluster.id, resource, { signal, query: { namespace, limit: "500" } });
      return ((response.items || []) as K8sObject[]).map((item): K8sObject => ({ ...item, kind: item.kind || String((response.resource as { kind?: string })?.kind || "") }));
    };
    const [ingresses, services, deployments, statefulsets, daemonsets, pods] = await Promise.all(["ingresses", "services", "deployments", "statefulsets", "daemonsets", "pods"].map(list));
    return { ingresses, services, workloads: [...deployments, ...statefulsets, ...daemonsets], pods };
  }, [cluster.id, namespace], { staleWhileRevalidate: true, refresh: tick, timeoutMs: 30_000 });
  const graph = useMemo(() => {
    const value = data.data;
    if (!value) return null;
    const edges: Edge[] = [];
    const serviceIds = new Set(value.services.map((service) => `Service/${meta(service).name}`));
    for (const ingress of value.ingresses) for (const backend of ingressBackends(ingress)) {
      if (serviceIds.has(`Service/${backend}`)) edges.push({ from: `Ingress/${meta(ingress).name}`, to: `Service/${backend}` });
    }
    for (const service of value.services) for (const workload of value.workloads) {
      if (selects(service.spec?.selector, workload.spec?.template?.metadata?.labels)) edges.push({ from: `Service/${meta(service).name}`, to: `${workload.kind}/${meta(workload).name}` });
    }
    const podsOf = new Map<string, K8sObject[]>();
    for (const item of value.pods) {
      const owner = podOwner(item, value.workloads);
      if (owner) podsOf.set(owner, [...(podsOf.get(owner) || []), item]);
    }
    return { edges, podsOf };
  }, [data.data]);

  return (
    <section className="space-y-3 rounded-xl border bg-card p-4">
      <div className="flex flex-wrap items-center gap-2">
        <p className="flex items-center gap-1.5 font-medium"><Boxes className="h-4 w-4" />{localize("应用拓扑", "Application topology")}</p>
        <span className="text-xs text-muted-foreground">{localize("访问入口 → 服务 → 负载 → Pod 的连接关系", "How entry points, Services, workloads and pods connect")}</span>
        <div className="ml-auto flex items-center gap-2">
          <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={namespace} onChange={(event) => setNamespace(event.target.value)} aria-label={localize("命名空间", "Namespace")}>
            {(namespaces.data?.length ? namespaces.data.map((item) => meta(item).name || "") : ["default"]).map((name) => <option key={name} value={name}>{name}</option>)}
          </Select>
          <Button size="sm" variant="ghost" onClick={() => setTick((value) => value + 1)} aria-label={localize("刷新", "Refresh")}><RefreshCw className={cn("h-4 w-4", data.refreshing && "animate-spin")} /></Button>
        </div>
      </div>
      {data.error && !data.data ? <ErrorNotice error={data.error} onRetry={data.reload} /> : !data.data || !graph ? <p className="text-xs text-muted-foreground">{localize("正在读取…", "Reading…")}</p> : (
        <Diagram ingresses={data.data.ingresses} services={data.data.services} workloads={data.data.workloads} edges={graph.edges} podsOf={graph.podsOf} onPod={setPod} />
      )}
      {pod && <PodSheet cluster={cluster} pod={pod} onClose={() => setPod(null)} />}
    </section>
  );
}

function Diagram({ ingresses, services, workloads, edges, podsOf, onPod }: { ingresses: K8sObject[]; services: K8sObject[]; workloads: K8sObject[]; edges: Edge[]; podsOf: Map<string, K8sObject[]>; onPod: (pod: K8sObject) => void }) {
  const box = useRef<HTMLDivElement>(null);
  const [lines, setLines] = useState<Array<{ x1: number; y1: number; x2: number; y2: number; key: string }>>([]);
  const [focus, setFocus] = useState("");
  // Lines are drawn between the measured cards and redrawn on resize.
  useLayoutEffect(() => {
    const root = box.current;
    if (!root) return;
    const draw = () => {
      const origin = root.getBoundingClientRect();
      const at = (id: string) => root.querySelector<HTMLElement>(`[data-node="${CSS.escape(id)}"]`)?.getBoundingClientRect();
      setLines(edges.flatMap((edge) => {
        const a = at(edge.from);
        const b = at(edge.to);
        if (!a || !b || a.width === 0 || b.width === 0) return [];
        return [{ key: `${edge.from}>${edge.to}`, x1: a.right - origin.left, y1: a.top + a.height / 2 - origin.top, x2: b.left - origin.left, y2: b.top + b.height / 2 - origin.top }];
      }));
    };
    draw();
    const observer = new ResizeObserver(draw);
    observer.observe(root);
    return () => observer.disconnect();
  }, [edges, ingresses, services, workloads]);
  const linked = (id: string) => edges.some((edge) => edge.from === id || edge.to === id);
  const related = (id: string) => !focus || focus === id || edges.some((edge) => (edge.from === focus && edge.to === id) || (edge.to === focus && edge.from === id) || (edges.some((other) => other.from === focus && other.to === edge.from) && edge.to === id) || (edges.some((other) => other.to === focus && other.from === edge.to) && edge.from === id));
  const card = (id: string, children: React.ReactNode, warn?: string) => (
    <div key={id} data-node={id} onMouseEnter={() => setFocus(id)} onMouseLeave={() => setFocus("")} onFocus={() => setFocus(id)} onBlur={() => setFocus("")} tabIndex={0}
      className={cn("rounded-lg border bg-background p-2.5 text-xs outline-none transition-opacity focus-visible:ring-2 focus-visible:ring-ring", !related(id) && "opacity-30", warn && "border-dashed border-warning/70")}>
      {children}
      {warn && <p className="mt-1 text-micro text-warning">{warn}</p>}
    </div>
  );
  const column = (title: string, icon: React.ReactNode, items: React.ReactNode[], empty: string) => (
    <div className="min-w-0 space-y-2">
      <p className="flex items-center gap-1 text-xs font-medium text-muted-foreground">{icon}{title} · {items.length}</p>
      {items.length ? items : <p className="rounded-lg border border-dashed p-2.5 text-xs text-muted-foreground">{empty}</p>}
    </div>
  );
  const target = (id: string) => edges.filter((edge) => edge.from === id).map((edge) => edge.to.split("/")[1]);
  return (
    <div ref={box} className="relative">
      <svg className="pointer-events-none absolute inset-0 hidden h-full w-full md:block" aria-hidden>
        {lines.map((line) => {
          const middle = (line.x1 + line.x2) / 2;
          const [from, to] = line.key.split(">");
          const active = !focus || related(from) && related(to);
          return <path key={line.key} d={`M${line.x1},${line.y1} C${middle},${line.y1} ${middle},${line.y2} ${line.x2},${line.y2}`} fill="none" strokeWidth={1.5} className={cn("stroke-primary/60 transition-opacity", !active && "opacity-15")} />;
        })}
      </svg>
      <div className="relative grid gap-4 md:grid-cols-[1fr_1fr_1.3fr] md:gap-10">
        {column(localize("访问入口（Ingress）", "Entry (Ingress)"), <Globe className="h-3.5 w-3.5" />, ingresses.map((ingress) => {
          const id = `Ingress/${meta(ingress).name}`;
          const hosts = (ingress.spec?.rules || []).map((rule: K8sObject) => rule.host).filter(Boolean);
          return card(id, <>
            <p className="truncate font-medium">{meta(ingress).name}</p>
            <p className="truncate text-muted-foreground">{hosts.join(", ") || localize("任意域名", "any host")}</p>
            <p className="truncate text-muted-foreground md:hidden">→ {target(id).join(", ") || "—"}</p>
          </>, linked(id) ? undefined : localize("指向的服务不存在", "Points to a missing Service"));
        }), localize("没有按域名访问的入口", "No domain entry points"))}
        {column(localize("服务（Service）", "Services"), <Network className="h-3.5 w-3.5" />, services.map((service) => {
          const id = `Service/${meta(service).name}`;
          const ports = (service.spec?.ports || []).map((port: K8sObject) => `${port.port}${port.nodePort ? `→${port.nodePort}` : ""}/${port.protocol || "TCP"}`).join(", ");
          const workloadsLinked = edges.some((edge) => edge.from === id);
          const external = !service.spec?.selector;
          return card(id, <>
            <div className="flex items-center gap-1.5"><span className="min-w-0 truncate font-medium">{meta(service).name}</span><Badge variant="secondary" className="ml-auto shrink-0 text-micro">{service.spec?.type || "ClusterIP"}</Badge></div>
            <p className="truncate text-muted-foreground">{ports || localize("无端口", "no ports")}</p>
            <p className="truncate text-muted-foreground md:hidden">→ {target(id).join(", ") || "—"}</p>
          </>, workloadsLinked || external ? undefined : localize("选择器没有匹配任何负载，访问会失败", "Its selector matches no workload; requests fail"));
        }), localize("没有服务", "No Services"))}
        {column(localize("负载与 Pod", "Workloads and pods"), <Boxes className="h-3.5 w-3.5" />, workloads.map((workload) => {
          const id = `${workload.kind}/${meta(workload).name}`;
          const status = workloadStatus(workload);
          const pods = podsOf.get(id) || [];
          return card(id, <>
            <div className="flex items-center gap-1.5"><span className="min-w-0 truncate font-medium">{meta(workload).name}</span><span className="shrink-0 text-micro text-muted-foreground">{workload.kind}</span><Badge variant={status.tone} className="ml-auto shrink-0">{status.text}</Badge></div>
            <div className="mt-1.5 flex flex-wrap gap-1">
              {pods.map((item) => {
                const podState = podStatus(item);
                return <PlainButton key={meta(item).uid || meta(item).name} type="button" onClick={(event) => { event.stopPropagation(); onPod(item); }} title={`${meta(item).name} · ${podState.text}`} aria-label={`${meta(item).name} ${podState.text}`} className={cn("h-5 w-5 rounded focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring", tile[podState.tone])} />;
              })}
              {pods.length === 0 && <span className="text-micro text-muted-foreground">{localize("没有 Pod", "No pods")}</span>}
            </div>
          </>, linked(id) || workload.kind === "DaemonSet" ? undefined : localize("没有服务指向它，集群内外都访问不到（后台任务可以忽略）", "No Service points to it, so nothing can reach it (fine for background jobs)"));
        }), localize("没有负载", "No workloads"))}
      </div>
    </div>
  );
}
