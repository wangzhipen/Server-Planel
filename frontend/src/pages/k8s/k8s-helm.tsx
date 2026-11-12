import { uiLocale } from "@/lib/formatters";
import { useMemo, useState } from "react";
import { Package, Plus, RefreshCw, RotateCcw, Trash2, Upload, X } from "lucide-react";

import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { invalidateAsyncCache, useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { ChangeReview, type ApplyResult, type Plan } from "./k8s-change";
import { useK8sLive, useSession } from "./k8s-data";
import { meta, sortObjects, type K8sCluster } from "./k8s-format";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type Release = { name: string; namespace: string; revision: number; status: string; chart: string; version: string; appVersion?: string; updated?: string; description?: string; repo?: string };
type ReleaseDetail = Release & { source: { repo: string; chart: string; version: string }; history: Release[]; values: string; notes?: string; objects: Array<{ apiVersion?: string; kind: string; namespace?: string; name: string }> };
type ChartInfo = { name: string; version: string; appVersion?: string; description?: string; versions?: string[]; values: string; readme?: string };
type ObjectRef = { kind: string; namespace?: string; name: string };
type HelmPlan = { plan: Plan; revision: number; upgrade: boolean; chart: string; version: string; notes?: string; removed: ObjectRef[]; hooks?: string[]; warnings?: string[] };
type Source = { repo: string; chart: string; version: string; upload?: string; uploadName?: string };

/** One form field of a catalog chart, written to a values path. */
type FormField = { path: string; zh: string; en: string; kind: "text" | "password" | "size" | "select" | "number"; initial: string; options?: Array<{ value: string; label: [string, string] }> };
/** version pins the chart; fixed values always go into the values (image sources). */
type CatalogChart = { id: string; name: string; zh: string; en: string; repo: string; chart: string; version?: string; fixed?: Record<string, string>; fields: FormField[] };

const BITNAMI = (name: string) => `oci://registry-1.docker.io/bitnamicharts/${name}`;
// Since August 2025 Bitnami publishes free images only as "latest" (some not
// at all); the versioned ones moved to bitnamilegacy. Each chart is pinned to
// its last release whose images are there, and reads them from it.
const LEGACY = (images: Record<string, string>) => Object.fromEntries(Object.entries(images).map(([path, name]) => [path, `bitnamilegacy/${name}`]));
const sizeField = (path: string, initial = "8Gi"): FormField => ({ path, zh: "存储大小", en: "Storage size", kind: "size", initial });
const password = (path: string, label: [string, string]): FormField => ({ path, zh: label[0], en: label[1], kind: "password", initial: "" });

/** Common charts with a hand-written form; anything else is edited as values. */
export const CATALOG: CatalogChart[] = [
  { id: "mysql", name: "MySQL", zh: "关系型数据库", en: "Relational database", repo: BITNAMI("mysql"), chart: "", version: "14.0.3", fixed: LEGACY({ "image.repository": "mysql" }), fields: [
    password("auth.rootPassword", ["root 密码", "Root password"]), { path: "auth.database", zh: "数据库名", en: "Database", kind: "text", initial: "app" },
    { path: "auth.username", zh: "用户名", en: "User", kind: "text", initial: "app" }, password("auth.password", ["用户密码", "User password"]), sizeField("primary.persistence.size"),
    { path: "architecture", zh: "架构", en: "Architecture", kind: "select", initial: "standalone", options: [{ value: "standalone", label: ["单实例", "Standalone"] }, { value: "replication", label: ["主从复制", "Replication"] }] },
  ] },
  { id: "postgresql", name: "PostgreSQL", zh: "关系型数据库", en: "Relational database", repo: BITNAMI("postgresql"), chart: "", version: "16.7.27", fixed: LEGACY({ "image.repository": "postgresql" }), fields: [
    password("auth.postgresPassword", ["postgres 密码", "postgres password"]), { path: "auth.database", zh: "数据库名", en: "Database", kind: "text", initial: "app" },
    { path: "auth.username", zh: "用户名", en: "User", kind: "text", initial: "app" }, password("auth.password", ["用户密码", "User password"]), sizeField("primary.persistence.size"),
  ] },
  { id: "redis", name: "Redis", zh: "缓存与消息队列", en: "Cache and queues", repo: BITNAMI("redis"), chart: "", version: "22.0.7", fixed: LEGACY({ "image.repository": "redis" }), fields: [
    password("auth.password", ["访问密码", "Password"]), sizeField("master.persistence.size"),
    { path: "architecture", zh: "架构", en: "Architecture", kind: "select", initial: "standalone", options: [{ value: "standalone", label: ["单实例", "Standalone"] }, { value: "replication", label: ["主从复制", "Replication"] }] },
  ] },
  { id: "minio", name: "MinIO", zh: "S3 兼容对象存储", en: "S3-compatible object storage", repo: BITNAMI("minio"), chart: "", version: "17.0.21", fixed: LEGACY({ "image.repository": "minio", "console.image.repository": "minio-object-browser" }), fields: [
    { path: "auth.rootUser", zh: "管理员用户名", en: "Admin user", kind: "text", initial: "admin" }, password("auth.rootPassword", ["管理员密码（至少 8 位）", "Admin password (8+ chars)"]), sizeField("persistence.size", "20Gi"),
  ] },
  { id: "nginx", name: "Nginx", zh: "静态网站与反向代理", en: "Static sites and reverse proxy", repo: BITNAMI("nginx"), chart: "", version: "21.1.23", fixed: LEGACY({ "image.repository": "nginx" }), fields: [
    { path: "replicaCount", zh: "副本数", en: "Replicas", kind: "number", initial: "1" },
    { path: "service.type", zh: "访问方式", en: "Access", kind: "select", initial: "ClusterIP", options: [{ value: "ClusterIP", label: ["仅集群内", "Cluster only"] }, { value: "NodePort", label: ["节点端口", "NodePort"] }] },
  ] },
];

function randomPassword() {
  const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789";
  const bytes = new Uint32Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (value) => alphabet[value % alphabet.length]).join("");
}

