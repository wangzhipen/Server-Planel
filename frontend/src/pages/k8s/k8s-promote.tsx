import { useState } from "react";
import { ArrowRight, GitCompare, Rocket } from "lucide-react";

import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { ChangeReview, type ApplyOptions, type ApplyResult, type Plan } from "./k8s-change";
import type { K8sCluster } from "./k8s-format";

type PromotionContainerDiff = {
  container: string;
  sourceImage: string;
  targetImage: string;
  changed: boolean;
};

type PromotionDiff = {
  kind: string;
  sourceClusterId: string;
  sourceNamespace: string;
  sourceName: string;
  targetClusterId: string;
  targetNamespace: string;
  targetName: string;
  sourceReplicas: number;
  targetReplicas: number;
  containers: PromotionContainerDiff[];
  changedContainers: number;
  configDiffNotes: string[];
  envKeysOnlySource?: string[];
  envKeysOnlyTarget?: string[];
};

export function K8sPromote({ cluster, readOnly = false }: { cluster: K8sCluster; readOnly?: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const clustersQuery = useV8Query(
    "k8s-clusters-for-promote",
    async (signal) =>
      (await v8Api.call<{ clusters: K8sCluster[] }>("GET", "/api/v8/k8s/clusters", undefined, { signal })).clusters || [],
    [],
  );
  const clusters = clustersQuery.data || [cluster];

  const [kind, setKind] = useState<"Deployment" | "StatefulSet" | "DaemonSet">("Deployment");
  const [sourceNamespace, setSourceNamespace] = useState("dev");
  const [sourceName, setSourceName] = useState("");
  const [targetClusterId, setTargetClusterId] = useState(cluster.id);
  const [targetNamespace, setTargetNamespace] = useState("prod");
  const [targetName, setTargetName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [diff, setDiff] = useState<PromotionDiff | null>(null);
  const [reviewing, setReviewing] = useState(false);

  const payload = () => ({
    sourceClusterId: cluster.id,
    sourceNamespace: sourceNamespace.trim(),
    targetClusterId: targetClusterId || cluster.id,
    targetNamespace: targetNamespace.trim(),
    kind,
    sourceName: sourceName.trim(),
    targetName: (targetName.trim() || sourceName.trim()),
  });

  const canCompare = Boolean(sourceNamespace.trim() && sourceName.trim() && targetNamespace.trim());

  const runCompare = async () => {
    if (!canCompare) return;
    setBusy(true);
    setError(null);
    try {
      const response = await v8Api.call<{ diff: PromotionDiff }>("POST", "/api/v8/k8s/promote/compare", payload());
      setDiff(response.diff);
    } catch (reason) {
      setError(reason);
      setDiff(null);
      toast(errorMessage(reason, t), "error");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card>
      <CardContent className="space-y-4 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <GitCompare className="h-4 w-4 text-primary" />
          <h3 className="font-medium">{localize("跨环境晋升（仅晋升镜像，保留目标配置与副本）", "Cross-environment promotion (images only)")}</h3>
        </div>
        <p className="text-xs text-muted-foreground">
          {localize(
            "对比源环境与目标环境的容器镜像和环境变量键（不读取 Secret 值）；应用时仅更新目标工作负载的容器镜像，目标环境的 ConfigMap、Secret 与副本数完全保持不变。",
            "Compares container images and env var keys (never secret values) between environments; applying updates container images only, keeping target ConfigMaps, Secrets, and replicas intact.",
          )}
        </p>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <div className="space-y-1.5">
            <label className="text-xs font-medium">{localize("工作负载类型", "Workload kind")}</label>
            <Select value={kind} onChange={(event) => setKind(event.target.value as "Deployment" | "StatefulSet" | "DaemonSet")}>
              <option value="Deployment">Deployment</option>
              <option value="StatefulSet">StatefulSet</option>
              <option value="DaemonSet">DaemonSet</option>
            </Select>
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium">{localize("源命名空间（当前集群）", "Source namespace (this cluster)")}</label>
            <Input value={sourceNamespace} onChange={(event) => setSourceNamespace(event.target.value)} placeholder="dev" />
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium">{localize("源工作负载名称", "Source workload name")}</label>
            <Input value={sourceName} onChange={(event) => setSourceName(event.target.value)} placeholder="api" />
          </div>

          <div className="space-y-1.5">
            <label className="text-xs font-medium">{localize("目标集群", "Target cluster")}</label>
            <Select value={targetClusterId} onChange={(event) => setTargetClusterId(event.target.value)}>
              {clusters.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name}
                </option>
              ))}
            </Select>
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium">{localize("目标命名空间", "Target namespace")}</label>
            <Input value={targetNamespace} onChange={(event) => setTargetNamespace(event.target.value)} placeholder="prod" />
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium">{localize("目标工作负载名称（留空同名）", "Target workload name (optional)")}</label>
            <Input value={targetName} onChange={(event) => setTargetName(event.target.value)} placeholder={sourceName || "api"} />
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="outline" disabled={!canCompare || busy} onClick={runCompare}>
            <GitCompare className="h-4 w-4" />
            {busy ? localize("对比中…", "Comparing…") : localize("对比差异", "Compare")}
          </Button>
          {!readOnly && diff && diff.changedContainers > 0 && (
            <Button size="sm" onClick={() => setReviewing(true)}>
              <Rocket className="h-4 w-4" />
              {localize("预览并晋升镜像（{n} 个容器）", "Preview & promote ({n} containers)", { n: diff.changedContainers })}
            </Button>
          )}
        </div>

        {Boolean(error) && <ErrorNotice error={error} onRetry={runCompare} />}

        {diff && (
          <div className="space-y-3 rounded-lg border p-3 text-xs">
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant="outline">
                {diff.sourceNamespace}/{diff.sourceName} (×{diff.sourceReplicas})
              </Badge>
              <ArrowRight className="h-3.5 w-3.5 text-muted-foreground" />
              <Badge variant="outline">
                {diff.targetNamespace}/{diff.targetName} (×{diff.targetReplicas})
              </Badge>
              {diff.changedContainers === 0 ? (
                <Badge variant="success">{localize("镜像已一致", "Images already match")}</Badge>
              ) : (
                <Badge variant="warning">
                  {localize("{n} 个容器镜像有更新", "{n} container image(s) changed", { n: diff.changedContainers })}
                </Badge>
              )}
            </div>

            <div className="overflow-x-auto rounded border">
              <table className="w-full text-left text-xs">
                <thead className="border-b bg-muted/40 text-muted-foreground">
                  <tr>
                    <th className="px-2.5 py-1.5">{localize("容器", "Container")}</th>
                    <th className="px-2.5 py-1.5">{localize("源镜像", "Source image")}</th>
                    <th className="px-2.5 py-1.5">{localize("目标当前镜像", "Target image")}</th>
                    <th className="px-2.5 py-1.5">{localize("状态", "Status")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y">
                  {diff.containers.map((container) => (
                    <tr key={container.container}>
                      <td className="px-2.5 py-1.5 font-medium">{container.container}</td>
                      <td className="break-all px-2.5 py-1.5 font-mono">{container.sourceImage}</td>
                      <td className="break-all px-2.5 py-1.5 font-mono text-muted-foreground">{container.targetImage || "—"}</td>
                      <td className="px-2.5 py-1.5">
                        {container.changed ? (
                          <Badge variant="warning">{localize("将更新", "Will update")}</Badge>
                        ) : (
                          <Badge variant="secondary">{localize("无变化", "Same")}</Badge>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {(diff.envKeysOnlySource?.length || diff.envKeysOnlyTarget?.length) ? (
              <div className="space-y-1 rounded bg-muted/40 p-2">
                {diff.envKeysOnlySource && diff.envKeysOnlySource.length > 0 && (
                  <p>
                    <span className="font-medium text-warning">{localize("仅源环境存在的环境变量键：", "Env keys only in source: ")}</span>
                    <span className="font-mono">{diff.envKeysOnlySource.join(", ")}</span>
                  </p>
                )}
                {diff.envKeysOnlyTarget && diff.envKeysOnlyTarget.length > 0 && (
                  <p>
                    <span className="font-medium text-muted-foreground">{localize("仅目标环境存在的环境变量键：", "Env keys only in target: ")}</span>
                    <span className="font-mono">{diff.envKeysOnlyTarget.join(", ")}</span>
                  </p>
                )}
              </div>
            ) : null}

            {diff.configDiffNotes && diff.configDiffNotes.length > 0 && (
              <ul className="list-disc space-y-0.5 pl-4 text-muted-foreground">
                {diff.configDiffNotes.map((note, idx) => (
                  <li key={idx}>{note}</li>
                ))}
              </ul>
            )}
          </div>
        )}

        {reviewing && diff && (
          <ChangeReview
            title={localize("晋升镜像到 {ns}/{name}", "Promote images to {ns}/{name}", {
              ns: diff.targetNamespace,
              name: diff.targetName,
            })}
            description={localize("仅修改目标工作负载的容器镜像，不改动目标副本数或配置。", "Updates container images only on the target workload.")}
            preview={async () =>
              (await v8Api.call<{ plan: Plan }>("POST", "/api/v8/k8s/promote/plan", payload())).plan
            }
            apply={async (options: ApplyOptions) =>
              (
                await v8Api.call<{ results: ApplyResult[] }>("POST", "/api/v8/k8s/promote/apply", {
                  ...payload(),
                  ...options,
                })
              ).results
            }
            onApplied={() => {
              toast(localize("已完成跨环境镜像晋升", "Cross-environment promotion applied"));
              setReviewing(false);
              runCompare();
            }}
            onClose={() => setReviewing(false)}
          />
        )}
      </CardContent>
    </Card>
  );
}
