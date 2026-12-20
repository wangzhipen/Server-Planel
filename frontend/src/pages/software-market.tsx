import { ErrorNotice } from "@/components/error-notice";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import "@/i18n/pages/market-next";
import { ManualChapterButton } from "@/components/manual-chapter-button";
import { useEffect, useMemo, useRef, useState } from "react";
import { useRemembered } from "@/lib/remembered";
import { Activity, Archive, Bot, CheckCircle2, Cloud, Code2, Container, Database, ExternalLink, FolderOpen, GitBranch, Globe, HardDrive, Layers, Loader2, MessageSquare, Network, Package, Radio, RefreshCw, Search, ShieldCheck, Terminal, Trash2, Wrench, Zap, type LucideIcon } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage, toAppError } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { AppAvatar } from "@/pages/market-avatar";
import { MarketInstallDialog } from "@/pages/market-install-dialog";
import { MarketSourceMonitor, type MarketSourcesData } from "@/pages/market-source-monitor";
import { MarketTaskView } from "@/pages/market-task-view";
import { MarketVersionRepo } from "@/pages/market-version-repo";
import { appUrl, inScope, kindLabel, statusText, statusVariant, type AppCheck, type Category, type Check, type Installed, type MarketApp, type MarketScope, type TaskRow } from "@/pages/market-types";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Skeleton } from "@/components/ui/skeleton";
import "@/i18n/pages/software-market";
import "@/i18n/pages/market-enhancements";

export { appInitials, appTone } from "@/pages/market-avatar";
export { groupTaskSteps, MarketTaskView, parseResults, type TaskStep } from "@/pages/market-task-view";
export type { MarketApp } from "@/pages/market-types";

const icons: Record<string, LucideIcon> = { docker: Container, stack: Layers, cloud: Cloud, language: Code2, web: Globe, database: Database, cache: Zap, mq: MessageSquare, search: Search, monitoring: Activity, devops: GitBranch, storage: HardDrive, network: Network, security: ShieldCheck, tools: Wrench, site: Globe, db: Database, dev: GitBranch, monitor: Activity, tool: Wrench, ai: Bot, media: FolderOpen };

