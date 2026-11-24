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
import { useI18n, translate } from "@/i18n";
import "@/i18n/pages/k8s-promote";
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
          <h3 className="font-medium">{translate("k8s-promote.crossEnvironmentPromotionImages")}</h3>
        </div>
        <p className="text-xs text-muted-foreground">
          {translate("k8s-promote.comparesContainerImagesAnd",
          )}
        </p>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <div className="space-y-1.5">
            <label className="text-xs font-medium">{translate("k8s-promote.workloadKind")}</label>
            <Select value={kind} onChange={(event) => setKind(event.target.value as "Deployment" | "StatefulSet" | "DaemonSet")}>
              <option value="Deployment">Deployment</option>
              <option value="StatefulSet">StatefulSet</option>
              <option value="DaemonSet">DaemonSet</option>
            </Select>
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium">{translate("k8s-promote.sourceNamespaceThisCluster")}</label>
            <Input value={sourceNamespace} onChange={(event) => setSourceNamespace(event.target.value)} placeholder="dev" />
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium">{translate("k8s-promote.sourceWorkloadName")}</label>
            <Input value={sourceName} onChange={(event) => setSourceName(event.target.value)} placeholder="api" />
          </div>

          <div className="space-y-1.5">
            <label className="text-xs font-medium">{translate("k8s-promote.targetCluster")}</label>
            <Select value={targetClusterId} onChange={(event) => setTargetClusterId(event.target.value)}>
              {clusters.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name}
                </option>
              ))}
            </Select>
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium">{translate("k8s-promote.targetNamespace")}</label>
            <Input value={targetNamespace} onChange={(event) => setTargetNamespace(event.target.value)} placeholder="prod" />
          </div>
          <div className="space-y-1.5">
            <label className="text-xs font-medium">{translate("k8s-promote.targetWorkloadNameOptional")}</label>
            <Input value={targetName} onChange={(event) => setTargetName(event.target.value)} placeholder={sourceName || "api"} />
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="outline" disabled={!canCompare || busy} onClick={runCompare}>
            <GitCompare className="h-4 w-4" />
            {busy ? translate("k8s-promote.comparing") : translate("k8s-promote.compare")}
          </Button>
          {!readOnly && diff && diff.changedContainers > 0 && (
            <Button size="sm" onClick={() => setReviewing(true)}>
              <Rocket className="h-4 w-4" />
              {translate("k8s-promote.previewPromoteContainers", { n: diff.changedContainers })}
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
                <Badge variant="success">{translate("k8s-promote.imagesAlreadyMatch")}</Badge>
              ) : (
                <Badge variant="warning">
                  {translate("k8s-promote.containerImageSChanged", { n: diff.changedContainers })}
                </Badge>
              )}
            </div>

            <div className="overflow-x-auto rounded border">
              <table className="w-full text-left text-xs">
                <thead className="border-b bg-muted/40 text-muted-foreground">
                  <tr>
                    <th className="px-2.5 py-1.5">{translate("k8s-promote.container")}</th>
                    <th className="px-2.5 py-1.5">{translate("k8s-promote.sourceImage")}</th>
                    <th className="px-2.5 py-1.5">{translate("k8s-promote.targetImage")}</th>
                    <th className="px-2.5 py-1.5">{translate("k8s-promote.status")}</th>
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
                          <Badge variant="warning">{translate("k8s-promote.willUpdate")}</Badge>
                        ) : (
                          <Badge variant="secondary">{translate("k8s-promote.same")}</Badge>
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
                    <span className="font-medium text-warning">{translate("k8s-promote.envKeysOnlyIn")}</span>
                    <span className="font-mono">{diff.envKeysOnlySource.join(", ")}</span>
                  </p>
                )}
                {diff.envKeysOnlyTarget && diff.envKeysOnlyTarget.length > 0 && (
                  <p>
                    <span className="font-medium text-muted-foreground">{translate("k8s-promote.envKeysOnlyIn2")}</span>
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
            title={translate("k8s-promote.promoteImagesTo", {
              ns: diff.targetNamespace,
              name: diff.targetName,
            })}
            description={translate("k8s-promote.updatesContainerImagesOnly")}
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
              toast(translate("k8s-promote.crossEnvironmentPromotionApplied"));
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
