import { useState } from "react";
import { EmptyState, LoadingState } from "@/components/ui/states";
import { Activity, AlertTriangle, CheckCircle2, Download, RefreshCw, Trash2 } from "lucide-react";

import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { invalidateAsyncCache, useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { ChangeReview, type ApplyResult, type Plan } from "./k8s-change";
import { K8sChart, type Series } from "./k8s-chart";
import { useK8sLive, useSession } from "./k8s-data";
import { age, meta, sortObjects, type K8sCluster } from "./k8s-format";
import { TaskView } from "./k8s-storage-ops";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/k8s-monitoring";
import { translate } from "@/i18n";

type Tier = { id: string; zh: string; en: string; totalMb: number; diskMb: number };
type Check = { code: string; ok: boolean; warn?: boolean; zh: string; en: string };
type Preflight = { tiers: Tier[]; recommended?: string; checks: Check[]; existing?: string; existingPort?: number; defaultStorage?: string; freeMemoryMb: number; freeDiskMb: number; allowed: boolean };
type Rule = { code: string; zh: string; en: string; threshold: number; unit?: string; enabled: boolean; severity: string };
type Alert = { id: string; code: string; zh: string; en: string; subject: string; severity: string; state: string; since: string; resolvedAt?: string };
type Template = { id: string; zh: string; en: string; params: string[] };
type Status = {
  config: { mode: string; tier?: string; namespace: string; service: string; port: number; events?: string[] };
  components?: Array<{ name: string; kind: string; ready: number; desired: number; images: string[]; problem?: string }>;
  reachable: boolean; message?: string; version?: string; templates: Template[]; rules: Rule[]; alerts: Alert[];
  targets?: Array<{ job: string; instance: string; health: string; lastError?: string }>;
  configOutdated?: boolean;
  task?: string;
};

const JOB_LABELS: Record<string, [string, string]> = {
  prometheus: ["Prometheus 自身", "Prometheus itself"],
  "kube-state-metrics": ["工作负载状态（kube-state-metrics）", "Workload state (kube-state-metrics)"],
  "node-exporter": ["节点指标（node-exporter）", "Node metrics (node-exporter)"],
  kubelet: ["存储卷用量（kubelet）", "Volume usage (kubelet)"],
  cadvisor: ["容器 CPU / 内存（cAdvisor）", "Container CPU / memory (cAdvisor)"],
};

/** Each metric source and whether Prometheus can read it: an empty chart
 * usually means one of these is down, and the error says why. */
function ScrapeHealth({ targets }: { targets: NonNullable<Status["targets"]> }) {
  const down = targets.filter((item) => item.health !== "up");
  const jobs = [...new Set(targets.map((item) => item.job))];
  return (
    <details className="rounded-lg border p-3 text-xs" open={down.length > 0}>
      <summary className="cursor-pointer font-medium">
        {translate("k8sMonitoring.collectionStatus")}{" "}
        {down.length ? <Badge variant="danger">{translate("k8sMonitoring.failing", { n: down.length })}</Badge> : <Badge variant="success">{translate("k8sMonitoring.allUp")}</Badge>}
      </summary>
      <ul className="mt-2 space-y-1.5">
        {jobs.map((job) => {
          const items = targets.filter((item) => item.job === job);
          const bad = items.filter((item) => item.health !== "up");
          const label = JOB_LABELS[job];
          return (
            <li key={job} className="rounded-md bg-muted/40 p-2">
              <p className="flex flex-wrap items-center gap-2"><span className="font-medium">{label ? localize(label[0], label[1]) : job}</span><Badge variant={bad.length ? "danger" : items.some((item) => item.health === "unknown") ? "warning" : "success"}>{items.length - bad.length}/{items.length}</Badge></p>
              {bad.map((item) => <p key={item.instance} className="mt-1 break-all text-destructive">{item.instance}：{item.lastError || item.health}</p>)}
            </li>
          );
        })}
      </ul>
      <p className="mt-2 text-muted-foreground">{translate("k8sMonitoring.eachSourceNeedsA")}</p>
    </details>
  );
}

const RANGES = ["15m", "1h", "6h", "1d", "7d", "30d"];
const field = "h-8 rounded-md border bg-background px-2 text-xs outline-none focus:ring-2 focus:ring-ring";

export function K8sMonitoring({ cluster }: { cluster: K8sCluster }) {
  const session = useSession();
  const admin = session.data?.user?.role === "admin";
  const key = `k8s-monitoring:${cluster.id}`;
  const status = useV8Query(key, async (signal) => (await v8Api.getK8sMonitoring(cluster.id, { signal })).status as Status, [cluster.id], { timeoutMs: 30_000, staleWhileRevalidate: true });
  const refresh = () => { invalidateAsyncCache(key); status.reload(); };
  if (status.error && !status.data) return <ErrorNotice error={status.error} onRetry={refresh} />;
  if (!status.data) return <LoadingState />;
  if (!status.data.config.mode) {
    return admin
      ? <MonitoringSetup cluster={cluster} onDone={refresh} />
      : <Card><CardContent className="py-8 text-center text-sm text-muted-foreground">{translate("k8sMonitoring.anAdministratorHasNot")}</CardContent></Card>;
  }
  return <MonitoringView cluster={cluster} status={status.data} admin={admin} onRefresh={refresh} />;
}

function MonitoringSetup({ cluster, onDone }: { cluster: K8sCluster; onDone: () => void }) {
  const { t } = useI18n();
  const preflight = useV8Query(`k8s-monitoring-preflight:${cluster.id}`, async (signal) => (await v8Api.getK8sMonitoringPreflight(cluster.id, { signal })).preflight as Preflight, [cluster.id], { timeoutMs: 60_000 });
  const [tier, setTier] = useState("");
  const [custom, setCustom] = useState({ days: 7, memory: 600, storage: 5 });
  const [review, setReview] = useState(false);
  const [target, setTarget] = useState<{ namespace: string; service: string; port: number } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const data = preflight.data;
  if (preflight.error && !data) return <ErrorNotice error={preflight.error} onRetry={preflight.reload} />;
  if (!data) return <p className="p-4 text-sm text-muted-foreground">{translate("k8sMonitoring.checkingClusterResources")}</p>;
  // A custom size travels as "custom:<days>:<memory MB>:<storage GB>".
  const customID = `custom:${custom.days}:${custom.memory}:${custom.storage}`;
  const customTier: Tier = { id: customID, zh: "", en: "", totalMb: custom.memory + 300, diskMb: custom.storage * 1024 };
  const customValid = custom.days >= 1 && custom.days <= 90 && custom.memory >= 256 && custom.memory <= 8192 && custom.storage >= 1 && custom.storage <= 500;
  const chosen = tier === "custom" ? customID : tier || data.recommended || "";
  const fits = (item: Tier) => data.freeMemoryMb >= item.totalMb && (data.freeDiskMb < 0 || !data.defaultStorage || data.freeDiskMb >= item.diskMb * 1.2);
  const existing = target || (data.existing ? { namespace: data.existing.split("/")[0], service: data.existing.split("/")[1], port: data.existingPort || 9090 } : null);
  const connect = async () => {
    if (!existing) return;
    setBusy(true);
    setError("");
    try {
      const response = await v8Api.connectK8sMonitoring(cluster.id, existing);
      if (!response.success) throw new Error(response.message || "connect failed");
      onDone();
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="space-y-4">
      <Card><CardContent className="space-y-3 pt-5">
        <p className="flex items-center gap-2 font-medium"><Activity className="h-4 w-4" />{translate("k8sMonitoring.setUpMonitoring")}</p>
        <p className="text-sm text-muted-foreground">{translate("k8sMonitoring.deploysPrometheusKubeState")}</p>
        <ul className="space-y-1 text-sm">
          {data.checks.map((check) => (
            <li key={check.code} className="flex gap-2">
              {check.ok && !check.warn ? <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-success" /> : <AlertTriangle className={cn("mt-0.5 h-4 w-4 shrink-0", check.ok ? "text-warning" : "text-destructive")} />}
              <span>{localize(check.zh, check.en)}</span>
            </li>
          ))}
        </ul>
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
          {data.tiers.map((item) => (
            <PlainButton key={item.id} type="button" disabled={!fits(item)} onClick={() => setTier(item.id)}
              className={cn("rounded-lg border p-3 text-left text-sm disabled:opacity-50", chosen === item.id ? "border-primary bg-primary/5" : "hover:bg-muted/50")}>
              <span className="font-medium">{localize(item.zh, item.en)}</span>
              {data.recommended === item.id && <Badge className="ml-2">{translate("k8sMonitoring.recommended")}</Badge>}
              {!fits(item) && <span className="block text-xs text-destructive">{translate("k8sMonitoring.notEnoughResources")}</span>}
            </PlainButton>
          ))}
          <PlainButton type="button" onClick={() => setTier("custom")}
            className={cn("rounded-lg border p-3 text-left text-sm", tier === "custom" ? "border-primary bg-primary/5" : "hover:bg-muted/50")}>
            <span className="font-medium">{translate("k8sMonitoring.custom")}</span>
            <span className="block text-xs text-muted-foreground">{translate("k8sMonitoring.setRetentionMemoryAnd")}</span>
          </PlainButton>
        </div>
        {tier === "custom" && (
          <div className="grid grid-cols-1 gap-3 text-sm sm:grid-cols-3">
            <label className="space-y-1"><span className="block">{translate("k8sMonitoring.daysKept190")}</span><Input type="number" className={`w-auto ${field}`} value={custom.days} onChange={(event) => setCustom({ ...custom, days: Number(event.target.value) || 0 })} /></label>
            <label className="space-y-1"><span className="block">{translate("k8sMonitoring.memoryMb2568192")}</span><Input type="number" className={`w-auto ${field}`} value={custom.memory} onChange={(event) => setCustom({ ...custom, memory: Number(event.target.value) || 0 })} /></label>
            <label className="space-y-1"><span className="block">{translate("k8sMonitoring.storageGb1500")}</span><Input type="number" className={`w-auto ${field}`} value={custom.storage} onChange={(event) => setCustom({ ...custom, storage: Number(event.target.value) || 0 })} /></label>
            {customValid && !fits(customTier) && <p className="text-xs text-destructive sm:col-span-3">{translate("k8sMonitoring.theClusterHasNo")}</p>}
          </div>
        )}
        <Button disabled={!chosen || !data.allowed || (tier === "custom" && (!customValid || !fits(customTier)))} onClick={() => setReview(true)}>{translate("k8sMonitoring.previewAndDeploy")}</Button>
      </CardContent></Card>
      <Card><CardContent className="space-y-3 pt-5">
        <p className="font-medium">{translate("k8sMonitoring.orConnectAnExisting")}</p>
        <p className="text-sm text-muted-foreground">{translate("k8sMonitoring.nothingIsDeployedThe")}</p>
        <div className="flex flex-wrap gap-2">
          <Input className={`w-auto ${field}`} placeholder={translate("k8sMonitoring.namespace")} value={existing?.namespace || ""} onChange={(event) => setTarget({ ...(existing || { service: "", port: 9090 }), namespace: event.target.value.trim() })} />
          <Input className={`w-auto ${field}`} placeholder={translate("k8sMonitoring.service")} value={existing?.service || ""} onChange={(event) => setTarget({ ...(existing || { namespace: "", port: 9090 }), service: event.target.value.trim() })} />
          <Input className={`w-auto ${cn(field, "w-24")}`} type="number" value={existing?.port || 9090} onChange={(event) => setTarget({ ...(existing || { namespace: "", service: "" }), port: Number(event.target.value) || 9090 })} />
          <Button size="sm" variant="outline" disabled={busy || !existing?.namespace || !existing?.service} onClick={connect}>{busy ? translate("k8sMonitoring.connecting") : translate("k8sMonitoring.connect")}</Button>
        </div>
        {error && <p className="text-xs text-destructive">{error}</p>}
      </CardContent></Card>
      {review && (
        <ChangeReview
          title={translate("k8sMonitoring.deployMonitoring")}
          description={translate("k8sMonitoring.nodeExporterNeedsThe")}
          preview={async (): Promise<Plan> => {
            const response = await v8Api.planK8sMonitoring(cluster.id, { tier: chosen });
            if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
            return response.plan as Plan;
          }}
          apply={async (options): Promise<ApplyResult[]> => {
            const response = await v8Api.applyK8sMonitoring(cluster.id, { tier: chosen, ...options });
            if (!response.success) throw new Error(response.message || "apply failed");
            return (response.results || []) as ApplyResult[];
          }}
          onClose={() => setReview(false)}
          onApplied={() => window.setTimeout(() => { setReview(false); onDone(); }, 1200)}
        />
      )}
    </div>
  );
}

function MonitoringView({ cluster, status, admin, onRefresh }: { cluster: K8sCluster; status: Status; admin: boolean; onRefresh: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [template, setTemplate] = useState("cluster");
  const [range, setRange] = useState("1h");
  const [params, setParams] = useState<Record<string, string>>({});
  const nodes = useK8sLive(cluster.id, "nodes", "");
  const namespaces = useK8sLive(cluster.id, "namespaces", "");
  const current = status.templates.find((item) => item.id === template) || status.templates[0];
  const ready = (current?.params || []).every((name) => params[name]);
  const shown = current?.id || template;
  const charts = useV8Query(`k8s-monitoring-query:${cluster.id}:${shown}:${range}:${JSON.stringify(params)}`, async (signal) => {
    const query: Record<string, string> = { template: shown, range };
    for (const name of current?.params || []) query[name] = params[name];
    return ((await v8Api.queryK8sMonitoring(cluster.id, { signal, query })).charts || []) as Array<{ id: string; zh: string; en: string; unit: string; series: Series[]; error?: string }>;
  }, [cluster.id, shown, range, JSON.stringify(params)], { enabled: ready && status.reachable, timeoutMs: 60_000, staleWhileRevalidate: true });
  const setRule = async (rule: Rule, patch: Partial<Rule>) => {
    try {
      const next = { ...rule, ...patch };
      const response = await v8Api.setK8sAlertRule(cluster.id, { code: rule.code, enabled: next.enabled, threshold: Math.round(next.threshold) });
      if (!response.success) throw new Error("failed");
      onRefresh();
    } catch (reason) {
      toast(translate("k8sMonitoring.saveFailed"), errorMessage(reason, t));
    }
  };
  const [refreshing, setRefreshing] = useState(false);
  const refreshConfig = async () => {
    setRefreshing(true);
    try {
      const response = await v8Api.call<{ success: boolean; message?: string }>("POST", `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/monitoring/refresh`);
      if (!response.success) throw new Error(response.message || "failed");
      toast(translate("k8sMonitoring.collectionUpdated"), translate("k8sMonitoring.prometheusIsRestartingCharts"));
      onRefresh();
    } catch (reason) {
      toast(translate("k8sMonitoring.updateFailed"), errorMessage(reason, t));
    } finally {
      setRefreshing(false);
    }
  };
  const remove = async () => {
    const ok = await confirm(status.config.mode === "deployed"
      ? translate("k8sMonitoring.deletesThePanelS")
      : translate("k8sMonitoring.onlyDisconnectsTheCluster"), { title: translate("k8sMonitoring.turnOffMonitoring"), confirmLabel: translate("k8sMonitoring.turnOff"), destructive: true });
    if (!ok) return;
    try {
      await v8Api.removeK8sMonitoring(cluster.id);
      onRefresh();
    } catch (reason) {
      toast(translate("k8sMonitoring.failed"), errorMessage(reason, t));
    }
  };
  const exportGrafana = async () => {
    const response = await v8Api.getK8sGrafana({ query: { template } });
    const blob = new Blob([JSON.stringify(response.dashboard, null, 2)], { type: "application/json" });
    const link = document.createElement("a");
    link.href = URL.createObjectURL(blob);
    link.download = `server-panel-${template}.json`;
    link.click();
    URL.revokeObjectURL(link.href);
  };
  const param = (name: string) => {
    const set = (value: string) => setParams((current) => ({ ...current, [name]: value }));
    if (name === "node") return <Select key={name} className={`w-auto ${field}`} value={params.node || ""} onChange={(event) => set(event.target.value)}><option value="">{translate("k8sMonitoring.node")}</option>{sortObjects(nodes.items).map((item) => <option key={meta(item).name}>{meta(item).name}</option>)}</Select>;
    if (name === "namespace") return <Select key={name} className={`w-auto ${field}`} value={params.namespace || ""} onChange={(event) => set(event.target.value)}><option value="">{translate("k8sMonitoring.namespace2")}</option>{sortObjects(namespaces.items).map((item) => <option key={meta(item).name}>{meta(item).name}</option>)}</Select>;
    const label = name === "workload" ? translate("k8sMonitoring.workload") : name === "pod" ? translate("k8sMonitoring.pod") : translate("k8sMonitoring.claim");
    return <Input key={name} className={`w-auto ${field}`} placeholder={label} value={params[name] || ""} onChange={(event) => set(event.target.value.trim())} />;
  };
  const active = status.alerts.filter((item) => item.state !== "resolved");
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <Badge variant={status.reachable ? "success" : "danger"}>{status.reachable ? translate("k8sMonitoring.online") : translate("k8sMonitoring.offline")}</Badge>
        <span className="text-xs text-muted-foreground">
          {status.config.mode === "deployed" ? translate("k8sMonitoring.panelStack", { tier: status.config.tier?.startsWith("custom:") ? translate("k8sMonitoring.custom2") : status.config.tier || "" }) : translate("k8sMonitoring.existing", { svc: `${status.config.namespace}/${status.config.service}` })}
          {status.version ? ` · Prometheus ${status.version}` : ""}
        </span>
        <Button size="sm" variant="ghost" className="ml-auto" onClick={onRefresh}><RefreshCw className="h-4 w-4" />{translate("k8sMonitoring.refresh")}</Button>
        {admin && <Button size="sm" variant="ghost" className="text-destructive" onClick={remove}><Trash2 className="h-4 w-4" />{translate("k8sMonitoring.turnOff")}</Button>}
      </div>
      {status.task ? <div className="rounded-lg border p-3"><TaskView cluster={cluster} taskId={status.task} /></div> : null}
      {!status.reachable && status.message && <p className="rounded-md bg-destructive/10 px-3 py-2 text-xs text-destructive">{status.message}</p>}
      {admin && status.configOutdated ? (
        <div className="flex flex-col gap-2 rounded-lg border border-warning/40 bg-warning/10 p-3 text-xs sm:flex-row sm:items-center">
          <p className="flex-1">{translate("k8sMonitoring.thisStackUsesThe")}</p>
          <Button size="sm" disabled={refreshing} onClick={() => void refreshConfig()}>{refreshing ? translate("k8sMonitoring.updating") : translate("k8sMonitoring.updateCollection")}</Button>
        </div>
      ) : null}
      {status.targets?.length ? <ScrapeHealth targets={status.targets} /> : null}
      {status.components?.length ? (
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
          {status.components.map((item) => (
            <div key={item.name} className="min-w-0 rounded-lg border p-2.5 text-xs">
              <p className="flex items-center justify-between font-medium">{item.name}<Badge variant={item.ready >= item.desired && item.desired > 0 ? "success" : "warning"}>{item.ready}/{item.desired}</Badge></p>
              <p className="mt-1 truncate font-mono text-muted-foreground" title={item.images.join(", ")}>{item.images.join(", ")}</p>
              {item.problem && <p className="mt-1 text-warning">{item.problem}</p>}
            </div>
          ))}
        </div>
      ) : null}
      {status.config.events?.length ? <details className="text-xs text-muted-foreground"><summary className="cursor-pointer">{translate("k8sMonitoring.deploymentNotes")}</summary>{status.config.events.slice().reverse().map((line, index) => <p key={index}>{line}</p>)}</details> : null}

      <Card><CardContent className="space-y-3 pt-5">
        <div className="flex flex-wrap items-center gap-2">
          <div className="flex flex-wrap gap-1">
            {status.templates.map((item) => (
              <PlainButton key={item.id} type="button" onClick={() => setTemplate(item.id)} className={cn("h-8 shrink-0 rounded-full border px-3 text-xs", shown === item.id ? "border-primary bg-primary/10 font-medium" : "text-muted-foreground")}>{localize(item.zh, item.en)}</PlainButton>
            ))}
          </div>
          {(current?.params || []).map(param)}
          <div className="ml-auto flex gap-0.5 rounded-md bg-muted p-0.5">
            {RANGES.map((value) => <PlainButton key={value} type="button" onClick={() => setRange(value)} className={cn("h-7 rounded px-2 text-xs", range === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{value}</PlainButton>)}
          </div>
          <Button size="sm" variant="ghost" onClick={exportGrafana} title={translate("k8sMonitoring.exportAsGrafanaDashboard")}><Download className="h-4 w-4" />Grafana</Button>
        </div>
        {!ready ? <EmptyState title={translate("k8sMonitoring.chooseWhatToLook")} className="py-6" />
          : charts.error && !charts.data ? <ErrorNotice error={charts.error} onRetry={charts.reload} />
          : <div className="grid gap-3 lg:grid-cols-2">{(charts.data || []).map((chart) => <K8sChart key={chart.id} title={localize(chart.zh, chart.en)} unit={chart.unit} series={chart.series} error={chart.error} />)}</div>}
      </CardContent></Card>

      <Card><CardContent className="space-y-3 pt-5">
        <p className="font-medium">{translate("k8sMonitoring.alerts")} {active.length > 0 && <Badge variant="danger">{active.length}</Badge>}</p>
        {status.alerts.length === 0 ? <p className="text-sm text-muted-foreground">{translate("k8sMonitoring.noAlertsInThe")}</p> : (
          <ul className="divide-y rounded-lg border">
            {status.alerts.map((item) => (
              <li key={item.id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
                <Badge variant={item.state === "resolved" ? "secondary" : item.state === "pending" ? "warning" : "danger"}>{item.state === "resolved" ? translate("k8sMonitoring.resolved") : item.state === "pending" ? translate("k8sMonitoring.pending") : translate("k8sMonitoring.firing")}</Badge>
                <span>{localize(item.zh, item.en)}</span>
                <span className="text-xs text-muted-foreground">{item.subject}</span>
                <span className="ml-auto text-xs text-muted-foreground">{age(item.since)}</span>
              </li>
            ))}
          </ul>
        )}
        <p className="text-xs text-muted-foreground">{translate("k8sMonitoring.alertsGoToNotification")}</p>
        {admin && (
          <details>
            <summary className="cursor-pointer text-sm font-medium">{translate("k8sMonitoring.alertRules")}</summary>
            <ul className="mt-2 divide-y rounded-lg border">
              {status.rules.map((rule) => (
                <li key={rule.code} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
                  <label className="flex items-center gap-2"><Checkbox checked={rule.enabled} onChange={(event) => setRule(rule, { enabled: event.target.checked })} />{localize(rule.zh, rule.en)}</label>
                  {rule.unit && (
                    <span className="ml-auto flex items-center gap-1 text-xs text-muted-foreground">
                      {translate("k8sMonitoring.threshold")}
                      <Input type="number" className={`w-auto ${cn(field, "w-20")}`} defaultValue={rule.threshold} onBlur={(event) => Number(event.target.value) !== rule.threshold && setRule(rule, { threshold: Number(event.target.value) })} />
                      {rule.unit}
                    </span>
                  )}
                </li>
              ))}
            </ul>
          </details>
        )}
      </CardContent></Card>
      {confirmDialog}
    </div>
  );
}