export function SoftwareMarket({ hostId, ready, isAdmin, scope = "all" }: { hostId?: string; ready: boolean; isAdmin: boolean; scope?: MarketScope }) {
  const { t, language } = useI18n();
  const en = language === "en-US";
  const [tab, setTab] = useRemembered("market.tab", "market");
  const [query, setQuery] = useRemembered("market.query", "");
  const [category, setCategory] = useRemembered("market.category", "all");
  const [onlyInstallable, setOnlyInstallable] = useRemembered("market.installable", false);
  const [selected, setSelected] = useState<MarketApp | null>(null);
  const [selectedPreset, setSelectedPreset] = useState<{ lineId?: string; version?: string }>({});
  const [watchTask, setWatchTask] = useState("");
  useEffect(() => { setCategory("all"); }, [scope]);
  const catalog = useV8Query("market-catalog", (signal) => v8Api.listMarketCatalog({ signal }), [], { staleWhileRevalidate: true });
  const sources = useV8Query(
    `market-sources:${hostId || "none"}`,
    (signal) => v8Api.listMarketSources({ signal, query: hostId ? { hostId } : undefined }),
    [hostId],
    { staleWhileRevalidate: true },
  );
  const check = useV8Query(`market-check:${hostId || "none"}`, (signal) => v8Api.checkMarketHost(hostId || "", { signal }), [hostId], { enabled: Boolean(hostId && ready) });
  const installed = useV8Query(`market-installed:${hostId || "none"}`, (signal) => v8Api.listMarketInstalled(hostId || "", { signal }), [hostId], { enabled: Boolean(hostId && ready) });
  const tasks = useV8Query(`market-tasks:${hostId || "none"}`, (signal) => v8Api.listSoftwareTasks({ signal, query: { hostId: hostId || "", limit: 50 } }), [hostId], { enabled: Boolean(hostId && ready) });
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const host = hosts.data?.hosts.find((item) => item.id === hostId);
  const refreshing = Boolean(catalog.data?.refreshing);
  useEffect(() => {
    if (!refreshing) return;
    const timer = window.setTimeout(() => catalog.reload(), 5000);
    return () => window.clearTimeout(timer);
  }, [refreshing, catalog]);
  // A lab VM or laptop Agent drops off now and then: while it is away the
  // page keeps asking, and fills in once it is back.
  const agentAway = Boolean(check.error && toAppError(check.error).code === "HOST_OFFLINE");
  const reloadHost = useRef(() => {});
  reloadHost.current = () => { check.reload(); installed.reload(); };
  useEffect(() => {
    if (!agentAway) return;
    const timer = window.setInterval(() => reloadHost.current(), 15000);
    return () => window.clearInterval(timer);
  }, [agentAway]);

  const allApps = (catalog.data?.apps || []) as unknown as MarketApp[];
  const apps = allApps.filter((app) => inScope(app.category, scope));
  const dockerGroups = ((catalog.data as { dockerGroups?: Category[] } | undefined)?.dockerGroups || []);
  const categories = scope === "docker" ? dockerGroups : ((catalog.data?.categories || []) as unknown as Category[]).filter((item) => inScope(item.id, scope));
  const groupOf = (app: MarketApp) => scope === "docker" ? app.tags || [] : [app.category];
  const checkData = (check.data?.check || undefined) as unknown as Check | undefined;
  const checks = useMemo(() => new Map((checkData?.apps || []).map((item) => [item.id, item])), [checkData]);
  const installedItems = ((installed.data?.installed || []) as unknown as Installed[]).filter((item) => inScope(item.category || allApps.find((app) => app.id === item.app)?.category || "", scope));
  const detected = useMemo(() => {
    const managed = new Set(installedItems.map((item) => item.app));
    return (checkData?.apps || []).filter((item) => item.system?.length && !managed.has(item.id) && apps.some((app) => app.id === item.id)).map((item) => ({ app: apps.find((entry) => entry.id === item.id), id: item.id, versions: item.system || [] }));
  }, [checkData, installedItems, apps]);
  const marketTasks = ((tasks.data?.tasks || []) as TaskRow[]).filter((item) => {
    const id = String(item.softwareId || "");
    if (!id.startsWith("market:")) return false;
    const app = allApps.find((entry) => entry.id === id.slice(7));
    return !app || inScope(app.category, scope);
  });

  const visible = apps.filter((app) => {
    if (category !== "all" && !groupOf(app).includes(category)) return false;
    const status = checks.get(app.id)?.status;
    if (onlyInstallable && status === "blocked") return false;
    const text = `${app.id} ${app.name} ${app.summary} ${app.summaryEn} ${(app.images || []).join(" ")}`.toLowerCase();
    return !query.trim() || text.includes(query.trim().toLowerCase());
  });
  const counts = new Map<string, number>();
  for (const app of apps) for (const group of groupOf(app)) counts.set(group, (counts.get(group) || 0) + 1);
  const statusCounts = { ok: 0, warn: 0, deps: 0, blocked: 0 };
  for (const app of apps) { const status = checks.get(app.id)?.status; if (status) statusCounts[status] += 1; }

  function openTask(taskId: string) {
    setWatchTask(taskId);
    setTab("tasks");
    tasks.reload();
  }
  async function recheck() {
    await v8Api.checkMarketHost(hostId || "", { query: { refresh: "1" } }).catch(() => undefined);
    check.reload();
    installed.reload();
  }
  async function refreshSources(force = false) {
    if (force) {
      await v8Api.listMarketSources({ query: { refresh: "1", ...(hostId ? { hostId } : {}) } }).catch(() => undefined);
    }
    sources.reload();
  }
  const sourceData = sources.data as unknown as MarketSourcesData | undefined;
  const sourceSummary = sourceData?.summary;
  const versionLineCount = useMemo(() => apps.reduce((sum, app) => sum + (app.lines?.filter((line) => line.versions?.length).length || 0), 0), [apps]);
  const searchHint = scope === "docker" ? t("softwareMarket.searchAppsOrImages") : scope === "stacks" ? t("softwareMarket.searchLnmpKubernetes") : t("softwareMarket.searchAppsLanguagesMiddleware");

  return (
    <div className="space-y-4">
      <HostFactsCard check={checkData} loading={check.loading || check.refreshing} error={check.error} onRefresh={() => void recheck()} statusCounts={statusCounts} scope={scope} />
      <Tabs value={tab} onValueChange={setTab}>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <TabsList className="no-scrollbar max-w-full overflow-x-auto">
            <TabsTrigger value="market"><Package className="h-4 w-4" />{scope === "docker" ? t("softwareMarket.apps") : scope === "stacks" ? t("softwareMarket.stacks") : t("softwareMarket.market")} <span className="text-xs text-muted-foreground">{apps.length}</span></TabsTrigger>
            <TabsTrigger value="versions"><Archive className="h-4 w-4" />{t("marketExt.tabVersions")} <span className="text-xs text-muted-foreground">{versionLineCount}</span></TabsTrigger>
            <TabsTrigger value="sources"><Radio className="h-4 w-4" />{t("marketExt.tabSources")} {sourceSummary ? <span className={cn("text-xs", sourceSummary.unreachable > 0 ? "text-warning" : "text-success")}>{sourceSummary.ok + sourceSummary.slow}/{sourceSummary.total}</span> : null}</TabsTrigger>
            <TabsTrigger value="installed"><CheckCircle2 className="h-4 w-4" />{t("softwareMarket.installed")} <span className="text-xs text-muted-foreground">{installedItems.length + detected.length}</span></TabsTrigger>
            <TabsTrigger value="tasks"><Terminal className="h-4 w-4" />{t("softwareMarket.jobs")} <span className="text-xs text-muted-foreground">{marketTasks.length}</span></TabsTrigger>
          </TabsList>
          <div className="flex items-center gap-2">
            <PlainButton
              type="button"
              onClick={() => setTab("sources")}
              className="inline-flex items-center gap-1.5 rounded-full border bg-card px-2.5 py-1 text-micro text-muted-foreground transition-colors hover:border-primary/40 hover:text-foreground"
            >
              <span className={cn("h-2 w-2 rounded-full", !sourceSummary ? "animate-pulse bg-muted-foreground/50" : sourceSummary.unreachable === 0 ? "bg-success" : sourceSummary.ok + sourceSummary.slow > 0 ? "bg-warning" : "bg-destructive")} />
              {sourceSummary
                ? t("marketExt.sourcesPill", { ok: sourceSummary.ok + sourceSummary.slow, total: sourceSummary.total })
                : t("marketExt.sourcesPillChecking")}
            </PlainButton>
            <p className="hidden text-xs text-muted-foreground sm:block">
              {refreshing ? <span className="inline-flex items-center gap-1"><Loader2 className="h-3 w-3 animate-spin" />{t("softwareMarket.fetchingCurrentVersionsFrom")}</span> : catalog.data?.updatedAt ? t("softwareMarket.versionsUpdated", { time: formatTimestamp(catalog.data.updatedAt) }) : null}
            </p>
          </div>
        </div>

        <TabsContent value="market" className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-[200px] flex-1">
              <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <Input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={searchHint} aria-label={t("softwareMarket.search")} className="h-10 w-full rounded-lg border bg-background pl-9 pr-3 text-sm outline-none focus:ring-2 focus:ring-ring" />
            </div>
            <label className="flex shrink-0 items-center gap-2 whitespace-nowrap text-sm"><Checkbox checked={onlyInstallable} onChange={(event) => setOnlyInstallable(event.target.checked)} />{t("softwareMarket.hideBlocked")}</label>
            {scope !== "docker" && <ManualChapterButton doc="software-compat" label={t("marketNext.matrix")} />}
          </div>
          {categories.length > 1 && <TabBar aria-label={t("softwareMarket.categories")} className="sm:flex-wrap">
            {[{ id: "all", zh: "全部", en: "All" }, ...categories].map((item) => {
              const Icon = icons[item.id] || Package;
              const active = category === item.id;
              return <TabBarItem key={item.id} active={active} onClick={() => setCategory(item.id)}>
                {item.id !== "all" && <Icon className="h-3.5 w-3.5" />}{en ? item.en : item.zh}<span className={cn("text-micro", active ? "opacity-80" : "text-muted-foreground")}>{item.id === "all" ? apps.length : counts.get(item.id) || 0}</span>
              </TabBarItem>;
            })}
          </TabBar>}
          {catalog.error && <ErrorNotice error={catalog.error} onRetry={catalog.reload} compact />}
          <div className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(min(100%,270px),1fr))]">
            {visible.map((app) => <AppCard key={app.id} app={app} apps={allApps} check={checks.get(app.id)} checking={!checkData && (check.loading || check.refreshing)} onOpen={() => { setSelectedPreset({}); setSelected(app); }} />)}
          </div>
          {!visible.length && !catalog.loading && <p className="rounded-lg border border-dashed p-8 text-center text-sm text-muted-foreground">{t("softwareMarket.noMatchingApps")}</p>}
        </TabsContent>

        <TabsContent value="versions" className="space-y-4">
          <MarketVersionRepo
            apps={apps}
            categories={categories}
            checks={checks}
            onSelectVersion={(app, lineId, version) => {
              setSelectedPreset({ lineId, version });
              setSelected(app);
            }}
          />
        </TabsContent>

        <TabsContent value="sources" className="space-y-4">
          <MarketSourceMonitor
            hostId={hostId}
            data={sourceData}
            loading={sources.loading || sources.refreshing}
            error={sources.error}
            onRefresh={refreshSources}
          />
        </TabsContent>

        <TabsContent value="installed" className="space-y-4">
          {detected.length > 0 && <Card><CardContent className="space-y-2 p-4">
            <div><p className="text-sm font-medium">{t("softwareMarket.alreadyOnTheServer", { n: detected.length })}</p><p className="text-xs text-muted-foreground">{t("softwareMarket.installedOutsideThePanel")}</p></div>
            <div className="flex flex-wrap gap-2">{detected.map((item) => <span key={item.id} className="inline-flex items-center gap-2 rounded-lg border px-2.5 py-1.5 text-sm"><AppAvatar id={item.id} name={item.app?.name || item.id} small />{item.app?.name || item.id}<span className="font-mono text-xs text-muted-foreground">{item.versions.join(", ")}</span></span>)}</div>
          </CardContent></Card>}
          <InstalledList items={installedItems} apps={allApps} loading={installed.loading} error={installed.error} hostId={hostId} hostAddress={host?.address} isAdmin={isAdmin} onTask={openTask} onReload={installed.reload} />
        </TabsContent>

        <TabsContent value="tasks" className="space-y-3">
          {watchTask && <MarketTaskView key={watchTask} taskId={watchTask} onDone={() => { installed.reload(); check.reload(); tasks.reload(); }} />}
          <Card><CardContent className="divide-y p-0">
            {marketTasks.map((item) => {
              const id = String(item.id);
              const app = allApps.find((entry) => `market:${entry.id}` === item.softwareId);
              return <PlainButton key={id} type="button" onClick={() => setWatchTask(id)} className={cn("flex w-full items-center gap-3 px-4 py-3 text-left text-sm hover:bg-muted/50", watchTask === id && "bg-muted/60")}>
                <AppAvatar id={String(item.softwareId).slice(7)} name={app?.name || String(item.softwareId).slice(7)} small />
                <span className="min-w-0 flex-1"><span className="font-medium">{app?.name || String(item.softwareId).slice(7)} {String(item.version)}</span><span className="block truncate text-xs text-muted-foreground">{String(item.message || item.errorMessage || item.phase || "")}</span></span>
                <Badge variant={item.status === "success" ? "success" : item.status === "failed" ? "danger" : item.status === "running" ? "default" : "secondary"}>{item.operation === "uninstall" ? t("softwareMarket.uninstall") : t("softwareMarket.install")} · {statusLabel(String(item.status), t)}</Badge>
                <span className="hidden text-xs text-muted-foreground sm:block">{formatTimestamp(item.createdAt)}</span>
              </PlainButton>;
            })}
            {!marketTasks.length && <p className="p-6 text-center text-sm text-muted-foreground">{t("softwareMarket.noJobsYet")}</p>}
          </CardContent></Card>
        </TabsContent>
      </Tabs>
      {selected && (
        <MarketInstallDialog
          key={`${selected.id}:${selectedPreset.lineId || ""}:${selectedPreset.version || ""}`}
          app={selected}
          apps={allApps}
          check={checks.get(selected.id)}
          facts={checkData?.facts}
          hostId={hostId}
          hostName={host?.name || host?.address}
          isAdmin={isAdmin}
          ready={ready && Boolean(checkData)}
          initialLineId={selectedPreset.lineId}
          initialVersion={selectedPreset.version}
          onClose={() => { setSelected(null); setSelectedPreset({}); }}
          onStarted={(taskId) => { setSelected(null); setSelectedPreset({}); openTask(taskId); }}
          onTaskDone={() => { installed.reload(); check.reload(); tasks.reload(); }}
          onRecheck={recheck}
        />
      )}
    </div>
  );
}

