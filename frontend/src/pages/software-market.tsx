import { useEffect, useMemo, useRef, useState } from "react";
import { Activity, AlertTriangle, CheckCircle2, Code2, Cpu, Database, ExternalLink, GitBranch, Globe, HardDrive, Info, Loader2, MessageSquare, Network, Package, RefreshCw, Search, ShieldCheck, Terminal, Trash2, Wrench, XCircle, Zap, type LucideIcon } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";

type Reason = { level: "block" | "warn" | "info"; code: string; zh: string; en: string };
type LineCheck = { line: string; status: "ok" | "warn" | "blocked"; reasons: Reason[]; recommended?: boolean };
type AppCheck = { id: string; status: "ok" | "warn" | "blocked"; lines: LineCheck[]; installed?: string[]; system?: string[] };
type MarketLine = { id: string; label?: string; lts?: boolean; eol?: boolean; versions: string[] };
export type MarketApp = { id: string; name: string; category: string; summary: string; summaryEn: string; website?: string; kind: "binary" | "source" | "package" | "installer"; lines: MarketLine[]; ports?: number[]; sources?: string[]; checksum: string };
type Category = { id: string; zh: string; en: string };
type Facts = { osPretty?: string; osId?: string; kernel?: string; arch?: string; glibc?: string; libc?: string; cpus?: number; memTotalMb?: number; memAvailMb?: number; diskFreeMb?: number; gcc?: string; gccToolsets?: number[]; java?: number; marketJava?: number[]; systemd?: boolean; packageManager?: string; root?: boolean; sudo?: boolean; network?: Record<string, boolean>; load1?: number };
type Check = { mode: string; facts: Facts; apps: AppCheck[]; checkedAt: string };
type Installed = { app: string; name: string; category: string; version: string; line: string; kind: string; dir: string; services?: string[]; status?: Record<string, string>; port?: string; reported?: string; installedAt?: string; packages?: string };
type TaskRow = Record<string, unknown>;

const icons: Record<string, LucideIcon> = { language: Code2, web: Globe, database: Database, cache: Zap, mq: MessageSquare, search: Search, monitoring: Activity, devops: GitBranch, storage: HardDrive, network: Network, tools: Wrench };
const palette = ["bg-sky-500/15 text-sky-600 dark:text-sky-300", "bg-emerald-500/15 text-emerald-600 dark:text-emerald-300", "bg-violet-500/15 text-violet-600 dark:text-violet-300", "bg-amber-500/15 text-amber-700 dark:text-amber-300", "bg-rose-500/15 text-rose-600 dark:text-rose-300", "bg-cyan-500/15 text-cyan-700 dark:text-cyan-300", "bg-indigo-500/15 text-indigo-600 dark:text-indigo-300", "bg-lime-500/15 text-lime-700 dark:text-lime-300"];
const STAGES = ["preflight", "resolving_dependencies", "downloading", "verifying_artifact", "installing", "configuring", "starting", "health_check", "verifying_runtime"] as const;

export function appTone(id: string) {
  let hash = 0;
  for (const char of id) hash = (hash * 31 + char.charCodeAt(0)) >>> 0;
  return palette[hash % palette.length];
}

export function appInitials(name: string) {
  const words = name.replace(/[()]/g, " ").split(/[\s.-]+/).filter(Boolean);
  if (words.length > 1 && /^[A-Z]/.test(words[1])) return (words[0][0] + words[1][0]).toUpperCase();
  return name.replace(/[^A-Za-z0-9]/g, "").slice(0, 2).replace(/^./, (c) => c.toUpperCase());
}

/** Result keys emitted by install scripts, in display order. */
export function parseResults(logs: TaskRow[]): Array<{ key: string; value: string }> {
  for (let index = logs.length - 1; index >= 0; index--) {
    if (logs[index].stream !== "result") continue;
    try {
      const parsed = JSON.parse(String(logs[index].message));
      if (Array.isArray(parsed)) return parsed.filter((item) => item && typeof item.key === "string").map((item) => ({ key: item.key, value: String(item.value ?? "") }));
    } catch { /* not a result payload */ }
  }
  return [];
}

function statusVariant(status?: string) {
  return status === "ok" ? "success" : status === "warn" ? "warning" : status === "blocked" ? "danger" : "secondary";
}

function ReasonIcon({ level }: { level: string }) {
  if (level === "block") return <XCircle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-destructive" />;
  if (level === "warn") return <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warning" />;
  return <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" />;
}