/** Writes form values into YAML (nested by dotted path). */
export function formValuesYAML(fields: FormField[], values: Record<string, string>, mirror: boolean, fixed: Record<string, string> = {}) {
  const tree: Record<string, unknown> = {};
  const set = (path: string, value: unknown) => {
    const parts = path.split(".");
    let node = tree as Record<string, unknown>;
    parts.slice(0, -1).forEach((part) => { node[part] = (node[part] as Record<string, unknown>) || {}; node = node[part] as Record<string, unknown>; });
    node[parts[parts.length - 1]] = value;
  };
  if (mirror) { set("global.imageRegistry", "docker.m.daocloud.io"); set("global.security.allowInsecureImages", true); }
  // Bitnami charts refuse images from another repository unless allowed.
  if (Object.keys(fixed).length) set("global.security.allowInsecureImages", true);
  for (const [path, value] of Object.entries(fixed)) set(path, value);
  for (const item of fields) {
    const value = values[item.path] ?? item.initial;
    if (value === "") continue;
    set(item.path, item.kind === "number" ? Number(value) : value);
  }
  const lines: string[] = [];
  const write = (node: Record<string, unknown>, indent: string) => {
    for (const [key, value] of Object.entries(node)) {
      if (value && typeof value === "object") { lines.push(`${indent}${key}:`); write(value as Record<string, unknown>, indent + "  "); }
      else lines.push(`${indent}${key}: ${typeof value === "string" ? JSON.stringify(value) : String(value)}`);
    }
  };
  write(tree, "");
  return lines.join("\n") + "\n";
}

const statusBadge = (status: string) => status === "deployed" ? <Badge variant="success">{localize("运行中", "Deployed")}</Badge>
  : status === "failed" ? <Badge variant="danger">{localize("失败", "Failed")}</Badge>
  : status === "superseded" ? <Badge variant="secondary">{localize("已被替换", "Superseded")}</Badge>
  : <Badge variant="warning">{status}</Badge>;

const releasesKey = (clusterId: string) => `k8s-helm:${clusterId}`;