// A host behind a firewall can fail to reach dozens of mirrors; the count
// and the first few say enough, the rest open on demand.
function UnreachableSources({ hosts }: { hosts: string[] }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const shown = open ? hosts : hosts.slice(0, 3);
  return (
    <p className="text-xs text-warning">
      {t("marketNext.unreachable", { count: String(hosts.length), hosts: shown.join(", ") })}
      {hosts.length > shown.length && <>{"… "}<PlainButton type="button" className="font-medium underline-offset-2 hover:underline" onClick={() => setOpen(true)}>{t("marketNext.showAll")}</PlainButton></>}
    </p>
  );
}

function HostFactsCard({ check, loading, error, onRefresh, statusCounts, scope }: { check?: Check; loading: boolean; error?: unknown; onRefresh: () => void; statusCounts: { ok: number; warn: number; deps: number; blocked: number }; scope: MarketScope }) {
  const { t } = useI18n();
  const f = check?.facts;
  const unreachable = Object.entries(f?.network || {}).filter(([, ok]) => !ok).map(([host]) => host);
  const items: Array<[string, string]> = f ? [
    [t("softwareMarket.os"), f.osPretty || f.osId || "—"],
    [t("softwareMarket.archCpu"), `${f.arch || "?"} · ${f.cpus || "?"} ${t("softwareMarket.cores")}`],
    [t("softwareMarket.memory"), `${f.memAvailMb ?? "?"} / ${f.memTotalMb ?? "?"} MB`],
    [t("softwareMarket.freeDisk"), `${f.diskFreeMb ?? "?"} MB`],
    ...(scope === "docker" || scope === "stacks" || scope === "all" ? [["Docker", f.docker ? `${f.docker}${f.compose ? ` · Compose ${f.compose}` : t("softwareMarket.noCompose")}${f.dockerRunning === false ? t("softwareMarket.stopped") : ""}` : t("softwareMarket.notInstalled")] as [string, string]] : []),
    ...(scope === "stacks" ? [["Kubernetes", f.k3s ? `K3s ${f.k3s}` : t("softwareMarket.notInstalled")] as [string, string]] : []),
    ...(scope !== "docker" ? [
      [t("softwareMarket.kernel"), f.kernel || "—"] as [string, string],
      ["libc", f.libc === "musl" ? "musl" : `glibc ${f.glibc || "?"}`] as [string, string],
      ["Java", [f.java ? `${t("softwareMarket.system")} ${f.java}` : "", ...(f.marketJava || []).map((v) => `JDK ${v}`)].filter(Boolean).join(", ") || t("softwareMarket.none")] as [string, string],
    ] : []),
  ] : [];
  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <ShieldCheck className="h-4 w-4 text-primary" />
          <p className="text-sm font-semibold">{t("softwareMarket.hostReadiness")}</p>
          {check && <Badge variant="secondary">{check.mode === "agent" ? t("softwareMarket.agentBroker") : f?.root ? "SSH · root" : f?.sudo ? "SSH · sudo" : t("softwareMarket.sshNoRoot")}</Badge>}
          {check && <span className="text-xs text-muted-foreground">{t("softwareMarket.checked", { time: formatTimestamp(check.checkedAt) })}</span>}
          <span className="ml-auto flex flex-wrap items-center gap-1.5 text-xs">
            {check && <><Badge variant="success">{t("softwareMarket.ready", { n: statusCounts.ok + statusCounts.warn })}</Badge>{statusCounts.deps > 0 && <Badge variant="warning">{t("softwareMarket.needsDeps", { n: statusCounts.deps })}</Badge>}<Badge variant="danger">{t("softwareMarket.blocked", { n: statusCounts.blocked })}</Badge></>}
            <Button size="sm" variant="outline" onClick={onRefresh} loading={loading}><RefreshCw className="h-3.5 w-3.5" />{t("softwareMarket.reCheck")}</Button>
          </span>
        </div>
        {Boolean(error) && <p role="alert" className="text-sm text-destructive">{errorMessage(error, t)}</p>}
        {/* While the first check runs, hold the space its result takes, so the
            app list below does not jump down when it arrives. */}
        {!check && !error && loading && <div aria-hidden="true" className="grid grid-cols-2 gap-x-6 gap-y-2 lg:grid-cols-4">{Array.from({ length: 6 }, (_, index) => <div key={index} className="space-y-1"><Skeleton className="h-3 w-12" /><Skeleton className="h-4 w-28" /></div>)}</div>}
        {!check && !error && <p className="text-sm text-muted-foreground">{loading ? t("softwareMarket.checkingTheHostS") : t("softwareMarket.pickAHostTo")}</p>}
        {f && <dl className="grid grid-cols-2 gap-x-6 gap-y-2 text-xs lg:grid-cols-4">
          {items.map(([label, value]) => <div key={label} className="min-w-0"><dt className="text-muted-foreground">{label}</dt><dd className="truncate font-medium" title={value}>{value}</dd></div>)}
        </dl>}
        {check?.mode === "agent" && f && (f.probe || 0) < 2 && <p className="rounded-md border border-warning/40 bg-warning/5 p-2 text-xs">{t("softwareMarket.thisHostSAgent")}</p>}
        {unreachable.length > 0 && <UnreachableSources hosts={unreachable} />}
      </CardContent>
    </Card>
  );
}