export function SoftwareMarket({ hostId, ready, isAdmin }: { hostId?: string; ready: boolean; isAdmin: boolean }) {
  const { t, tx, language } = useI18n();
  const en = language === "en-US";
  const [tab, setTab] = useState("market");
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState("all");
  const [onlyInstallable, setOnlyInstallable] = useState(false);
  const [selected, setSelected] = useState<MarketApp | null>(null);
  const [watchTask, setWatchTask] = useState("");
  const catalog = useV8Query("market-catalog", (signal) => v8Api.listMarketCatalog({ signal }), [], { staleWhileRevalidate: true });
  const check = useV8Query(`market-check:${hostId || "none"}`, (signal) => v8Api.checkMarketHost(hostId || "", { signal }), [hostId], { enabled: Boolean(hostId && ready) });
  const installed = useV8Query(`market-installed:${hostId || "none"}`, (signal) => v8Api.listMarketInstalled(hostId || "", { signal }), [hostId], { enabled: Boolean(hostId && ready) });
  const tasks = useV8Query(`market-tasks:${hostId || "none"}`, (signal) => v8Api.listSoftwareTasks({ signal, query: { hostId: hostId || "", limit: 50 } }), [hostId], { enabled: Boolean(hostId && ready) });
  const refreshing = Boolean(catalog.data?.refreshing);
  useEffect(() => {
    if (!refreshing) return;
    const timer = window.setTimeout(() => catalog.reload(), 5000);
    return () => window.clearTimeout(timer);
  }, [refreshing, catalog]);

  const apps = (catalog.data?.apps || []) as unknown as MarketApp[];
  const categories = (catalog.data?.categories || []) as unknown as Category[];
  const checkData = (check.data?.check || undefined) as unknown as Check | undefined;
  const checks = useMemo(() => new Map((checkData?.apps || []).map((item) => [item.id, item])), [checkData]);
  const installedItems = (installed.data?.installed || []) as unknown as Installed[];
  const detected = useMemo(() => {
    const managed = new Set(installedItems.map((item) => item.app));
    return (checkData?.apps || []).filter((item) => item.system?.length && !managed.has(item.id)).map((item) => ({ app: apps.find((entry) => entry.id === item.id), id: item.id, versions: item.system || [] }));
  }, [checkData, installedItems, apps]);
  const marketTasks = ((tasks.data?.tasks || []) as TaskRow[]).filter((item) => String(item.softwareId || "").startsWith("market:"));

  const visible = apps.filter((app) => {
    if (category !== "all" && app.category !== category) return false;
    const status = checks.get(app.id)?.status;
    if (onlyInstallable && status === "blocked") return false;
    const text = `${app.id} ${app.name} ${app.summary} ${app.summaryEn}`.toLowerCase();
    return !query.trim() || text.includes(query.trim().toLowerCase());
  });
  const counts = new Map<string, number>();
  for (const app of apps) counts.set(app.category, (counts.get(app.category) || 0) + 1);
  const statusCounts = { ok: 0, warn: 0, blocked: 0 };
  for (const item of checks.values()) statusCounts[item.status] += 1;

  function openTask(taskId: string) {
    setWatchTask(taskId);
    setTab("tasks");
    tasks.reload();
  }

  return (
    <div className="space-y-4">
      <HostFactsCard check={checkData} loading={check.loading || check.refreshing} error={check.error} onRefresh={() => { void v8Api.checkMarketHost(hostId || "", { query: { refresh: "1" } }).then(() => check.reload()); }} statusCounts={statusCounts} />
      <Tabs value={tab} onValueChange={setTab}>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <TabsList>
            <TabsTrigger value="market"><Package className="h-4 w-4" />{tx("软件市场", "Market")} <span className="text-xs text-muted-foreground">{apps.length}</span></TabsTrigger>
            <TabsTrigger value="installed"><CheckCircle2 className="h-4 w-4" />{tx("已安装", "Installed")} <span className="text-xs text-muted-foreground">{installedItems.length + detected.length}</span></TabsTrigger>
            <TabsTrigger value="tasks"><Terminal className="h-4 w-4" />{tx("安装任务", "Jobs")} <span className="text-xs text-muted-foreground">{marketTasks.length}</span></TabsTrigger>
          </TabsList>
          <p className="text-xs text-muted-foreground">
            {refreshing ? <span className="inline-flex items-center gap-1"><Loader2 className="h-3 w-3 animate-spin" />{tx("正在从镜像站获取最新版本…", "Fetching current versions from mirrors…")}</span> : catalog.data?.updatedAt ? tx("版本更新于 {time}", "Versions updated {time}", { time: formatTimestamp(catalog.data.updatedAt) }) : null}
          </p>
        </div>

        <TabsContent value="market" className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-[220px] flex-1">
              <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={tx("搜索软件、语言、中间件…", "Search apps, languages, middleware…")} aria-label={tx("搜索软件", "Search apps")} className="h-10 w-full rounded-lg border bg-background pl-9 pr-3 text-sm outline-none focus:ring-2 focus:ring-ring" />
            </div>
            <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={onlyInstallable} onChange={(event) => setOnlyInstallable(event.target.checked)} />{tx("只看可安装", "Installable only")}</label>
          </div>
          <div className="flex flex-wrap gap-1.5" role="tablist" aria-label={tx("分类", "Categories")}>
            {[{ id: "all", zh: "全部", en: "All" }, ...categories].map((item) => {
              const Icon = icons[item.id] || Package;
              const active = category === item.id;
              return <button key={item.id} type="button" role="tab" aria-selected={active} onClick={() => setCategory(item.id)} className={cn("inline-flex h-8 items-center gap-1.5 rounded-full border px-3 text-xs transition-colors", active ? "border-primary bg-primary text-primary-foreground" : "bg-card hover:bg-muted")}>
                {item.id !== "all" && <Icon className="h-3.5 w-3.5" />}{en ? item.en : item.zh}<span className={cn("text-[10px]", active ? "opacity-80" : "text-muted-foreground")}>{item.id === "all" ? apps.length : counts.get(item.id) || 0}</span>
              </button>;
            })}
          </div>
          {catalog.error && <p role="alert" className="text-sm text-destructive">{errorMessage(catalog.error, t)}</p>}
          <div className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(260px,1fr))]">
            {visible.map((app) => <AppCard key={app.id} app={app} check={checks.get(app.id)} checking={!checkData && (check.loading || check.refreshing)} onOpen={() => setSelected(app)} />)}
          </div>
          {!visible.length && !catalog.loading && <p className="rounded-lg border border-dashed p-8 text-center text-sm text-muted-foreground">{tx("没有匹配的软件", "No matching apps")}</p>}
        </TabsContent>

        <TabsContent value="installed" className="space-y-4">
          {detected.length > 0 && <Card><CardContent className="space-y-2 p-4">
            <div><p className="text-sm font-medium">{tx("服务器上已有的软件（{n}）", "Already on the server ({n})", { n: detected.length })}</p><p className="text-xs text-muted-foreground">{tx("这些软件不是通过面板安装的，面板只做识别，不会改动它们。", "Installed outside the panel; detected only, never changed.")}</p></div>
            <div className="flex flex-wrap gap-2">{detected.map((item) => <span key={item.id} className="inline-flex items-center gap-2 rounded-lg border px-2.5 py-1.5 text-sm"><AppAvatar id={item.id} name={item.app?.name || item.id} small />{item.app?.name || item.id}<span className="font-mono text-xs text-muted-foreground">{item.versions.join(", ")}</span></span>)}</div>
          </CardContent></Card>}
          <InstalledList items={installedItems} loading={installed.loading} error={installed.error} hostId={hostId} isAdmin={isAdmin} onTask={openTask} onReload={installed.reload} />
        </TabsContent>

        <TabsContent value="tasks" className="space-y-3">
          {watchTask && <MarketTaskView key={watchTask} taskId={watchTask} onDone={() => { installed.reload(); check.reload(); tasks.reload(); }} />}
          <Card><CardContent className="divide-y p-0">
            {marketTasks.map((item) => {
              const id = String(item.id);
              const app = apps.find((entry) => `market:${entry.id}` === item.softwareId);
              return <button key={id} type="button" onClick={() => setWatchTask(id)} className={cn("flex w-full items-center gap-3 px-4 py-3 text-left text-sm hover:bg-muted/50", watchTask === id && "bg-muted/60")}>
                <AppAvatar id={String(item.softwareId).slice(7)} name={app?.name || String(item.softwareId).slice(7)} small />
                <span className="min-w-0 flex-1"><span className="font-medium">{app?.name || String(item.softwareId).slice(7)} {String(item.version)}</span><span className="block truncate text-xs text-muted-foreground">{String(item.message || item.errorMessage || item.phase || "")}</span></span>
                <Badge variant={item.status === "success" ? "success" : item.status === "failed" ? "danger" : item.status === "running" ? "default" : "secondary"}>{item.operation === "uninstall" ? tx("卸载", "Uninstall") : tx("安装", "Install")} · {String(item.status)}</Badge>
                <span className="hidden text-xs text-muted-foreground sm:block">{formatTimestamp(item.createdAt)}</span>
              </button>;
            })}
            {!marketTasks.length && <p className="p-6 text-center text-sm text-muted-foreground">{tx("还没有安装任务", "No jobs yet")}</p>}
          </CardContent></Card>
        </TabsContent>
      </Tabs>
      {selected && <AppDialog app={selected} check={checks.get(selected.id)} hostId={hostId} isAdmin={isAdmin} ready={ready && Boolean(checkData)} onClose={() => setSelected(null)} onStarted={(taskId) => { setSelected(null); openTask(taskId); }} />}
    </div>
  );
}

