import { EmptyState, LoadingState } from "@/components/ui/states";
import "@/i18n/pages/security-polish";
import { ModuleTabs } from "@/components/ui/module-tabs";
import { hostDisplayName } from "@/lib/host-name";
import { ErrorNotice } from "@/components/error-notice";
import { PageBarActions } from "@/components/page-bar-actions";
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { appPath } from "@/app/routes";
import { openAppPath } from "@/lib/app-navigate";
import { useRemembered } from "@/lib/remembered";
import { CheckCircle2, EyeOff, Loader2, Plus, RefreshCw, RotateCcw, ShieldAlert, ShieldCheck, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n, translate } from "@/i18n";
import "@/i18n/pages/security-center-page";
import { errorMessage } from "@/errors";
import { cn } from "@/lib/utils";
import { SecurityHostPanel, SecuritySettingsPanel } from "@/pages/security-host-panel";
import { SSHKeyAuditPanel } from "@/pages/security-sshkeys";
import { CISGapPanel } from "@/pages/security-cis";
import { IsolatedHostsBanner } from "@/pages/security-isolation";
import { ExceptionsCard } from "@/pages/security-exceptions";
import { ComponentsPanel, FleetPanel, useStateLabels, type HostPosture } from "@/pages/security-fleet";
import { PolicyPanel } from "@/pages/security-policy";
import { guardAction } from "@/pages/security-guard";
import { useMethodLabel } from "@/pages/security-vuln";
import { ReportPanel } from "@/pages/security-report";
import { FixCenter } from "@/pages/security-fixes";
import "@/i18n/pages/batch471";
import { SecurityP0P1Section } from "@/pages/security-p0p1";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

type JsonRecord = Record<string, unknown>;

export interface SecurityEvent {
  id: string;
  category: string;
  rule: string;
  severity: "critical" | "high" | "medium" | "low" | "info";
  title: string;
  detail: string;
  hostId: string;
  sourceIp: string;
  userAgent: string;
  deviceId: string;
  username: string;
  evidence?: Record<string, string>;
  count: number;
  status: "open" | "resolved" | "ignored";
  firstSeen: string;
  lastSeen: string;
  resolvedAt?: string;
  resolvedBy?: string;
  note?: string;
  /** What an open event asks for: act now, improve, or nothing (it happened). */
  tier?: "must" | "advice" | "record";
}

interface WhitelistEntry { id: string; kind: string; value: string; hostId: string; note: string; createdBy: string; createdAt: string }
interface HostScore { hostId: string; score: number; open: number; must?: number; severity: Record<string, number> }
interface Overview { states: Record<string, number>; postures: HostPosture[]; score: number; open: number; must?: number; advice?: number; records?: number; severity: Record<string, number>; categories: Record<string, number>; hosts: HostScore[]; topSources: Array<{ ip: string; count: number }>; last24h: number }

const SEVERITIES = ["critical", "high", "medium", "low", "info"] as const;
const PAGE_SIZE = 100;

function asRecord(value: unknown): JsonRecord {
  return value && typeof value === "object" ? value as JsonRecord : {};
}

function requireOk(value: unknown): JsonRecord {
  const record = asRecord(value);
  if (record.success === false) throw new Error(String(record.message || "request failed"));
  return record;
}

export function severityVariant(severity: string): "danger" | "warning" | "secondary" | "outline" {
  if (severity === "critical" || severity === "high") return "danger";
  if (severity === "medium") return "warning";
  if (severity === "low") return "outline";
  return "secondary";
}

function scoreTone(score: number) {
  if (score >= 90) return "text-success";
  if (score >= 70) return "text-warning";
  return "text-destructive";
}

function useLabels() {
  const { tx } = useI18n();
  return useMemo(() => ({
    severity: (value: string) => ({ critical: tx("严重", "Critical"), high: tx("高危", "High"), medium: tx("中危", "Medium"), low: tx("低危", "Low"), info: tx("提示", "Info") } as Record<string, string>)[value] || value,
    status: (value: string) => ({ open: tx("待处理", "Open"), resolved: tx("已处理", "Resolved"), ignored: tx("已忽略", "Ignored") } as Record<string, string>)[value] || value,
    category: (value: string) => ({ login: tx("登录安全", "Login"), baseline: tx("安全基线", "Baseline"), exposure: tx("暴露面", "Exposure"), intrusion: tx("入侵检测", "Intrusion"), malware: tx("病毒木马", "Malware"), vulnerability: tx("漏洞", "Vulnerability"), system: tx("系统", "System") } as Record<string, string>)[value] || value,
    whitelist: (value: string) => ({ ip: tx("IP / 网段", "IP / range"), device: tx("浏览器指纹", "Browser fingerprint"), rule: tx("检测规则", "Rule"), path: tx("文件路径", "File path"), hash: tx("文件 SHA-256", "File SHA-256"), process: tx("进程名", "Process"), user: tx("账号", "Account") } as Record<string, string>)[value] || value,
  }), [tx]);
}

function useHostNames() {
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }).then((value) => asRecord(value)), [], { passSignal: true, dedupKey: "hosts-list" });
  return useMemo(() => {
    const names = new Map<string, string>();
    const list = Array.isArray(asRecord(hosts.data).hosts) ? asRecord(hosts.data).hosts as JsonRecord[] : [];
    for (const host of list) names.set(String(host.id), String(host.name || host.address || host.id));
    return names;
  }, [hosts.data]);
}

// The audit health card (log audit LA5) loads with its own code.
const AuditHealthCard = lazy(() => import("@/pages/audit-keep").then((module) => ({ default: module.AuditHealthCard })));