function AppCard({ app, apps, check, checking, onOpen }: { app: MarketApp; apps: MarketApp[]; check?: AppCheck; checking: boolean; onOpen: () => void }) {
  const { t, language } = useI18n();
  const lines = app.lines.filter((line) => line.versions?.length);
  const status = check?.status;
  const text = status ? statusText(status) : checking ? t("softwareMarket.checking") : "";
  const blockedReason = status === "blocked" ? check?.lines.flatMap((line) => line.reasons).find((reason) => reason.level === "block") : undefined;
  return (
    <PlainButton type="button" onClick={onOpen} className="group flex h-full flex-col gap-3 rounded-xl border bg-card p-4 text-left transition-all hover:-translate-y-0.5 hover:border-primary/40 hover:shadow-elev2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
      <div className="flex items-start gap-3">
        <AppAvatar id={app.id} name={app.name} />
        <div className="min-w-0 flex-1">
          <p className="truncate font-semibold">{app.name}</p>
          <p className="truncate text-micro text-muted-foreground">{kindLabel(app.kind)}{app.kind === "compose" ? ` · ${app.lines[0]?.id}` : app.kind !== "package" && app.kind !== "stack" ? ` · ${t("softwareMarket.versions", { n: lines.length })}` : ""}</p>
        </div>
        {check?.installed?.length ? <Badge variant="success" title={check.installed.join(", ")}><CheckCircle2 className="h-3 w-3" />{t("softwareMarket.installed2")}</Badge> : null}
      </div>
      <p className="line-clamp-2 min-h-[2.5rem] text-xs text-muted-foreground">{language === "en-US" ? app.summaryEn : app.summary}</p>
      {app.components?.length ? <div className="flex flex-wrap gap-1">{app.components.map((item) => <span key={item.app} className="rounded-md bg-muted px-1.5 py-0.5 text-micro font-medium">{apps.find((entry) => entry.id === item.app)?.name || item.app} {item.line}</span>)}</div> : null}
      {blockedReason && <p className="line-clamp-1 text-micro text-destructive/90" title={language === "en-US" ? blockedReason.en : blockedReason.zh}>{language === "en-US" ? blockedReason.en : blockedReason.zh}</p>}
      <div className="mt-auto flex flex-wrap items-center gap-1">
        {app.kind !== "package" && app.kind !== "compose" && app.kind !== "stack" && lines.slice(-4).map((line) => {
          const lineStatus = check?.lines.find((item) => item.line === line.id)?.status;
          return <span key={line.id} className={cn("rounded-md border px-1.5 py-0.5 text-micro font-medium", lineStatus === "ok" ? "border-success/30 text-success" : lineStatus === "warn" || lineStatus === "deps" ? "border-warning/40 text-warning" : lineStatus === "blocked" ? "border-destructive/30 text-destructive/80 line-through decoration-1" : "text-muted-foreground")}>{line.label && !/[一-鿿]/.test(line.label) ? line.label : line.id}</span>;
        })}
        {app.kind === "compose" && app.ports?.length ? <span className="rounded-md border px-1.5 py-0.5 text-micro text-muted-foreground">{t("softwareMarket.port", { p: app.ports[0] })}</span> : null}
        {text && <Badge className="ml-auto" variant={statusVariant(status)}>{text}</Badge>}
      </div>
    </PlainButton>
  );
}

