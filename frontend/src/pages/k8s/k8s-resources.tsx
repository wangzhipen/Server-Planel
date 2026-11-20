import { uiLocale } from "@/lib/formatters";
import { useRemembered } from "@/lib/remembered";
import { useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, Copy, FileCode2, Lock, Plus, Search, Store, X } from "lucide-react";

import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { Pager, useClientPage } from "@/components/ui/pager";
import { EmptyState, LoadingState } from "@/components/ui/states";
import { useToast } from "@/components/ui/toast";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { ObjectActions, YamlEdit } from "./k8s-actions";
import { CreateWorkload } from "./k8s-create";
import { ImportApp } from "./k8s-import";
import { K8sLogs, K8sMergedLogs } from "./k8s-logs";

import { NetworkOverview, RegistryList } from "./k8s-network";
import { ConfigEditor } from "./k8s-config";
import { StorageMap } from "./k8s-storage";
import { NewClaimDialog, NfsStorageDialog, TaskList } from "./k8s-storage-ops";
import { K8sFiles } from "./k8s-files";
import { K8sTerminal } from "./k8s-terminal";
import { NodeSummary, type NodeUsage } from "./k8s-node-detail";
import { useK8sLive, useSession } from "./k8s-data";
import {
  age, columnsFor, images, meta, podStatus, readyCount, restarts, searchText, sortObjects,
  type Column, type K8sCluster, type K8sObject, type K8sResource, type Status,
} from "./k8s-format";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { usePageObject } from "@/lib/page-context";

/** The log tab's choice that merges every pod of a workload. */
const ALL_PODS = "__all-pods__";

const control = "h-9 rounded-md border bg-background px-2 text-sm outline-none focus:ring-2 focus:ring-ring";
const storageKey = (clusterId: string) => `k8s-namespace:${clusterId}`;

function readNamespace(clusterId: string) {
  try { return window.localStorage.getItem(storageKey(clusterId)) || ""; } catch { return ""; }
}

function Cell({ value }: { value: string | number | Status }) {
  if (value && typeof value === "object") return <Badge variant={value.tone}>{value.text}</Badge>;
  return <>{value}</>;
}