export function SecurityCenterPage() {
  const { t, tx } = useI18n();
  const [tab, setTab] = useState<"fixes" | "fleet" | "events" | "keys" | "cis" | "report" | "advanced" | "policies" | "components" | "whitelist" | "settings">("fixes");
  const [drawerEvent, setDrawerEvent] = useState<SecurityEvent | null>(null);
  const labels = useLabels();
  const states = useStateLabels();
  const [openHost, setOpenHost] = useState("");
  const [refreshKey, setRefreshKey] = useState(0);
  const hostNames = useHostNames();
  const hostLabel = (id: string) => id === "" || id === "panel" ? tx("面板", "Panel") : hostNames.get(id) || hostDisplayName(id, hostNames.size ? [] : undefined, t);
  // Checks and fixes keep running in the background; keep the score live.
  const [liveTick, setLiveTick] = useState(0);
  useEffect(() => {
    const timer = window.setInterval(() => { if (document.visibilityState === "visible") setLiveTick((value) => value + 1); }, 30_000);
    return () => window.clearInterval(timer);
  }, []);
  const overview = useV8Query((signal) => v8Api.getSecurityOverview({ signal }).then((value) => asRecord(requireOk(value).overview) as unknown as Overview), [], { passSignal: true, refresh: `${refreshKey}:${liveTick}`, dedupKey: `security-overview` });
  const refresh = () => setRefreshKey((value) => value + 1);
  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">{tx("安全中心", "Security Center")}</p>
          <p className="mt-1 text-sm text-muted-foreground">{tx("集中查看面板与主机的安全威胁，追溯来源并一键处置。", "Security threats across the panel and hosts, traced to their source and handled in one place.")}</p>
        </div>
        <PageBarActions>
          <Button variant="outline" onClick={refresh}><RefreshCw className="h-4 w-4" />{tx("刷新", "Refresh")}</Button>
        </PageBarActions>
      </div>
      <IsolatedHostsBanner refreshKey={refreshKey} onOpenHost={(id) => { setTab("fleet"); setOpenHost(id); }} />
      <OverviewCards overview={overview.data} loading={overview.loading} error={overview.error} hostLabel={hostLabel} onOpenHost={(id) => { setTab("fleet"); setOpenHost(id); }} />
      <Suspense fallback={null}><AuditHealthCard onOpen={() => openAppPath(appPath("/audit?view=protect"))} /></Suspense>
      <ModuleTabs label={t("nav.security.label")} value={tab} onValueChange={(key) => { setTab(key); setOpenHost(""); }}
        items={([["fixes", tx("待修复", "To fix")], ["fleet", tx("主机安全", "Hosts")], ["events", tx("安全事件", "Events")], ["keys", tx("SSH 公钥", "SSH keys")], ["cis", tx("合规基线", "CIS baseline")], ["report", tx("安全报告", "Reports")], ["advanced", translate("security-center-page.surfaceFleet")], ["policies", tx("策略管理", "Policies")], ["components", tx("组件管理", "Components")], ["whitelist", tx("白名单", "Whitelist")], ["settings", tx("防护设置", "Settings")]] as const).map(([value, label]) => ({ value, label, badge: value === "fixes" && overview.data?.must ? <span className="ml-1.5 rounded-full bg-destructive/15 px-1.5 text-micro font-semibold tabular-nums text-destructive">{overview.data.must}</span> : undefined }))} />
      <EventDrawer key={drawerEvent?.id || "closed"} event={drawerEvent} hostLabel={hostLabel} onClose={() => setDrawerEvent(null)} onChanged={(next) => { setDrawerEvent(next); refresh(); }} onOpenHost={(id) => { setDrawerEvent(null); setTab("fleet"); setOpenHost(id); }} />
      {tab === "fixes" ? <FixCenter hostLabel={hostLabel} knownHosts={hostNames.size ? hostNames : undefined} refreshKey={refreshKey} onChanged={refresh} onOpenEvent={setDrawerEvent} onOpenPolicies={() => setTab("policies")} />
        : tab === "fleet" ? (openHost ? <SecurityHostPanel hostIds={[...hostNames.keys()]} hostLabel={hostLabel} initialHost={openHost} onBack={() => setOpenHost("")} onChanged={refresh} /> : <FleetPanel postures={overview.data?.postures || []} onOpenHost={setOpenHost} onChanged={refresh} />)
        : tab === "events" ? <EventsPanel hostLabel={hostLabel} hostIds={[...hostNames.keys()]} refreshKey={refreshKey} onChanged={refresh} onOpenHost={(id) => { setOpenHost(id); setTab("fleet"); }} />
        : tab === "keys" ? <SSHKeyAuditPanel onOpenHost={(id) => { setOpenHost(id); setTab("fleet"); }} />
        : tab === "cis" ? <CISGapPanel onOpenTab={setTab} onOpenHost={(id) => { setOpenHost(id); setTab("fleet"); }} />
        : tab === "report" ? <ReportPanel hostLabel={hostLabel} severityLabel={labels.severity} categoryLabel={labels.category} stateLabel={states.label} />
        : tab === "advanced" ? <SecurityP0P1Section hostIds={[...hostNames.keys()]} hostLabel={hostLabel} />
        : tab === "policies" ? <PolicyPanel postures={overview.data?.postures || []} onChanged={refresh} />
        : tab === "components" ? <ComponentsPanel postures={overview.data?.postures || []} />
        : tab === "whitelist" ? <div className="space-y-4"><ExceptionsCard hostLabel={hostLabel} refreshKey={refreshKey} onChanged={refresh} /><WhitelistPanel hostLabel={hostLabel} hostIds={[...hostNames.keys()]} refreshKey={refreshKey} onChanged={refresh} /></div>
        : <SecuritySettingsPanel />}
    </div>
  );
}

