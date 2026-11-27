import { useState } from "react";
import { RefreshCw, ShieldAlert, ShieldCheck, Wrench } from "lucide-react";

import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { useV8Query } from "@/hooks/use-v8-query";
import { pickLanguage, translate } from "@/i18n";
import "@/i18n/pages/k8s-availability";
import { ChangeReview, type ApplyOptions, type ApplyResult, type Plan } from "./k8s-change";
import type { K8sCluster } from "./k8s-format";

type AvailabilityFinding = {
  code: string;
  severity: "high" | "medium" | "low";
  kind: string;
  namespace: string;
  name: string;
  replicas: number;
  titleZh: string;
  titleEn: string;
  detailZh: string;
  detailEn: string;
  fixable: boolean;
  fixAction?: string;
  fixZh?: string;
  fixEn?: string;
};

type AvailabilityReport = {
  clusterId: string;
  namespace?: string;
  nodeCount: number;
  score: number;
  totalChecks: number;
  issueCount: number;
  checkedAt: string;
  items: AvailabilityFinding[];
};

function severityVariant(sev: AvailabilityFinding["severity"]) {
  if (sev === "high") return "danger" as const;
  if (sev === "medium") return "warning" as const;
  return "secondary" as const;
}

export function K8sAvailabilityAudit({ cluster, readOnly = false }: { cluster: K8sCluster; readOnly?: boolean }) {
  const { toast } = useToast();
  const [namespace, setNamespace] = useState("");
  const [fixing, setFixing] = useState<AvailabilityFinding | null>(null);
  const base = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/availability`;
  const query = useV8Query(
    `k8s-availability:${cluster.id}:${namespace}`,
    async (signal) =>
      (
        await v8Api.call<{ report: AvailabilityReport }>("GET", base, undefined, {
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
          {report && report.issueCount === 0 ? (
            <ShieldCheck className="h-4 w-4 text-success" />
          ) : (
            <ShieldAlert className="h-4 w-4 text-warning" />
          )}
          <h3 className="font-medium">{translate("k8s-availability.availabilityAuditHardening")}</h3>
          {report && (
            <Badge variant={report.score >= 85 ? "success" : report.score >= 60 ? "warning" : "danger"}>
              {translate("k8s-availability.score100", { s: report.score })}
            </Badge>
          )}
          {report && (
            <span className="text-xs text-muted-foreground">
              {translate("k8s-availability.nodesIssues", {
                n: report.nodeCount,
                i: report.issueCount,
              })}
            </span>
          )}
          <div className="ml-auto flex items-center gap-2">
            <Input
              className="h-8 w-40"
              value={namespace}
              onChange={(event) => setNamespace(event.target.value)}
              placeholder={translate("k8s-availability.filterNamespace")}
            />
            <Button size="sm" variant="ghost" onClick={query.reload} aria-label={translate("k8s-availability.refresh")}>
              <RefreshCw className="h-4 w-4" />
            </Button>
          </div>
        </div>

        {query.error && !report && <ErrorNotice error={query.error} onRetry={query.reload} />}
        {!report && !query.error && (
          <p className="py-4 text-center text-sm text-muted-foreground">
            {translate("k8s-availability.auditingWorkloadHighAvailability")}
          </p>
        )}

        {report && report.items.length === 0 && (
          <p className="rounded-lg border px-3 py-6 text-center text-sm text-muted-foreground">
            {translate("k8s-availability.noHighAvailabilityRisks")}
          </p>
        )}

        {report && report.items.length > 0 && (
          <ul className="divide-y rounded-lg border">
            {report.items.map((item, idx) => (
              <li key={`${item.code}-${item.namespace}-${item.name}-${idx}`} className="flex flex-wrap items-center gap-3 px-3 py-2.5 text-sm">
                <div className="min-w-0 flex-1 basis-72 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant={severityVariant(item.severity)}>
                      {item.severity === "high"
                        ? translate("k8s-availability.sevHigh")
                        : item.severity === "medium"
                          ? translate("k8s-availability.sevMedium")
                          : translate("k8s-availability.sevLow")}
                    </Badge>
                    <span className="font-medium">{pickLanguage(item.titleZh, item.titleEn)}</span>
                    <span className="text-xs text-muted-foreground">
                      {item.kind} {item.namespace}/{item.name}
                    </span>
                  </div>
                  <p className="text-xs text-muted-foreground">{pickLanguage(item.detailZh, item.detailEn)}</p>
                </div>
                {!readOnly && item.fixable && item.fixAction && (
                  <Button size="sm" variant="outline" onClick={() => setFixing(item)}>
                    <Wrench className="h-3.5 w-3.5" />
                    {item.fixZh && item.fixEn ? pickLanguage(item.fixZh, item.fixEn) : translate("k8s-availability.hardenNow")}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}

        {fixing && fixing.fixAction && (
          <ChangeReview
            title={translate("k8s-availability.harden", { name: fixing.name })}
            description={pickLanguage(fixing.fixZh || "", fixing.fixEn || "")}
            preview={async () =>
              (
                await v8Api.call<{ plan: Plan }>("POST", `${base}/plan`, {
                  kind: fixing.kind,
                  namespace: fixing.namespace,
                  name: fixing.name,
                  fixAction: fixing.fixAction,
                })
              ).plan
            }
            apply={async (options: ApplyOptions) =>
              (
                await v8Api.call<{ results: ApplyResult[] }>("POST", `${base}/apply`, {
                  kind: fixing.kind,
                  namespace: fixing.namespace,
                  name: fixing.name,
                  fixAction: fixing.fixAction,
                  ...options,
                })
              ).results
            }
            onApplied={() => {
              toast(translate("k8s-availability.appliedAvailabilityFixFor", { name: fixing.name }));
              setFixing(null);
              query.reload();
            }}
            onClose={() => setFixing(null)}
          />
        )}
      </CardContent>
    </Card>
  );
}
