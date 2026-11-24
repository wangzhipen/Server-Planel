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
import { pickLanguage, translate } from "@/i18n";
import "@/i18n/pages/k8s-rightsizing";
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
      return <Badge variant="warning">{translate("k8s-rightsizing.overprovisioned")}</Badge>;
    case "underprovisioned":
      return <Badge variant="danger">{translate("k8s-rightsizing.underprovisioned")}</Badge>;
    case "idle":
      return <Badge variant="secondary">{translate("k8s-rightsizing.idle")}</Badge>;
    default:
      return <Badge variant="success">{translate("k8s-rightsizing.optimal")}</Badge>;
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
          <h3 className="font-medium">{translate("k8s-rightsizing.resourceRightSizing")}</h3>
          {report && (
            <Badge variant="outline">
              {report.source === "prometheus-7d"
                ? translate("k8s-rightsizing.n7dP95Prometheus")
                : report.source === "metrics-api"
                  ? translate("k8s-rightsizing.liveMetricsServer")
                  : translate("k8s-rightsizing.noMetrics")}
            </Badge>
          )}
          <div className="ml-auto flex items-center gap-2">
            <Input
              className="h-8 w-40"
              value={namespace}
              onChange={(event) => setNamespace(event.target.value)}
              placeholder={translate("k8s-rightsizing.filterNamespace")}
            />
            <Button size="sm" variant="ghost" onClick={query.reload} aria-label={translate("k8s-rightsizing.refresh")}>
              <RefreshCw className="h-4 w-4" />
            </Button>
          </div>
        </div>

        {query.error && !report && <ErrorNotice error={query.error} onRetry={query.reload} />}
        {!report && !query.error && (
          <p className="py-4 text-center text-sm text-muted-foreground">
            {translate("k8s-rightsizing.analyzingWorkloadResourceUsage")}
          </p>
        )}

        {report && (
          <>
            <div className="flex flex-wrap gap-2 text-xs">
              <Badge variant="warning">{translate("k8s-rightsizing.overprovisioned2", { n: report.overprovisioned })}</Badge>
              <Badge variant="danger">{translate("k8s-rightsizing.underprovisioned2", { n: report.underprovisioned })}</Badge>
              <Badge variant="secondary">{translate("k8s-rightsizing.idle2", { n: report.idle })}</Badge>
              <Badge variant="success">{translate("k8s-rightsizing.optimal2", { n: report.optimal })}</Badge>
              {(report.savingsCpuMilli > 0 || report.savingsMemoryBytes > 0) && (
                <span className="ml-auto text-muted-foreground">
                  {translate("k8s-rightsizing.estSavingsCpuMem", {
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
                {translate("k8s-rightsizing.noWorkloadContainersFound")}
              </p>
            ) : (
              <div className="overflow-x-auto rounded-lg border">
                <table className="w-full text-left text-xs">
                  <thead className="border-b bg-muted/40 text-muted-foreground">
                    <tr>
                      <th className="px-3 py-2">{translate("k8s-rightsizing.workloadContainer")}</th>
                      <th className="px-3 py-2">{translate("k8s-rightsizing.status")}</th>
                      <th className="px-3 py-2">{translate("k8s-rightsizing.currentReqLim")}</th>
                      <th className="px-3 py-2">{translate("k8s-rightsizing.p95Usage")}</th>
                      <th className="px-3 py-2">{translate("k8s-rightsizing.recommendedReqLim")}</th>
                      <th className="px-3 py-2 text-right">{translate("k8s-rightsizing.action")}</th>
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
                              {translate("k8s-rightsizing.apply")}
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
            title={translate("k8s-rightsizing.rightSize", { name: applying.name, c: applying.container })}
            description={translate("k8s-rightsizing.previewAndApplyCpu")}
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
              toast(translate("k8s-rightsizing.updatedResourcesFor", { name: applying.name }));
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
