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
import { localize, pickLanguage, useI18n } from "@/i18n";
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
          <h4 className="text-sm font-medium">{localize("可视化网络策略（NetworkPolicy）", "Visual NetworkPolicy builder")}</h4>
          {overview && (
            <Badge variant={overview.protectedPods > 0 ? "success" : "secondary"}>
              {localize("已隔离 Pod {p}/{t}", "Protected Pods {p}/{t}", { p: overview.protectedPods, t: overview.totalPods })}
            </Badge>
          )}
          <div className="ml-auto flex items-center gap-2">
            <Input
              className="h-8 w-36"
              value={namespace}
              onChange={(event) => setNamespace(event.target.value)}
              placeholder="default"
            />
            <Button size="sm" variant="ghost" onClick={query.reload} aria-label={localize("刷新", "Refresh")}>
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
                      {localize("匹配 {n} 个 Pod", "Matches {n} Pods", { n: policy.matchedPods })}
                    </span>
                    {policy.managed && <Badge variant="secondary">{localize("面板托管", "Panel managed")}</Badge>}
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
                      placeholder={localize("允许访问的命名空间（逗号分隔，如 frontend,gateway）", "Allowed namespaces (comma-separated)")}
                    />
                    <Input
                      className="h-8 text-xs"
                      value={portsText}
                      onChange={(event) => setPortsText(event.target.value)}
                      placeholder={localize("可选端口（逗号分隔，如 80,443）", "Optional ports (e.g. 80,443)")}
                    />
                  </div>
                )}

                <div className="flex justify-end">
                  <Button size="sm" onClick={() => setReviewing(true)}>
                    <Plus className="h-4 w-4" />
                    {localize("预览并应用策略", "Preview & apply policy")}
                  </Button>
                </div>
              </div>
            )}
          </>
        )}

        {reviewing && (
          <ChangeReview
            title={localize("应用网络策略：{preset}（{ns}）", "Apply NetworkPolicy: {preset} ({ns})", {
              preset: selectedPreset,
              ns,
            })}
            description={
              affectedPods.length > 0
                ? localize("将影响以下 Pod：{pods}", "Affected Pods: {pods}", { pods: affectedPods.slice(0, 8).join(", ") })
                : localize("将通过服务端预演并应用标准 networking.k8s.io/v1 NetworkPolicy。", "Server-side dry-run and apply standard NetworkPolicy.")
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
              toast(localize("已应用网络策略", "NetworkPolicy applied"));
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
      toast(localize("端口转发已开启：{addr}", "Port forward started: {addr}", { addr: response.forward.listenAddr }));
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
      toast(localize("已停止端口转发", "Port forward stopped"));
      query.reload();
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    }
  };

  const copyAddr = (addr: string) => {
    navigator.clipboard?.writeText(addr).then(() => toast(localize("已复制地址：{addr}", "Copied {addr}", { addr })));
  };

  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <Cable className="h-4 w-4 text-primary" />
          <h4 className="text-sm font-medium">{localize("集群端口转发（临时回环通道）", "Cluster port forwarding (loopback)")}</h4>
          <Badge variant="outline">{localize("{n} 个活跃会话", "{n} active", { n: forwards.length })}</Badge>
          <Button size="sm" variant="ghost" className="ml-auto" onClick={query.reload} aria-label={localize("刷新", "Refresh")}>
            <RefreshCw className="h-4 w-4" />
          </Button>
        </div>

        {!readOnly && (
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-7">
            <Input
              className="h-8 text-xs"
              value={namespace}
              onChange={(event) => setNamespace(event.target.value)}
              placeholder={localize("命名空间", "Namespace")}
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
              placeholder={localize("服务或 Pod 名称", "Service or Pod name")}
            />
            <Input
              className="h-8 text-xs"
              type="number"
              min={1}
              max={65535}
              value={targetPort}
              onChange={(event) => setTargetPort(event.target.value)}
              placeholder={localize("目标端口", "Port")}
            />
            <Select
              className="h-8 text-xs"
              value={ttlMinutes}
              onChange={(event) => setTtlMinutes(event.target.value)}
              aria-label={localize("有效期", "TTL")}
            >
              <option value="30">30m</option>
              <option value="60">60m</option>
              <option value="240">4h</option>
            </Select>
            <Button size="sm" disabled={!targetName.trim() || starting} onClick={startForward}>
              <Plus className="h-3.5 w-3.5" />
              {localize("开启转发", "Forward")}
            </Button>
          </div>
        )}

        {query.error && <ErrorNotice error={query.error} onRetry={query.reload} />}

        {forwards.length === 0 ? (
          <p className="rounded-lg border px-3 py-4 text-center text-xs text-muted-foreground">
            {localize("暂无活跃端口转发。仅监听 127.0.0.1 回环地址，到期自动关闭。", "No active port forwards. Listens on 127.0.0.1 only and auto-expires after TTL.")}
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
                <Badge variant="outline">{localize("连接 {n}", "Conns {n}", { n: item.activeConns })}</Badge>
                <span className="text-muted-foreground">
                  {localize("过期：{t}", "Expires: {t}", { t: new Date(item.expiresAt).toLocaleTimeString() })}
                </span>
                {!readOnly && (
                  <Button size="sm" variant="outline" className="ml-auto text-destructive" onClick={() => stopForward(item.id)}>
                    <Square className="h-3 w-3" />
                    {localize("停止", "Stop")}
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