/** The kinds of one category, a namespace filter, a search box and a live table. */
export function K8sResources({ cluster, category, resources, resource, onResource }: {
  cluster: K8sCluster; category: string; resources: K8sResource[]; resource?: string; onResource: (name: string) => void;
}) {
  const kinds = resources.filter((item) => item.category === category);
  const active = kinds.find((item) => item.name === resource) || kinds[0];
  // The storage tab opens on its overview (usage and what mounts what).
  // Some categories open on an overview chip and end with an extra view.
  const lead = category === "storage" ? { id: "map", zh: "总览与用量", en: "Overview & usage" } : category === "network" ? { id: "overview", zh: "总览与发布", en: "Overview & publishing" } : null;
  const trail = category === "storage" ? { id: "tasks", zh: "存储任务", en: "Storage tasks" } : category === "config" ? { id: "registries", zh: "镜像仓库凭据", en: "Registry credentials" } : null;
  const view = lead && (!resource || resource === lead.id) ? lead.id : trail && resource === trail.id ? trail.id : "";
  const showMap = view === "map";
  const showTasks = view === "tasks";
  const [namespace, setNamespace] = useState(() => readNamespace(cluster.id));
  const [query, setQuery] = useRemembered("k8s.query", "");
  const [selected, setSelected] = useState<K8sObject | null>(null);
  useEffect(() => {
    try { window.localStorage.setItem(storageKey(cluster.id), namespace); } catch { /* per-viewer convenience only */ }
  }, [cluster.id, namespace]);
  const pendingQuery = useRef("");
  useEffect(() => { setQuery(pendingQuery.current); pendingQuery.current = ""; setSelected(null); }, [active?.name, view]);
  const namespaces = useK8sLive(cluster.id, "namespaces", "");
  const nodes = useK8sLive(cluster.id, "nodes", "");
  const session = useSession();
  const readOnly = session.data?.user?.role === "readonly" || !session.data;
  // "Deploy to K8s" from the software market arrives as ?import=<app>.
  const [importing, setImporting] = useState(() => new URLSearchParams(window.location.search).get("import") || "");
  const [creating, setCreating] = useState<null | "app" | "yaml" | "ConfigMap" | "Secret" | "claim" | "nfs">(null);
  if (!active) return null;
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap gap-1.5">
        {lead && (
          <PlainButton type="button" onClick={() => onResource(lead.id)}
            className={cn("h-8 shrink-0 rounded-full border px-3 text-xs", view === lead.id ? "border-primary bg-primary/10 font-medium text-foreground" : "text-muted-foreground hover:text-foreground")}>
            {localize(lead.zh, lead.en)}
          </PlainButton>
        )}
        {kinds.map((kind) => (
          <PlainButton key={kind.name} type="button" onClick={() => onResource(kind.name)}
            className={cn("h-8 shrink-0 rounded-full border px-3 text-xs", !view && kind.name === active.name ? "border-primary bg-primary/10 font-medium text-foreground" : "text-muted-foreground hover:text-foreground")}>
            {localize(kind.zh, kind.en)}
          </PlainButton>
        ))}
        {trail && (
          <PlainButton type="button" onClick={() => onResource(trail.id)}
            className={cn("h-8 shrink-0 rounded-full border px-3 text-xs", view === trail.id ? "border-primary bg-primary/10 font-medium text-foreground" : "text-muted-foreground hover:text-foreground")}>
            {localize(trail.zh, trail.en)}
          </PlainButton>
        )}
      </div>
      {view === "overview" ? <NetworkOverview cluster={cluster} admin={session.data?.user?.role === "admin"} readOnly={readOnly} />
        : view === "registries" ? <RegistryList cluster={cluster} readOnly={readOnly} />
        : showTasks ? <TaskList cluster={cluster} kinds={["migrate"]} /> : showMap ? <StorageMap cluster={cluster} onOpenClaim={(claimNamespace, name) => { setNamespace(claimNamespace); pendingQuery.current = name; onResource("persistentvolumeclaims"); }} /> : <>
      <div className="flex flex-wrap items-center gap-2">
        {active.namespaced && (
          <Select className={`w-auto ${cn(control, "max-w-[14rem]")}`} value={namespace} onChange={(event) => setNamespace(event.target.value)} aria-label={localize("命名空间", "Namespace")}>
            <option value="">{localize("全部命名空间", "All namespaces")}</option>
            {sortObjects(namespaces.items).map((item) => <option key={meta(item).name} value={meta(item).name}>{meta(item).name}</option>)}
            {namespace && !namespaces.items.some((item) => meta(item).name === namespace) && <option value={namespace}>{namespace}</option>}
          </Select>
        )}
        <label className="relative min-w-[12rem] flex-1 max-md:basis-full">
          <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
          <Input className={`w-auto ${cn(control, "w-full pl-8")}`} value={query} onChange={(event) => setQuery(event.target.value)} placeholder={localize("按名称、标签或镜像搜索", "Search by name, label or image")} />
        </label>
        <div className="flex flex-wrap gap-2 max-md:grid max-md:w-full max-md:grid-cols-2 [&>button]:max-md:w-full">
        {!readOnly && category === "workloads" && <Button size="sm" onClick={() => setCreating("app")}><Plus className="h-4 w-4" />{localize("创建应用", "Create app")}</Button>}
        {!readOnly && category === "workloads" && <Button size="sm" variant="outline" onClick={() => setImporting("-")}><Store className="h-4 w-4" />{localize("从软件市场部署", "From the market")}</Button>}
        {session.data?.user?.role === "admin" && (active.name === "storageclasses" || active.name === "csidrivers") && <Button size="sm" onClick={() => setCreating("nfs")}><Plus className="h-4 w-4" />{localize("添加 NFS 共享存储", "Add NFS storage")}</Button>}
        {!readOnly && active.name === "persistentvolumeclaims" && <Button size="sm" onClick={() => setCreating("claim")}><Plus className="h-4 w-4" />{localize("新建存储申请", "New volume claim")}</Button>}
        {!readOnly && category === "config" && <Button size="sm" onClick={() => setCreating("ConfigMap")}><Plus className="h-4 w-4" />{localize("新建配置", "New ConfigMap")}</Button>}
        {!readOnly && category === "config" && <Button size="sm" variant="outline" onClick={() => setCreating("Secret")}><Plus className="h-4 w-4" />{localize("新建密钥", "New secret")}</Button>}
        {!readOnly && <Button size="sm" variant="outline" onClick={() => setCreating("yaml")}><FileCode2 className="h-4 w-4" />{localize("导入 YAML", "Apply YAML")}</Button>}
        </div>
      </div>
      <ResourceTable key={`${active.name}:${namespace}`} cluster={cluster} resource={active} namespace={active.namespaced ? namespace : ""} query={query} onSelect={setSelected} />
      </>}
      {selected && <DetailDrawer cluster={cluster} resource={active} object={selected} readOnly={readOnly} nodes={nodes.items.length} onClose={() => setSelected(null)} />}
      {creating === "app" && <CreateWorkload cluster={cluster} namespace={namespace || "default"} nodes={nodes.items.length} onClose={() => setCreating(null)} />}
      {creating === "yaml" && <YamlEdit cluster={cluster} onClose={() => setCreating(null)} />}
      {creating === "nfs" && <NfsStorageDialog cluster={cluster} onClose={() => setCreating(null)} />}
      {creating === "claim" && <NewClaimDialog cluster={cluster} namespace={namespace} onClose={() => setCreating(null)} />}
      {importing && !readOnly && <ImportApp cluster={cluster} initial={importing === "-" ? "" : importing} onClose={() => { setImporting(""); if (window.location.search.includes("import=")) window.history.replaceState(null, "", window.location.pathname); }} />}
      {(creating === "ConfigMap" || creating === "Secret") && <ConfigEditor cluster={cluster} kind={creating} namespace={namespace || "default"} admin={session.data?.user?.role === "admin"} onClose={() => setCreating(null)} />}
    </div>
  );
}