function AppAvatar({ id, name, small }: { id: string; name: string; small?: boolean }) {
  return <span aria-hidden className={cn("grid shrink-0 place-items-center rounded-xl font-semibold", small ? "h-8 w-8 text-[11px]" : "h-11 w-11 text-sm", appTone(id))}>{appInitials(name)}</span>;
}

function HostFactsCard({ check, loading, error, onRefresh, statusCounts }: { check?: Check; loading: boolean; error?: unknown; onRefresh: () => void; statusCounts: { ok: number; warn: number; blocked: number } }) {
  const { t, tx } = useI18n();
  const f = check?.facts;
  const unreachable = Object.entries(f?.network || {}).filter(([, ok]) => !ok).map(([host]) => host);
  const items: Array<[string, string]> = f ? [
    [tx("系统", "OS"), f.osPretty || f.osId || "—"],
    [tx("内核", "Kernel"), f.kernel || "—"],
    ["libc", f.libc === "musl" ? "musl" : `glibc ${f.glibc || "?"}`],
    [tx("架构 / CPU", "Arch / CPU"), `${f.arch || "?"} · ${f.cpus || "?"} ${tx("核", "cores")}`],
    [tx("内存", "Memory"), `${f.memAvailMb ?? "?"} / ${f.memTotalMb ?? "?"} MB`],
    [tx("可用磁盘", "Free disk"), `${f.diskFreeMb ?? "?"} MB`],
    ["gcc", `${f.gcc || tx("未安装", "none")}${f.gccToolsets?.length ? ` (+toolset ${f.gccToolsets.join(", ")})` : ""}`],
    ["Java", [f.java ? `${tx("系统", "system")} ${f.java}` : "", ...(f.marketJava || []).map((v) => `JDK ${v}`)].filter(Boolean).join(", ") || tx("未安装", "none")],
  ] : [];
  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <ShieldCheck className="h-4 w-4 text-primary" />
          <p className="text-sm font-semibold">{tx("主机安装条件", "Host readiness")}</p>
          {check && <Badge variant="secondary">{check.mode === "agent" ? tx("Agent（root 代理执行）", "Agent (root broker)") : f?.root ? tx("SSH · root", "SSH · root") : f?.sudo ? tx("SSH · sudo", "SSH · sudo") : tx("SSH · 无 root 权限", "SSH · no root")}</Badge>}
          {check && <span className="text-xs text-muted-foreground">{tx("检测于 {time}", "Checked {time}", { time: formatTimestamp(check.checkedAt) })}</span>}
          <span className="ml-auto flex items-center gap-1.5 text-xs">
            {check && <><Badge variant="success">{tx("可安装 {n}", "Ready {n}", { n: statusCounts.ok })}</Badge><Badge variant="warning">{tx("有提示 {n}", "Warnings {n}", { n: statusCounts.warn })}</Badge><Badge variant="danger">{tx("不满足 {n}", "Blocked {n}", { n: statusCounts.blocked })}</Badge></>}
            <Button size="sm" variant="outline" onClick={onRefresh} loading={loading}><RefreshCw className="h-3.5 w-3.5" />{tx("重新检测", "Re-check")}</Button>
          </span>
        </div>
        {Boolean(error) && <p role="alert" className="text-sm text-destructive">{errorMessage(error, t)}</p>}
        {!check && !error && <p className="text-sm text-muted-foreground">{loading ? tx("正在检测主机的系统、内核、glibc、资源与网络…", "Checking the host's OS, kernel, glibc, resources and network…") : tx("选择主机后自动检测", "Pick a host to check it")}</p>}
        {f && <dl className="grid gap-x-6 gap-y-2 text-xs sm:grid-cols-2 lg:grid-cols-4">
          {items.map(([label, value]) => <div key={label} className="min-w-0"><dt className="text-muted-foreground">{label}</dt><dd className="truncate font-medium" title={value}>{value}</dd></div>)}
        </dl>}
        {unreachable.length > 0 && <p className="text-xs text-warning">{tx("无法访问的下载源：{hosts}", "Unreachable sources: {hosts}", { hosts: unreachable.join(", ") })}</p>}
      </CardContent>
    </Card>
  );
}