/** Helm applications of a cluster. */
export function HelmApps({ cluster }: { cluster: K8sCluster }) {
  const session = useSession();
  const readOnly = session.data?.user?.role === "readonly" || !session.data;
  const releases = useV8Query(releasesKey(cluster.id), async (signal) => ((await v8Api.listK8sHelmReleases(cluster.id, { signal })).releases || []) as Release[], [cluster.id], { staleWhileRevalidate: true, timeoutMs: 60_000 });
  const [installing, setInstalling] = useState(false);
  const [open, setOpen] = useState<Release | null>(null);
  const reload = () => { invalidateAsyncCache(releasesKey(cluster.id)); releases.reload(); };
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <p className="text-sm text-muted-foreground">{localize("用 Helm Chart 安装的应用。面板渲染 Chart 并走同一套预览和权限检查；版本记录与 helm 命令行互通。", "Apps installed from Helm charts. The panel renders charts and applies them with the usual preview and checks; release records work with the helm CLI.")}</p>
        <div className="ml-auto flex gap-2">
          <Button size="sm" variant="ghost" onClick={reload} aria-label={localize("刷新", "Refresh")}><RefreshCw className="h-4 w-4" /></Button>
          {!readOnly && <Button size="sm" onClick={() => setInstalling(true)}><Plus className="h-4 w-4" />{localize("安装应用", "Install an app")}</Button>}
        </div>
      </div>
      {releases.error && !releases.data ? <ErrorNotice error={releases.error} onRetry={releases.reload} /> : !releases.data ? <p className="py-6 text-center text-sm text-muted-foreground">{localize("加载中…", "Loading…")}</p> : releases.data.length === 0 ? (
        <p className="rounded-lg border px-3 py-6 text-center text-sm text-muted-foreground">{localize("还没有 Helm 应用", "No Helm apps yet")}</p>
      ) : (
        <ul className="divide-y rounded-lg border">
          {releases.data.map((release) => (
            <li key={`${release.namespace}/${release.name}`}>
              <PlainButton type="button" onClick={() => setOpen(release)} className="flex w-full flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 text-left text-sm hover:bg-muted/50">
                <Package className="h-4 w-4 text-muted-foreground" />
                <span className="font-medium">{release.name}</span>
                <span className="text-xs text-muted-foreground">{release.namespace}</span>
                {statusBadge(release.status)}
                <span className="ml-auto text-xs text-muted-foreground">{release.chart} {release.version}{release.appVersion ? ` · ${release.appVersion}` : ""} · {localize("第 {n} 版", "rev {n}", { n: release.revision })}</span>
              </PlainButton>
            </li>
          ))}
        </ul>
      )}
      {installing && <InstallDialog cluster={cluster} onClose={() => setInstalling(false)} onDone={reload} />}
      {open && <ReleaseDrawer cluster={cluster} release={open} readOnly={readOnly} onClose={() => setOpen(null)} onChanged={reload} />}
    </div>
  );
}

