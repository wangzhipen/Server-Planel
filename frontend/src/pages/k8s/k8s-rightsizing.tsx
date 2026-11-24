import { useState } from "react";
import { Gauge, RefreshCw, SlidersHorizontal } from "lucide-react";

import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, pickLanguage } from "@/i18n";
import { ChangeReview, type ApplyOptions, type ApplyResult, type Plan } from "./k8s-change";
import type { K8sCluster } from "./k8s-format";

type RightSizingItem = {
  kind: string;
  namespace: string;
  name: string;
  container: string;
  replicas: number;
  status: "overprovisioned" | "underprovisioned" | "idle" | "optimal";
  currentCpuRequest?: string;
  currentCpuLimit?: string;
  currentMemoryRequest?: string;
  currentMemoryLimit?: string;
  p95CpuMilli: number;
  p95MemoryBytes: number;
  recommendedCpuRequest: string;
  recommendedCpuLimit: string;
  recommendedMemoryRequest: string;
  recommendedMemoryLimit: string;
  savingsCpuMilli: number;
  savingsMemoryBytes: number;
  reasonZh: string;
  reasonEn: string;
};

type RightSizingReport = {
  clusterId: string;
  namespace?: string;
  source: "prometheus-7d" | "metrics-api" | "none";
  generatedAt: string;
  items: RightSizingItem[];
  overprovisioned: number;
  underprovisioned: number;
  idle: number;
  optimal: number;
  savingsCpuMilli: number;
  savingsMemoryBytes: number;
  noteZh?: string;
  noteEn?: string;
};

function formatCpu(milli: number) {
  if (!milli) return "0m";
  if (milli >= 1000 && milli % 100 === 0) return `${(milli / 1000).toFixed(1)}c`;
  return `${milli}m`;
}

function formatBytes(bytes: number) {
  if (!bytes) return "0Mi";
  const mib = bytes / (1024 * 1024);
  if (mib >= 1024) return `${(mib / 1024).toFixed(1)}Gi`;
  return `${Math.round(mib)}Mi`;
}

function statusBadge(status: RightSizingItem["status"]) {
  switch (status) {
    case "overprovisioned":
      return <Badge variant="warning">{localize("过度分配", "Overprovisioned")}</Badge>;
    case "underprovisioned":
      return <Badge variant="danger">{localize("配置不足", "Underprovisioned")}</Badge>;
    case "idle":
      return <Badge variant="secondary">{localize("近乎闲置", "Idle")}</Badge>;
    default:
      return <Badge variant="success">{localize("合理", "Optimal")}</Badge>;
  }
}

