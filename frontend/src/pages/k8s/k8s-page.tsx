import { ModuleTabs } from "@/components/ui/module-tabs";
import { PageActions } from "@/components/page-shell";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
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
import { formatTimestamp } from "@/lib/formatters";
import { clusterProblem } from "@/pages/k8s/cluster-problem";
import { cn } from "@/lib/utils";
import { useK8sClusters, useSession } from "./k8s-data";
import { CATEGORIES, clusterStatus, type K8sCluster } from "./k8s-format";
import { K8sBackups } from "./k8s-backups";
import { HelmApps } from "./k8s-helm";
import { K8sMonitoring } from "./k8s-monitoring";
import { ClusterHA, ClusterTeardown, ClusterTuning } from "./k8s-ha";
import { ClusterApiAudit } from "./k8s-api-audit";
import { ClusterExports } from "./k8s-exports";
import { ClusterNodes } from "./k8s-nodes";
import { ClusterUpgrade } from "./k8s-upgrade";
import { ClusterGlance, K8sOverview } from "./k8s-overview";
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
import "@/i18n/pages/k8s-page";
import { translate } from "@/i18n";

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
  if (cluster.mode === "agent") return translate("k8sPage.throughTheAgent");
  return cluster.relayHostId ? translate("k8sPage.importedRelayed") : translate("k8sPage.importedDirect");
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
      <PageActions primary={admin && <Button size="sm" onClick={() => setAdding(true)}><Plus className="h-4 w-4" />{translate("k8sPage.newAddCluster")}</Button>}>
        <Button size="sm" variant="outline" onClick={refresh}><RefreshCw className="h-4 w-4" />{translate("k8sPage.refresh")}</Button>
      </PageActions>
      {importing && list.length > 1 && <p className="rounded-md bg-primary/10 px-3 py-2 text-sm">{translate("k8sPage.chooseTheClusterTo", { app: importing })}</p>}
      {clusters.error && <ErrorNotice error={clusters.error} onRetry={refresh} />}
      {!clusters.loading && !clusters.error && list.length === 0 && (
        <Card><CardContent className="space-y-3 py-8 text-center">
          <ShipWheel className="mx-auto h-8 w-8 text-muted-foreground" />
          <p className="font-medium">{translate("k8sPage.noClustersYet")}</p>
          <p className="mx-auto max-w-lg text-sm text-muted-foreground">{translate("k8sPage.installSingleNodeK3s")}</p>
          <div className="flex flex-wrap justify-center gap-2">
            <Button variant="outline" size="sm" onClick={() => onNavigate("/apps/stacks")}>{translate("k8sPage.installK3s")}</Button>
            {admin && <Button size="sm" onClick={() => setAdding(true)}><Plus className="h-4 w-4" />{translate("k8sPage.addCluster")}</Button>}
          </div>
        </CardContent></Card>
      )}
      <div className={cn("grid grid-cols-1 gap-3", list.length > 1 && "xl:grid-cols-2")}>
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
                {cluster.status === "online" && <ClusterGlance cluster={cluster} />}
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs text-muted-foreground">{cluster.checkedAt ? t("k8sGlance.checked", { time: formatTimestamp(cluster.checkedAt) }) : ""}</span>
                  <div className="flex gap-1.5">
                    {admin && <Button size="sm" variant="ghost" aria-label={translate("k8sPage.clusterSettings")} onClick={() => setEditing(cluster)}><Settings2 className="h-4 w-4" /></Button>}
                    <Button size="sm" variant="outline" onClick={() => onNavigate(target(cluster.id))}>{translate("k8sPage.open")}</Button>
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
      <option value="">{optional ? translate("k8sPage.connectDirectlyFromThe") : translate("k8sPage.chooseAHost")}</option>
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
    setStage(translate("k8sPage.preparingTheInstall"));
    const catalog = await v8Api.listMarketCatalog();
    const app = (catalog.apps || []).find((item) => item.id === "k3s") as { lines?: Array<{ versions?: string[] }> } | undefined;
    const version = app?.lines?.flatMap((line) => line.versions || [])[0];
    if (!version) throw new Error(translate("k8sPage.noInstallableK3sVersion"));
    const response = await v8Api.installMarketApp(hostId, { appId: "k3s", version, confirm: true });
    const task = response.task as { id?: string } | undefined;
    if (!response.success || !task?.id) throw new Error(String(response.message || translate("k8sPage.theInstallJobWas")));
    setTaskId(String(task.id));
    setStage(translate("k8sPage.installingK3sUsually2"));
    const status = await waitTask(String(task.id), () => false);
    if (status !== "success") throw new Error(translate("k8sPage.theK3sInstallDid", { status }));
    setStage(translate("k8sPage.installedAddingTheCluster"));
  };
  const submit = async () => {
    setBusy(true);
    setError("");
    try {
      if (mode === "install") await install();
      const response = await v8Api.createK8sCluster({ mode: mode === "install" ? "agent" : mode, name, hostId, kubeconfig, context, relayHostId: relay });
      if (!response.success || !response.cluster) throw responseError(response, t);
      toast(translate("k8sPage.clusterAdded"));
      onAdded(response.cluster as K8sCluster);
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
      setStage("");
    }
  };
  const tab = (key: "install" | "agent" | "direct", label: string) => (
    <TabBarItem active={mode === key} onClick={() => setMode(key)} className="flex-1">{label}</TabBarItem>
  );
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{translate("k8sPage.addACluster")}</DialogTitle>
          <DialogDescription>{translate("k8sPage.thePanelCreatesIts")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4">
          <TabBar className="flex w-full">
            {tab("install", translate("k8sPage.newK3sCluster"))}
            {tab("agent", translate("k8sPage.clusterOnAHost"))}
            {tab("direct", translate("k8sPage.importKubeconfig"))}
          </TabBar>
          <label className="block space-y-1.5 text-sm">
            <span className="font-medium">{translate("k8sPage.nameOptional")}</span>
            <Input className={`w-auto ${input}`} value={name} maxLength={64} onChange={(event) => setName(event.target.value)} placeholder={mode === "agent" ? translate("k8sPage.defaultsToTheHost") : translate("k8sPage.defaultsToTheContext")} />
          </label>
          {mode === "install" ? (
            <div className="space-y-2 text-sm">
              <span className="font-medium">{translate("k8sPage.hostToInstallOn")}</span>
              <HostSelect value={hostId} onChange={setHostId} />
              <p className="text-xs text-muted-foreground">{translate("k8sPage.installsSingleNodeK3s")}</p>
              {taskId && <div className="max-h-64 overflow-auto rounded-md border"><MarketTaskView taskId={taskId} /></div>}
              {stage && <p className="text-xs text-primary">{stage}</p>}
            </div>
          ) : mode === "agent" ? (
            <div className="space-y-2 text-sm">
              <span className="font-medium">{translate("k8sPage.hostRunningTheCluster")}</span>
              <HostSelect value={hostId} onChange={setHostId} />
              <p className="text-xs text-muted-foreground">{translate("k8sPage.worksWithK3sFrom")}</p>
            </div>
          ) : (
            <div className="space-y-3 text-sm">
              <label className="block space-y-1.5">
                <span className="font-medium">kubeconfig</span>
                <Textarea rows={8} className="font-mono text-xs" value={kubeconfig} onChange={(event) => setKubeconfig(event.target.value)} placeholder="apiVersion: v1&#10;kind: Config&#10;clusters: …" spellCheck={false} />
              </label>
              <label className="block space-y-1.5">
                <span className="font-medium">{translate("k8sPage.contextOptional")}</span>
                <Input className={`w-auto ${input}`} value={context} onChange={(event) => setContext(event.target.value)} placeholder={translate("k8sPage.defaultsToCurrentContext")} />
              </label>
              <div className="space-y-1.5">
                <span className="font-medium">{translate("k8sPage.relayHostOptional")}</span>
                <HostSelect value={relay} onChange={setRelay} optional />
                <p className="text-xs text-muted-foreground">{translate("k8sPage.ifTheApiServer")}</p>
              </div>
              <p className="rounded-md bg-muted px-3 py-2 text-xs text-muted-foreground">{translate("k8sPage.requiresClusterAdminCredentials")}</p>
            </div>
          )}
          {error && <p className="rounded-md bg-destructive/10 px-3 py-2 text-sm text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>{translate("k8sPage.cancel")}</Button>
          <Button onClick={submit} disabled={!ready || busy}>{busy ? (mode === "install" ? translate("k8sPage.creating") : translate("k8sPage.addingAbout30S")) : mode === "install" ? translate("k8sPage.installAndAdd") : translate("k8sPage.add")}</Button>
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
      translate("k8sPage.k3sRenewsCertificatesThat"),
      { title: translate("k8sPage.restartK3sToRenew"), confirmLabel: translate("k8sPage.restartAndRenew") },
    );
    if (ok) await run("renew", () => v8Api.renewK8sCertificates(cluster.id), translate("k8sPage.k3sRestartedTheNew"));
  };
  const remove = async () => {
    const ok = await confirm(
      cleanup
        ? translate("k8sPage.thePanelSAccount")
        : translate("k8sPage.onlyForgottenByThe"),
      { title: translate("k8sPage.removeCluster", { name: cluster.name }), confirmLabel: translate("k8sPage.remove"), destructive: true },
    );
    if (ok) await run("remove", () => v8Api.deleteK8sCluster(cluster.id, { query: cleanup ? { cleanup: "1" } : {} }), translate("k8sPage.removed"));
  };
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{translate("k8sPage.clusterSettings")}</DialogTitle>
          <DialogDescription>{cluster.server}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-5 text-sm">
          <section className="space-y-2">
            <p className="font-medium">{translate("k8sPage.name")}</p>
            <div className="flex gap-2">
              <Input className={`w-auto ${input}`} value={name} maxLength={64} onChange={(event) => setName(event.target.value)} />
              <Button variant="outline" disabled={!name.trim() || name === cluster.name || Boolean(busy)} onClick={() => run("rename", () => v8Api.renameK8sCluster(cluster.id, { name }), translate("k8sPage.saved"))}>{translate("k8sPage.save")}</Button>
            </div>
          </section>
          <section className="space-y-2">
            <p className="font-medium">{translate("k8sPage.reconnect")}</p>
            <p className="text-xs text-muted-foreground">{translate("k8sPage.issuesANewToken")}</p>
            {cluster.mode === "direct" && <Textarea rows={5} className="font-mono text-xs" value={kubeconfig} onChange={(event) => setKubeconfig(event.target.value)} placeholder={translate("k8sPage.pasteAClusterAdmin")} spellCheck={false} />}
            <Button variant="outline" disabled={Boolean(busy) || (cluster.mode === "direct" && !kubeconfig.trim())} onClick={() => run("reconnect", () => v8Api.reconnectK8sCluster(cluster.id, { kubeconfig, context: "" }), translate("k8sPage.reconnected"))}>
              {busy === "reconnect" ? translate("k8sPage.reconnecting") : translate("k8sPage.reconnect")}
            </Button>
          </section>
          <section className="space-y-2">
            <p className="font-medium">{translate("k8sPage.certificatesAndToken")}</p>
            {credentials.length === 0 ? (
              <p className="text-xs text-muted-foreground">{translate("k8sPage.expiryNotReadYet")}</p>
            ) : (
              <ul className="space-y-1 text-xs">
                {credentials.map((item) => {
                  const days = daysLeft(item.at!);
                  return (
                    <li key={item.en} className="flex justify-between gap-3">
                      <span>{localize(item.zh, item.en)}</span>
                      <span className={days < 7 ? "text-destructive" : days < 30 ? "text-amber-600" : "text-muted-foreground"}>
                        {new Date(item.at!).toLocaleDateString(uiLocale())} · {days < 0 ? translate("k8sPage.expired") : translate("k8sPage.daysLeft", { days })}
                      </span>
                    </li>
                  );
                })}
              </ul>
            )}
            <p className="text-xs text-muted-foreground">{translate("k8sPage.thePanelAccountS")}</p>
            {renewable ? (
              <Button variant="outline" disabled={Boolean(busy)} onClick={renew}>{busy === "renew" ? translate("k8sPage.restartingK3s") : translate("k8sPage.renewCertificatesRestartK3s")}</Button>
            ) : (
              <p className="text-xs text-muted-foreground">{translate("k8sPage.forOtherClustersRenew")}</p>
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
            <p className="font-medium text-destructive">{translate("k8sPage.removeCluster2")}</p>
            <label className="flex items-start gap-2 text-xs">
              <Checkbox className="mt-0.5" checked={cleanup} onChange={(event) => setCleanup(event.target.checked)} />
              <span>{translate("k8sPage.alsoDeleteTheAccount")}</span>
            </label>
            {offline && <p className="text-xs text-muted-foreground">{t("overviewTrend.k8sOfflineRemove")}</p>}
            <Button variant="outline" className="border-destructive/40 text-destructive" disabled={Boolean(busy)} onClick={remove}>{translate("k8sPage.remove")}</Button>
          </section>
          {error && <p className="rounded-md bg-destructive/10 px-3 py-2 text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter><Button variant="outline" onClick={onClose} disabled={Boolean(busy)}>{translate("k8sPage.close")}</Button></DialogFooter>
      </DialogContent>
      {confirmDialog}
    </Dialog>
  );
}

/** The graphical views: how applications are wired, and where pods run. */
function MapViews({ cluster }: { cluster: K8sCluster }) {
  const [view, setView] = useState<"apps" | "nodes">("apps");
  const option = (key: "apps" | "nodes", label: string) => (
    <TabBarItem active={view === key} onClick={() => setView(key)}>{label}</TabBarItem>
  );
  return (
    <div className="space-y-3">
      <TabBar>
        {option("apps", translate("k8sPage.byApplication"))}
        {option("nodes", translate("k8sPage.byNode"))}
      </TabBar>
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
        <Button variant="ghost" size="sm" onClick={() => onNavigate("/k8s")} aria-label={translate("k8sPage.backToClusters")}><ArrowLeft className="h-4 w-4" /></Button>
        <h2 className="min-w-0 truncate text-lg font-semibold">{cluster.name}</h2>
        <Badge variant={status.tone}>{status.text}</Badge>
        <span className="text-xs text-muted-foreground">{[cluster.platform, cluster.version, modeLabel(cluster)].filter(Boolean).join(" · ")}</span>
      </div>
      {cluster.status !== "online" && cluster.message && <ClusterProblemText message={cluster.message} detail className="rounded-md bg-destructive/10 px-3 py-2 text-sm text-destructive" />}
      <SectionPicker sections={tabs} current={category} onSelect={(id) => onNavigate(id === "overview" ? base : `${base}/${id}`)} />
      <ModuleTabs className="max-md:hidden" label={cluster.name} value={category} onValueChange={(id) => onNavigate(id === "overview" ? base : `${base}/${id}`)} items={tabs.map((tab) => ({ value: tab.id, label: localize(tab.zh, tab.en) }))} max={10} />
      {category === "map" ? <MapViews cluster={cluster} /> : category === "monitoring" ? <K8sMonitoring cluster={cluster} /> : category === "projects" ? <K8sProjects cluster={cluster} /> : category === "helm" ? <HelmApps cluster={cluster} /> : category === "backups" ? <K8sBackups cluster={cluster} /> : category === "delivery" ? <Suspense fallback={<LoadingState />}><K8sDelivery cluster={cluster} admin={admin} /></Suspense> : category === "overview"
        ? <K8sOverview cluster={cluster} onOpen={(path) => onNavigate(`${base}/${path}`)} />
        : <K8sResources cluster={cluster} category={category} resources={resources} resource={resource} onResource={(name) => onNavigate(`${base}/${category}/${encodeURIComponent(name)}`)} />}
    </main>
  );
}