function InstalledList({ items, apps, loading, error, hostId, hostAddress, isAdmin, onTask, onReload }: { items: Installed[]; apps: MarketApp[]; loading: boolean; error?: unknown; hostId?: string; hostAddress?: string; isAdmin: boolean; onTask: (id: string) => void; onReload: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  async function uninstall(item: Installed, purge = false) {
    if (!hostId) return;
    const vars = { name: item.name || item.app, version: item.version, dir: item.dir, packages: item.packages || item.app };
    const ok = await confirm(purge
      ? item.kind === "compose"
        ? t("softwareMarket.removeSContainersAnd", vars)
        : t("softwareMarket.uninstallAndPermanentlyDelete", vars)
      : item.kind === "package"
        ? t("softwareMarket.uninstallRemoveThePackage", vars)
        : item.kind === "compose"
          ? t("softwareMarket.stopAndRemoveS", vars)
          : item.kind === "stack"
            ? t("softwareMarket.removeSSiteAnd", vars)
            : t("softwareMarket.uninstallStopAndRemove", vars), { title: purge ? t("softwareMarket.confirmUninstallAndDelete") : t("softwareMarket.confirmUninstall"), confirmLabel: purge ? t("softwareMarket.uninstallAndDeleteData") : t("softwareMarket.uninstall"), destructive: true });
    if (!ok) return;
    try {
      const response = await v8Api.uninstallMarketApp(hostId, { appId: item.app, version: item.version, confirm: true, purge });
      const task = response.task as TaskRow | undefined;
      if (!task?.id) throw new Error(String(response.message || ""));
      toast(t("softwareMarket.uninstallStarted"), `${item.name || item.app} ${item.version}`);
      onTask(String(task.id));
    } catch (failure) { toast(t("softwareMarket.uninstallFailed"), errorMessage(failure, t)); }
    onReload();
  }
  if (error) return <p role="alert" className="text-sm text-destructive">{errorMessage(error, t)}</p>;
  if (loading && !items.length) return <p className="text-sm text-muted-foreground">{t("softwareMarket.loading")}</p>;
  if (!items.length) return <p className="rounded-lg border border-dashed p-8 text-center text-sm text-muted-foreground">{t("softwareMarket.nothingInstalledThroughThe")}</p>;
  return (
    <div className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(min(100%,320px),1fr))]">
      {confirmDialog}
      {items.map((item) => {
        const entry = apps.find((app) => app.id === item.app);
        const states = Object.entries(item.status || {});
        const running = states.length > 0 && states.every(([, state]) => state === "active");
        const url = entry?.web ? appUrl(hostAddress, item.port, entry.urlPath || "") : "";
        const dataDir = item.kind === "compose" ? `/opt/server-panel/data/${item.app}/${item.line}` : item.kind === "stack" ? item.dir : "";
        return <Card key={`${item.app}@${item.version}`}><CardContent className="space-y-2 p-4">
          <div className="flex items-center gap-3">
            <AppAvatar id={item.app} name={item.name || item.app} small />
            <div className="min-w-0 flex-1"><p className="truncate font-medium">{item.name || item.app} <span className="font-mono text-xs text-muted-foreground">{item.version}</span></p><p className="truncate text-xs text-muted-foreground" title={item.reported}>{item.kind === "compose" ? t("softwareMarket.dockerContainers") : item.reported}</p></div>
            {states.length > 0 && <Badge variant={running ? "success" : "warning"}>{running ? t("softwareMarket.running") : t("softwareMarket.stopped2")}</Badge>}
          </div>
          <dl className="space-y-1 text-xs">
            <div className="flex gap-2"><dt className="w-14 shrink-0 text-muted-foreground">{item.kind === "stack" ? t("softwareMarket.site") : t("softwareMarket.path")}</dt><dd className="break-all font-mono">{item.kind === "package" ? item.packages : item.dir}</dd></div>
            {item.kind === "stack" && item.reported && <div className="flex gap-2"><dt className="w-14 shrink-0 text-muted-foreground">{t("softwareMarket.parts")}</dt><dd className="break-all">{item.reported}</dd></div>}
            {states.map(([unit, state]) => <div key={unit} className="flex gap-2"><dt className="w-14 shrink-0 text-muted-foreground">{item.kind === "compose" ? t("softwareMarket.container") : t("softwareMarket.service")}</dt><dd className="truncate font-mono">{unit} · {state}</dd></div>)}
            {item.port && <div className="flex gap-2"><dt className="w-14 shrink-0 text-muted-foreground">{t("softwareMarket.port2")}</dt><dd className="font-mono">{item.port}</dd></div>}
            {item.installedAt && <div className="flex gap-2"><dt className="w-14 shrink-0 text-muted-foreground">{t("softwareMarket.installed3")}</dt><dd>{formatTimestamp(item.installedAt)}</dd></div>}
          </dl>
          <div className="flex flex-wrap justify-end gap-2 pt-1">
            {url && <a href={url} target="_blank" rel="noreferrer" className="mr-auto inline-flex h-8 items-center gap-1.5 rounded-md bg-primary px-3 text-xs font-medium text-primary-foreground hover:bg-primary/90"><ExternalLink className="h-3.5 w-3.5" />{t("softwareMarket.open")}</a>}
            {dataDir && hostId && <a href={`/app/hosts/${encodeURIComponent(hostId)}/files?path=${encodeURIComponent(dataDir)}`} className={cn("inline-flex h-8 items-center gap-1.5 rounded-md border px-3 text-xs hover:bg-muted", !url && "mr-auto")}><FolderOpen className="h-3.5 w-3.5" />{item.kind === "compose" ? t("softwareMarket.dataCredentials") : t("softwareMarket.siteFiles")}</a>}
            {item.kind !== "package" && <Button size="sm" variant="ghost" className="text-destructive" onClick={() => void uninstall(item, true)} disabled={!isAdmin} disabledReason={!isAdmin ? t("softwareMarket.onlyAdminsCanUninstall") : undefined}>{t("softwareMarket.uninstallDeleteData")}</Button>}
            <Button size="sm" variant="outline" onClick={() => void uninstall(item)} disabled={!isAdmin} disabledReason={!isAdmin ? t("softwareMarket.onlyAdminsCanUninstall") : undefined}><Trash2 className="h-3.5 w-3.5" />{t("softwareMarket.uninstall")}</Button>
          </div>
        </CardContent></Card>;
      })}
    </div>
  );
}