function kindLabel(kind: string, tx: (zh: string, en: string) => string) {
  return kind === "source" ? tx("源码编译", "Source build") : kind === "package" ? tx("系统仓库", "Repository") : kind === "installer" ? tx("官方安装器", "Installer") : tx("官方二进制", "Binary");
}

function AppCard({ app, check, checking, onOpen }: { app: MarketApp; check?: AppCheck; checking: boolean; onOpen: () => void }) {
  const { t, tx, language } = useI18n();
  const lines = app.lines.filter((line) => line.versions?.length);
  const statusText = check?.status === "ok" ? tx("可安装", "Ready") : check?.status === "warn" ? tx("可安装（有提示）", "Ready (warnings)") : check?.status === "blocked" ? tx("不满足条件", "Blocked") : checking ? tx("检测中", "Checking") : "";
  return (
    <button type="button" onClick={onOpen} className="group flex h-full flex-col gap-3 rounded-xl border bg-card p-4 text-left transition-all hover:-translate-y-0.5 hover:border-primary/40 hover:shadow-elev2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
      <div className="flex items-start gap-3">
        <AppAvatar id={app.id} name={app.name} />
        <div className="min-w-0 flex-1">
          <p className="truncate font-semibold">{app.name}</p>
          <p className="text-[11px] text-muted-foreground">{kindLabel(app.kind, tx)}{app.kind !== "package" ? ` · ${tx("{n} 个版本线", "{n} lines", { n: lines.length })}` : ""}</p>
        </div>
        {check?.installed?.length ? <Badge variant="success" title={check.installed.join(", ")}><CheckCircle2 className="h-3 w-3" />{tx("已装", "Installed")}</Badge> : null}
      </div>
      <p className="line-clamp-2 min-h-[2.5rem] text-xs text-muted-foreground">{language === "en-US" ? app.summaryEn : app.summary}</p>
      <div className="mt-auto flex flex-wrap items-center gap-1">
        {app.kind !== "package" && lines.slice(-5).map((line) => {
          const status = check?.lines.find((item) => item.line === line.id)?.status;
          return <span key={line.id} className={cn("rounded-md border px-1.5 py-0.5 text-[10px] font-medium", status === "ok" ? "border-success/30 text-success" : status === "warn" ? "border-warning/40 text-warning" : status === "blocked" ? "border-destructive/30 text-destructive/80 line-through decoration-1" : "text-muted-foreground")}>{line.label && !/[一-鿿]/.test(line.label) ? line.label : line.id}</span>;
        })}
        {statusText && <Badge className="ml-auto" variant={statusVariant(check?.status)}>{statusText}</Badge>}
      </div>
    </button>
  );
}

