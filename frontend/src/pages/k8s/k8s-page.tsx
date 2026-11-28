import { uiLocale } from "@/lib/formatters";
import "@/i18n/pages/overview-trend";
import { LoadingState } from "@/components/ui/states";
import { lazy, Suspense, useEffect, useMemo, useState } from "react";
import { ArrowLeft, Plus, RefreshCw, Settings2, ShipWheel } from "lucide-react";

import { v8Api } from "@/api/v8";
import { appRelativePath } from "@/app/routes";
import { useConfirm } from "@/components/confirm-dialog";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { errorMessage, responseError } from "@/errors";
import { invalidateAsyncCache } from "@/hooks/use-v8-query";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { clusterProblem } from "@/pages/k8s/cluster-problem";
import { cn } from "@/lib/utils";
import { useK8sClusters, useSession } from "./k8s-data";
import { CATEGORIES, age, clusterStatus, type K8sCluster } from "./k8s-format";
import { K8sBackups } from "./k8s-backups";
import { HelmApps } from "./k8s-helm";
import { K8sMonitoring } from "./k8s-monitoring";
import { ClusterHA, ClusterTeardown, ClusterTuning } from "./k8s-ha";
import { ClusterApiAudit } from "./k8s-api-audit";
import { ClusterExports } from "./k8s-exports";
import { ClusterNodes } from "./k8s-nodes";
import { ClusterUpgrade } from "./k8s-upgrade";
import { K8sOverview } from "./k8s-overview";
import { K8sProjects } from "./k8s-projects";
import { K8sResources } from "./k8s-resources";
import { SectionPicker } from "./k8s-sections";
import { ClusterMap } from "./k8s-topology";
import { AppTopology } from "./k8s-app-topology";

const K8sDelivery = lazy(() => import("./k8s-delivery"));
import { waitTask } from "@/pages/market-install-dialog";
import { MarketTaskView } from "@/pages/market-task-view";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

const input = "h-9 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring";