function OverviewCards({ overview, loading, error, hostLabel, onOpenHost }: { overview?: Overview; loading: boolean; error?: Error | null; hostLabel: (id: string) => string; onOpenHost: (hostId: string) => void }) {
  const { tx, t } = useI18n();
  const labels = useLabels();
  if (loading && !overview) return <Card><CardContent className="py-10"><LoadingState className="py-4" /></CardContent></Card>;
  if (error) return <Card><CardContent className="py-6 text-sm text-destructive" role="alert">{errorMessage(error, t)}</CardContent></Card>;
  if (!overview) return null;
  const severity = overview.severity || {};
  const hostStates = overview.states || {};
  const unchecked = (hostStates.unchecked || 0) + (hostStates.failed || 0) + (hostStates.unreachable || 0);
  // Every host unchecked: the score counts nothing, and 100 would read as all clear.
  const noneChecked = unchecked > 0 && Object.entries(hostStates).every(([key, n]) => !n || key === "unchecked" || key === "failed" || key === "unreachable");
  return (
    <div className="grid gap-4 lg:grid-cols-3">
      <Card>
        <CardHeader className="pb-2"><CardDescription title={t("securityTier.scoreHelp")}>{tx("安全评分", "Security score")}</CardDescription></CardHeader>
        <CardContent>
          <div className="flex items-end gap-3">
            <span className={cn("text-5xl font-semibold tabular-nums", noneChecked ? "text-muted-foreground" : scoreTone(overview.score))} data-testid="security-score">{noneChecked ? "—" : overview.score}</span>
            <span className="pb-2 text-sm text-muted-foreground">/ 100</span>
            {overview.open === 0 ? <span className="ml-auto flex items-center gap-1 pb-2 text-sm text-success"><ShieldCheck className="h-4 w-4" />{tx("暂无待处理威胁", "No open threats")}</span> : overview.must ? <span className="ml-auto flex items-center gap-1 pb-2 text-sm text-destructive"><ShieldAlert className="h-4 w-4" />{t("securityTier.mustCount", { count: overview.must })}</span> : <span className="ml-auto flex items-center gap-1 pb-2 text-sm text-success"><ShieldCheck className="h-4 w-4" />{t("securityTier.noneMust")}</span>}
          </div>
          <div className="mt-4 flex flex-wrap gap-2">
            {SEVERITIES.filter((key) => severity[key]).map((key) => <Badge key={key} variant={severityVariant(key)}>{labels.severity(key)} {severity[key]}</Badge>)}
            <span className="w-full text-xs text-muted-foreground">{t("securityTier.summary", { must: overview.must || 0, advice: overview.advice || 0, records: overview.records || 0 })}</span>
            <span className="text-xs text-muted-foreground">{tx("近 24 小时活跃 {n}", "{n} active in 24h", { n: overview.last24h })}</span>
          </div>
          {noneChecked ? <p className="mt-3 text-xs text-warning">{t("securityPolish.noneChecked", { n: unchecked })}</p> : unchecked > 0 ? <p className="mt-3 text-xs text-warning">{tx("另有 {n} 台主机未检测、检测失败或无法连接，评分未包含它们。", "{n} hosts are unchecked, failed or unreachable and are not in the score.", { n: unchecked })}</p> : null}
          <HostStateChips states={hostStates} />
        </CardContent>
      </Card>
      <Card>
        <CardHeader className="pb-2"><CardDescription>{tx("风险最高的主机", "Most at-risk")}</CardDescription></CardHeader>
        <CardContent className="space-y-2">
          {overview.hosts.length === 0 ? <p className="text-sm text-muted-foreground">{tx("没有待处理事件（未检测的主机不在此列）。", "No open events (unchecked hosts are not listed).")}</p> : overview.hosts.slice(0, 5).map((host) => (
            <div key={host.hostId} className="flex items-center justify-between text-sm">
              {host.hostId === "panel" ? <span className="truncate">{hostLabel(host.hostId)}</span> : <PlainButton type="button" className="truncate text-left text-primary hover:underline" onClick={() => onOpenHost(host.hostId)}>{hostLabel(host.hostId)}</PlainButton>}
              <span className="flex items-center gap-3"><span className="text-xs text-muted-foreground">{tx("{n} 个事件", "{n} events", { n: host.open })}</span><span className={cn("w-8 text-right font-semibold tabular-nums", scoreTone(host.score))}>{host.score}</span></span>
            </div>
          ))}
        </CardContent>
      </Card>
      <Card>
        <CardHeader className="pb-2"><CardDescription>{tx("攻击来源 IP（按次数）", "Top source IPs")}</CardDescription></CardHeader>
        <CardContent className="space-y-2">
          {overview.topSources.length === 0 ? <p className="text-sm text-muted-foreground">{tx("暂无来源记录。", "No sources recorded.")}</p> : overview.topSources.slice(0, 5).map((source) => (
            <div key={source.ip} className="flex items-center justify-between font-mono text-sm"><span>{source.ip}</span><span className="text-muted-foreground">{source.count}</span></div>
          ))}
        </CardContent>
      </Card>
    </div>
  );
}

function HostStateChips({ states }: { states: Record<string, number> }) {
  const labels = useStateLabels();
  const keys = ["risk", "warning", "failed", "unreachable", "unchecked", "ok"].filter((key) => states[key]);
  if (!keys.length) return null;
  return <div className="mt-2 flex flex-wrap gap-1.5">{keys.map((key) => <Badge key={key} variant={labels.variant(key)}>{labels.label(key)} {states[key]}</Badge>)}</div>;
}