function AppDialog({ app, check, hostId, isAdmin, ready, onClose, onStarted }: { app: MarketApp; check?: AppCheck; hostId?: string; isAdmin: boolean; ready: boolean; onClose: () => void; onStarted: (taskId: string) => void }) {
  const { t, tx, language } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const lines = app.lines.filter((line) => line.versions?.length);
  const recommended = check?.lines.find((line) => line.recommended)?.line;
  const [lineId, setLineId] = useState(recommended || lines[lines.length - 1]?.id || "");
  const line = lines.find((item) => item.id === lineId) || lines[0];
  const [version, setVersion] = useState(line?.versions[0] || "");
  useEffect(() => { setVersion(line?.versions[0] || ""); }, [lineId]); // eslint-disable-line react-hooks/exhaustive-deps
  const lineCheck = check?.lines.find((item) => item.line === line?.id);
  const blocked = lineCheck?.status === "blocked";
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const zh = language !== "en-US";
  const target = app.kind === "package" ? tx("系统包管理器（/usr、/etc）", "System package manager (/usr, /etc)") : `/opt/server-panel/apps/${app.id}/${version}`;

  async function install() {
    if (!hostId || !version) return;
    const ok = await confirm(tx("将在主机上以 root 身份安装 {name} {version}，安装目录 {dir}。安装在后台运行，可随时查看输出。", "Install {name} {version} on the host as root into {dir}. It runs in the background and you can watch the output.", { name: app.name, version, dir: target }), { title: tx("确认一键安装", "Confirm install"), confirmLabel: tx("开始安装", "Install") });
    if (!ok) return;
    setBusy(true); setError("");
    try {
      const response = await v8Api.installMarketApp(hostId, { appId: app.id, version, confirm: true });
      const task = response.task as TaskRow | undefined;
      if (!response.success || !task?.id) throw new Error(String(response.message || tx("安装任务未创建", "The install job was not created")));
      toast(tx("已开始安装", "Install started"), `${app.name} ${version}`);
      onStarted(String(task.id));
    } catch (failure) {
      const reasons = (failure as { body?: { reasons?: Reason[] } })?.body?.reasons;
      setError(reasons?.length ? reasons.map((r) => (zh ? r.zh : r.en)).join("；") : errorMessage(failure, t));
    } finally { setBusy(false); }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      {confirmDialog}
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <div className="flex items-center gap-3">
            <AppAvatar id={app.id} name={app.name} />
            <div className="min-w-0">
              <DialogTitle className="flex items-center gap-2">{app.name}{app.website && <a href={app.website} target="_blank" rel="noreferrer" className="text-muted-foreground hover:text-primary" aria-label={tx("官网", "Website")}><ExternalLink className="h-3.5 w-3.5" /></a>}</DialogTitle>
              <DialogDescription>{zh ? app.summary : app.summaryEn}</DialogDescription>
            </div>
          </div>
        </DialogHeader>
        <DialogBody className="space-y-4">
          <div className="flex flex-wrap gap-1.5 text-xs">
            <Badge variant="outline">{kindLabel(app.kind, tx)}</Badge>
            <Badge variant="outline"><ShieldCheck className="h-3 w-3" />{app.checksum === "none" ? tx("源站无校验和（HTTPS）", "No publisher checksum (HTTPS)") : tx("校验：{c}", "Verified: {c}", { c: app.checksum })}</Badge>
            {app.sources?.map((source) => <Badge key={source} variant="secondary">{source}</Badge>)}
            {app.ports?.length ? <Badge variant="secondary">{tx("默认端口 {p}", "Port {p}", { p: app.ports.join(", ") })}</Badge> : null}
          </div>
          {app.kind !== "package" && <div>
            <p className="mb-2 text-xs font-medium text-muted-foreground">{tx("选择版本线", "Release line")}</p>
            <div className="grid gap-2 sm:grid-cols-2">
              {lines.map((item) => {
                const lc = check?.lines.find((entry) => entry.line === item.id);
                return <button key={item.id} type="button" onClick={() => setLineId(item.id)} className={cn("flex items-center gap-2 rounded-lg border p-2.5 text-left text-sm transition-colors", item.id === line?.id ? "border-primary bg-primary/5 ring-1 ring-primary/40" : "hover:bg-muted/50")}>
                  <span className={cn("h-2 w-2 shrink-0 rounded-full", lc?.status === "ok" ? "bg-success" : lc?.status === "warn" ? "bg-warning" : lc?.status === "blocked" ? "bg-destructive" : "bg-muted-foreground/40")} />
                  <span className="font-medium">{item.label && !/[一-鿿]/.test(item.label) ? item.label : item.id}</span>
                  <span className="truncate text-xs text-muted-foreground">{item.versions[0]}</span>
                  <span className="ml-auto flex gap-1">{item.lts && <Badge variant="secondary">LTS</Badge>}{item.eol && <Badge variant="warning">EOL</Badge>}{lc?.recommended && <Badge variant="success">{tx("推荐", "Pick")}</Badge>}</span>
                </button>;
              })}
            </div>
          </div>}
          {line && line.versions.length > 1 && <label className="block text-sm"><span className="mb-1 block text-xs font-medium text-muted-foreground">{tx("具体版本", "Version")}</span>
            <select value={version} onChange={(event) => setVersion(event.target.value)} className="h-9 w-full rounded-md border bg-background px-2 text-sm">{line.versions.map((v) => <option key={v} value={v}>{v}</option>)}</select>
          </label>}
          <div className="rounded-lg border bg-muted/30 p-3">
            <p className="mb-2 flex items-center gap-2 text-sm font-medium">{blocked ? <XCircle className="h-4 w-4 text-destructive" /> : lineCheck?.status === "warn" ? <AlertTriangle className="h-4 w-4 text-warning" /> : <CheckCircle2 className="h-4 w-4 text-success" />}
              {!lineCheck ? tx("尚未检测主机", "The host has not been checked") : blocked ? tx("当前主机不满足安装条件", "This host does not meet the requirements") : tx("当前主机满足安装条件", "This host meets the requirements")}</p>
            <ul className="space-y-1.5 text-xs">
              {(lineCheck?.reasons || []).map((reason, index) => <li key={index} className="flex gap-2"><ReasonIcon level={reason.level} /><span>{zh ? reason.zh : reason.en}</span></li>)}
              {lineCheck && !lineCheck.reasons?.length && <li className="flex gap-2 text-muted-foreground"><Info className="mt-0.5 h-3.5 w-3.5" />{tx("系统、内核、glibc、架构、内存、磁盘与网络均满足要求", "OS, kernel, glibc, architecture, memory, disk and network all meet the requirements")}</li>}
            </ul>
          </div>
          <dl className="grid gap-2 text-xs sm:grid-cols-2">
            <div><dt className="text-muted-foreground">{tx("安装位置", "Install location")}</dt><dd className="break-all font-mono">{target}</dd></div>
            {check?.installed?.length ? <div><dt className="text-muted-foreground">{tx("已安装版本", "Installed")}</dt><dd className="font-mono">{check.installed.join(", ")}</dd></div> : null}
            {check?.system?.length ? <div><dt className="text-muted-foreground">{tx("服务器已有（非面板安装）", "On the server (not via panel)")}</dt><dd className="font-mono">{check.system.join(", ")}</dd></div> : null}
          </dl>
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="outline" onClick={onClose}>{tx("关闭", "Close")}</Button>
            <Button onClick={() => void install()} loading={busy} disabled={!isAdmin || !ready || blocked || !version} disabledReason={!isAdmin ? tx("仅管理员可以安装软件", "Only admins can install software") : !ready ? tx("等待主机检测完成", "Waiting for the host check") : blocked ? tx("主机不满足条件", "The host does not meet the requirements") : undefined}>
              <Package className="h-4 w-4" />{check?.installed?.includes(version) ? tx("重新安装", "Reinstall") : tx("一键安装", "Install")}
            </Button>
          </div>
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}

function InstalledList({ items, loading, error, hostId, isAdmin, onTask, onReload }: { items: Installed[]; loading: boolean; error?: unknown; hostId?: string; isAdmin: boolean; onTask: (id: string) => void; onReload: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  async function uninstall(item: Installed, purge = false) {
    if (!hostId) return;
    const vars = { name: item.name || item.app, version: item.version, dir: item.dir, packages: item.packages || item.app };
    const ok = await confirm(purge
      ? tx("卸载 {name} {version} 并永久删除它的数据目录（数据库文件、日志、配置等），此操作不可恢复。", "Uninstall {name} {version} and permanently delete its data directory (database files, logs, config). This cannot be undone.", vars)
      : item.kind === "package"
        ? tx("卸载 {name}：通过系统包管理器移除软件包 {packages}。", "Uninstall {name}: remove the package {packages} with the system package manager.", vars)
        : tx("卸载 {name} {version}：停止并移除服务、删除安装目录 {dir}。数据目录会保留。", "Uninstall {name} {version}: stop and remove its services and delete {dir}. Data is kept.", vars), { title: purge ? tx("确认卸载并删除数据", "Confirm uninstall and delete data") : tx("确认卸载", "Confirm uninstall"), confirmLabel: purge ? tx("卸载并删除数据", "Uninstall and delete data") : tx("卸载", "Uninstall"), destructive: true });
    if (!ok) return;
    try {
      const response = await v8Api.uninstallMarketApp(hostId, { appId: item.app, version: item.version, confirm: true, purge });
      const task = response.task as TaskRow | undefined;
      if (!task?.id) throw new Error(String(response.message || ""));
      toast(tx("已开始卸载", "Uninstall started"), `${item.name || item.app} ${item.version}`);
      onTask(String(task.id));
    } catch (failure) { toast(tx("卸载失败", "Uninstall failed"), errorMessage(failure, t)); }
    onReload();
  }
  if (error) return <p role="alert" className="text-sm text-destructive">{errorMessage(error, t)}</p>;
  if (loading && !items.length) return <p className="text-sm text-muted-foreground">{tx("正在读取…", "Loading…")}</p>;
  if (!items.length) return <p className="rounded-lg border border-dashed p-8 text-center text-sm text-muted-foreground">{tx("还没有通过面板安装的软件", "Nothing installed through the panel yet")}</p>;
  return (
    <div className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(320px,1fr))]">
      {confirmDialog}
      {items.map((item) => {
        const states = Object.entries(item.status || {});
        const running = states.length > 0 && states.every(([, state]) => state === "active");
        return <Card key={`${item.app}@${item.version}`}><CardContent className="space-y-2 p-4">
          <div className="flex items-center gap-3">
            <AppAvatar id={item.app} name={item.name || item.app} small />
            <div className="min-w-0 flex-1"><p className="truncate font-medium">{item.name || item.app} <span className="font-mono text-xs text-muted-foreground">{item.version}</span></p><p className="truncate text-xs text-muted-foreground" title={item.reported}>{item.reported}</p></div>
            {states.length > 0 && <Badge variant={running ? "success" : "warning"}>{running ? tx("运行中", "Running") : tx("未运行", "Stopped")}</Badge>}
          </div>
          <dl className="space-y-1 text-xs">
            <div className="flex gap-2"><dt className="w-14 shrink-0 text-muted-foreground">{tx("目录", "Path")}</dt><dd className="break-all font-mono">{item.kind === "package" ? item.packages : item.dir}</dd></div>
            {states.map(([unit, state]) => <div key={unit} className="flex gap-2"><dt className="w-14 shrink-0 text-muted-foreground">{tx("服务", "Service")}</dt><dd className="font-mono">{unit} · {state}</dd></div>)}
            {item.port && <div className="flex gap-2"><dt className="w-14 shrink-0 text-muted-foreground">{tx("端口", "Port")}</dt><dd className="font-mono">{item.port}</dd></div>}
            {item.installedAt && <div className="flex gap-2"><dt className="w-14 shrink-0 text-muted-foreground">{tx("安装于", "Installed")}</dt><dd>{formatTimestamp(item.installedAt)}</dd></div>}
          </dl>
          <div className="flex justify-end gap-2">{item.kind !== "package" && <Button size="sm" variant="ghost" className="text-destructive" onClick={() => void uninstall(item, true)} disabled={!isAdmin} disabledReason={!isAdmin ? tx("仅管理员可以卸载", "Only admins can uninstall") : undefined}>{tx("卸载并删除数据", "Uninstall + delete data")}</Button>}<Button size="sm" variant="outline" onClick={() => void uninstall(item)} disabled={!isAdmin} disabledReason={!isAdmin ? tx("仅管理员可以卸载", "Only admins can uninstall") : undefined}><Trash2 className="h-3.5 w-3.5" />{tx("卸载", "Uninstall")}</Button></div>
        </CardContent></Card>;
      })}
    </div>
  );
}

