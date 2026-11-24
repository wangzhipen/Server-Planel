import { useState } from "react";
import { Cable, Copy, Plus, RefreshCw, Shield, Square } from "lucide-react";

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
import { pickLanguage, useI18n, translate } from "@/i18n";
import "@/i18n/pages/netpol-and-forward";
import { ChangeReview, type ApplyOptions, type ApplyResult, type Plan } from "@/pages/k8s/k8s-change";
import type { K8sCluster } from "@/pages/k8s/k8s-format";

type NetPolPreset = {
  id: string;
  titleZh: string;
  titleEn: string;
  detailZh: string;
  detailEn: string;
};

type NetPolSummary = {
  name: string;
  namespace: string;
  policyTypes: string[];
  podSelector?: Record<string, string>;
  matchedPods: number;
  managed: boolean;
};

type NetPolOverview = {
  clusterId: string;
  namespace: string;
  policies: NetPolSummary[];
  totalPods: number;
  protectedPods: number;
  presets: NetPolPreset[];
};

type NetPolPlanResult = {
  plan: Plan;
  affectedPods: string[];
};

type PortForwardSession = {
  id: string;
  clusterId: string;
  namespace: string;
  targetKind: string;
  targetName: string;
  targetAddr: string;
  targetPort: number;
  localPort: number;
  listenAddr: string;
  createdBy: string;
  createdAt: string;
  expiresAt: string;
  activeConns: number;
};