function InstallDialog({ cluster, upgrade, onClose, onDone }: { cluster: K8sCluster; upgrade?: ReleaseDetail; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const namespaces = useK8sLive(cluster.id, "namespaces", "");
  const [picked, setPicked] = useState<CatalogChart | "custom" | "upload" | null>(upgrade ? "custom" : null);
  const [source, setSource] = useState<Source>(upgrade ? { repo: upgrade.source.repo, chart: upgrade.source.chart, version: "" } : { repo: "", chart: "", version: "" });
  const [form, setForm] = useState<Record<string, string>>({});
  const [mirror, setMirror] = useState(true);
  const [values, setValues] = useState(upgrade?.values || "");
  const [valuesTouched, setValuesTouched] = useState(Boolean(upgrade));
  const [name, setName] = useState(upgrade?.name || "");
  const [namespace, setNamespace] = useState(upgrade?.namespace || "default");
  const [info, setInfo] = useState<ChartInfo | null>(null);
  const [showDefaults, setShowDefaults] = useState(false);
  const [busy, setBusy] = useState(false);
  const [check, setCheck] = useState<HelmPlan | null>(null);
  const [review, setReview] = useState(false);
  const catalog = picked && typeof picked === "object" ? picked : null;
  const formYAML = catalog ? formValuesYAML(catalog.fields, form, mirror, catalog.fixed) : "";
  const effectiveValues = catalog && !valuesTouched ? formYAML : values;
  const payload = { namespace, release: name, repo: source.upload ? "" : source.repo, chart: source.upload ? "" : source.chart, version: source.version, upload: source.upload || "", values: effectiveValues };
  const choose = (item: CatalogChart) => {
    setPicked(item);
    setSource({ repo: item.repo, chart: item.chart, version: item.version || "" });
    setName((current) => current || item.id);
    const initial: Record<string, string> = {};
    for (const entry of item.fields) initial[entry.path] = entry.kind === "password" ? randomPassword() : entry.initial;
    setForm(initial);
    setInfo(null);
  };
  const loadInfo = async () => {
    setBusy(true);
    try {
      const response = await v8Api.getK8sHelmChart(cluster.id, { repo: payload.repo, chart: payload.chart, version: source.version, upload: payload.upload });
      if (!response.success || !response.chart) throw new Error(response.message || "failed");
      setInfo(response.chart as ChartInfo);
    } catch (reason) {
      toast(localize("读取 Chart 失败", "Cannot read the chart"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const upload = (file?: File) => {
    if (!file) return;
    if (file.size > 4 << 20) { toast(localize("Chart 包太大", "The chart is too large"), localize("最大 4 MB", "At most 4 MB")); return; }
    const reader = new FileReader();
    reader.onload = () => { setSource({ repo: "", chart: "", version: "", upload: String(reader.result).replace(/^data:[^,]*,/, ""), uploadName: file.name }); setInfo(null); };
    reader.readAsDataURL(file);
  };
  const runCheck = async () => {
    setBusy(true);
    try {
      const response = await v8Api.planK8sHelm(cluster.id, payload);
      if (!response.success || !response.result) throw new Error(response.message || "failed");
      setCheck(response.result as HelmPlan);
    } catch (reason) {
      toast(localize("无法生成变更", "Cannot build the change"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  if (review && check) return (
    <ChangeReview title={check.upgrade ? localize("升级 {name} 到第 {n} 版", "Upgrade {name} to revision {n}", { name, n: check.revision }) : localize("安装 {name}", "Install {name}", { name })}
      description={check.removed.length ? localize("会删除：{list}", "Will delete: {list}", { list: check.removed.map((item) => `${item.kind}/${item.name}`).join(", ") }) : localize("完成后写入 Helm 的版本记录。", "A Helm release record is written afterwards.")}
      initialPlan={check.plan}
      preview={async (): Promise<Plan> => {
        const response = await v8Api.planK8sHelm(cluster.id, payload);
        if (!response.success || !response.result) throw new Error(response.message || "preview failed");
        return (response.result as HelmPlan).plan;
      }}
      apply={async (options): Promise<ApplyResult[]> => {
        const response = await v8Api.applyK8sHelm(cluster.id, { ...payload, ...options });
        if (!response.success) throw new Error(response.message || "apply failed");
        return ((response.result as { results?: ApplyResult[] })?.results || []) as ApplyResult[];
      }}
      onClose={() => setReview(false)} onApplied={() => { onDone(); window.setTimeout(onClose, 1500); }} />
  );
  const namesList = sortObjects(namespaces.items).map((item) => meta(item).name || "");
  const ready = /^[a-z0-9]([-a-z0-9]{0,51}[a-z0-9])?$/.test(name) && namespace !== "" && (Boolean(source.upload) || source.repo.startsWith("oci://") || (source.repo !== "" && source.chart !== ""));
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-3xl [&>*]:min-w-0">
        <DialogHeader>
          <DialogTitle>{upgrade ? localize("升级或修改参数：{name}", "Upgrade or change {name}", { name: upgrade.name }) : localize("安装应用", "Install an app")}</DialogTitle>
          <DialogDescription>{localize("密码类的值在之后的查看中会隐藏；保持“[REDACTED]”不变即沿用原值。", "Secret-looking values are hidden afterwards; leave \"[REDACTED]\" to keep the stored value.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          {check ? (
            <div className="space-y-2">
              <p>{check.upgrade ? localize("将把 {name} 升级到 {chart} {version}（第 {n} 版）。", "{name} goes to {chart} {version} (revision {n}).", { name, chart: check.chart, version: check.version, n: check.revision }) : localize("将安装 {chart} {version} 为 {name}。", "Installs {chart} {version} as {name}.", { name, chart: check.chart, version: check.version })}</p>
              <p className="text-muted-foreground">{localize("{n} 个对象", "{n} objects", { n: check.plan.objects.length })}{check.hooks?.length ? localize("，安装前后运行：{h}", "; hooks: {h}", { h: check.hooks.join(", ") }) : ""}</p>
              {check.removed.length > 0 && <p className="rounded-md bg-warning/10 px-3 py-2 text-warning">{localize("新版本不再包含、会被删除的对象：{list}", "No longer in the chart and deleted: {list}", { list: check.removed.map((item) => `${item.kind}/${item.name}`).join(", ") })}</p>}
              {check.warnings?.map((warning) => <p key={warning} className="text-xs text-warning">{warning}</p>)}
              {check.notes && <pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded-md bg-muted/60 p-2 text-xs">{check.notes}</pre>}
            </div>
          ) : (<>
            {!upgrade && (
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                {CATALOG.map((item) => (
                  <PlainButton key={item.id} type="button" onClick={() => choose(item)} className={cn("rounded-lg border p-3 text-left", catalog?.id === item.id ? "border-primary bg-primary/5" : "hover:bg-muted/50")}>
                    <p className="font-medium">{item.name}</p><p className="text-xs text-muted-foreground">{localize(item.zh, item.en)}</p>
                  </PlainButton>
                ))}
                <PlainButton type="button" onClick={() => { setPicked("custom"); setSource({ repo: "", chart: "", version: "" }); setValuesTouched(true); }} className={cn("rounded-lg border p-3 text-left", picked === "custom" ? "border-primary bg-primary/5" : "hover:bg-muted/50")}>
                  <p className="font-medium">{localize("其他 Chart", "Another chart")}</p><p className="text-xs text-muted-foreground">{localize("Chart 仓库地址或 OCI 地址", "A chart repository or OCI address")}</p>
                </PlainButton>
                <PlainButton type="button" onClick={() => { setPicked("upload"); setValuesTouched(true); }} className={cn("rounded-lg border p-3 text-left", picked === "upload" ? "border-primary bg-primary/5" : "hover:bg-muted/50")}>
                  <p className="font-medium">{localize("上传 Chart 包", "Upload a chart")}</p><p className="text-xs text-muted-foreground">{localize(".tgz，适合离线环境", ".tgz, for offline clusters")}</p>
                </PlainButton>
              </div>
            )}
            {picked === "custom" && (
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <label className="block space-y-1 sm:col-span-2"><span className="font-medium">{localize("仓库地址", "Repository")}</span><Input className={`w-auto ${field}`} value={source.repo} disabled={Boolean(upgrade?.source.repo)} onChange={(event) => setSource({ ...source, repo: event.target.value.trim() })} placeholder={localize("https://charts.example.com 或 oci://registry/path/chart", "https://charts.example.com or oci://registry/path/chart")} /></label>
                <label className="block space-y-1"><span className="font-medium">{localize("Chart 名称", "Chart")}</span><Input className={`w-auto ${field}`} value={source.chart} disabled={Boolean(upgrade?.source.repo) || source.repo.startsWith("oci://")} onChange={(event) => setSource({ ...source, chart: event.target.value.trim() })} placeholder={source.repo.startsWith("oci://") ? localize("（OCI 地址已包含）", "(in the OCI address)") : "minio"} /></label>
              </div>
            )}
            {picked === "upload" && (
              <label className="flex cursor-pointer items-center gap-2 rounded-lg border border-dashed px-3 py-3">
                <Upload className="h-4 w-4" />{source.uploadName || localize("选择 .tgz 文件", "Choose a .tgz file")}
                <Input type="file" accept=".tgz,.tar.gz,application/gzip" className="hidden" onChange={(event) => upload(event.target.files?.[0])} />
              </label>
            )}
            {picked && (<>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <label className="block space-y-1"><span className="font-medium">{localize("应用名称", "Release name")}</span><Input className={`w-auto ${field}`} value={name} disabled={Boolean(upgrade)} onChange={(event) => setName(event.target.value.toLowerCase())} /></label>
                <label className="block space-y-1"><span className="font-medium">{localize("命名空间", "Namespace")}</span>
                  <Input className={`w-auto ${field}`} list="helm-namespaces" value={namespace} disabled={Boolean(upgrade)} onChange={(event) => setNamespace(event.target.value.trim())} />
                  <datalist id="helm-namespaces">{namesList.map((item) => <option key={item} value={item} />)}</datalist>
                </label>
                {!source.upload && (
                  <label className="block space-y-1"><span className="font-medium">{localize("版本", "Version")}</span>
                    {info?.versions?.length ? (
                      <Select className={`w-auto ${field}`} value={source.version} onChange={(event) => setSource({ ...source, version: event.target.value })}>
                        <option value="">{localize("最新稳定版", "Latest stable")}</option>
                        {info.versions.map((version) => <option key={version} value={version}>{version}</option>)}
                      </Select>
                    ) : <Button size="sm" variant="outline" className="w-full" disabled={busy || !ready} onClick={loadInfo}>{localize("读取版本和默认参数", "Load versions and defaults")}</Button>}
                  </label>
                )}
              </div>
              {catalog && !valuesTouched && (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  {catalog.fields.map((item) => (
                    <label key={item.path} className="block space-y-1"><span className="font-medium">{localize(item.zh, item.en)}</span>
                      {item.kind === "select"
                        ? <Select className={`w-auto ${field}`} value={form[item.path] ?? item.initial} onChange={(event) => setForm({ ...form, [item.path]: event.target.value })}>{item.options?.map((option) => <option key={option.value} value={option.value}>{localize(option.label[0], option.label[1])}</option>)}</Select>
                        : <Input className={`w-auto ${cn(field, "font-mono")}`} value={form[item.path] ?? item.initial} onChange={(event) => setForm({ ...form, [item.path]: event.target.value })} />}
                    </label>
                  ))}
                  <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={mirror} onChange={(event) => setMirror(event.target.checked)} />{localize("镜像从国内镜像源拉取（docker.m.daocloud.io）", "Pull images through a mirror (docker.m.daocloud.io)")}</label>
                </div>
              )}
              <div className="space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{localize("参数（values）", "Values")}</span>
                  {catalog && !valuesTouched && <PlainButton type="button" className="text-xs text-primary" onClick={() => { setValues(formYAML); setValuesTouched(true); }}>{localize("直接编辑 YAML", "Edit as YAML")}</PlainButton>}
                  {info?.values && <PlainButton type="button" className="ml-auto text-xs text-primary" onClick={() => setShowDefaults(!showDefaults)}>{showDefaults ? localize("收起默认参数", "Hide defaults") : localize("查看 Chart 的默认参数", "Show the chart's defaults")}</PlainButton>}
                </div>
                <Textarea rows={10} className="font-mono text-xs" value={effectiveValues} readOnly={Boolean(catalog && !valuesTouched)} onChange={(event) => setValues(event.target.value)} placeholder={localize("只写需要改动的参数，例如：\nreplicaCount: 2", "Only what differs from the defaults, e.g.\nreplicaCount: 2")} />
                {showDefaults && info?.values && <pre className="max-h-64 overflow-auto rounded-md bg-muted/60 p-2 font-mono text-micro">{info.values}</pre>}
              </div>
            </>)}
          </>)}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={check ? () => setCheck(null) : onClose}>{check ? localize("返回修改", "Back") : localize("取消", "Cancel")}</Button>
          {check ? <Button disabled={check.plan.blocked} onClick={() => setReview(true)}>{localize("预览变更", "Preview")}</Button>
            : <Button disabled={!ready || busy} onClick={runCheck}>{busy ? localize("正在渲染…", "Rendering…") : localize("下一步", "Next")}</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ReleaseDrawer({ cluster, release, readOnly, onClose, onChanged }: { cluster: K8sCluster; release: Release; readOnly: boolean; onClose: () => void; onChanged: () => void }) {
  const detail = useV8Query(`k8s-helm-release:${cluster.id}:${release.namespace}/${release.name}`, async (signal) => {
    const response = await v8Api.getK8sHelmRelease(cluster.id, { signal, query: { namespace: release.namespace, name: release.name } });
    return response.release as ReleaseDetail;
  }, [cluster.id, release.namespace, release.name], { cacheTtlMs: 0 });
  const [tab, setTab] = useState<"summary" | "history" | "values">("summary");
  const [upgrading, setUpgrading] = useState(false);
  const [rollback, setRollback] = useState<number | null>(null);
  const [removing, setRemoving] = useState(false);
  const data = detail.data;
  const changed = () => { detail.reload(); onChanged(); };
  const tabButton = (key: typeof tab, label: string) => (
    <PlainButton type="button" role="tab" aria-selected={tab === key} onClick={() => setTab(key)} className={cn("h-8 rounded-md px-3 text-sm", tab === key ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{label}</PlainButton>
  );
  return (
    <Drawer open onOpenChange={(open) => !open && onClose()}>
      <DrawerContent className="w-[min(46rem,100%)] space-y-4 p-4 sm:p-6" aria-describedby={undefined}>
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <p className="text-xs text-muted-foreground">Helm · {release.namespace}</p>
            <h3 className="truncate text-lg font-semibold">{release.name}</h3>
          </div>
          <Button size="sm" variant="ghost" onClick={onClose} aria-label={localize("关闭", "Close")}><X className="h-4 w-4" /></Button>
        </div>
        {detail.error && !data ? <ErrorNotice error={detail.error} onRetry={detail.reload} /> : !data ? <p className="text-sm text-muted-foreground">{localize("加载中…", "Loading…")}</p> : (<>
          <div className="flex flex-wrap items-center gap-2 text-sm">
            {statusBadge(data.status)}
            <span>{data.chart} {data.version}</span>
            {data.appVersion && <span className="text-muted-foreground">{localize("应用版本 {v}", "app {v}", { v: data.appVersion })}</span>}
            <span className="text-muted-foreground">{localize("第 {n} 版", "rev {n}", { n: data.revision })}</span>
          </div>
          {!readOnly && (
            <div className="flex flex-wrap gap-2">
              <Button size="sm" variant="outline" onClick={() => setUpgrading(true)} disabled={!data.source?.repo} title={!data.source?.repo ? localize("这个应用不是从仓库安装的（或由命令行安装），请上传新的 Chart 包升级", "Not installed from a repository here; upgrade by uploading a chart") : undefined}>{localize("升级或修改参数", "Upgrade or change values")}</Button>
              <Button size="sm" variant="outline" className="text-destructive" onClick={() => setRemoving(true)}><Trash2 className="h-4 w-4" />{localize("卸载", "Uninstall")}</Button>
            </div>
          )}
          <div role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">
            {tabButton("summary", localize("概要", "Summary"))}
            {tabButton("history", localize("历史 {n}", "History {n}", { n: data.history.length }))}
            {tabButton("values", localize("参数", "Values"))}
          </div>
          {tab === "summary" && (
            <div className="space-y-3 text-sm">
              {data.notes && <pre className="max-h-56 overflow-auto whitespace-pre-wrap rounded-md bg-muted/60 p-2 text-xs">{data.notes}</pre>}
              <p className="text-xs text-muted-foreground">{localize("这些对象由 Helm 管理，在其他页面只读；请通过升级或修改参数来改动。", "These objects are managed by Helm and read-only elsewhere; change them through an upgrade.")}</p>
              <ul className="divide-y rounded-lg border text-xs">
                {data.objects.map((item) => <li key={`${item.kind}/${item.namespace}/${item.name}`} className="flex gap-2 px-3 py-1.5"><span className="w-40 shrink-0 text-muted-foreground">{item.kind}</span><span className="truncate font-mono">{item.name}</span></li>)}
              </ul>
            </div>
          )}
          {tab === "history" && (
            <ul className="divide-y rounded-lg border text-sm">
              {data.history.map((item) => (
                <li key={item.revision} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                  <span className="font-medium">{localize("第 {n} 版", "Rev {n}", { n: item.revision })}</span>
                  {statusBadge(item.status)}
                  <span className="text-xs text-muted-foreground">{item.chart} {item.version} · {item.updated ? new Date(item.updated).toLocaleString(uiLocale()) : ""} · {item.description}</span>
                  {!readOnly && item.revision !== data.revision && <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setRollback(item.revision)}><RotateCcw className="h-4 w-4" />{localize("回滚到此版本", "Roll back")}</Button>}
                </li>
              ))}
            </ul>
          )}
          {tab === "values" && <pre className="max-h-[60vh] overflow-auto rounded-md bg-muted/60 p-2 font-mono text-xs">{data.values || localize("（使用 Chart 默认参数）", "(chart defaults)")}</pre>}
          {upgrading && <InstallDialog cluster={cluster} upgrade={data} onClose={() => setUpgrading(false)} onDone={changed} />}
          {rollback !== null && <RollbackReview cluster={cluster} release={data} revision={rollback} onClose={() => setRollback(null)} onDone={changed} />}
          {removing && <UninstallDialog cluster={cluster} release={data} onClose={() => setRemoving(false)} onDone={() => { onChanged(); onClose(); }} />}
        </>)}
      </DrawerContent>
    </Drawer>
  );
}

function RollbackReview({ cluster, release, revision, onClose, onDone }: { cluster: K8sCluster; release: ReleaseDetail; revision: number; onClose: () => void; onDone: () => void }) {
  const payload = useMemo(() => ({ namespace: release.namespace, release: release.name, revision }), [release, revision]);
  return (
    <ChangeReview title={localize("把 {name} 回滚到第 {n} 版", "Roll {name} back to revision {n}", { name: release.name, n: revision })} description={localize("恢复那一版的对象，并记为新的一版。", "Restores that revision's objects as a new revision.")}
      preview={async (): Promise<Plan> => {
        const response = await v8Api.planK8sHelmRollback(cluster.id, payload);
        if (!response.success || !response.result) throw new Error(response.message || "preview failed");
        return (response.result as HelmPlan).plan;
      }}
      apply={async (options): Promise<ApplyResult[]> => {
        const response = await v8Api.applyK8sHelmRollback(cluster.id, { ...payload, ...options });
        if (!response.success) throw new Error(response.message || "apply failed");
        return ((response.result as { results?: ApplyResult[] })?.results || []) as ApplyResult[];
      }}
      onClose={onClose} onApplied={() => { onDone(); window.setTimeout(onClose, 1200); }} />
  );
}

function UninstallDialog({ cluster, release, onClose, onDone }: { cluster: K8sCluster; release: ReleaseDetail; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    try {
      const response = await v8Api.uninstallK8sHelm(cluster.id, { namespace: release.namespace, release: release.name, confirmName: typed });
      if (!response.success) throw new Error(response.message || "failed");
      const failed = ((response.results || []) as ApplyResult[]).filter((item) => item.error);
      toast(localize("已卸载 {name}", "Uninstalled {name}", { name: release.name }), failed.length ? localize("{n} 个对象没有删除", "{n} objects were not deleted", { n: failed.length }) : undefined);
      onDone();
    } catch (reason) {
      toast(localize("卸载失败", "Uninstall failed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{localize("卸载 {name}？", "Uninstall {name}?", { name: release.name })}</DialogTitle>
          <DialogDescription>{localize("删除这个应用的 {n} 个对象和全部版本记录。由有状态负载自动创建的存储申请会保留，可在存储页清理。", "Deletes the app's {n} objects and all release records. Claims created by StatefulSets are kept; clean them up on the storage page.", { n: release.objects.length })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-1 text-sm">
          <span>{localize("输入应用名称 {name} 确认", "Type {name} to confirm", { name: release.name })}</span>
          <Input className={`w-auto ${field}`} value={typed} onChange={(event) => setTyped(event.target.value)} />
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button variant="destructive" disabled={typed !== release.name || busy} onClick={run}>{localize("卸载", "Uninstall")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