function ResourceTable({ cluster, resource, namespace, query, onSelect }: { cluster: K8sCluster; resource: K8sResource; namespace: string; query: string; onSelect: (object: K8sObject) => void }) {
  // Secrets are never watched: they are listed on request, as the user.
  const watchable = resource.name !== "secrets";
  const live = useK8sLive(cluster.id, resource.name, namespace, watchable);
  const listed = useV8Query(`k8s-list:${cluster.id}:${resource.name}:${namespace}`, async (signal) => {
    const response = await v8Api.listK8sResources(cluster.id, resource.name, { signal, query: namespace ? { namespace } : {} });
    return (response.items || []) as K8sObject[];
  }, [cluster.id, resource.name, namespace], { enabled: !watchable || Boolean(live.error && !live.synced), timeoutMs: 30_000 });
  const fromLive = watchable && live.synced;
  // A watch that cannot start (e.g. no permission to watch) falls back to
  // a plain list read with the user's permissions.
  const fallback = !watchable || Boolean(live.error && !live.synced);
  const items = fromLive ? live.items : listed.data || [];
  const loading = fromLive ? false : fallback ? listed.loading : true;
  const error = fallback ? listed.error : null;
  const [now, setNow] = useState(Date.now());
  useEffect(() => { const timer = window.setInterval(() => setNow(Date.now()), 30_000); return () => window.clearInterval(timer); }, []);
  const columns = useMemo(() => columnsFor(resource).filter((column) => !(column.key === "namespace" && namespace)), [resource, namespace]);
  const rows = useMemo(() => {
    const text = query.trim().toLowerCase();
    return sortObjects(items).filter((item) => !text || searchText(item).includes(text));
  }, [items, query]);
  const { page, pager } = useClientPage(rows, 100, `${resource.name}:${namespace}:${query}`);
  return (
    <div className="space-y-2">
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        {watchable ? (
          <span className="flex items-center gap-1.5"><span className={cn("h-2 w-2 rounded-full", live.live && live.synced ? "bg-success" : live.paused ? "bg-muted-foreground" : "bg-warning")} />
            {live.paused ? localize("页面在后台，实时更新已暂停", "Paused while the page is hidden") : live.live && live.synced ? localize("实时", "Live") : localize("正在连接…", "Connecting…")}</span>
        ) : <span className="flex items-center gap-1"><Lock className="h-3.5 w-3.5" />{localize("密钥的值已隐藏", "Secret values are hidden")}</span>}
        <span>· {localize("{n} 项", "{n} items", { n: rows.length })}</span>
        {live.error && <span className="truncate text-warning">· {live.error}</span>}
      </div>
      {error && !items.length ? <ErrorNotice error={error} onRetry={listed.reload} /> : null}
      {loading && !items.length ? <LoadingState /> : null}
      {!loading && !error && rows.length === 0 ? <EmptyState className="rounded-lg border border-dashed" title={query ? localize("没有匹配的结果", "No matches") : localize("这里还没有{kind}", "No {kind} here", { kind: localize(resource.zh, resource.en) })} /> : null}
      {rows.length > 0 && (
        <>
          <div className="hidden overflow-x-auto rounded-lg border md:block">
            <table className="w-full text-sm">
              <thead className="bg-muted/50 text-left text-xs text-muted-foreground">
                <tr>{columns.map((column) => <th key={column.key} className="whitespace-nowrap px-3 py-2 font-medium">{localize(column.zh, column.en)}</th>)}</tr>
              </thead>
              <tbody className="divide-y">
                {page.map((item) => (
                  <tr key={meta(item).uid || `${meta(item).namespace}/${meta(item).name}`} className="cursor-pointer hover:bg-muted/40" onClick={() => onSelect(item)}>
                    {columns.map((column, index) => (
                      <td key={column.key} className={cn("max-w-[22rem] truncate px-3 py-2", index === 0 && "font-medium")} title={typeof column.value(item, now) === "string" ? String(column.value(item, now)) : undefined}>
                        <Cell value={column.value(item, now)} />
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <ul className="space-y-2 md:hidden">
            {page.map((item) => <MobileRow key={meta(item).uid || `${meta(item).namespace}/${meta(item).name}`} item={item} columns={columns} now={now} onClick={() => onSelect(item)} />)}
          </ul>
          <Pager {...pager} />
        </>
      )}
    </div>
  );
}

function MobileRow({ item, columns, now, onClick }: { item: K8sObject; columns: Column[]; now: number; onClick: () => void }) {
  const primary = columns.filter((column) => column.mobile && column.key !== "name");
  return (
    <li>
      <PlainButton type="button" onClick={onClick} className="w-full rounded-lg border bg-card p-3 text-left active:bg-muted/50">
        <div className="flex items-center justify-between gap-2">
          <p className="min-w-0 truncate text-sm font-medium">{meta(item).name}</p>
          <span className="shrink-0 text-xs text-muted-foreground">{age(meta(item).creationTimestamp, now)}</span>
        </div>
        <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
          {meta(item).namespace && <span>{meta(item).namespace}</span>}
          {primary.map((column) => <span key={column.key}><Cell value={column.value(item, now)} /></span>)}
        </div>
      </PlainButton>
    </li>
  );
}

type Diagnosis = { code: string; severity: "error" | "warning"; subject: string; zh: string; en: string; fixZh: string; fixEn: string; action?: string; detail?: string };
type Detail = { object: K8sObject; yaml: string; events: K8sObject[]; pods?: K8sObject[]; managedBy?: string; diagnoses?: Diagnosis[]; usage?: NodeUsage };

function DetailDrawer({ cluster, resource, object, readOnly, nodes, onClose }: { cluster: K8sCluster; resource: K8sResource; object: K8sObject; readOnly: boolean; nodes: number; onClose: () => void }) {
  const { toast } = useToast();
  const [tab, setTab] = useState<"summary" | "yaml" | "events" | "logs" | "terminal" | "files">("summary");
  const [logPod, setLogPod] = useState("");
  const [previousLogs, setPreviousLogs] = useState(false);
  const name = meta(object).name || "";
  const namespace = meta(object).namespace || "";
  usePageObject({ type: `k8s ${resource.name}`, id: `${cluster.id}/${namespace ? namespace + "/" : ""}${name}`, name: namespace ? `${namespace}/${name}` : name, tab });
  const detail = useV8Query(`k8s-detail:${cluster.id}:${resource.name}:${namespace}:${name}`, async (signal) => {
    const response = await v8Api.getK8sResource(cluster.id, resource.name, name, { signal, query: namespace ? { namespace } : {} });
    return response.detail as Detail;
  }, [cluster.id, resource.name, namespace, name], { timeoutMs: 30_000 });
  // The drawer follows the live list: after an action (cordon, scale …) it
  // shows the new state at once instead of the copy read when it opened,
  // and reads its events and pods again shortly after.
  const live = useK8sLive(cluster.id, resource.name, namespace, resource.name !== "events");
  const liveObject = live.items.find((item) => meta(item).uid === meta(object).uid);
  const liveVersion = String(liveObject?.metadata?.resourceVersion || "");
  const detailVersion = String(detail.data?.object?.metadata?.resourceVersion || "");
  const current = liveObject && (!detail.data || Number(liveVersion) > Number(detailVersion)) ? { ...liveObject, kind: resource.kind } : detail.data?.object || object;
  const reloadDetail = detail.reload;
  useEffect(() => {
    if (!liveVersion || !detailVersion || liveVersion === detailVersion) return;
    const timer = window.setTimeout(reloadDetail, 2_000);
    return () => window.clearTimeout(timer);
  }, [liveVersion, detailVersion, reloadDetail]);
  const [logContainer, setLogContainer] = useState("");
  // Logs and terminals belong to pods: the pod itself, or a workload's pods.
  const logPods: K8sObject[] = resource.kind === "Pod" ? [current] : resource.kind === "Node" || resource.kind === "PersistentVolumeClaim" ? [] : detail.data?.pods || [];
  const selectedPod = logPods.find((pod) => meta(pod).name === logPod) || logPods[0];
  const copy = async () => {
    try { await navigator.clipboard.writeText(detail.data?.yaml || ""); toast(localize("已复制", "Copied")); } catch { /* clipboard unavailable */ }
  };
  const tabButton = (key: typeof tab, label: string) => (
    <PlainButton type="button" role="tab" aria-selected={tab === key} onClick={() => setTab(key)} className={cn("h-8 rounded-md px-3 text-sm", tab === key ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{label}</PlainButton>
  );
  return (
    <Drawer open onOpenChange={(open) => !open && onClose()}>
      <DrawerContent className={cn("space-y-4 p-4 sm:p-6", tab === "logs" || tab === "terminal" || tab === "files" ? "w-[min(64rem,100%)]" : "w-[min(46rem,100%)]")} aria-describedby={undefined}>
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <p className="text-xs text-muted-foreground">{resource.kind}{namespace ? ` · ${namespace}` : ""}</p>
            <h3 className="truncate text-lg font-semibold">{name}</h3>
          </div>
          <Button size="sm" variant="ghost" onClick={onClose} aria-label={localize("关闭", "Close")}><X className="h-4 w-4" /></Button>
        </div>
        {detail.data?.managedBy && <p className="rounded-md bg-muted px-3 py-2 text-xs">{localize("这个对象由 {tool} 管理，面板里只读；请在 {tool} 里修改。", "Managed by {tool}: read-only here; change it in {tool}.", { tool: detail.data.managedBy })}</p>}
        {detail.data && <ObjectActions cluster={cluster} resource={resource} object={current} managedBy={detail.data.managedBy} readOnly={readOnly || resource.kind === "Event"} nodes={nodes} pods={detail.data.pods} onDeleted={onClose} />}
        <div role="tablist" className="inline-flex flex-wrap gap-0.5 rounded-lg bg-muted p-0.5 max-md:grid max-md:w-full max-md:grid-cols-3">
          {tabButton("summary", localize("概要", "Summary"))}
          {tabButton("yaml", "YAML")}
          {tabButton("events", localize("事件 {n}", "Events {n}", { n: detail.data?.events.length ?? "" }))}
          {logPods.length > 0 && tabButton("logs", localize("日志", "Logs"))}
          {logPods.length > 0 && !readOnly && tabButton("terminal", localize("终端", "Terminal"))}
          {logPods.length > 0 && !readOnly && tabButton("files", localize("文件", "Files"))}
        </div>
        {detail.error && !detail.data ? <ErrorNotice error={detail.error} onRetry={detail.reload} /> : null}
        {tab === "summary" && detail.data?.diagnoses?.length ? (
          <div className="space-y-2">
            {detail.data.diagnoses.map((item, index) => (
              <div key={index} className={cn("rounded-md border p-3 text-sm", item.severity === "error" ? "border-destructive/30 bg-destructive/5" : "border-warning/30 bg-warning/5")}>
                <p className="flex items-start gap-1.5 font-medium"><AlertTriangle className={cn("mt-0.5 h-4 w-4 shrink-0", item.severity === "error" ? "text-destructive" : "text-warning")} />{localize(item.zh, item.en)}<span className="ml-auto shrink-0 text-xs font-normal text-muted-foreground">{item.subject}</span></p>
                <p className="mt-1 text-xs">{localize("建议：", "Fix: ")}{localize(item.fixZh, item.fixEn)}</p>
                {item.detail && <p className="mt-1 break-words text-xs text-muted-foreground">{item.detail}</p>}
                {item.action === "logs-previous" && logPods.length > 0 && (
                  <Button size="sm" variant="outline" className="mt-2" onClick={() => { const pod = item.subject.split("/")[0]; setLogPod(logPods.some((p) => meta(p).name === pod) ? pod : ""); setLogContainer(item.subject.split("/")[1] || ""); setPreviousLogs(true); setTab("logs"); }}>
                    {localize("查看上次崩溃时的日志", "Log of the last crash")}
                  </Button>
                )}
              </div>
            ))}
          </div>
        ) : null}
        {(tab === "logs" || tab === "terminal" || tab === "files") && selectedPod && (
          <div className="space-y-2">
            {logPods.length > 1 && (
              <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={tab === "logs" && logPod === ALL_PODS ? ALL_PODS : meta(selectedPod).name} onChange={(event) => setLogPod(event.target.value)} aria-label="Pod">
                {tab === "logs" && <option value={ALL_PODS}>{localize("所有 Pod（按时间合并）", "All pods (merged by time)")}</option>}
                {logPods.map((pod) => <option key={meta(pod).name} value={meta(pod).name}>{meta(pod).name}</option>)}
              </Select>
            )}
            {tab === "logs" && logPod === ALL_PODS && logPods.length > 1
              ? <K8sMergedLogs cluster={cluster} namespace={namespace} pods={logPods.map((pod) => meta(pod).name || "").filter(Boolean)} containers={containersOf(logPods[0])} />
              : tab === "logs"
              ? <K8sLogs key={`${meta(selectedPod).name}:${previousLogs}:${logContainer}`} cluster={cluster} namespace={namespace} pod={meta(selectedPod).name || ""} containers={containersOf(selectedPod)} initialContainer={logContainer || undefined} initialPrevious={previousLogs} />
              : tab === "files"
                ? <K8sFiles key={meta(selectedPod).name} cluster={cluster} namespace={namespace} pod={meta(selectedPod).name || ""} containers={containersOf(selectedPod)} object={selectedPod} />
                : <K8sTerminal key={meta(selectedPod).name} cluster={cluster} namespace={namespace} pod={meta(selectedPod).name || ""} containers={containersOf(selectedPod)} canDebug={!readOnly} />}
          </div>
        )}
        {tab === "summary" && (resource.kind === "Node" ? <NodeSummary node={current} pods={detail.data?.pods} usage={detail.data?.usage} /> : <Summary object={current} pods={detail.data?.pods} />)}
        {tab === "yaml" && (
          <div className="space-y-2">
            <div className="flex items-center justify-between text-xs text-muted-foreground">
              <span>{localize("只读；密钥的值和 managedFields 已移除", "Read-only; secret values and managedFields removed")}</span>
              <Button size="sm" variant="ghost" onClick={copy} disabled={!detail.data}><Copy className="h-4 w-4" />{localize("复制", "Copy")}</Button>
            </div>
            <pre className="max-h-[65vh] overflow-auto rounded-lg bg-muted/60 p-3 font-mono text-xs leading-5">{detail.data?.yaml || localize("加载中…", "Loading…")}</pre>
          </div>
        )}
        {tab === "events" && <Events events={detail.data?.events || []} />}
      </DrawerContent>
    </Drawer>
  );
}

function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="grid grid-cols-[7rem_1fr] gap-2 py-1.5 text-sm">
      <span className="text-muted-foreground">{label}</span>
      <span className="min-w-0 break-words">{children}</span>
    </div>
  );
}

function Chips({ values }: { values?: Record<string, string> }) {
  const entries = Object.entries(values || {});
  if (!entries.length) return <span className="text-muted-foreground">—</span>;
  return <span className="flex flex-wrap gap-1">{entries.map(([key, value]) => <span key={key} className="max-w-full truncate rounded bg-muted px-1.5 py-0.5 font-mono text-micro" title={`${key}=${value}`}>{key}={value}</span>)}</span>;
}

function Summary({ object, pods }: { object: K8sObject; pods?: K8sObject[] }) {
  const m = meta(object);
  const spec = object.kind === "Pod" ? object.spec : object.spec?.template?.spec;
  const statuses: any[] = object.status?.containerStatuses || [];
  return (
    <div className="space-y-4">
      <div className="divide-y rounded-lg border px-3">
        <Row label={localize("创建时间", "Created")}>{m.creationTimestamp ? `${new Date(m.creationTimestamp).toLocaleString(uiLocale())}（${age(m.creationTimestamp)}）` : "—"}</Row>
        {m.ownerReferences?.length ? <Row label={localize("所属", "Owner")}>{m.ownerReferences.map((owner) => `${owner.kind}/${owner.name}`).join(", ")}</Row> : null}
        {object.kind === "Pod" && <>
          <Row label={localize("状态", "Status")}><Cell value={podStatus(object)} /> <span className="text-xs text-muted-foreground">{localize("就绪 {r} · 重启 {n} 次", "ready {r} · {n} restarts", { r: readyCount(object), n: restarts(object) })}</span></Row>
          <Row label={localize("节点", "Node")}>{object.spec?.nodeName || "—"} {object.status?.podIP ? `· ${object.status.podIP}` : ""}</Row>
        </>}
        {object.kind === "PersistentVolumeClaim" && <>
          <Row label={localize("状态", "Status")}>{m.deletionTimestamp ? <span className="text-warning">{pods?.length ? localize("删除中：等使用它的 Pod 停止后才会真正删除", "Deleting: waits until the pods using it stop") : localize("删除中", "Deleting")}</span> : <Cell value={object.status?.phase || "—"} />}</Row>
          <Row label={localize("容量", "Capacity")}>{object.status?.capacity?.storage || "—"}{object.spec?.resources?.requests?.storage && object.spec.resources.requests.storage !== object.status?.capacity?.storage ? ` · ${localize("申请 {size}", "requested {size}", { size: object.spec.resources.requests.storage })}` : ""}</Row>
          <Row label={localize("存储类型", "Storage class")}>{object.spec?.storageClassName || "—"}</Row>
          <Row label={localize("访问模式", "Access modes")}>{(object.spec?.accessModes || []).map(accessModeLabel).join(listSep()) || "—"}</Row>
          <Row label={localize("绑定的卷", "Volume")}><span className="font-mono text-xs">{object.spec?.volumeName || "—"}</span></Row>
          <Row label={localize("使用它的 Pod", "Used by")}>{pods === undefined ? "…" : pods.length ? pods.map((pod) => meta(pod).name).join(", ") : localize("没有 Pod 在用", "No pod uses it")}</Row>
        </>}
        {conditionProblems(object).map((item) => <Row key={item.type} label={localize("异常", "Problem")}><span className="text-warning">{item.text}</span></Row>)}
        {images(object).length > 0 && <Row label={localize("镜像", "Images")}>{images(object).map((image) => <span key={image} className="block font-mono text-xs">{image}</span>)}</Row>}
        <Row label={localize("标签", "Labels")}><Chips values={m.labels} /></Row>
        <Row label={localize("注解", "Annotations")}><Chips values={m.annotations} /></Row>
        {(object.kind === "ConfigMap" || object.kind === "Secret") && <Row label={localize("键", "Keys")}>{Object.keys({ ...(object.data || {}), ...(object.binaryData || {}) }).join(", ") || "—"}{object.kind === "Secret" && Object.keys(object.data || {}).length > 0 && <span className="block text-xs text-muted-foreground">{localize("值已隐藏；要查看，点上方「编辑键值」，再点键旁的眼睛按钮（会记入审计）。", "Values are hidden; to see one, choose “Edit keys” above, then the eye button next to the key (audited).")}</span>}</Row>}
      </div>
      {spec?.containers?.length ? (
        <div className="space-y-2">
          <p className="text-sm font-medium">{localize("容器", "Containers")}</p>
          {spec.containers.map((container: any) => {
            const status = statuses.find((item) => item.name === container.name);
            const state = status?.state ? Object.keys(status.state)[0] : "";
            const reason = status?.state?.[state]?.reason;
            return (
              <div key={container.name} className="rounded-lg border p-3 text-xs">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-medium">{container.name}</span>
                  {status && <Badge variant={status.ready ? "success" : "warning"}>{reason || state}</Badge>}
                </div>
                <p className="mt-1 break-all font-mono text-muted-foreground">{container.image}</p>
                <p className="mt-1 text-muted-foreground">
                  {(container.ports || []).map((port: any) => `${port.containerPort}/${port.protocol || "TCP"}`).join(", ") || localize("无端口", "no ports")}
                  {container.resources?.limits ? ` · ${localize("上限", "limits")} ${Object.entries(container.resources.limits).map(([k, v]) => `${k} ${v}`).join(", ")}` : ""}
                  {status ? ` · ${localize("重启 {n} 次", "{n} restarts", { n: status.restartCount || 0 })}` : ""}
                </p>
              </div>
            );
          })}
        </div>
      ) : null}
      {pods && object.kind !== "PersistentVolumeClaim" && (
        <div className="space-y-2">
          <p className="text-sm font-medium">{localize("Pod（{n}）", "Pods ({n})", { n: pods.length })}</p>
          <ul className="divide-y rounded-lg border">
            {pods.map((pod) => (
              <li key={meta(pod).uid} className="flex items-center justify-between gap-2 px-3 py-2 text-xs">
                <span className="min-w-0 truncate font-medium">{meta(pod).name}</span>
                <span className="flex shrink-0 items-center gap-2 text-muted-foreground"><Cell value={podStatus(pod)} />{readyCount(pod)} · {pod.spec?.nodeName}</span>
              </li>
            ))}
            {pods.length === 0 && <li className="px-3 py-2 text-xs text-muted-foreground">{localize("没有匹配的 Pod", "No matching pods")}</li>}
          </ul>
        </div>
      )}
    </div>
  );
}

function accessModeLabel(mode: string) {
  if (mode === "ReadWriteOnce") return localize("单节点读写", "one node read-write");
  if (mode === "ReadWriteOncePod") return localize("单 Pod 读写", "one pod read-write");
  if (mode === "ReadOnlyMany") return localize("多节点只读", "many nodes read-only");
  if (mode === "ReadWriteMany") return localize("多节点读写", "many nodes read-write");
  return mode;
}

/** Conditions that explain why a workload is not where it should be (a quota
 * that stops new pods shows only here and on its ReplicaSet). */
export function conditionProblems(object: K8sObject): Array<{ type: string; text: string }> {
  const out: Array<{ type: string; text: string }> = [];
  for (const condition of (object.status?.conditions || []) as Array<{ type: string; status: string; reason?: string; message?: string }>) {
    const bad = (condition.type === "ReplicaFailure" && condition.status === "True") || (condition.type === "Progressing" && condition.status === "False") || (condition.type === "Available" && condition.status === "False" && object.kind !== "Pod");
    if (!bad) continue;
    const quota = (condition.message || "").match(/exceeded quota: ([^,]+), requested: ([^,]+), used: ([^,]+), limited: (.+)$/);
    const text = quota
      ? localize("超出项目配额 {quota}：申请 {requested}，已用 {used}，上限 {limited}", "Over project quota {quota}: requested {requested}, used {used}, limit {limited}", { quota: quota[1], requested: quota[2], used: quota[3], limited: quota[4] })
      : `${condition.reason || condition.type}${condition.message ? `：${condition.message}` : ""}`;
    out.push({ type: condition.type, text });
  }
  return out;
}

function Events({ events }: { events: K8sObject[] }) {
  if (!events.length) return <p className="text-sm text-muted-foreground">{localize("最近没有事件（集群只保留约 1 小时）", "No recent events (the cluster keeps about an hour)")}</p>;
  return (
    <ul className="divide-y rounded-lg border">
      {events.map((event, index) => (
        <li key={meta(event).uid || index} className="space-y-0.5 px-3 py-2 text-sm">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant={event.type === "Warning" ? "warning" : "secondary"}>{event.reason}</Badge>
            <span className="ml-auto text-xs text-muted-foreground">{age(event.lastTimestamp || event.eventTime || meta(event).creationTimestamp)}{event.count > 1 ? ` · ×${event.count}` : ""}</span>
          </div>
          <p className="break-words text-xs">{event.message}</p>
        </li>
      ))}
    </ul>
  );
}

function containersOf(pod: K8sObject): string[] {
  return [...(pod.spec?.containers || []), ...(pod.spec?.initContainers || [])].map((container: K8sObject) => container.name).filter(Boolean);
}