const resultLabels: Record<string, [string, string]> = {
  version: ["版本", "Version"], dir: ["安装目录", "Install path"], bin: ["可执行文件", "Binary"], data: ["数据目录", "Data"], service: ["服务", "Service"], status: ["服务状态", "Status"], port: ["端口", "Port"], url: ["访问地址", "URL"], config: ["配置文件", "Config"], logs: ["日志", "Logs"], secret: ["凭据文件", "Credentials"], connect: ["连接方式", "Connect"], env: ["环境变量", "Environment"], package: ["软件包", "Package"], packages: ["软件包", "Packages"], checksum: ["SHA 校验和", "Checksum"], verified: ["发布方校验", "Publisher verified"], source: ["下载源", "Source"], removed: ["已卸载", "Removed"], note: ["说明", "Note"],
};

const UNINSTALL_STAGES = ["preflight", "installing", "verifying_runtime"] as const;

// What each step does, in the words a user reads while it runs.
const STEP_TEXT: Record<string, { title: [string, string]; detail: [string, string] }> = {
  preflight: { title: ["检查系统环境", "Check the system"], detail: ["确认操作系统、glibc、内存和磁盘空间满足要求", "Confirm the OS, glibc, memory and disk space meet the requirements"] },
  resolving_dependencies: { title: ["准备依赖", "Prepare dependencies"], detail: ["安装编译或运行所需的系统软件包", "Install the system packages needed to build or run it"] },
  downloading: { title: ["下载软件", "Download"], detail: ["从官方源或国内镜像下载安装包，中断后自动续传", "Download from the official source or a mirror, resuming after interruptions"] },
  verifying_artifact: { title: ["校验文件", "Verify the download"], detail: ["核对 SHA-256 校验和或发布方签名，防止文件损坏或被篡改", "Check the SHA-256 checksum or publisher signature"] },
  installing: { title: ["安装文件", "Install files"], detail: ["解压到独立安装目录并创建命令链接，不影响系统自带版本", "Unpack into its own directory and link its commands, leaving system copies alone"] },
  configuring: { title: ["写入配置", "Configure"], detail: ["生成配置文件、数据目录和专用运行用户", "Create the config file, data directory and service user"] },
  starting: { title: ["启动服务", "Start the service"], detail: ["注册 systemd 服务并设为开机自启", "Register the systemd service and enable it at boot"] },
  health_check: { title: ["健康检查", "Health check"], detail: ["等待端口开始监听，确认服务能正常响应", "Wait for the port to listen and the service to respond"] },
  verifying_runtime: { title: ["核验版本", "Confirm the version"], detail: ["运行程序确认实际版本，并记录安装信息", "Run the program to confirm its version and record the install"] },
};
const UNINSTALL_STEP_TEXT: Record<string, { title: [string, string]; detail: [string, string] }> = {
  preflight: { title: ["检查安装记录", "Check the install record"], detail: ["确认该版本是通过软件市场安装的", "Confirm this version was installed from the market"] },
  installing: { title: ["停止并移除", "Stop and remove"], detail: ["停止服务、删除服务文件和安装目录，或通过包管理器卸载软件包", "Stop its services and delete them and the install directory, or remove the package"] },
  verifying_runtime: { title: ["完成清理", "Finish cleanup"], detail: ["删除安装记录并确认已卸载", "Delete the install record and confirm the removal"] },
};