function EventsPanel({ hostLabel, hostIds, refreshKey, onChanged, onOpenHost }: { hostLabel: (id: string) => string; hostIds: string[]; refreshKey: number; onChanged: () => void; onOpenHost: (hostId: string) => void }) {
  const { tx, t } = useI18n();
  const labels = useLabels();
  const [status, setStatus] = useRemembered("security.status", "open");
  const [severity, setSeverity] = useRemembered("security.severity", "");
  const [category, setCategory] = useRemembered("security.category", "");
  const [hostId, setHostId] = useState("");
  const [query, setQuery] = useRemembered("security.query", "");
  const [selected, setSelected] = useState<SecurityEvent | null>(null);
  const [checked, setChecked] = useState<Set<string>>(new Set());
  const [bulk, setBulk] = useState("");
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const search = new URLSearchParams();
  if (status) search.set("status", status);
  if (severity) search.set("severity", severity);
  if (category) search.set("category", category);
  if (hostId) search.set("hostId", hostId);
  if (query.trim()) search.set("q", query.trim());
  const filters = search.toString();
  const [page, setPage] = useState(0);
  useEffect(() => { setPage(0); }, [filters]);
  search.set("limit", String(PAGE_SIZE));
  if (page) search.set("offset", String(page * PAGE_SIZE));
  const queryString = "?" + search.toString();
  useEffect(() => { setChecked(new Set()); }, [queryString]);
  const events = useV8Query((signal) => v8Api.listSecurityEvents({ signal, query: queryString }).then((value) => {
    const record = requireOk(value);
    return { events: (Array.isArray(record.events) ? record.events : []) as SecurityEvent[], total: Number(record.total || 0) };
  }), [queryString], { passSignal: true, refresh: refreshKey, dedupKey: `security-events:${queryString}` });
  const select = "h-9 rounded-lg border bg-card pl-3 pr-2 text-sm";
  const shown = events.data?.events || [];
  const allChecked = shown.length > 0 && shown.every((event) => checked.has(event.id));
  const toggle = (id: string) => setChecked((current) => { const next = new Set(current); if (next.has(id)) next.delete(id); else next.add(id); return next; });
  // Updates the checked events three at a time; a failure is counted and the
  // rest continue.
  const setMany = async (target: "resolved" | "ignored" | "open") => {
    const ids = shown.filter((event) => checked.has(event.id)).map((event) => event.id);
    if (!ids.length) return;
    const label = labels.status(target);
    const verb = target === "resolved" ? tx("标记已处理", "Mark resolved") : target === "ignored" ? tx("忽略", "Ignore") : tx("重新打开", "Reopen");
    if (!await confirm(tx("把选中的 {n} 个事件标记为「{s}」？", "Mark the {n} selected events as {s}?", { n: ids.length, s: label }), { title: tx("批量处理", "Bulk update"), confirmLabel: verb })) return;
    setBulk(target);
    let failed = 0;
    const queue = [...ids];
    await Promise.all([0, 1, 2].map(async () => {
      for (let id = queue.shift(); id; id = queue.shift()) {
        try { requireOk(await v8Api.setSecurityEventStatus(id, { status: target, note: tx("批量处理", "Bulk update") })); } catch { failed++; }
      }
    }));
    setBulk("");
    setChecked(new Set());
    toast(failed ? tx("部分失败", "Partly failed") : tx("已更新", "Updated"), failed ? tx("{f} 个事件未能更新", "{f} events were not updated", { f: failed }) : tx("{n} 个事件已标记为「{s}」", "{n} events marked {s}", { n: ids.length, s: label }));
    onChanged();
  };
  return (
    <Card>
      <CardContent className="space-y-4 pt-5">
        {confirmDialog}
        <div className="flex flex-wrap gap-2">
          <Select className={`w-auto ${select}`} value={status} onChange={(event) => setStatus(event.target.value)} aria-label={tx("状态", "Status")}>
            <option value="open">{labels.status("open")}</option><option value="resolved">{labels.status("resolved")}</option><option value="ignored">{labels.status("ignored")}</option><option value="">{tx("全部状态", "All statuses")}</option>
          </Select>
          <Select className={`w-auto ${select}`} value={severity} onChange={(event) => setSeverity(event.target.value)} aria-label={tx("级别", "Severity")}>
            <option value="">{tx("全部级别", "All severities")}</option>{SEVERITIES.map((key) => <option key={key} value={key}>{labels.severity(key)}</option>)}
          </Select>
          <Select className={`w-auto ${select}`} value={category} onChange={(event) => setCategory(event.target.value)} aria-label={tx("类型", "Type")}>
            <option value="">{tx("全部类型", "All types")}</option>{["login", "baseline", "exposure", "intrusion", "malware", "vulnerability", "system"].map((key) => <option key={key} value={key}>{labels.category(key)}</option>)}
          </Select>
          <Select className={`w-auto ${select}`} value={hostId} onChange={(event) => setHostId(event.target.value)} aria-label={tx("主机", "Host")}>
            <option value="">{tx("全部来源", "All sources")}</option><option value="panel">{tx("面板", "Panel")}</option>{hostIds.map((id) => <option key={id} value={id}>{hostLabel(id)}</option>)}
          </Select>
          <Input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={tx("搜索标题、IP、账号…", "Search title, IP, account…")} aria-label={tx("搜索", "Search")} className="h-9 min-w-[12rem] flex-1 rounded-lg border bg-card px-3 text-sm" />
        </div>
        {events.loading && !events.data ? <LoadingState /> : events.error ? <ErrorNotice error={events.error} onRetry={events.reload} compact /> : events.data && events.data.events.length === 0 ? (
          <EmptyState title={status === "open" ? tx("没有待处理的安全事件。", "No open security events.") : tx("没有符合条件的事件。", "No matching events.")} />
        ) : (
          <div className="divide-y rounded-xl border">
            <div className="flex min-h-11 flex-wrap items-center gap-2 bg-muted/40 px-4 py-2 text-xs text-muted-foreground">
              <Checkbox checked={allChecked} onChange={() => setChecked(allChecked ? new Set() : new Set(shown.map((event) => event.id)))} aria-label={tx("全选", "Select all")} />
              <span>{checked.size ? tx("已选 {n} 个", "{n} selected", { n: checked.size }) : tx("全选当前列表", "Select all listed")}</span>
              {checked.size ? <span className="ml-auto flex flex-wrap gap-2">
                {status !== "resolved" ? <Button size="sm" variant="outline" className="h-7" disabled={Boolean(bulk)} onClick={() => void setMany("resolved")}>{bulk === "resolved" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <CheckCircle2 className="h-3.5 w-3.5" />}{tx("标记已处理", "Mark resolved")}</Button> : null}
                {status !== "ignored" ? <Button size="sm" variant="outline" className="h-7" disabled={Boolean(bulk)} onClick={() => void setMany("ignored")}>{bulk === "ignored" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <EyeOff className="h-3.5 w-3.5" />}{tx("忽略", "Ignore")}</Button> : null}
                {status !== "open" ? <Button size="sm" variant="outline" className="h-7" disabled={Boolean(bulk)} onClick={() => void setMany("open")}>{bulk === "open" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}{tx("重新打开", "Reopen")}</Button> : null}
                <Button size="sm" variant="ghost" className="h-7" disabled={Boolean(bulk)} onClick={() => setChecked(new Set())}>{tx("取消选择", "Clear")}</Button>
              </span> : null}
            </div>
            {shown.map((event) => (
              <div key={event.id} className="flex items-center gap-3 px-4 hover:bg-muted/40">
                <Checkbox checked={checked.has(event.id)} onChange={() => toggle(event.id)} aria-label={event.title} />
                <PlainButton type="button" onClick={() => setSelected(event)} className="flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-1 py-3 text-left" data-security-event={event.rule}>
                  <Badge variant={severityVariant(event.severity)} className="shrink-0">{labels.severity(event.severity)}</Badge>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm font-medium">{event.title}</span>
                    <span className="block truncate text-xs text-muted-foreground">{labels.category(event.category)} · {hostLabel(event.hostId)}{event.sourceIp ? ` · ${event.sourceIp}` : ""}{event.username ? ` · ${event.username}` : ""}</span>
                  </span>
                  <span className="text-xs text-muted-foreground">{event.count > 1 ? tx("{n} 次", "×{n}", { n: event.count }) : ""}</span>
                  <span className="w-36 text-right text-xs text-muted-foreground">{formatTimestamp(event.lastSeen)}</span>
                </PlainButton>
              </div>
            ))}
          </div>
        )}
        {events.data && events.data.total > PAGE_SIZE ? <div className="flex items-center justify-end gap-2 text-xs text-muted-foreground">
          <span>{tx("共 {total} 条 · 第 {p} / {n} 页", "{total} in all · page {p} of {n}", { total: events.data.total, p: page + 1, n: Math.ceil(events.data.total / PAGE_SIZE) })}</span>
          <Button size="sm" variant="outline" className="h-7" disabled={page === 0} onClick={() => setPage((value) => value - 1)}>{tx("上一页", "Previous")}</Button>
          <Button size="sm" variant="outline" className="h-7" disabled={(page + 1) * PAGE_SIZE >= events.data.total} onClick={() => setPage((value) => value + 1)}>{tx("下一页", "Next")}</Button>
        </div> : null}
      </CardContent>
      <EventDrawer key={selected?.id || "closed"} event={selected} hostLabel={hostLabel} onClose={() => setSelected(null)} onChanged={(next) => { setSelected(next); onChanged(); }} onOpenHost={(id) => { setSelected(null); onOpenHost(id); }} />
    </Card>
  );
}