export function NetworkPolicyBuilder({ cluster, readOnly }: { cluster: K8sCluster; readOnly: boolean }) {
  const { toast } = useToast();
  const [namespace, setNamespace] = useState("default");
  const [selectedPreset, setSelectedPreset] = useState("default-deny-ingress");
  const [allowedNamespaces, setAllowedNamespaces] = useState("");
  const [portsText, setPortsText] = useState("");
  const [reviewing, setReviewing] = useState(false);
  const [affectedPods, setAffectedPods] = useState<string[]>([]);

  const base = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/network-policies`;
  const ns = namespace.trim() || "default";
  const query = useV8Query(
    `k8s-netpol:${cluster.id}:${ns}`,
    async (signal) =>
      (await v8Api.call<{ overview: NetPolOverview }>("GET", base, undefined, { signal, query: { namespace: ns } })).overview,
    [cluster.id, ns],
  );
  const overview = query.data;

  const requestBody = () => {
    const allowed = allowedNamespaces
      .split(",")
      .map((item) => item.trim())
      .filter(Boolean);
    const ports = portsText
      .split(",")
      .map((item) => Number(item.trim()))
      .filter((num) => Number.isInteger(num) && num > 0 && num <= 65535);
    return {
      namespace: ns,
      preset: selectedPreset,
      allowedNamespaces: allowed.length ? allowed : undefined,
      ports: ports.length ? ports : undefined,
    };
  };

  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <Shield className="h-4 w-4 text-primary" />
          <h4 className="text-sm font-medium">{translate("netpol-and-forward.visualNetworkpolicyBuilder")}</h4>
          {overview && (
            <Badge variant={overview.protectedPods > 0 ? "success" : "secondary"}>
              {translate("netpol-and-forward.protectedPods", { p: overview.protectedPods, t: overview.totalPods })}
            </Badge>
          )}
          <div className="ml-auto flex items-center gap-2">
            <Input
              className="h-8 w-36"
              value={namespace}
              onChange={(event) => setNamespace(event.target.value)}
              placeholder="default"
            />
            <Button size="sm" variant="ghost" onClick={query.reload} aria-label={translate("netpol-and-forward.refresh")}>
              <RefreshCw className="h-4 w-4" />
            </Button>
          </div>
        </div>

        {query.error && !overview && <ErrorNotice error={query.error} onRetry={query.reload} />}

        {overview && (
          <>
            {overview.policies.length > 0 && (
              <ul className="divide-y rounded-lg border text-xs">
                {overview.policies.map((policy) => (
                  <li key={`${policy.namespace}/${policy.name}`} className="flex flex-wrap items-center gap-2 px-3 py-2">
                    <span className="font-medium">{policy.name}</span>
                    <Badge variant="outline">{policy.policyTypes.join(", ") || "Ingress"}</Badge>
                    <span className="text-muted-foreground">
                      {translate("netpol-and-forward.matchesPods", { n: policy.matchedPods })}
                    </span>
                    {policy.managed && <Badge variant="secondary">{translate("netpol-and-forward.panelManaged")}</Badge>}
                  </li>
                ))}
              </ul>
            )}

            {!readOnly && (
              <div className="space-y-2.5 rounded-lg border bg-muted/20 p-3">
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  {overview.presets.map((preset) => (
                    <Button
                      key={preset.id}
                      variant="outline"
                      onClick={() => setSelectedPreset(preset.id)}
                      className={`h-auto flex-col items-start whitespace-normal p-2.5 text-left ${
                        selectedPreset === preset.id ? "border-primary bg-primary/5" : ""
                      }`}
                    >
                      <div className="text-xs font-medium">{pickLanguage(preset.titleZh, preset.titleEn)}</div>
                      <p className="mt-0.5 text-xs font-normal text-muted-foreground">{pickLanguage(preset.detailZh, preset.detailEn)}</p>
                    </Button>
                  ))}
                </div>

                {selectedPreset === "allow-namespaces" && (
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <Input
                      className="h-8 text-xs"
                      value={allowedNamespaces}
                      onChange={(event) => setAllowedNamespaces(event.target.value)}
                      placeholder={translate("netpol-and-forward.allowedNamespacesCommaSeparated")}
                    />
                    <Input
                      className="h-8 text-xs"
                      value={portsText}
                      onChange={(event) => setPortsText(event.target.value)}
                      placeholder={translate("netpol-and-forward.optionalPortsEG")}
                    />
                  </div>
                )}

                <div className="flex justify-end">
                  <Button size="sm" onClick={() => setReviewing(true)}>
                    <Plus className="h-4 w-4" />
                    {translate("netpol-and-forward.previewApplyPolicy")}
                  </Button>
                </div>
              </div>
            )}
          </>
        )}

        {reviewing && (
          <ChangeReview
            title={translate("netpol-and-forward.applyNetworkpolicy", {
              preset: selectedPreset,
              ns,
            })}
            description={
              affectedPods.length > 0
                ? translate("netpol-and-forward.affectedPods", { pods: affectedPods.slice(0, 8).join(", ") })
                : translate("netpol-and-forward.serverSideDryRun")
            }
            preview={async () => {
              const response = await v8Api.call<{ result: NetPolPlanResult }>("POST", `${base}/plan`, requestBody());
              setAffectedPods(response.result.affectedPods || []);
              return response.result.plan;
            }}
            apply={async (options: ApplyOptions) =>
              (
                await v8Api.call<{ results: ApplyResult[] }>("POST", `${base}/apply`, {
                  ...requestBody(),
                  ...options,
                })
              ).results
            }
            onApplied={() => {
              toast(translate("netpol-and-forward.networkpolicyApplied"));
              setReviewing(false);
              query.reload();
            }}
            onClose={() => setReviewing(false)}
          />
        )}
      </CardContent>
    </Card>
  );
}

export function PortForwardPanel({ cluster, readOnly }: { cluster: K8sCluster; readOnly: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [namespace, setNamespace] = useState("default");
  const [targetKind, setTargetKind] = useState<"Service" | "Pod">("Service");
  const [targetName, setTargetName] = useState("");
  const [targetPort, setTargetPort] = useState("80");
  const [ttlMinutes, setTtlMinutes] = useState("60");
  const [starting, setStarting] = useState(false);

  const base = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/port-forwards`;
  const query = useV8Query(
    `k8s-port-forwards:${cluster.id}`,
    async (signal) =>
      (await v8Api.call<{ forwards: PortForwardSession[] }>("GET", base, undefined, { signal })).forwards || [],
    [cluster.id],
  );
  const forwards = query.data || [];

  const startForward = async () => {
    const port = Number(targetPort);
    if (!targetName.trim() || !Number.isInteger(port) || port <= 0 || port > 65535) return;
    setStarting(true);
    try {
      const response = await v8Api.call<{ forward: PortForwardSession }>("POST", base, {
        namespace: namespace.trim() || "default",
        targetKind,
        targetName: targetName.trim(),
        targetPort: port,
        ttlMinutes: Number(ttlMinutes) || 60,
      });
      toast(translate("netpol-and-forward.portForwardStarted", { addr: response.forward.listenAddr }));
      setTargetName("");
      query.reload();
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    } finally {
      setStarting(false);
    }
  };

  const stopForward = async (id: string) => {
    try {
      await v8Api.call("DELETE", `${base}/${encodeURIComponent(id)}`);
      toast(translate("netpol-and-forward.portForwardStopped"));
      query.reload();
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    }
  };

  const copyAddr = (addr: string) => {
    navigator.clipboard?.writeText(addr).then(() => toast(translate("netpol-and-forward.copied", { addr })));
  };

  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <Cable className="h-4 w-4 text-primary" />
          <h4 className="text-sm font-medium">{translate("netpol-and-forward.clusterPortForwardingLoopback")}</h4>
          <Badge variant="outline">{translate("netpol-and-forward.active", { n: forwards.length })}</Badge>
          <Button size="sm" variant="ghost" className="ml-auto" onClick={query.reload} aria-label={translate("netpol-and-forward.refresh")}>
            <RefreshCw className="h-4 w-4" />
          </Button>
        </div>

        {!readOnly && (
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-7">
            <Input
              className="h-8 text-xs"
              value={namespace}
              onChange={(event) => setNamespace(event.target.value)}
              placeholder={translate("netpol-and-forward.namespace")}
            />
            <Select
              className="h-8 text-xs"
              value={targetKind}
              onChange={(event) => setTargetKind(event.target.value as "Service" | "Pod")}
            >
              <option value="Service">Service</option>
              <option value="Pod">Pod</option>
            </Select>
            <Input
              className="h-8 text-xs sm:col-span-2"
              value={targetName}
              onChange={(event) => setTargetName(event.target.value)}
              placeholder={translate("netpol-and-forward.serviceOrPodName")}
            />
            <Input
              className="h-8 text-xs"
              type="number"
              min={1}
              max={65535}
              value={targetPort}
              onChange={(event) => setTargetPort(event.target.value)}
              placeholder={translate("netpol-and-forward.port")}
            />
            <Select
              className="h-8 text-xs"
              value={ttlMinutes}
              onChange={(event) => setTtlMinutes(event.target.value)}
              aria-label={translate("netpol-and-forward.ttl")}
            >
              <option value="30">30m</option>
              <option value="60">60m</option>
              <option value="240">4h</option>
            </Select>
            <Button size="sm" disabled={!targetName.trim() || starting} onClick={startForward}>
              <Plus className="h-3.5 w-3.5" />
              {translate("netpol-and-forward.forward")}
            </Button>
          </div>
        )}

        {query.error && <ErrorNotice error={query.error} onRetry={query.reload} />}

        {forwards.length === 0 ? (
          <p className="rounded-lg border px-3 py-4 text-center text-xs text-muted-foreground">
            {translate("netpol-and-forward.noActivePortForwards")}
          </p>
        ) : (
          <ul className="divide-y rounded-lg border text-xs">
            {forwards.map((item) => (
              <li key={item.id} className="flex flex-wrap items-center gap-2 px-3 py-2">
                <span className="num font-mono font-medium">{item.listenAddr}</span>
                <Button size="sm" variant="ghost" className="h-6 px-1.5" onClick={() => copyAddr(item.listenAddr)}>
                  <Copy className="h-3 w-3" />
                </Button>
                <span className="text-muted-foreground">
                  → {item.namespace}/{item.targetKind}/{item.targetName}:{item.targetPort}
                </span>
                <Badge variant="outline">{translate("netpol-and-forward.conns", { n: item.activeConns })}</Badge>
                <span className="text-muted-foreground">
                  {translate("netpol-and-forward.expires", { t: new Date(item.expiresAt).toLocaleTimeString() })}
                </span>
                {!readOnly && (
                  <Button size="sm" variant="outline" className="ml-auto text-destructive" onClick={() => stopForward(item.id)}>
                    <Square className="h-3 w-3" />
                    {translate("netpol-and-forward.stop")}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}