export function K8sRightSizing({ cluster, readOnly = false }: { cluster: K8sCluster; readOnly?: boolean }) {
  const { toast } = useToast();
  const [namespace, setNamespace] = useState("");
  const [applying, setApplying] = useState<RightSizingItem | null>(null);
  const base = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/rightsizing`;
  const query = useV8Query(
    `k8s-rightsizing:${cluster.id}:${namespace}`,
    async (signal) =>
      (
        await v8Api.call<{ report: RightSizingReport }>("GET", base, undefined, {
          signal,
          query: namespace.trim() ? { namespace: namespace.trim() } : undefined,
        })
      ).report,
    [cluster.id, namespace],
  );
  const report = query.data;

  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <Gauge className="h-4 w-4 text-primary" />
          <h3 className="font-medium">{localize("资源规格优化（Right-Sizing）", "Resource right-sizing")}</h3>
          {report && (
            <Badge variant="outline">
              {report.source === "prometheus-7d"
                ? localize("7 天 P95（Prometheus）", "7d P95 (Prometheus)")
                : report.source === "metrics-api"
                  ? localize("实时采样（metrics-server）", "Live (metrics-server)")
                  : localize("暂无监控数据", "No metrics")}
            </Badge>
          )}
          <div className="ml-auto flex items-center gap-2">
            <Input
              className="h-8 w-40"
              value={namespace}
              onChange={(event) => setNamespace(event.target.value)}
              placeholder={localize("筛选命名空间…", "Filter namespace…")}
            />
            <Button size="sm" variant="ghost" onClick={query.reload} aria-label={localize("刷新", "Refresh")}>
              <RefreshCw className="h-4 w-4" />
            </Button>
          </div>
        </div>

        {query.error && !report && <ErrorNotice error={query.error} onRetry={query.reload} />}
        {!report && !query.error && (
          <p className="py-4 text-center text-sm text-muted-foreground">
            {localize("正在分析工作负载资源使用…", "Analyzing workload resource usage…")}
          </p>
        )}

        {report && (
          <>
            <div className="flex flex-wrap gap-2 text-xs">
              <Badge variant="warning">{localize("过度分配 {n}", "Overprovisioned {n}", { n: report.overprovisioned })}</Badge>
              <Badge variant="danger">{localize("配置不足 {n}", "Underprovisioned {n}", { n: report.underprovisioned })}</Badge>
              <Badge variant="secondary">{localize("闲置 {n}", "Idle {n}", { n: report.idle })}</Badge>
              <Badge variant="success">{localize("合理 {n}", "Optimal {n}", { n: report.optimal })}</Badge>
              {(report.savingsCpuMilli > 0 || report.savingsMemoryBytes > 0) && (
                <span className="ml-auto text-muted-foreground">
                  {localize("预计可回收：CPU {cpu} · 内存 {mem}", "Est. savings: CPU {cpu} · Mem {mem}", {
                    cpu: formatCpu(report.savingsCpuMilli),
                    mem: formatBytes(report.savingsMemoryBytes),
                  })}
                </span>
              )}
            </div>

            {(report.noteZh || report.noteEn) && (
              <p className="rounded-md bg-muted/50 px-3 py-2 text-xs text-muted-foreground">
                {pickLanguage(report.noteZh || "", report.noteEn || "")}
              </p>
            )}

            {report.items.length === 0 ? (
              <p className="rounded-lg border px-3 py-6 text-center text-sm text-muted-foreground">
                {localize("当前范围内没有可分析的工作负载容器", "No workload containers found in scope")}
              </p>
            ) : (
              <div className="overflow-x-auto rounded-lg border">
                <table className="w-full text-left text-xs">
                  <thead className="border-b bg-muted/40 text-muted-foreground">
                    <tr>
                      <th className="px-3 py-2">{localize("工作负载 / 容器", "Workload / Container")}</th>
                      <th className="px-3 py-2">{localize("状态", "Status")}</th>
                      <th className="px-3 py-2">{localize("当前 Request / Limit", "Current Req / Lim")}</th>
                      <th className="px-3 py-2">{localize("P95 实际", "P95 Usage")}</th>
                      <th className="px-3 py-2">{localize("建议 Request / Limit", "Recommended Req / Lim")}</th>
                      <th className="px-3 py-2 text-right">{localize("操作", "Action")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y">
                    {report.items.map((item) => (
                      <tr key={`${item.kind}/${item.namespace}/${item.name}/${item.container}`}>
                        <td className="px-3 py-2">
                          <div className="font-medium">
                            {item.namespace}/{item.name}
                          </div>
                          <div className="text-muted-foreground">
                            {item.kind} · {item.container} (×{item.replicas})
                          </div>
                        </td>
                        <td className="px-3 py-2">
                          {statusBadge(item.status)}
                          <div className="mt-1 max-w-xs text-muted-foreground">{pickLanguage(item.reasonZh, item.reasonEn)}</div>
                        </td>
                        <td className="num px-3 py-2">
                          <div>CPU: {item.currentCpuRequest || "—"} / {item.currentCpuLimit || "—"}</div>
                          <div>Mem: {item.currentMemoryRequest || "—"} / {item.currentMemoryLimit || "—"}</div>
                        </td>
                        <td className="num px-3 py-2">
                          <div>CPU: {formatCpu(item.p95CpuMilli)}</div>
                          <div>Mem: {formatBytes(item.p95MemoryBytes)}</div>
                        </td>
                        <td className="num px-3 py-2">
                          <div>CPU: {item.recommendedCpuRequest} / {item.recommendedCpuLimit}</div>
                          <div>Mem: {item.recommendedMemoryRequest} / {item.recommendedMemoryLimit}</div>
                        </td>
                        <td className="px-3 py-2 text-right">
                          {!readOnly && item.status !== "optimal" && (
                            <Button size="sm" variant="outline" onClick={() => setApplying(item)}>
                              <SlidersHorizontal className="h-3.5 w-3.5" />
                              {localize("应用建议", "Apply")}
                            </Button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </>
        )}

        {applying && (
          <ChangeReview
            title={localize("调整资源规格：{name}/{c}", "Right-size {name}/{c}", { name: applying.name, c: applying.container })}
            description={localize("将通过服务端预演与 diff 审核后仅修改该容器的 CPU/内存 requests 与 limits。", "Preview and apply CPU/memory requests and limits for this container.")}
            preview={async () =>
              (
                await v8Api.call<{ plan: Plan }>("POST", `${base}/plan`, {
                  kind: applying.kind,
                  namespace: applying.namespace,
                  name: applying.name,
                  container: applying.container,
                  cpuRequest: applying.recommendedCpuRequest,
                  cpuLimit: applying.recommendedCpuLimit,
                  memoryRequest: applying.recommendedMemoryRequest,
                  memoryLimit: applying.recommendedMemoryLimit,
                })
              ).plan
            }
            apply={async (options: ApplyOptions) =>
              (
                await v8Api.call<{ results: ApplyResult[] }>("POST", `${base}/apply`, {
                  kind: applying.kind,
                  namespace: applying.namespace,
                  name: applying.name,
                  container: applying.container,
                  cpuRequest: applying.recommendedCpuRequest,
                  cpuLimit: applying.recommendedCpuLimit,
                  memoryRequest: applying.recommendedMemoryRequest,
                  memoryLimit: applying.recommendedMemoryLimit,
                  ...options,
                })
              ).results
            }
            onApplied={() => {
              toast(localize("已更新 {name} 资源规格", "Updated resources for {name}", { name: applying.name }));
              setApplying(null);
              query.reload();
            }}
            onClose={() => setApplying(null)}
          />
        )}
      </CardContent>
    </Card>
  );
}
