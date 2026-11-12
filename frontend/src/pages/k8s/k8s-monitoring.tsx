import { useState } from "react";
import { LoadingState } from "@/components/ui/states";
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
        {localize("数据采集状态", "Collection status")}{" "}
        {down.length ? <Badge variant="danger">{localize("{n} 个来源异常", "{n} failing", { n: down.length })}</Badge> : <Badge variant="success">{localize("全部正常", "All up")}</Badge>}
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
      <p className="mt-2 text-muted-foreground">{localize("刚部署时各来源需要 1–2 分钟完成首次采集；图表上的「暂无数据」通常对应这里的异常来源。", "Each source needs a minute or two after deployment; an empty chart usually maps to a failing source here.")}</p>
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
      : <Card><CardContent className="py-8 text-center text-sm text-muted-foreground">{localize("管理员还没有为这个集群开启监控。", "An administrator has not set up monitoring for this cluster yet.")}</CardContent></Card>;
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
  if (!data) return <p className="p-4 text-sm text-muted-foreground">{localize("正在检查集群资源…", "Checking cluster resources…")}</p>;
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
        <p className="flex items-center gap-2 font-medium"><Activity className="h-4 w-4" />{localize("开启集群监控", "Set up monitoring")}</p>
        <p className="text-sm text-muted-foreground">{localize("在集群的 server-panel-system 命名空间里部署 Prometheus、kube-state-metrics 和 node-exporter，镜像走国内加速。数据保存在集群里，不占用面板主机。", "Deploys Prometheus, kube-state-metrics and node-exporter into server-panel-system using China mirrors. Data stays in the cluster.")}</p>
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
              {data.recommended === item.id && <Badge className="ml-2">{localize("推荐", "recommended")}</Badge>}
              {!fits(item) && <span className="block text-xs text-destructive">{localize("资源不够", "not enough resources")}</span>}
            </PlainButton>
          ))}
          <PlainButton type="button" onClick={() => setTier("custom")}
            className={cn("rounded-lg border p-3 text-left text-sm", tier === "custom" ? "border-primary bg-primary/5" : "hover:bg-muted/50")}>
            <span className="font-medium">{localize("自定义", "Custom")}</span>
            <span className="block text-xs text-muted-foreground">{localize("自己设定保留天数、内存和存储", "Set retention, memory and storage yourself")}</span>
          </PlainButton>
        </div>
        {tier === "custom" && (
          <div className="grid grid-cols-1 gap-3 text-sm sm:grid-cols-3">
            <label className="space-y-1"><span className="block">{localize("保留天数（1–90）", "Days kept (1–90)")}</span><Input type="number" className={`w-auto ${field}`} value={custom.days} onChange={(event) => setCustom({ ...custom, days: Number(event.target.value) || 0 })} /></label>
            <label className="space-y-1"><span className="block">{localize("内存 MB（256–8192）", "Memory MB (256–8192)")}</span><Input type="number" className={`w-auto ${field}`} value={custom.memory} onChange={(event) => setCustom({ ...custom, memory: Number(event.target.value) || 0 })} /></label>
            <label className="space-y-1"><span className="block">{localize("存储 GB（1–500）", "Storage GB (1–500)")}</span><Input type="number" className={`w-auto ${field}`} value={custom.storage} onChange={(event) => setCustom({ ...custom, storage: Number(event.target.value) || 0 })} /></label>
            {customValid && !fits(customTier) && <p className="text-xs text-destructive sm:col-span-3">{localize("集群剩余资源放不下这个大小", "The cluster has no room for this size")}</p>}
          </div>
        )}
        <Button disabled={!chosen || !data.allowed || (tier === "custom" && (!customValid || !fits(customTier)))} onClick={() => setReview(true)}>{localize("预览并部署", "Preview and deploy")}</Button>
      </CardContent></Card>
      <Card><CardContent className="space-y-3 pt-5">
        <p className="font-medium">{localize("或者接入集群里已有的 Prometheus", "Or connect an existing Prometheus")}</p>
        <p className="text-sm text-muted-foreground">{localize("不会部署任何东西，只授权面板账号通过集群接口查询这一个服务。", "Nothing is deployed; the panel account may query this one service through the API server.")}</p>
        <div className="flex flex-wrap gap-2">
          <Input className={`w-auto ${field}`} placeholder={localize("命名空间", "namespace")} value={existing?.namespace || ""} onChange={(event) => setTarget({ ...(existing || { service: "", port: 9090 }), namespace: event.target.value.trim() })} />
          <Input className={`w-auto ${field}`} placeholder={localize("服务名", "service")} value={existing?.service || ""} onChange={(event) => setTarget({ ...(existing || { namespace: "", port: 9090 }), service: event.target.value.trim() })} />
          <Input className={`w-auto ${cn(field, "w-24")}`} type="number" value={existing?.port || 9090} onChange={(event) => setTarget({ ...(existing || { namespace: "", service: "" }), port: Number(event.target.value) || 9090 })} />
          <Button size="sm" variant="outline" disabled={busy || !existing?.namespace || !existing?.service} onClick={connect}>{busy ? localize("正在连接…", "Connecting…") : localize("接入", "Connect")}</Button>
        </div>
        {error && <p className="text-xs text-destructive">{error}</p>}
      </CardContent></Card>
      {review && (
        <ChangeReview
          title={localize("部署集群监控", "Deploy monitoring")}
          description={localize("node-exporter 需要宿主机网络和只读的宿主机目录，请逐项确认。", "node-exporter needs the host network and a read-only host mount; confirm each item.")}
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
      toast(localize("保存失败", "Save failed"), errorMessage(reason, t));
    }
  };
  const [refreshing, setRefreshing] = useState(false);
  const refreshConfig = async () => {
    setRefreshing(true);
    try {
      const response = await v8Api.call<{ success: boolean; message?: string }>("POST", `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/monitoring/refresh`);
      if (!response.success) throw new Error(response.message || "failed");
      toast(localize("已更新采集配置", "Collection updated"), localize("Prometheus 正在重启，1–2 分钟后图表开始出现数据。", "Prometheus is restarting; charts fill within a minute or two."));
      onRefresh();
    } catch (reason) {
      toast(localize("更新失败", "Update failed"), errorMessage(reason, t));
    } finally {
      setRefreshing(false);
    }
  };
  const remove = async () => {
    const ok = await confirm(status.config.mode === "deployed"
      ? localize("删除面板部署的 Prometheus、kube-state-metrics、node-exporter 和它们的历史数据。", "Deletes the panel's Prometheus, kube-state-metrics, node-exporter and their history.")
      : localize("只断开接入，集群里的 Prometheus 不受影响。", "Only disconnects; the cluster's Prometheus is untouched."), { title: localize("停用监控？", "Turn off monitoring?"), confirmLabel: localize("停用", "Turn off"), destructive: true });
    if (!ok) return;
    try {
      await v8Api.removeK8sMonitoring(cluster.id);
      onRefresh();
    } catch (reason) {
      toast(localize("操作失败", "Failed"), errorMessage(reason, t));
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
    if (name === "node") return <Select key={name} className={`w-auto ${field}`} value={params.node || ""} onChange={(event) => set(event.target.value)}><option value="">{localize("选择节点", "Node")}</option>{sortObjects(nodes.items).map((item) => <option key={meta(item).name}>{meta(item).name}</option>)}</Select>;
    if (name === "namespace") return <Select key={name} className={`w-auto ${field}`} value={params.namespace || ""} onChange={(event) => set(event.target.value)}><option value="">{localize("选择命名空间", "Namespace")}</option>{sortObjects(namespaces.items).map((item) => <option key={meta(item).name}>{meta(item).name}</option>)}</Select>;
    const label = name === "workload" ? localize("负载名称", "Workload") : name === "pod" ? localize("Pod 名称", "Pod") : localize("存储申请名称", "Claim");
    return <Input key={name} className={`w-auto ${field}`} placeholder={label} value={params[name] || ""} onChange={(event) => set(event.target.value.trim())} />;
  };
  const active = status.alerts.filter((item) => item.state !== "resolved");
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <Badge variant={status.reachable ? "success" : "danger"}>{status.reachable ? localize("监控在线", "Online") : localize("监控离线", "Offline")}</Badge>
        <span className="text-xs text-muted-foreground">
          {status.config.mode === "deployed" ? localize("面板部署（{tier}）", "Panel stack ({tier})", { tier: status.config.tier?.startsWith("custom:") ? localize("自定义", "custom") : status.config.tier || "" }) : localize("接入已有：{svc}", "Existing: {svc}", { svc: `${status.config.namespace}/${status.config.service}` })}
          {status.version ? ` · Prometheus ${status.version}` : ""}
        </span>
        <Button size="sm" variant="ghost" className="ml-auto" onClick={onRefresh}><RefreshCw className="h-4 w-4" />{localize("刷新", "Refresh")}</Button>
        {admin && <Button size="sm" variant="ghost" className="text-destructive" onClick={remove}><Trash2 className="h-4 w-4" />{localize("停用", "Turn off")}</Button>}
      </div>
      {status.task ? <div className="rounded-lg border p-3"><TaskView cluster={cluster} taskId={status.task} /></div> : null}
      {!status.reachable && status.message && <p className="rounded-md bg-destructive/10 px-3 py-2 text-xs text-destructive">{status.message}</p>}
      {admin && status.configOutdated ? (
        <div className="flex flex-col gap-2 rounded-lg border border-warning/40 bg-warning/10 p-3 text-xs sm:flex-row sm:items-center">
          <p className="flex-1">{localize("这套监控使用的是旧的采集配置：节点和容器指标直接连节点端口，常被主机防火墙拦截，导致部分图表一直没有数据。更新后改经集群 API 采集，并重启 Prometheus（持久卷上的历史数据保留）。", "This stack uses the old scrape configuration, which reads node and container metrics from node ports that host firewalls often block, so some charts never fill. Updating switches to the cluster API and restarts Prometheus (history on a persistent volume is kept).")}</p>
          <Button size="sm" disabled={refreshing} onClick={() => void refreshConfig()}>{refreshing ? localize("正在更新…", "Updating…") : localize("更新采集配置", "Update collection")}</Button>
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
      {status.config.events?.length ? <details className="text-xs text-muted-foreground"><summary className="cursor-pointer">{localize("部署记录", "Deployment notes")}</summary>{status.config.events.slice().reverse().map((line, index) => <p key={index}>{line}</p>)}</details> : null}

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
          <Button size="sm" variant="ghost" onClick={exportGrafana} title={localize("导出为 Grafana 面板", "Export as Grafana dashboard")}><Download className="h-4 w-4" />Grafana</Button>
        </div>
        {!ready ? <p className="py-6 text-center text-sm text-muted-foreground">{localize("请先选择要查看的对象", "Choose what to look at")}</p>
          : charts.error && !charts.data ? <ErrorNotice error={charts.error} onRetry={charts.reload} />
          : <div className="grid gap-3 lg:grid-cols-2">{(charts.data || []).map((chart) => <K8sChart key={chart.id} title={localize(chart.zh, chart.en)} unit={chart.unit} series={chart.series} error={chart.error} />)}</div>}
      </CardContent></Card>

      <Card><CardContent className="space-y-3 pt-5">
        <p className="font-medium">{localize("告警", "Alerts")} {active.length > 0 && <Badge variant="danger">{active.length}</Badge>}</p>
        {status.alerts.length === 0 ? <p className="text-sm text-muted-foreground">{localize("最近 24 小时没有告警", "No alerts in the last 24 hours")}</p> : (
          <ul className="divide-y rounded-lg border">
            {status.alerts.map((item) => (
              <li key={item.id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
                <Badge variant={item.state === "resolved" ? "secondary" : item.state === "pending" ? "warning" : "danger"}>{item.state === "resolved" ? localize("已恢复", "resolved") : item.state === "pending" ? localize("观察中", "pending") : localize("告警中", "firing")}</Badge>
                <span>{localize(item.zh, item.en)}</span>
                <span className="text-xs text-muted-foreground">{item.subject}</span>
                <span className="ml-auto text-xs text-muted-foreground">{age(item.since)}</span>
              </li>
            ))}
          </ul>
        )}
        <p className="text-xs text-muted-foreground">{localize("告警会发到「设置 → 通知」里订阅了告警的渠道；同一问题持续期间只通知一次，恢复时再通知。集群失联由面板自己判断，不依赖集群里的监控。", "Alerts go to notification channels subscribed to alerts; once per incident and once on recovery. A lost cluster is detected by the panel itself.")}</p>
        {admin && (
          <details>
            <summary className="cursor-pointer text-sm font-medium">{localize("告警规则", "Alert rules")}</summary>
            <ul className="mt-2 divide-y rounded-lg border">
              {status.rules.map((rule) => (
                <li key={rule.code} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
                  <label className="flex items-center gap-2"><Checkbox checked={rule.enabled} onChange={(event) => setRule(rule, { enabled: event.target.checked })} />{localize(rule.zh, rule.en)}</label>
                  {rule.unit && (
                    <span className="ml-auto flex items-center gap-1 text-xs text-muted-foreground">
                      {localize("阈值", "threshold")}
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