function useEvidenceLabel() {
  const { tx } = useI18n();
  return (key: string) => ({ reason: tx("失败原因", "Reason"), tool: tx("检测工具", "Tool"), test: tx("检查项", "Check"), reference: tx("参考", "Reference"), path: tx("文件路径", "Path"), signature: tx("病毒名", "Signature"), sha256: "SHA-256", size: tx("大小（字节）", "Size (bytes)"), modified: tx("修改时间", "Modified"), jail: tx("规则", "Jail"), quarantine: tx("文件处置", "File action"), method: tx("检测方式", "Detected by"), advisory: tx("安全公告", "Advisory"), severity: tx("公告等级", "Advisory severity"), packages: tx("涉及软件包数", "Packages"), packageManager: tx("包管理器", "Package manager"), os: tx("操作系统", "OS"), backend: tx("防火墙", "Firewall"), process: tx("进程名", "Process"), failures24h: tx("24 小时失败次数", "Failures in 24h"), baselineAt: tx("基线时间", "Baseline"), loginMethod: tx("登录方式", "Login method"), log: tx("日志文件", "Log file"), requests: tx("可疑请求数", "Suspicious requests"), ports: tx("端口范围", "Ports"), mode: tx("模式", "Mode"), setting: tx("配置项", "Setting"), value: tx("当前值", "Value"), current: tx("当前值", "Current"), want: tx("期望值", "Expected"), target: tx("检查对象", "Target"), changes: tx("变化", "Changes"), time: tx("时间", "Time"), advisories: tx("公告数", "Advisories"), pid: "PID", killed: tx("已结束进程", "Process ended") } as Record<string, string>)[key] || key;
}

function Field({ label, children, mono }: { label: string; children: React.ReactNode; mono?: boolean }) {
  return <div className="grid grid-cols-[6.5rem_1fr] gap-2 py-1.5 text-sm"><span className="text-muted-foreground">{label}</span><span className={cn("min-w-0 break-all", mono && "font-mono text-xs")}>{children}</span></div>;
}