/** /k8s, /k8s/{cluster}, /k8s/{cluster}/{category}[/{resource}] */
export function K8sPage({ pathname, onNavigate }: { pathname: string; onNavigate: (path: string) => void }) {
  const parts = appRelativePath(pathname).split(/[?#]/, 1)[0].split("/").filter(Boolean).slice(1).map(decodeURIComponent);
  const [clusterId, category, resource] = parts;
  if (!clusterId) return <ClusterList onNavigate={onNavigate} />;
  return <ClusterWorkspace clusterId={clusterId} category={category || "overview"} resource={resource} onNavigate={onNavigate} />;
}

/** A connection error in words, the error itself as a tooltip (and, in the
 * workspace, underneath). */
function ClusterProblemText({ message, detail = false, className }: { message: string; detail?: boolean; className: string }) {
  const { t } = useI18n();
  const problem = clusterProblem(message, t);
  if (!problem) return <p className={className}>{message}</p>;
  if (!detail) return <p className={className} title={t("k8sProblems.detail", { message })}>{problem}</p>;
  return (
    <div className={className} title={t("k8sProblems.detail", { message })}>
      <p>{problem}</p>
      <p className="mt-1 break-all text-xs opacity-75">{t("k8sProblems.detail", { message })}</p>
    </div>
  );
}

function modeLabel(cluster: K8sCluster) {
  if (cluster.mode === "agent") return localize("经 Agent 连接", "Through the Agent");
  return cluster.relayHostId ? localize("导入 · 经 Agent 中转", "Imported · relayed") : localize("导入 · 直连", "Imported · direct");
}

function ClusterList({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const clusters = useK8sClusters();
  const session = useSession();
  const admin = session.data?.user?.role === "admin";
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<K8sCluster | null>(null);
  const list = clusters.data?.clusters || [];
  const refresh = () => { invalidateAsyncCache("k8s-clusters"); clusters.reload(); };
  // "Deploy to K8s" from the software market: pick the cluster, then the
  // import opens on its workloads page.
  const importing = new URLSearchParams(window.location.search).get("import") || "";
  const target = (id: string) => importing ? `/k8s/${encodeURIComponent(id)}/workloads?import=${encodeURIComponent(importing)}` : `/k8s/${encodeURIComponent(id)}`;
  useEffect(() => {
    if (importing && list.length === 1) onNavigate(target(list[0].id));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [importing, list.length]);
  return (
    <main className="space-y-5">
      {/* The workbench header already shows the page title and description. */}
      <div className="flex flex-wrap items-center gap-2">
        {admin && <Button size="sm" onClick={() => setAdding(true)}><Plus className="h-4 w-4" />{localize("新建 / 接入集群", "New / add cluster")}</Button>}
        <Button size="sm" variant="outline" onClick={refresh}><RefreshCw className="h-4 w-4" />{localize("刷新", "Refresh")}</Button>
      </div>
      {importing && list.length > 1 && <p className="rounded-md bg-primary/10 px-3 py-2 text-sm">{localize("选择要把 {app} 部署到的集群。", "Choose the cluster to deploy {app} to.", { app: importing })}</p>}
      {clusters.error && <ErrorNotice error={clusters.error} onRetry={refresh} />}
      {!clusters.loading && !clusters.error && list.length === 0 && (
        <Card><CardContent className="space-y-3 py-8 text-center">
          <ShipWheel className="mx-auto h-8 w-8 text-muted-foreground" />
          <p className="font-medium">{localize("还没有接入的集群", "No clusters yet")}</p>
          <p className="mx-auto max-w-lg text-sm text-muted-foreground">{localize("可以在「应用与软件 → 一键部署环境」里一键安装单节点 K3s，装好后在这里接入；也可以导入已有集群的 kubeconfig。", "Install single-node K3s from Apps → Stacks and add it here, or import an existing cluster's kubeconfig.")}</p>
          <div className="flex flex-wrap justify-center gap-2">
            <Button variant="outline" size="sm" onClick={() => onNavigate("/apps/stacks")}>{localize("去安装 K3s", "Install K3s")}</Button>
            {admin && <Button size="sm" onClick={() => setAdding(true)}><Plus className="h-4 w-4" />{localize("接入集群", "Add cluster")}</Button>}
          </div>
        </CardContent></Card>
      )}
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
        {list.map((cluster) => {
          const status = clusterStatus(cluster);
          return (
            <Card key={cluster.id} className="transition-shadow hover:shadow-elev2">
              <CardContent className="space-y-3 pt-5">
                <div className="flex items-start justify-between gap-2">
                  <PlainButton type="button" className="min-w-0 text-left" onClick={() => onNavigate(target(cluster.id))}>
                    <p className="truncate font-semibold">{cluster.name}</p>
                    <p className="truncate text-xs text-muted-foreground">{[cluster.platform, cluster.version].filter(Boolean).join(" · ") || cluster.server}</p>
                  </PlainButton>
                  <Badge variant={status.tone}>{status.text}</Badge>
                </div>
                <div className="flex flex-wrap gap-1.5 text-xs text-muted-foreground">
                  <span className="rounded bg-muted px-1.5 py-0.5">{modeLabel(cluster)}</span>
                  <span className="truncate rounded bg-muted px-1.5 py-0.5">{cluster.server}</span>
                </div>
                {cluster.message && cluster.status !== "online" && <ClusterProblemText message={cluster.message} className="line-clamp-2 text-xs text-destructive" />}
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs text-muted-foreground">{cluster.checkedAt ? localize("{age} 前检查", "checked {age} ago", { age: age(cluster.checkedAt) }) : ""}</span>
                  <div className="flex gap-1.5">
                    {admin && <Button size="sm" variant="ghost" aria-label={localize("集群设置", "Cluster settings")} onClick={() => setEditing(cluster)}><Settings2 className="h-4 w-4" /></Button>}
                    <Button size="sm" variant="outline" onClick={() => onNavigate(target(cluster.id))}>{localize("进入", "Open")}</Button>
                  </div>
                </div>
              </CardContent>
            </Card>
          );
        })}
      </div>
      {adding && <AddClusterDialog onClose={() => setAdding(false)} onAdded={(cluster) => { setAdding(false); refresh(); onNavigate(`/k8s/${encodeURIComponent(cluster.id)}`); }} />}
      {editing && <ClusterSettingsDialog cluster={editing} onClose={() => setEditing(null)} onChanged={() => { setEditing(null); refresh(); }} />}
    </main>
  );
}

function HostSelect({ value, onChange, optional }: { value: string; onChange: (value: string) => void; optional?: boolean }) {
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const linux = (hosts.data?.hosts || []).filter((host) => host.enabled && !/windows/i.test(host.os));
  return (
    <Select className={`w-auto ${input}`} value={value} onChange={(event) => onChange(event.target.value)}>
      <option value="">{optional ? localize("不经过 Agent，面板直接连接", "Connect directly from the panel") : localize("选择主机", "Choose a host")}</option>
      {linux.map((host) => <option key={host.id} value={host.id}>{host.name} · {host.address}{host.connectionMode === "agent" ? " · Agent" : ""}</option>)}
    </Select>
  );
}

function AddClusterDialog({ onClose, onAdded }: { onClose: () => void; onAdded: (cluster: K8sCluster) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [mode, setMode] = useState<"install" | "agent" | "direct">("install");
  const [taskId, setTaskId] = useState("");
  const [stage, setStage] = useState("");
  const [name, setName] = useState("");
  const [hostId, setHostId] = useState("");
  const [kubeconfig, setKubeconfig] = useState("");
  const [context, setContext] = useState("");
  const [relay, setRelay] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const ready = mode !== "direct" ? Boolean(hostId) : kubeconfig.trim().length > 0;
  // A new cluster: install single-node K3s from the market on the host,
  // wait for the job, then add it like any cluster on a host.
  const install = async () => {
    setStage(localize("正在准备安装…", "Preparing the install…"));
    const catalog = await v8Api.listMarketCatalog();
    const app = (catalog.apps || []).find((item) => item.id === "k3s") as { lines?: Array<{ versions?: string[] }> } | undefined;
    const version = app?.lines?.flatMap((line) => line.versions || [])[0];
    if (!version) throw new Error(localize("软件市场里没有可安装的 K3s 版本", "No installable K3s version in the market"));
    const response = await v8Api.installMarketApp(hostId, { appId: "k3s", version, confirm: true });
    const task = response.task as { id?: string } | undefined;
    if (!response.success || !task?.id) throw new Error(String(response.message || localize("安装任务未创建", "The install job was not created")));
    setTaskId(String(task.id));
    setStage(localize("正在安装 K3s（通常 2–5 分钟）…", "Installing K3s (usually 2–5 minutes)…"));
    const status = await waitTask(String(task.id), () => false);
    if (status !== "success") throw new Error(localize("K3s 安装没有成功（{status}），请查看上面的安装日志", "The K3s install did not succeed ({status}); see the log above", { status }));
    setStage(localize("安装完成，正在接入集群…", "Installed; adding the cluster…"));
  };
  const submit = async () => {
    setBusy(true);
    setError("");
    try {
      if (mode === "install") await install();
      const response = await v8Api.createK8sCluster({ mode: mode === "install" ? "agent" : mode, name, hostId, kubeconfig, context, relayHostId: relay });
      if (!response.success || !response.cluster) throw responseError(response, t);
      toast(localize("集群已接入", "Cluster added"));
      onAdded(response.cluster as K8sCluster);
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
      setStage("");
    }
  };
  const tab = (key: "install" | "agent" | "direct", label: string) => (
    <PlainButton type="button" role="tab" aria-selected={mode === key} onClick={() => setMode(key)} className={cn("h-8 flex-1 rounded-md px-3 text-sm", mode === key ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{label}</PlainButton>
  );
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{localize("接入集群", "Add a cluster")}</DialogTitle>
          <DialogDescription>{localize("面板会在集群里创建专用账号 server-panel 和三个面板角色组，之后只用这个账号访问集群。", "The panel creates its own account (server-panel) and three role groups in the cluster and uses only that account afterwards.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4">
          <div role="tablist" className="flex gap-0.5 rounded-lg bg-muted p-0.5">
            {tab("install", localize("新建 K3s 集群", "New K3s cluster"))}
            {tab("agent", localize("主机上的集群", "Cluster on a host"))}
            {tab("direct", localize("导入 kubeconfig", "Import kubeconfig"))}
          </div>
          <label className="block space-y-1.5 text-sm">
            <span className="font-medium">{localize("名称（可选）", "Name (optional)")}</span>
            <Input className={`w-auto ${input}`} value={name} maxLength={64} onChange={(event) => setName(event.target.value)} placeholder={mode === "agent" ? localize("默认使用主机名", "defaults to the host name") : localize("默认使用上下文名", "defaults to the context name")} />
          </label>
          {mode === "install" ? (
            <div className="space-y-2 text-sm">
              <span className="font-medium">{localize("安装到哪台主机", "Host to install on")}</span>
              <HostSelect value={hostId} onChange={setHostId} />
              <p className="text-xs text-muted-foreground">{localize("在所选 Linux 主机上安装单节点 K3s（国内镜像源），装好后自动接入面板。之后可以在「集群设置 → 节点」里把其他主机加入，扩成多节点集群。主机需要至少 2 核 2 GB 内存。集群拉取 Docker Hub 镜像会经过 docker.m.daocloud.io 和第三方公共代理 dockerproxy.net（主机上已有 /etc/rancher/k3s/registries.yaml 时保持不变）。", "Installs single-node K3s (with China mirrors) on the chosen Linux host and adds it to the panel. Add more hosts as nodes later under Cluster settings → Nodes. The host needs at least 2 cores and 2 GB of memory. The cluster pulls Docker Hub images through docker.m.daocloud.io and the third-party public proxy dockerproxy.net (an existing /etc/rancher/k3s/registries.yaml on the host is kept).")}</p>
              {taskId && <div className="max-h-64 overflow-auto rounded-md border"><MarketTaskView taskId={taskId} /></div>}
              {stage && <p className="text-xs text-primary">{stage}</p>}
            </div>
          ) : mode === "agent" ? (
            <div className="space-y-2 text-sm">
              <span className="font-medium">{localize("集群所在主机", "Host running the cluster")}</span>
              <HostSelect value={hostId} onChange={setHostId} />
              <p className="text-xs text-muted-foreground">{localize("支持软件市场装的 K3s 和 kubeadm 集群。集群管理员凭据只在主机上使用，不会传到面板；集群接口不需要对外开放。", "Works with K3s from the market and kubeadm clusters. The admin kubeconfig is used on the host only and never sent to the panel; the API server does not need to be exposed.")}</p>
            </div>
          ) : (
            <div className="space-y-3 text-sm">
              <label className="block space-y-1.5">
                <span className="font-medium">kubeconfig</span>
                <Textarea rows={8} className="font-mono text-xs" value={kubeconfig} onChange={(event) => setKubeconfig(event.target.value)} placeholder="apiVersion: v1&#10;kind: Config&#10;clusters: …" spellCheck={false} />
              </label>
              <label className="block space-y-1.5">
                <span className="font-medium">{localize("上下文（可选）", "Context (optional)")}</span>
                <Input className={`w-auto ${input}`} value={context} onChange={(event) => setContext(event.target.value)} placeholder={localize("默认使用 current-context", "defaults to current-context")} />
              </label>
              <div className="space-y-1.5">
                <span className="font-medium">{localize("经哪台主机连接（可选）", "Relay host (optional)")}</span>
                <HostSelect value={relay} onChange={setRelay} optional />
                <p className="text-xs text-muted-foreground">{localize("集群接口只在内网可达时，选一台能访问它的 Agent 主机中转；中转只能连这一个地址。", "If the API server is only reachable inside a private network, pick an Agent host that can reach it; the relay can reach that one address only.")}</p>
              </div>
              <p className="rounded-md bg-muted px-3 py-2 text-xs text-muted-foreground">{localize("需要集群管理员凭据，只用于创建面板账号，用完即丢弃，面板不会保存。不支持 exec 插件和 auth-provider 凭据。", "Requires cluster-admin credentials, used once to create the panel account and then discarded. exec plugins and auth-provider credentials are not supported.")}</p>
            </div>
          )}
          {error && <p className="rounded-md bg-destructive/10 px-3 py-2 text-sm text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>{localize("取消", "Cancel")}</Button>
          <Button onClick={submit} disabled={!ready || busy}>{busy ? (mode === "install" ? localize("正在创建…", "Creating…") : localize("正在接入（约 30 秒）…", "Adding (about 30 s)…")) : mode === "install" ? localize("安装并接入", "Install and add") : localize("接入", "Add")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ClusterSettingsDialog({ cluster, onClose, onChanged }: { cluster: K8sCluster; onClose: () => void; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [name, setName] = useState(cluster.name);
  const [kubeconfig, setKubeconfig] = useState("");
  // An unreachable cluster has nothing to clean: it can only be forgotten.
  const offline = cluster.status !== "online";
  const [cleanup, setCleanup] = useState(!offline);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const run = async (what: string, action: () => Promise<{ success?: boolean }>, done: string) => {
    setBusy(what);
    setError("");
    try {
      const response = await action();
      if (!response.success) throw responseError(response, t);
      toast(done);
      onChanged();
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy("");
    }
  };
  const credentials = [
    { zh: "集群 CA 证书", en: "Cluster CA certificate", at: cluster.caExpires },
    { zh: "集群接口证书", en: "API server certificate", at: cluster.serverCertExpires },
    { zh: "面板账号令牌", en: "Panel account token", at: cluster.tokenExpires },
  ].filter((item) => item.at && !item.at.startsWith("0001"));
  const daysLeft = (at: string) => Math.floor((new Date(at).getTime() - Date.now()) / 86400000);
  const renewable = cluster.mode === "agent" && cluster.platform === "K3s";
  const renew = async () => {
    const ok = await confirm(
      localize("K3s 启动时会续期 90 天内到期的证书。重启期间集群接口会中断片刻，运行中的业务不受影响。", "K3s renews certificates that expire within 90 days when it starts. The API server is away for a moment; running workloads are not affected."),
      { title: localize("重启 K3s 续期证书？", "Restart K3s to renew certificates?"), confirmLabel: localize("重启并续期", "Restart and renew") },
    );
    if (ok) await run("renew", () => v8Api.renewK8sCertificates(cluster.id), localize("已重启 K3s，新到期时间稍后刷新", "K3s restarted; the new expiry shows shortly"));
  };
  const remove = async () => {
    const ok = await confirm(
      cleanup
        ? localize("会先删除面板在集群里创建的账号、角色和 server-panel-system 命名空间（包括其中的监控），集群里的业务不受影响。", "The panel's account, roles and the server-panel-system namespace (with its monitoring) are deleted first; your workloads are not touched.")
        : localize("只从面板移除，集群里的面板账号保留。", "Only forgotten by the panel; its account stays in the cluster."),
      { title: localize("移除集群 {name}？", "Remove cluster {name}?", { name: cluster.name }), confirmLabel: localize("移除", "Remove"), destructive: true },
    );
    if (ok) await run("remove", () => v8Api.deleteK8sCluster(cluster.id, { query: cleanup ? { cleanup: "1" } : {} }), localize("已移除", "Removed"));
  };
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{localize("集群设置", "Cluster settings")}</DialogTitle>
          <DialogDescription>{cluster.server}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-5 text-sm">
          <section className="space-y-2">
            <p className="font-medium">{localize("名称", "Name")}</p>
            <div className="flex gap-2">
              <Input className={`w-auto ${input}`} value={name} maxLength={64} onChange={(event) => setName(event.target.value)} />
              <Button variant="outline" disabled={!name.trim() || name === cluster.name || Boolean(busy)} onClick={() => run("rename", () => v8Api.renameK8sCluster(cluster.id, { name }), localize("已保存", "Saved"))}>{localize("保存", "Save")}</Button>
            </div>
          </section>
          <section className="space-y-2">
            <p className="font-medium">{localize("重新接入", "Reconnect")}</p>
            <p className="text-xs text-muted-foreground">{localize("重新创建面板账号的令牌并修复面板角色。凭据失效或角色被改动后使用。", "Issues a new token for the panel account and repairs its roles; use it when the credential was rejected or the roles were changed.")}</p>
            {cluster.mode === "direct" && <Textarea rows={5} className="font-mono text-xs" value={kubeconfig} onChange={(event) => setKubeconfig(event.target.value)} placeholder={localize("粘贴集群管理员 kubeconfig（只用一次）", "Paste a cluster-admin kubeconfig (used once)")} spellCheck={false} />}
            <Button variant="outline" disabled={Boolean(busy) || (cluster.mode === "direct" && !kubeconfig.trim())} onClick={() => run("reconnect", () => v8Api.reconnectK8sCluster(cluster.id, { kubeconfig, context: "" }), localize("已重新接入", "Reconnected"))}>
              {busy === "reconnect" ? localize("正在重新接入…", "Reconnecting…") : localize("重新接入", "Reconnect")}
            </Button>
          </section>
          <section className="space-y-2">
            <p className="font-medium">{localize("证书与令牌", "Certificates and token")}</p>
            {credentials.length === 0 ? (
              <p className="text-xs text-muted-foreground">{localize("尚未读取到期时间（每小时检查一次）；令牌不过期时不列出。", "Expiry not read yet (checked hourly); a token that does not expire is not listed.")}</p>
            ) : (
              <ul className="space-y-1 text-xs">
                {credentials.map((item) => {
                  const days = daysLeft(item.at!);
                  return (
                    <li key={item.en} className="flex justify-between gap-3">
                      <span>{localize(item.zh, item.en)}</span>
                      <span className={days < 7 ? "text-destructive" : days < 30 ? "text-amber-600" : "text-muted-foreground"}>
                        {new Date(item.at!).toLocaleDateString(uiLocale())} · {days < 0 ? localize("已过期", "expired") : localize("剩 {days} 天", "{days} days left", { days })}
                      </span>
                    </li>
                  );
                })}
              </ul>
            )}
            <p className="text-xs text-muted-foreground">{localize("面板账号令牌每 90 天自动更换。", "The panel account's token is renewed automatically every 90 days.")}</p>
            {renewable ? (
              <Button variant="outline" disabled={Boolean(busy)} onClick={renew}>{busy === "renew" ? localize("正在重启 K3s…", "Restarting K3s…") : localize("续期证书（重启 K3s）", "Renew certificates (restart K3s)")}</Button>
            ) : (
              <p className="text-xs text-muted-foreground">{localize("非 Agent 接入的 K3s 集群请用发行版自带工具续期（如 kubeadm certs renew）。", "For other clusters renew with the distribution's own tool (such as kubeadm certs renew).")}</p>
            )}
          </section>
          {renewable && <ClusterNodes cluster={cluster} />}
          {renewable && <ClusterHA cluster={cluster} />}
          {renewable && <ClusterUpgrade cluster={cluster} />}
          {renewable && <ClusterTuning cluster={cluster} />}
          <ClusterApiAudit cluster={cluster} />
          <ClusterExports cluster={cluster} />
          {renewable && <ClusterTeardown cluster={cluster} />}
          <section className="space-y-2 rounded-md border border-destructive/30 p-3">
            <p className="font-medium text-destructive">{localize("移除集群", "Remove cluster")}</p>
            <label className="flex items-start gap-2 text-xs">
              <Checkbox className="mt-0.5" checked={cleanup} onChange={(event) => setCleanup(event.target.checked)} />
              <span>{localize("同时清理面板在集群里创建的账号、角色和命名空间", "Also delete the account, roles and namespace the panel created in the cluster")}</span>
            </label>
            {offline && <p className="text-xs text-muted-foreground">{t("overviewTrend.k8sOfflineRemove")}</p>}
            <Button variant="outline" className="border-destructive/40 text-destructive" disabled={Boolean(busy)} onClick={remove}>{localize("移除", "Remove")}</Button>
          </section>
          {error && <p className="rounded-md bg-destructive/10 px-3 py-2 text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter><Button variant="outline" onClick={onClose} disabled={Boolean(busy)}>{localize("关闭", "Close")}</Button></DialogFooter>
      </DialogContent>
      {confirmDialog}
    </Dialog>
  );
}

/** The graphical views: how applications are wired, and where pods run. */
function MapViews({ cluster }: { cluster: K8sCluster }) {
  const [view, setView] = useState<"apps" | "nodes">("apps");
  const option = (key: "apps" | "nodes", label: string) => (
    <PlainButton type="button" role="tab" aria-selected={view === key} onClick={() => setView(key)} className={cn("h-8 rounded-md px-3 text-sm", view === key ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{label}</PlainButton>
  );
  return (
    <div className="space-y-3">
      <div role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">
        {option("apps", localize("按应用", "By application"))}
        {option("nodes", localize("按节点", "By node"))}
      </div>
      {view === "apps" ? <AppTopology cluster={cluster} /> : <ClusterMap cluster={cluster} />}
    </div>
  );
}

function ClusterWorkspace({ clusterId, category, resource, onNavigate }: { clusterId: string; category: string; resource?: string; onNavigate: (path: string) => void }) {
  const clusters = useK8sClusters();
  const cluster = clusters.data?.clusters.find((item) => item.id === clusterId);
  const resources = clusters.data?.resources || [];
  const admin = useSession().data?.user?.role === "admin";
  const base = `/k8s/${encodeURIComponent(clusterId)}`;
  const tabs = useMemo(() => [{ id: "overview", zh: "概览", en: "Overview" }, { id: "map", zh: "集群地图", en: "Map" }, { id: "monitoring", zh: "监控", en: "Monitoring" }, { id: "projects", zh: "项目", en: "Projects" }, { id: "helm", zh: "应用（Helm）", en: "Apps (Helm)" }, { id: "backups", zh: "备份", en: "Backups" }, { id: "delivery", zh: "交付", en: "Delivery" }, ...CATEGORIES], []);
  useEffect(() => {
    if (!clusters.loading && clusters.data && !cluster) onNavigate("/k8s");
  }, [clusters.loading, clusters.data, cluster, onNavigate]);
  if (!cluster) return clusters.error ? <ErrorNotice error={clusters.error} onRetry={clusters.reload} /> : <LoadingState />;
  const status = clusterStatus(cluster);
  return (
    <main className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="ghost" size="sm" onClick={() => onNavigate("/k8s")} aria-label={localize("返回集群列表", "Back to clusters")}><ArrowLeft className="h-4 w-4" /></Button>
        <h2 className="min-w-0 truncate text-lg font-semibold">{cluster.name}</h2>
        <Badge variant={status.tone}>{status.text}</Badge>
        <span className="text-xs text-muted-foreground">{[cluster.platform, cluster.version, modeLabel(cluster)].filter(Boolean).join(" · ")}</span>
      </div>
      {cluster.status !== "online" && cluster.message && <ClusterProblemText message={cluster.message} detail className="rounded-md bg-destructive/10 px-3 py-2 text-sm text-destructive" />}
      <SectionPicker sections={tabs} current={category} onSelect={(id) => onNavigate(id === "overview" ? base : `${base}/${id}`)} />
      <div role="tablist" className="hidden max-w-full flex-wrap gap-0.5 rounded-lg bg-muted p-0.5 md:inline-flex">
        {tabs.map((tab) => (
          <PlainButton key={tab.id} type="button" role="tab" aria-selected={category === tab.id} onClick={() => onNavigate(tab.id === "overview" ? base : `${base}/${tab.id}`)}
            className={cn("h-9 shrink-0 rounded-md px-3 text-sm sm:px-4", category === tab.id ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground")}>
            {localize(tab.zh, tab.en)}
          </PlainButton>
        ))}
      </div>
      {category === "map" ? <MapViews cluster={cluster} /> : category === "monitoring" ? <K8sMonitoring cluster={cluster} /> : category === "projects" ? <K8sProjects cluster={cluster} /> : category === "helm" ? <HelmApps cluster={cluster} /> : category === "backups" ? <K8sBackups cluster={cluster} /> : category === "delivery" ? <Suspense fallback={<LoadingState />}><K8sDelivery cluster={cluster} admin={admin} /></Suspense> : category === "overview"
        ? <K8sOverview cluster={cluster} onOpen={(path) => onNavigate(`${base}/${path}`)} />
        : <K8sResources cluster={cluster} category={category} resources={resources} resource={resource} onResource={(name) => onNavigate(`${base}/${category}/${encodeURIComponent(name)}`)} />}
    </main>
  );
}