type StepState = "done" | "current" | "failed" | "skipped" | "pending";
export type TaskStep = { id: string; state: StepState; lines: TaskRow[] };

// groupTaskSteps assigns each output line to the step it ran in (the runner
// logs a "stage" entry whenever the host script enters a step). Tasks from
// before those entries existed fall back to the task's current phase.
export function groupTaskSteps(logs: TaskRow[], operation: string, status: string, phase: string): { steps: TaskStep[]; intro: TaskRow[] } {
  const order: readonly string[] = operation === "uninstall" ? UNINSTALL_STAGES : STAGES;
  const lines: Record<string, TaskRow[]> = {};
  const intro: TaskRow[] = [];
  const seen = new Set<string>();
  let current = "";
  for (const entry of logs) {
    if (entry.stream === "stage") {
      current = String(entry.message || "");
      seen.add(current);
      continue;
    }
    if (entry.stream === "result" || entry.stream === "progress" || !String(entry.message || "").trim()) continue;
    if (current) (lines[current] ||= []).push(entry);
    else intro.push(entry);
  }
  const marked = seen.size > 0;
  const active = !status || status === "pending" || status === "running";
  const last = marked ? [...order].reverse().find((id) => seen.has(id)) || "" : phase;
  const lastIndex = order.indexOf(last);
  const steps = order.map((id, index): TaskStep => {
    let state: StepState = "pending";
    // A finished step that printed nothing did no work for this app (for
    // example "start the service" for a command-line package).
    const idle = marked && !(lines[id] || []).length && id !== "preflight" && id !== "verifying_runtime";
    if (status === "success") state = !marked || (seen.has(id) && !idle) ? "done" : "skipped";
    else if (index < lastIndex) state = !marked || seen.has(id) ? "done" : "skipped";
    else if (index === lastIndex) state = active ? "current" : status === "failed" || status === "cancelled" ? "failed" : "done";
    return { id, state, lines: lines[id] || [] };
  });
  return { steps, intro };
}

function LogLine({ entry }: { entry: TaskRow }) {
  const text = String(entry.message || "").replace(/^==> /, "").replace(/^ {4}/, "");
  return <span className={cn("block whitespace-pre-wrap break-all", entry.stream === "stderr" && "text-destructive", entry.stream === "warning" && "text-amber-700 dark:text-amber-400", entry.stream === "system" && "text-muted-foreground")}>{text}</span>;
}

function StepIcon({ state }: { state: StepState }) {
  if (state === "done") return <CheckCircle2 className="h-5 w-5 text-success" />;
  if (state === "current") return <Loader2 className="h-5 w-5 animate-spin text-primary" />;
  if (state === "failed") return <XCircle className="h-5 w-5 text-destructive" />;
  return <span className={cn("m-0.5 block h-4 w-4 rounded-full border-2", state === "skipped" ? "border-dashed border-muted-foreground/40" : "border-muted-foreground/30")} />;
}

function TaskSteps({ steps, intro, operation }: { steps: TaskStep[]; intro: TaskRow[]; operation: string }) {
  const { tx, language } = useI18n();
  const en = language === "en-US";
  const [open, setOpen] = useState<Record<string, boolean>>({});
  const text = operation === "uninstall" ? UNINSTALL_STEP_TEXT : STEP_TEXT;
  return (
    <div className="space-y-3">
      {intro.length > 0 && <div className="text-xs text-muted-foreground">{intro.map((entry, index) => <LogLine key={index} entry={entry} />)}</div>}
      <ol>
        {steps.map((step, index) => {
          const { title, detail } = text[step.id] || { title: [step.id, step.id], detail: ["", ""] };
          const expanded = open[step.id] ?? (step.state === "current" || step.state === "failed");
          const quiet = step.state === "pending" || step.state === "skipped";
          return (
            <li key={step.id} className="flex gap-3">
              <div className="flex flex-col items-center">
                <StepIcon state={step.state} />
                {index < steps.length - 1 && <span className={cn("my-1 w-px flex-1", step.state === "done" ? "bg-success/40" : "bg-border")} />}
              </div>
              <div className="min-w-0 flex-1 pb-4">
                <button type="button" disabled={!step.lines.length} onClick={() => setOpen((value) => ({ ...value, [step.id]: !expanded }))} className="flex w-full items-start justify-between gap-3 text-left disabled:cursor-default">
                  <span className="min-w-0">
                    <span className={cn("block text-sm font-medium", quiet && "text-muted-foreground")}>{en ? title[1] : title[0]}{step.state === "skipped" && <span className="ml-2 text-xs font-normal">{tx("（无需此步骤）", "(not needed)")}</span>}</span>
                    <span className="block text-xs text-muted-foreground">{en ? detail[1] : detail[0]}</span>
                  </span>
                  {step.lines.length > 0 && <span className="shrink-0 pt-0.5 text-xs text-muted-foreground">{expanded ? tx("收起", "Hide") : tx("{count} 行输出", "{count} lines", { count: step.lines.length })}</span>}
                </button>
                {expanded && step.lines.length > 0 && (
                  <div ref={(node) => { if (node && step.state === "current") node.scrollTop = node.scrollHeight; }} className="mt-2 max-h-56 overflow-auto rounded-md border bg-muted/40 p-2 font-mono text-[12px] leading-5">
                    {step.lines.map((entry, line) => <LogLine key={line} entry={entry} />)}
                  </div>
                )}
              </div>
            </li>
          );
        })}
      </ol>
    </div>
  );
}