function EventDrawer({ event, hostLabel, onClose, onChanged: notifyChanged, onOpenHost }: { event: SecurityEvent | null; hostLabel: (id: string) => string; onClose: () => void; onChanged: (event: SecurityEvent | null) => void; onOpenHost: (hostId: string) => void }) {
  const { tx, t } = useI18n();
  const labels = useLabels();
  const evidenceLabel = useEvidenceLabel();
  const methodLabel = useMethodLabel();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const [note, setNote] = useState("");
  const [ignoreDays, setIgnoreDays] = useState(0);
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const onChanged = (next: SecurityEvent | null) => { if (mounted.current) notifyChanged(next); };
  if (!event) return null;
  const setStatus = async (status: string) => {
    setBusy(status);
    try {
      const days = status === "ignored" ? ignoreDays : 0;
      const record = requireOk(await v8Api.setSecurityEventStatus(event.id, { status, note, days }));
      toast(tx("已更新", "Updated"), days ? tx("{d} 天内同一问题不再上报，到期后重新检测", "The same finding stays quiet for {d} days, then is checked again", { d: days }) : labels.status(status));
      onChanged(record.event as SecurityEvent);
    } catch (error) {
      toast(tx("操作失败", "Failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const allow = async (kind: string, value: string, scopeHost: string) => {
    if (!await confirm(tx("加入白名单后，同类事件将不再上报。确定把「{value}」加入白名单吗？", "Matching events will no longer be reported. Whitelist \"{value}\"?", { value }), { title: tx("加入白名单", "Whitelist"), confirmLabel: tx("加入", "Add") })) return;
    setBusy("allow:" + kind);
    try {
      requireOk(await v8Api.addSecurityWhitelist({ kind, value, hostId: scopeHost, note: event.title }));
      requireOk(await v8Api.setSecurityEventStatus(event.id, { status: "ignored", note: tx("已加入白名单", "Whitelisted") }));
      toast(tx("已加入白名单", "Whitelisted"), value);
      onChanged(null);
    } catch (error) {
      toast(tx("操作失败", "Failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const evidence = Object.entries(event.evidence || {});
  const fileAction = async (action: string) => {
    const messages: Record<string, string> = {
      kill: tx("立即结束进程 {pid}（{p}）。只有当这个 PID 仍在运行同一个程序时才会执行。结束后请继续排查它是怎么启动的（计划任务、自启服务、网站漏洞），否则可能会再次出现。确定结束吗？", "End process {pid} ({p}) now. It is only done while the PID still runs the same program. Afterwards find out how it started (cron, services, a web hole) or it may come back. Continue?", { pid: event.evidence?.pid || "", p: event.evidence?.path || "" }),
      quarantine: tx("把文件移到隔离区（仅 root 可访问、权限清零），之后可以恢复。确定隔离吗？", "Move the file into the root-only quarantine (it can be restored). Continue?"),
      restore: tx("把文件放回原位置。只有确认是误报时才这样做。确定恢复吗？", "Put the file back. Only do this for a false positive. Continue?"),
      purge: tx("永久删除隔离区里的这个文件，无法恢复。确定删除吗？", "Permanently delete the quarantined file. This cannot be undone. Continue?"),
    };
    if (!await confirm(messages[action], { title: action === "kill" ? tx("结束进程", "End process") : tx("文件处置", "File action"), confirmLabel: action === "kill" ? tx("结束进程", "End process") : undefined, destructive: action === "purge" || action === "kill" })) return;
    setBusy("file:" + action);
    try {
      const record = requireOk(await v8Api.securityFileAction(event.id, { action }));
      toast(tx("已完成", "Done"), "");
      onChanged(record.event as SecurityEvent);
    } catch (error) {
      toast(tx("操作失败", "Failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const webAttack = event.rule === "web.attack" || event.rule === "web.autoblock";
  const ban = async (doBan: boolean) => {
    if (doBan && !await confirm(webAttack ? tx("禁止 {ip} 访问这台主机的网站端口（80/443）24 小时？", "Block {ip} from this host's web ports (80/443) for 24 hours?", { ip: event.sourceIp }) : tx("禁止 {ip} 访问这台主机的全部端口 24 小时？", "Block {ip} from every port on this host for 24 hours?", { ip: event.sourceIp }), { title: tx("封禁地址", "Block address"), confirmLabel: tx("封禁", "Block"), destructive: true })) return;
    setBusy(doBan ? "ban" : "unban");
    try {
      if (event.rule === "fail2ban.banned") requireOk(await v8Api.setSecurityBan(event.hostId, { jail: event.evidence?.jail || "sshd", ip: event.sourceIp, ban: doBan }));
      else await guardAction(event.hostId, doBan ? { action: "block", ip: event.sourceIp, ports: webAttack ? "web" : "all", hours: 24, note: event.title.slice(0, 80) } : { action: "unblock", ip: event.sourceIp });
      toast(doBan ? tx("已封禁", "Banned") : tx("已解封", "Unbanned"), event.sourceIp);
      onChanged(null);
    } catch (error) {
      toast(tx("操作失败", "Failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  return (
    <Drawer open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DrawerContent className="w-[min(34rem,calc(100%-1rem))] space-y-5" aria-describedby={undefined}>
        {confirmDialog}
        <div>
          <div className="flex items-center gap-2"><Badge variant={severityVariant(event.severity)}>{labels.severity(event.severity)}</Badge><Badge variant="secondary">{labels.status(event.status)}</Badge></div>
          <h2 className="mt-3 text-lg font-semibold">{event.title}</h2>
          <p className="mt-2 text-sm text-muted-foreground">{event.detail}</p>
        </div>
        <div className="divide-y rounded-xl border px-4 py-1">
          <Field label={tx("威胁类型", "Type")}>{labels.category(event.category)}</Field>
          <Field label={tx("检测规则", "Rule")} mono>{event.rule}</Field>
          <Field label={tx("所在位置", "Where")}>{hostLabel(event.hostId)}{event.hostId ? <PlainButton type="button" className="ml-2 text-xs text-primary hover:underline" onClick={() => onOpenHost(event.hostId!)}>{tx("查看主机安全并处理", "Open host security")}</PlainButton> : null}</Field>
          {event.sourceIp ? <Field label={tx("来源 IP", "Source IP")} mono>{event.sourceIp}</Field> : null}
          {event.username ? <Field label={tx("账号", "Account")}>{event.username}</Field> : null}
          {event.evidence?.browser ? <Field label={tx("浏览器", "Browser")}>{event.evidence.browser}</Field> : null}
          {event.deviceId ? <Field label={tx("浏览器指纹", "Fingerprint")} mono>{event.deviceId}</Field> : null}
          {event.userAgent ? <Field label="User-Agent" mono>{event.userAgent}</Field> : null}
          <Field label={tx("发生次数", "Occurrences")}>{event.count}</Field>
          <Field label={tx("首次发现", "First seen")}>{formatTimestamp(event.firstSeen)}</Field>
          <Field label={tx("最近发生", "Last seen")}>{formatTimestamp(event.lastSeen)}</Field>
          {event.resolvedAt ? <Field label={tx("处理人", "Handled by")}>{event.resolvedBy} · {formatTimestamp(event.resolvedAt)}{event.note ? ` · ${event.note}` : ""}</Field> : null}
          {evidence.filter(([key, value]) => key !== "browser" && key !== "device" && value !== "").map(([key, value]) => <Field key={key} label={evidenceLabel(key)} mono={key !== "method" && key !== "baselineAt" && key !== "modified" && key !== "killed"}>{key === "reference" && /^https?:\/\//i.test(value.trim()) ? <a href={value.trim()} target="_blank" rel="noreferrer noopener" className="text-primary hover:underline">{value}</a> : key === "method" ? methodLabel(value) : key === "baselineAt" || key === "killed" ? formatTimestamp(value) : key === "modified" && /^\d{9,}$/.test(value) ? formatTimestamp(new Date(Number(value) * 1000).toISOString()) : value}</Field>)}
        </div>
        <div className="space-y-3">
          {event.status === "open" ? <>
            <Textarea value={note} onChange={(e) => setNote(e.target.value)} maxLength={500} rows={2} placeholder={tx("处理备注（可选）", "Note (optional)")} className="w-full rounded-lg border bg-background px-3 py-2 text-sm" />
            <div className="flex flex-wrap gap-2">
              <Button onClick={() => void setStatus("resolved")} disabled={!!busy}>{busy === "resolved" ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{tx("标记已处理", "Mark resolved")}</Button>
              <span className="inline-flex">
                <Button variant="outline" className="rounded-r-none" onClick={() => void setStatus("ignored")} disabled={!!busy}><EyeOff className="h-4 w-4" />{ignoreDays ? tx("接受 {d} 天", "Accept for {d} days", { d: ignoreDays }) : tx("忽略", "Ignore")}</Button>
                <Select aria-label={tx("忽略期限", "Ignore for")} value={ignoreDays} onChange={(e) => setIgnoreDays(Number(e.target.value))} disabled={!!busy} className="w-auto h-9 rounded-r-lg border border-l-0 bg-background px-2 text-sm">
                  <option value={0}>{tx("仅本次", "This time only")}</option>
                  {[7, 30, 90, 180].map((d) => <option key={d} value={d}>{tx("{d} 天内不再上报", "Quiet for {d} days", { d })}</option>)}
                </Select>
              </span>
            </div>
            {ignoreDays ? <p className="text-xs text-muted-foreground">{tx("作为例外接受：期限内同一问题不再上报，到期后重新检测，仍存在就重新打开。建议在备注里写明原因。可在「白名单」页提前结束。", "Accepted as an exception: the same finding is not reported until then; afterwards it is checked again and reopens if still there. Note the reason. End it early on the Whitelist tab.")}</p> : null}
          </> : <Button variant="outline" onClick={() => void setStatus("open")} disabled={!!busy}><RotateCcw className="h-4 w-4" />{tx("重新打开", "Reopen")}</Button>}
          {event.rule === "clamav.detection" || event.rule === "webshell.file" ? <div className="rounded-xl border p-3">
            <p className="mb-2 text-xs font-medium text-muted-foreground">{tx("文件处置", "File action")}</p>
            <div className="flex flex-wrap gap-2">
              {event.evidence?.quarantine === "quarantine" ? <>
                <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void fileAction("restore")}>{tx("从隔离区恢复", "Restore")}</Button>
                <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void fileAction("purge")}>{tx("永久删除", "Delete permanently")}</Button>
              </> : event.evidence?.quarantine === "purge" ? <span className="text-xs text-muted-foreground">{tx("文件已永久删除。", "The file was deleted.")}</span> : <Button size="sm" disabled={!!busy} onClick={() => void fileAction("quarantine")}>{tx("一键隔离文件", "Quarantine the file")}</Button>}
            </div>
          </div> : null}
          {(event.rule === "int.miner" || event.rule === "int.tmpexe" || event.rule === "int.revshell") && event.evidence?.pid ? <div className="rounded-xl border p-3">
            <p className="mb-2 text-xs font-medium text-muted-foreground">{tx("进程处置", "Process")}</p>
            {event.evidence.killed ? <span className="text-xs text-muted-foreground">{tx("进程已结束（{t}）。", "The process was ended ({t}).", { t: formatTimestamp(event.evidence.killed) })}</span> : <Button size="sm" variant="destructive" disabled={!!busy} onClick={() => void fileAction("kill")}>{busy === "file:kill" ? <Loader2 className="h-4 w-4 animate-spin" /> : null}{tx("结束进程 PID {pid}", "End process {pid}", { pid: event.evidence.pid })}</Button>}
          </div> : null}
          {event.hostId && event.sourceIp ? <div className="rounded-xl border p-3">
            <p className="mb-2 text-xs font-medium text-muted-foreground">{event.rule === "fail2ban.banned" ? tx("来源 IP 处置（fail2ban）", "Source IP (fail2ban)") : tx("来源 IP 处置（主机防护）", "Source IP (host guard)")}</p>
            <div className="flex flex-wrap gap-2">
              {event.rule === "fail2ban.banned" || event.rule === "web.autoblock" ? <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void ban(false)}>{tx("解封此 IP", "Unban this IP")}</Button> : <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void ban(true)}>{webAttack ? tx("封禁此 IP 的网站访问（24 小时）", "Block web access from this IP (24 h)") : tx("在这台主机封禁此 IP（24 小时）", "Block this IP on the host (24 h)")}</Button>}
            </div>
          </div> : null}
          <div className="rounded-xl border p-3">
            <p className="mb-2 text-xs font-medium text-muted-foreground">{tx("加入白名单（以后不再上报）", "Whitelist (stop reporting)")}</p>
            <div className="flex flex-wrap gap-2">
              {event.sourceIp ? <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void allow("ip", event.sourceIp, "")}>{tx("信任此 IP", "Trust this IP")}</Button> : null}
              {event.deviceId ? <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void allow("device", event.deviceId, "")}>{tx("信任此浏览器", "Trust this browser")}</Button> : null}
              <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void allow("rule", event.rule, event.hostId)}>{event.hostId ? tx("此主机忽略该规则", "Ignore rule on this host") : tx("忽略该规则", "Ignore this rule")}</Button>
            </div>
          </div>
        </div>
      </DrawerContent>
    </Drawer>
  );
}

function WhitelistPanel({ hostLabel, hostIds, refreshKey, onChanged }: { hostLabel: (id: string) => string; hostIds: string[]; refreshKey: number; onChanged: () => void }) {
  const { tx, t } = useI18n();
  const labels = useLabels();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [form, setForm] = useState({ kind: "ip", value: "", hostId: "", note: "" });
  const [saving, setSaving] = useState(false);
  const list = useV8Query((signal) => v8Api.listSecurityWhitelist({ signal }).then((value) => (Array.isArray(requireOk(value).entries) ? requireOk(value).entries : []) as WhitelistEntry[]), [], { passSignal: true, refresh: refreshKey, dedupKey: `security-whitelist` });
  const add = async () => {
    setSaving(true);
    try {
      requireOk(await v8Api.addSecurityWhitelist(form));
      setForm((value) => ({ ...value, value: "", note: "" }));
      toast(tx("已添加", "Added"), form.value);
      onChanged();
    } catch (error) {
      toast(tx("添加失败", "Failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  };
  const remove = async (entry: WhitelistEntry) => {
    if (!await confirm(tx("确定删除白名单「{value}」吗？删除后匹配的事件会重新上报。", "Remove \"{value}\" from the whitelist? Matching events will be reported again.", { value: entry.value }), { title: tx("删除白名单", "Remove from whitelist"), confirmLabel: tx("删除", "Remove"), destructive: true })) return;
    try {
      requireOk(await v8Api.deleteSecurityWhitelist(entry.id));
      onChanged();
    } catch (error) {
      toast(tx("删除失败", "Failed"), errorMessage(error, t));
    }
  };
  const placeholder = ({ ip: "203.0.113.5 / 10.0.0.0/8", device: tx("登录事件中的指纹", "Fingerprint from a login event"), rule: "panel.new_ip", path: "/var/www/uploads", hash: "sha256", process: "java", user: "deploy" } as Record<string, string>)[form.kind];
  const input = "h-9 rounded-lg border bg-background px-3 text-sm";
  return (
    <div className="space-y-4">
      {confirmDialog}
      <Card>
        <CardHeader><CardTitle className="text-base">{tx("添加白名单", "Add to whitelist")}</CardTitle><CardDescription>{tx("白名单内的 IP 不会被封禁，匹配的事件不再上报。", "Whitelisted IPs are never blocked and matching events are not reported.")}</CardDescription></CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          <Select className={`w-auto ${input}`} value={form.kind} onChange={(event) => setForm({ ...form, kind: event.target.value })} aria-label={tx("类型", "Kind")}>
            {["ip", "device", "rule", "user", "path", "hash", "process"].map((kind) => <option key={kind} value={kind}>{labels.whitelist(kind)}</option>)}
          </Select>
          <Input className={cn(input, "min-w-[14rem] flex-1 font-mono")} value={form.value} onChange={(event) => setForm({ ...form, value: event.target.value })} placeholder={placeholder} aria-label={tx("值", "Value")} />
          <Select className={`w-auto ${input}`} value={form.hostId} onChange={(event) => setForm({ ...form, hostId: event.target.value })} aria-label={tx("范围", "Scope")}>
            <option value="">{tx("全部主机", "All hosts")}</option>{hostIds.map((id) => <option key={id} value={id}>{hostLabel(id)}</option>)}
          </Select>
          <Input className={`w-auto ${cn(input, "min-w-[10rem]")}`} value={form.note} onChange={(event) => setForm({ ...form, note: event.target.value })} placeholder={tx("备注", "Note")} maxLength={300} aria-label={tx("备注", "Note")} />
          <Button onClick={() => void add()} disabled={saving || !form.value.trim()}>{saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{tx("添加", "Add")}</Button>
        </CardContent>
      </Card>
      <Card>
        <CardContent className="pt-5">
          {list.loading && !list.data ? <LoadingState className="py-8" /> : list.error ? <ErrorNotice error={list.error} onRetry={list.reload} compact /> : !list.data?.length ? <EmptyState title={tx("白名单为空。", "The whitelist is empty.")} className="py-8" /> : (
            <div className="divide-y rounded-xl border">
              {list.data.map((entry) => (
                <div key={entry.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3 text-sm">
                  <Badge variant="secondary">{labels.whitelist(entry.kind)}</Badge>
                  <span className="min-w-0 flex-1 break-all font-mono text-xs">{entry.value}</span>
                  <span className="text-xs text-muted-foreground">{entry.hostId ? hostLabel(entry.hostId) : tx("全部主机", "All hosts")}</span>
                  {entry.note ? <span className="max-w-[16rem] truncate text-xs text-muted-foreground">{entry.note}</span> : null}
                  <span className="text-xs text-muted-foreground">{entry.createdBy} · {formatTimestamp(entry.createdAt)}</span>
                  <Button size="sm" variant="ghost" aria-label={tx("删除", "Remove")} onClick={() => void remove(entry)}><Trash2 className="h-4 w-4" /></Button>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