export function MarketTaskView({ taskId, onDone }: { taskId: string; onDone?: () => void }) {
  const { t, tx, language } = useI18n();
  const [logs, setLogs] = useState<TaskRow[]>([]);
  const cursor = useRef(0);
  const consoleRef = useRef<HTMLDivElement>(null);
  const [showAll, setShowAll] = useState(false);
  const task = useV8Query(`market-task:${taskId}`, (signal) => v8Api.getSoftwareTask(taskId, { signal }), [taskId]);
  const value = (task.data?.task || {}) as TaskRow;
  const active = value.status === "pending" || value.status === "running" || !value.status;
  const finished = useRef(false);
  useEffect(() => {
    let stop = false;
    async function pull() {
      try {
        for (let page = 0; page < 6; page++) {
          const response = await v8Api.getSoftwareTaskLogs(taskId, { query: { after: cursor.current, limit: 500 } });
          const entries = (response.logs || []) as TaskRow[];
          if (!entries.length) break;
          cursor.current = Math.max(cursor.current, ...entries.map((entry) => Number(entry.sequence || 0)));
          if (!stop) setLogs((current) => [...current, ...entries].slice(-3000));
          if (entries.length < 500) break;
        }
      } catch { /* next tick retries */ }
    }
    void pull();
    const timer = window.setInterval(() => { void pull(); task.reload(); }, 2000);
    return () => { stop = true; window.clearInterval(timer); };
  }, [taskId]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!active && value.status && !finished.current) { finished.current = true; onDone?.(); }
  }, [active, value.status, onDone]);
  useEffect(() => {
    const node = consoleRef.current;
    if (node && node.scrollHeight - node.scrollTop - node.clientHeight < 120) node.scrollTop = node.scrollHeight;
  }, [logs.length, showAll]);
  const results = parseResults(logs);
  const progress = value.status === "success" ? 100 : Number(value.progress || 0);
  const { steps, intro } = groupTaskSteps(logs, String(value.operation || "install"), String(value.status || ""), String(value.phase || ""));
  const en = language === "en-US";
  const visibleResults = results.filter((item) => !["noteEn", "note"].includes(item.key));
  const note = results.find((item) => item.key === (en ? "noteEn" : "note"))?.value;
  return (
    <Card className="overflow-hidden">
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <AppAvatar id={String(value.softwareId || "").slice(7)} name={String(value.softwareId || "").slice(7) || "?"} small />
          <p className="font-medium">{String(value.softwareId || "").slice(7)} {String(value.version || "")}</p>
          <Badge variant={value.status === "success" ? "success" : value.status === "failed" ? "danger" : "default"}>{value.status === "success" ? tx("完成", "Done") : value.status === "failed" ? tx("失败", "Failed") : value.status === "cancelled" ? tx("已取消", "Cancelled") : tx("进行中", "Running")}</Badge>
          <span className="text-xs text-muted-foreground">{String(value.hostName || "")}</span>
          {active && Boolean(value.status) && <Button size="sm" variant="outline" className="ml-auto" onClick={() => void v8Api.cancelSoftwareTask(taskId).then(() => task.reload())}>{tx("取消", "Cancel")}</Button>}
        </div>
        <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className={cn("h-full transition-all duration-500", value.status === "failed" ? "bg-destructive" : "bg-primary")} style={{ width: `${Math.max(3, progress)}%` }} /></div>
        <TaskSteps steps={steps} intro={intro} operation={String(value.operation || "install")} />
        {(value.status === "failed" || value.status === "cancelled") && <p role="alert" className="break-words rounded-md border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{String(value.errorMessage || value.message || "")}</p>}
        {visibleResults.length > 0 && <div className="rounded-lg border border-success/30 bg-success/5 p-3">
          <p className="mb-2 flex items-center gap-2 text-sm font-medium text-success"><CheckCircle2 className="h-4 w-4" />{value.operation === "uninstall" ? tx("卸载结果", "Uninstall result") : tx("安装结果", "Install result")}</p>
          <dl className="grid gap-x-6 gap-y-1.5 text-xs sm:grid-cols-2">
            {visibleResults.map((item) => <div key={item.key} className="min-w-0"><dt className="text-muted-foreground">{resultLabels[item.key] ? (en ? resultLabels[item.key][1] : resultLabels[item.key][0]) : item.key}</dt>
              <dd className="break-all font-mono">{item.key === "url" ? <a className="text-primary underline" href={item.value} target="_blank" rel="noreferrer">{item.value}</a> : item.key === "checksum" ? item.value.slice(0, 24) + "…" : item.value}</dd></div>)}
          </dl>
          {note && <p className="mt-2 text-xs text-muted-foreground">{note}</p>}
        </div>}
        <div>
          <button type="button" className="text-xs text-muted-foreground underline-offset-2 hover:underline" onClick={() => setShowAll((value) => !value)}>{showAll ? tx("收起完整输出", "Hide full output") : tx("查看完整输出", "Show full output")}</button>
          {showAll && <div ref={consoleRef} tabIndex={0} aria-label={tx("完整输出", "Full output")} className="mt-2 max-h-[420px] overflow-auto rounded-lg border bg-muted/40 p-3 font-mono text-[12px] leading-5">
            {logs.filter((entry) => entry.stream !== "result" && entry.stream !== "progress" && entry.stream !== "stage").map((entry, index) => <LogLine key={index} entry={entry} />)}
          </div>}
        </div>
      </CardContent>
    </Card>
  );
}
