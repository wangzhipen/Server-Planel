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
import "@/i18n/pages/pages-security-center-page";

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
  const { t, tx } = useI18n();
  return useMemo(() => ({
    severity: (value: string) => ({ critical: t("pagesSecurityCenterPage.critical"), high: t("pagesSecurityCenterPage.high"), medium: t("pagesSecurityCenterPage.medium"), low: t("pagesSecurityCenterPage.low"), info: t("pagesSecurityCenterPage.info") } as Record<string, string>)[value] || value,
    status: (value: string) => ({ open: t("pagesSecurityCenterPage.open"), resolved: t("pagesSecurityCenterPage.resolved"), ignored: t("pagesSecurityCenterPage.ignored") } as Record<string, string>)[value] || value,
    category: (value: string) => ({ login: t("pagesSecurityCenterPage.login"), baseline: t("pagesSecurityCenterPage.baseline"), exposure: t("pagesSecurityCenterPage.exposure"), intrusion: t("pagesSecurityCenterPage.intrusion"), malware: t("pagesSecurityCenterPage.malware"), vulnerability: t("pagesSecurityCenterPage.vulnerability"), system: t("pagesSecurityCenterPage.system") } as Record<string, string>)[value] || value,
    whitelist: (value: string) => ({ ip: t("pagesSecurityCenterPage.ipRange"), device: t("pagesSecurityCenterPage.browserFingerprint"), rule: t("pagesSecurityCenterPage.rule"), path: t("pagesSecurityCenterPage.filePath"), hash: t("pagesSecurityCenterPage.fileSha256"), process: t("pagesSecurityCenterPage.process"), user: t("pagesSecurityCenterPage.account") } as Record<string, string>)[value] || value,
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
  const { t } = useI18n();
  const [tab, setTab] = useState<"fixes" | "fleet" | "events" | "keys" | "cis" | "report" | "advanced" | "policies" | "components" | "whitelist" | "settings">("fixes");
  const [drawerEvent, setDrawerEvent] = useState<SecurityEvent | null>(null);
  const labels = useLabels();
  const states = useStateLabels();
  const [openHost, setOpenHost] = useState("");
  const [refreshKey, setRefreshKey] = useState(0);
  const hostNames = useHostNames();
  const hostLabel = (id: string) => id === "" || id === "panel" ? t("pagesSecurityCenterPage.panel") : hostNames.get(id) || hostDisplayName(id, hostNames.size ? [] : undefined, t);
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
          <p className="text-2xl font-semibold tracking-tight">{t("pagesSecurityCenterPage.securityCenter")}</p>
          <p className="mt-1 text-sm text-muted-foreground">{t("pagesSecurityCenterPage.securityThreatsAcrossThe")}</p>
        </div>
        <PageBarActions>
          <Button variant="outline" onClick={refresh}><RefreshCw className="h-4 w-4" />{t("pagesSecurityCenterPage.refresh")}</Button>
        </PageBarActions>
      </div>
      <IsolatedHostsBanner refreshKey={refreshKey} onOpenHost={(id) => { setTab("fleet"); setOpenHost(id); }} />
      <OverviewCards overview={overview.data} loading={overview.loading} error={overview.error} hostLabel={hostLabel} onOpenHost={(id) => { setTab("fleet"); setOpenHost(id); }} />
      <Suspense fallback={null}><AuditHealthCard onOpen={() => openAppPath(appPath("/audit?view=protect"))} /></Suspense>
      <ModuleTabs label={t("nav.security.label")} value={tab} onValueChange={(key) => { setTab(key); setOpenHost(""); }}
        items={([["fixes", t("pagesSecurityCenterPage.toFix")], ["fleet", t("pagesSecurityCenterPage.hosts")], ["events", t("pagesSecurityCenterPage.events")], ["keys", t("pagesSecurityCenterPage.sshKeys")], ["cis", t("pagesSecurityCenterPage.cisBaseline")], ["report", t("pagesSecurityCenterPage.reports")], ["advanced", translate("security-center-page.surfaceFleet")], ["policies", t("pagesSecurityCenterPage.policies")], ["components", t("pagesSecurityCenterPage.components")], ["whitelist", t("pagesSecurityCenterPage.whitelist")], ["settings", t("pagesSecurityCenterPage.settings")]] as const).map(([value, label]) => ({ value, label, badge: value === "fixes" && overview.data?.must ? <span className="ml-1.5 rounded-full bg-destructive/15 px-1.5 text-micro font-semibold tabular-nums text-destructive">{overview.data.must}</span> : undefined }))} />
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
  const { t } = useI18n();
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
        <CardHeader className="pb-2"><CardDescription title={t("securityTier.scoreHelp")}>{t("pagesSecurityCenterPage.securityScore")}</CardDescription></CardHeader>
        <CardContent>
          <div className="flex items-end gap-3">
            <span className={cn("text-5xl font-semibold tabular-nums", noneChecked ? "text-muted-foreground" : scoreTone(overview.score))} data-testid="security-score">{noneChecked ? "—" : overview.score}</span>
            <span className="pb-2 text-sm text-muted-foreground">/ 100</span>
            {overview.open === 0 ? <span className="ml-auto flex items-center gap-1 pb-2 text-sm text-success"><ShieldCheck className="h-4 w-4" />{t("pagesSecurityCenterPage.noOpenThreats")}</span> : overview.must ? <span className="ml-auto flex items-center gap-1 pb-2 text-sm text-destructive"><ShieldAlert className="h-4 w-4" />{t("securityTier.mustCount", { count: overview.must })}</span> : <span className="ml-auto flex items-center gap-1 pb-2 text-sm text-success"><ShieldCheck className="h-4 w-4" />{t("securityTier.noneMust")}</span>}
          </div>
          <div className="mt-4 flex flex-wrap gap-2">
            {SEVERITIES.filter((key) => severity[key]).map((key) => <Badge key={key} variant={severityVariant(key)}>{labels.severity(key)} {severity[key]}</Badge>)}
            <span className="w-full text-xs text-muted-foreground">{t("securityTier.summary", { must: overview.must || 0, advice: overview.advice || 0, records: overview.records || 0 })}</span>
            <span className="text-xs text-muted-foreground">{t("pagesSecurityCenterPage.activeIn24h", { n: overview.last24h })}</span>
          </div>
          {noneChecked ? <p className="mt-3 text-xs text-warning">{t("securityPolish.noneChecked", { n: unchecked })}</p> : unchecked > 0 ? <p className="mt-3 text-xs text-warning">{t("pagesSecurityCenterPage.hostsAreUncheckedFailed", { n: unchecked })}</p> : null}
          <HostStateChips states={hostStates} />
        </CardContent>
      </Card>
      <Card>
        <CardHeader className="pb-2"><CardDescription>{t("pagesSecurityCenterPage.mostAtRisk")}</CardDescription></CardHeader>
        <CardContent className="space-y-2">
          {overview.hosts.length === 0 ? <p className="text-sm text-muted-foreground">{t("pagesSecurityCenterPage.noOpenEventsUnchecked")}</p> : overview.hosts.slice(0, 5).map((host) => (
            <div key={host.hostId} className="flex items-center justify-between text-sm">
              {host.hostId === "panel" ? <span className="truncate">{hostLabel(host.hostId)}</span> : <PlainButton type="button" className="truncate text-left text-primary hover:underline" onClick={() => onOpenHost(host.hostId)}>{hostLabel(host.hostId)}</PlainButton>}
              <span className="flex items-center gap-3"><span className="text-xs text-muted-foreground">{t("pagesSecurityCenterPage.events2", { n: host.open })}</span><span className={cn("w-8 text-right font-semibold tabular-nums", scoreTone(host.score))}>{host.score}</span></span>
            </div>
          ))}
        </CardContent>
      </Card>
      <Card>
        <CardHeader className="pb-2"><CardDescription>{t("pagesSecurityCenterPage.topSourceIps")}</CardDescription></CardHeader>
        <CardContent className="space-y-2">
          {overview.topSources.length === 0 ? <p className="text-sm text-muted-foreground">{t("pagesSecurityCenterPage.noSourcesRecorded")}</p> : overview.topSources.slice(0, 5).map((source) => (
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
  const { t } = useI18n();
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
    const verb = target === "resolved" ? t("pagesSecurityCenterPage.markResolved") : target === "ignored" ? t("pagesSecurityCenterPage.ignore") : t("pagesSecurityCenterPage.reopen");
    if (!await confirm(t("pagesSecurityCenterPage.markTheSelectedEvents", { n: ids.length, s: label }), { title: t("pagesSecurityCenterPage.bulkUpdate"), confirmLabel: verb })) return;
    setBulk(target);
    let failed = 0;
    const queue = [...ids];
    await Promise.all([0, 1, 2].map(async () => {
      for (let id = queue.shift(); id; id = queue.shift()) {
        try { requireOk(await v8Api.setSecurityEventStatus(id, { status: target, note: t("pagesSecurityCenterPage.bulkUpdate") })); } catch { failed++; }
      }
    }));
    setBulk("");
    setChecked(new Set());
    toast(failed ? t("pagesSecurityCenterPage.partlyFailed") : t("pagesSecurityCenterPage.updated"), failed ? t("pagesSecurityCenterPage.eventsWereNotUpdated", { f: failed }) : t("pagesSecurityCenterPage.eventsMarked", { n: ids.length, s: label }));
    onChanged();
  };
  return (
    <Card>
      <CardContent className="space-y-4 pt-5">
        {confirmDialog}
        <div className="flex flex-wrap gap-2">
          <Select className={`w-auto ${select}`} value={status} onChange={(event) => setStatus(event.target.value)} aria-label={t("pagesSecurityCenterPage.status")}>
            <option value="open">{labels.status("open")}</option><option value="resolved">{labels.status("resolved")}</option><option value="ignored">{labels.status("ignored")}</option><option value="">{t("pagesSecurityCenterPage.allStatuses")}</option>
          </Select>
          <Select className={`w-auto ${select}`} value={severity} onChange={(event) => setSeverity(event.target.value)} aria-label={t("pagesSecurityCenterPage.severity")}>
            <option value="">{t("pagesSecurityCenterPage.allSeverities")}</option>{SEVERITIES.map((key) => <option key={key} value={key}>{labels.severity(key)}</option>)}
          </Select>
          <Select className={`w-auto ${select}`} value={category} onChange={(event) => setCategory(event.target.value)} aria-label={t("pagesSecurityCenterPage.type")}>
            <option value="">{t("pagesSecurityCenterPage.allTypes")}</option>{["login", "baseline", "exposure", "intrusion", "malware", "vulnerability", "system"].map((key) => <option key={key} value={key}>{labels.category(key)}</option>)}
          </Select>
          <Select className={`w-auto ${select}`} value={hostId} onChange={(event) => setHostId(event.target.value)} aria-label={t("pagesSecurityCenterPage.host")}>
            <option value="">{t("pagesSecurityCenterPage.allSources")}</option><option value="panel">{t("pagesSecurityCenterPage.panel")}</option>{hostIds.map((id) => <option key={id} value={id}>{hostLabel(id)}</option>)}
          </Select>
          <Input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={t("pagesSecurityCenterPage.searchTitleIpAccount")} aria-label={t("pagesSecurityCenterPage.search")} className="h-9 min-w-[12rem] flex-1 rounded-lg border bg-card px-3 text-sm" />
        </div>
        {events.loading && !events.data ? <LoadingState /> : events.error ? <ErrorNotice error={events.error} onRetry={events.reload} compact /> : events.data && events.data.events.length === 0 ? (
          <EmptyState title={status === "open" ? t("pagesSecurityCenterPage.noOpenSecurityEvents") : t("pagesSecurityCenterPage.noMatchingEvents")} />
        ) : (
          <div className="divide-y rounded-xl border">
            <div className="flex min-h-11 flex-wrap items-center gap-2 bg-muted/40 px-4 py-2 text-xs text-muted-foreground">
              <Checkbox checked={allChecked} onChange={() => setChecked(allChecked ? new Set() : new Set(shown.map((event) => event.id)))} aria-label={t("pagesSecurityCenterPage.selectAll")} />
              <span>{checked.size ? t("pagesSecurityCenterPage.selected", { n: checked.size }) : t("pagesSecurityCenterPage.selectAllListed")}</span>
              {checked.size ? <span className="ml-auto flex flex-wrap gap-2">
                {status !== "resolved" ? <Button size="sm" variant="outline" className="h-7" disabled={Boolean(bulk)} onClick={() => void setMany("resolved")}>{bulk === "resolved" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <CheckCircle2 className="h-3.5 w-3.5" />}{t("pagesSecurityCenterPage.markResolved")}</Button> : null}
                {status !== "ignored" ? <Button size="sm" variant="outline" className="h-7" disabled={Boolean(bulk)} onClick={() => void setMany("ignored")}>{bulk === "ignored" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <EyeOff className="h-3.5 w-3.5" />}{t("pagesSecurityCenterPage.ignore")}</Button> : null}
                {status !== "open" ? <Button size="sm" variant="outline" className="h-7" disabled={Boolean(bulk)} onClick={() => void setMany("open")}>{bulk === "open" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}{t("pagesSecurityCenterPage.reopen")}</Button> : null}
                <Button size="sm" variant="ghost" className="h-7" disabled={Boolean(bulk)} onClick={() => setChecked(new Set())}>{t("pagesSecurityCenterPage.clear")}</Button>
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
                  <span className="text-xs text-muted-foreground">{event.count > 1 ? t("pagesSecurityCenterPage.text", { n: event.count }) : ""}</span>
                  <span className="w-36 text-right text-xs text-muted-foreground">{formatTimestamp(event.lastSeen)}</span>
                </PlainButton>
              </div>
            ))}
          </div>
        )}
        {events.data && events.data.total > PAGE_SIZE ? <div className="flex items-center justify-end gap-2 text-xs text-muted-foreground">
          <span>{t("pagesSecurityCenterPage.inAllPageOf", { total: events.data.total, p: page + 1, n: Math.ceil(events.data.total / PAGE_SIZE) })}</span>
          <Button size="sm" variant="outline" className="h-7" disabled={page === 0} onClick={() => setPage((value) => value - 1)}>{t("pagesSecurityCenterPage.previous")}</Button>
          <Button size="sm" variant="outline" className="h-7" disabled={(page + 1) * PAGE_SIZE >= events.data.total} onClick={() => setPage((value) => value + 1)}>{t("pagesSecurityCenterPage.next")}</Button>
        </div> : null}
      </CardContent>
      <EventDrawer key={selected?.id || "closed"} event={selected} hostLabel={hostLabel} onClose={() => setSelected(null)} onChanged={(next) => { setSelected(next); onChanged(); }} onOpenHost={(id) => { setSelected(null); onOpenHost(id); }} />
    </Card>
  );
}

function useEvidenceLabel() {
  const { t } = useI18n();
  return (key: string) => ({ reason: t("pagesSecurityCenterPage.reason"), tool: t("pagesSecurityCenterPage.tool"), test: t("pagesSecurityCenterPage.check"), reference: t("pagesSecurityCenterPage.reference"), path: t("pagesSecurityCenterPage.path"), signature: t("pagesSecurityCenterPage.signature"), sha256: "SHA-256", size: t("pagesSecurityCenterPage.sizeBytes"), modified: t("pagesSecurityCenterPage.modified"), jail: t("pagesSecurityCenterPage.jail"), quarantine: t("pagesSecurityCenterPage.fileAction"), method: t("pagesSecurityCenterPage.detectedBy"), advisory: t("pagesSecurityCenterPage.advisory"), severity: t("pagesSecurityCenterPage.advisorySeverity"), packages: t("pagesSecurityCenterPage.packages"), packageManager: t("pagesSecurityCenterPage.packageManager"), os: t("pagesSecurityCenterPage.os"), backend: t("pagesSecurityCenterPage.firewall"), process: t("pagesSecurityCenterPage.process"), failures24h: t("pagesSecurityCenterPage.failuresIn24h"), baselineAt: t("pagesSecurityCenterPage.baseline2"), loginMethod: t("pagesSecurityCenterPage.loginMethod"), log: t("pagesSecurityCenterPage.logFile"), requests: t("pagesSecurityCenterPage.suspiciousRequests"), ports: t("pagesSecurityCenterPage.ports"), mode: t("pagesSecurityCenterPage.mode"), setting: t("pagesSecurityCenterPage.setting"), value: t("pagesSecurityCenterPage.value"), current: t("pagesSecurityCenterPage.current"), want: t("pagesSecurityCenterPage.expected"), target: t("pagesSecurityCenterPage.target"), changes: t("pagesSecurityCenterPage.changes"), time: t("pagesSecurityCenterPage.time"), advisories: t("pagesSecurityCenterPage.advisories"), pid: "PID", killed: t("pagesSecurityCenterPage.processEnded") } as Record<string, string>)[key] || key;
}

function Field({ label, children, mono }: { label: string; children: React.ReactNode; mono?: boolean }) {
  return <div className="grid grid-cols-[6.5rem_1fr] gap-2 py-1.5 text-sm"><span className="text-muted-foreground">{label}</span><span className={cn("min-w-0 break-all", mono && "font-mono text-xs")}>{children}</span></div>;
}

function EventDrawer({ event, hostLabel, onClose, onChanged: notifyChanged, onOpenHost }: { event: SecurityEvent | null; hostLabel: (id: string) => string; onClose: () => void; onChanged: (event: SecurityEvent | null) => void; onOpenHost: (hostId: string) => void }) {
  const { t } = useI18n();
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
      toast(t("pagesSecurityCenterPage.updated"), days ? t("pagesSecurityCenterPage.theSameFindingStays", { d: days }) : labels.status(status));
      onChanged(record.event as SecurityEvent);
    } catch (error) {
      toast(t("pagesSecurityCenterPage.failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const allow = async (kind: string, value: string, scopeHost: string) => {
    if (!await confirm(t("pagesSecurityCenterPage.matchingEventsWillNo", { value }), { title: t("pagesSecurityCenterPage.whitelist2"), confirmLabel: t("pagesSecurityCenterPage.add") })) return;
    setBusy("allow:" + kind);
    try {
      requireOk(await v8Api.addSecurityWhitelist({ kind, value, hostId: scopeHost, note: event.title }));
      requireOk(await v8Api.setSecurityEventStatus(event.id, { status: "ignored", note: t("pagesSecurityCenterPage.whitelisted") }));
      toast(t("pagesSecurityCenterPage.whitelisted"), value);
      onChanged(null);
    } catch (error) {
      toast(t("pagesSecurityCenterPage.failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const evidence = Object.entries(event.evidence || {});
  const fileAction = async (action: string) => {
    const messages: Record<string, string> = {
      kill: t("pagesSecurityCenterPage.endProcessNowIt", { pid: event.evidence?.pid || "", p: event.evidence?.path || "" }),
      quarantine: t("pagesSecurityCenterPage.moveTheFileInto"),
      restore: t("pagesSecurityCenterPage.putTheFileBack"),
      purge: t("pagesSecurityCenterPage.permanentlyDeleteTheQuarantined"),
    };
    if (!await confirm(messages[action], { title: action === "kill" ? t("pagesSecurityCenterPage.endProcess") : t("pagesSecurityCenterPage.fileAction"), confirmLabel: action === "kill" ? t("pagesSecurityCenterPage.endProcess") : undefined, destructive: action === "purge" || action === "kill" })) return;
    setBusy("file:" + action);
    try {
      const record = requireOk(await v8Api.securityFileAction(event.id, { action }));
      toast(t("pagesSecurityCenterPage.done"), "");
      onChanged(record.event as SecurityEvent);
    } catch (error) {
      toast(t("pagesSecurityCenterPage.failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const webAttack = event.rule === "web.attack" || event.rule === "web.autoblock";
  const ban = async (doBan: boolean) => {
    if (doBan && !await confirm(webAttack ? t("pagesSecurityCenterPage.blockFromThisHost", { ip: event.sourceIp }) : t("pagesSecurityCenterPage.blockFromEveryPort", { ip: event.sourceIp }), { title: t("pagesSecurityCenterPage.blockAddress"), confirmLabel: t("pagesSecurityCenterPage.block"), destructive: true })) return;
    setBusy(doBan ? "ban" : "unban");
    try {
      if (event.rule === "fail2ban.banned") requireOk(await v8Api.setSecurityBan(event.hostId, { jail: event.evidence?.jail || "sshd", ip: event.sourceIp, ban: doBan }));
      else await guardAction(event.hostId, doBan ? { action: "block", ip: event.sourceIp, ports: webAttack ? "web" : "all", hours: 24, note: event.title.slice(0, 80) } : { action: "unblock", ip: event.sourceIp });
      toast(doBan ? t("pagesSecurityCenterPage.banned") : t("pagesSecurityCenterPage.unbanned"), event.sourceIp);
      onChanged(null);
    } catch (error) {
      toast(t("pagesSecurityCenterPage.failed"), errorMessage(error, t));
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
          <Field label={t("pagesSecurityCenterPage.type2")}>{labels.category(event.category)}</Field>
          <Field label={t("pagesSecurityCenterPage.rule")} mono>{event.rule}</Field>
          <Field label={t("pagesSecurityCenterPage.where")}>{hostLabel(event.hostId)}{event.hostId ? <PlainButton type="button" className="ml-2 text-xs text-primary hover:underline" onClick={() => onOpenHost(event.hostId!)}>{t("pagesSecurityCenterPage.openHostSecurity")}</PlainButton> : null}</Field>
          {event.sourceIp ? <Field label={t("pagesSecurityCenterPage.sourceIp")} mono>{event.sourceIp}</Field> : null}
          {event.username ? <Field label={t("pagesSecurityCenterPage.account")}>{event.username}</Field> : null}
          {event.evidence?.browser ? <Field label={t("pagesSecurityCenterPage.browser")}>{event.evidence.browser}</Field> : null}
          {event.deviceId ? <Field label={t("pagesSecurityCenterPage.fingerprint")} mono>{event.deviceId}</Field> : null}
          {event.userAgent ? <Field label="User-Agent" mono>{event.userAgent}</Field> : null}
          <Field label={t("pagesSecurityCenterPage.occurrences")}>{event.count}</Field>
          <Field label={t("pagesSecurityCenterPage.firstSeen")}>{formatTimestamp(event.firstSeen)}</Field>
          <Field label={t("pagesSecurityCenterPage.lastSeen")}>{formatTimestamp(event.lastSeen)}</Field>
          {event.resolvedAt ? <Field label={t("pagesSecurityCenterPage.handledBy")}>{event.resolvedBy} · {formatTimestamp(event.resolvedAt)}{event.note ? ` · ${event.note}` : ""}</Field> : null}
          {evidence.filter(([key, value]) => key !== "browser" && key !== "device" && value !== "").map(([key, value]) => <Field key={key} label={evidenceLabel(key)} mono={key !== "method" && key !== "baselineAt" && key !== "modified" && key !== "killed"}>{key === "reference" && /^https?:\/\//i.test(value.trim()) ? <a href={value.trim()} target="_blank" rel="noreferrer noopener" className="text-primary hover:underline">{value}</a> : key === "method" ? methodLabel(value) : key === "baselineAt" || key === "killed" ? formatTimestamp(value) : key === "modified" && /^\d{9,}$/.test(value) ? formatTimestamp(new Date(Number(value) * 1000).toISOString()) : value}</Field>)}
        </div>
        <div className="space-y-3">
          {event.status === "open" ? <>
            <Textarea value={note} onChange={(e) => setNote(e.target.value)} maxLength={500} rows={2} placeholder={t("pagesSecurityCenterPage.noteOptional")} className="w-full rounded-lg border bg-background px-3 py-2 text-sm" />
            <div className="flex flex-wrap gap-2">
              <Button onClick={() => void setStatus("resolved")} disabled={!!busy}>{busy === "resolved" ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{t("pagesSecurityCenterPage.markResolved")}</Button>
              <span className="inline-flex">
                <Button variant="outline" className="rounded-r-none" onClick={() => void setStatus("ignored")} disabled={!!busy}><EyeOff className="h-4 w-4" />{ignoreDays ? t("pagesSecurityCenterPage.acceptForDays", { d: ignoreDays }) : t("pagesSecurityCenterPage.ignore")}</Button>
                <Select aria-label={t("pagesSecurityCenterPage.ignoreFor")} value={ignoreDays} onChange={(e) => setIgnoreDays(Number(e.target.value))} disabled={!!busy} className="w-auto h-9 rounded-r-lg border border-l-0 bg-background px-2 text-sm">
                  <option value={0}>{t("pagesSecurityCenterPage.thisTimeOnly")}</option>
                  {[7, 30, 90, 180].map((d) => <option key={d} value={d}>{t("pagesSecurityCenterPage.quietForDays", { d })}</option>)}
                </Select>
              </span>
            </div>
            {ignoreDays ? <p className="text-xs text-muted-foreground">{t("pagesSecurityCenterPage.acceptedAsAnException")}</p> : null}
          </> : <Button variant="outline" onClick={() => void setStatus("open")} disabled={!!busy}><RotateCcw className="h-4 w-4" />{t("pagesSecurityCenterPage.reopen")}</Button>}
          {event.rule === "clamav.detection" || event.rule === "webshell.file" ? <div className="rounded-xl border p-3">
            <p className="mb-2 text-xs font-medium text-muted-foreground">{t("pagesSecurityCenterPage.fileAction")}</p>
            <div className="flex flex-wrap gap-2">
              {event.evidence?.quarantine === "quarantine" ? <>
                <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void fileAction("restore")}>{t("pagesSecurityCenterPage.restore")}</Button>
                <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void fileAction("purge")}>{t("pagesSecurityCenterPage.deletePermanently")}</Button>
              </> : event.evidence?.quarantine === "purge" ? <span className="text-xs text-muted-foreground">{t("pagesSecurityCenterPage.theFileWasDeleted")}</span> : <Button size="sm" disabled={!!busy} onClick={() => void fileAction("quarantine")}>{t("pagesSecurityCenterPage.quarantineTheFile")}</Button>}
            </div>
          </div> : null}
          {(event.rule === "int.miner" || event.rule === "int.tmpexe" || event.rule === "int.revshell") && event.evidence?.pid ? <div className="rounded-xl border p-3">
            <p className="mb-2 text-xs font-medium text-muted-foreground">{t("pagesSecurityCenterPage.process2")}</p>
            {event.evidence.killed ? <span className="text-xs text-muted-foreground">{t("pagesSecurityCenterPage.theProcessWasEnded", { t: formatTimestamp(event.evidence.killed) })}</span> : <Button size="sm" variant="destructive" disabled={!!busy} onClick={() => void fileAction("kill")}>{busy === "file:kill" ? <Loader2 className="h-4 w-4 animate-spin" /> : null}{t("pagesSecurityCenterPage.endProcess2", { pid: event.evidence.pid })}</Button>}
          </div> : null}
          {event.hostId && event.sourceIp ? <div className="rounded-xl border p-3">
            <p className="mb-2 text-xs font-medium text-muted-foreground">{event.rule === "fail2ban.banned" ? t("pagesSecurityCenterPage.sourceIpFail2ban") : t("pagesSecurityCenterPage.sourceIpHostGuard")}</p>
            <div className="flex flex-wrap gap-2">
              {event.rule === "fail2ban.banned" || event.rule === "web.autoblock" ? <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void ban(false)}>{t("pagesSecurityCenterPage.unbanThisIp")}</Button> : <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void ban(true)}>{webAttack ? t("pagesSecurityCenterPage.blockWebAccessFrom") : t("pagesSecurityCenterPage.blockThisIpOn")}</Button>}
            </div>
          </div> : null}
          <div className="rounded-xl border p-3">
            <p className="mb-2 text-xs font-medium text-muted-foreground">{t("pagesSecurityCenterPage.whitelistStopReporting")}</p>
            <div className="flex flex-wrap gap-2">
              {event.sourceIp ? <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void allow("ip", event.sourceIp, "")}>{t("pagesSecurityCenterPage.trustThisIp")}</Button> : null}
              {event.deviceId ? <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void allow("device", event.deviceId, "")}>{t("pagesSecurityCenterPage.trustThisBrowser")}</Button> : null}
              <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void allow("rule", event.rule, event.hostId)}>{event.hostId ? t("pagesSecurityCenterPage.ignoreRuleOnThis") : t("pagesSecurityCenterPage.ignoreThisRule")}</Button>
            </div>
          </div>
        </div>
      </DrawerContent>
    </Drawer>
  );
}

function WhitelistPanel({ hostLabel, hostIds, refreshKey, onChanged }: { hostLabel: (id: string) => string; hostIds: string[]; refreshKey: number; onChanged: () => void }) {
  const { t } = useI18n();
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
      toast(t("pagesSecurityCenterPage.added"), form.value);
      onChanged();
    } catch (error) {
      toast(t("pagesSecurityCenterPage.failed2"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  };
  const remove = async (entry: WhitelistEntry) => {
    if (!await confirm(t("pagesSecurityCenterPage.removeFromTheWhitelist", { value: entry.value }), { title: t("pagesSecurityCenterPage.removeFromWhitelist"), confirmLabel: t("pagesSecurityCenterPage.remove"), destructive: true })) return;
    try {
      requireOk(await v8Api.deleteSecurityWhitelist(entry.id));
      onChanged();
    } catch (error) {
      toast(t("pagesSecurityCenterPage.failed3"), errorMessage(error, t));
    }
  };
  const placeholder = ({ ip: "203.0.113.5 / 10.0.0.0/8", device: t("pagesSecurityCenterPage.fingerprintFromALogin"), rule: "panel.new_ip", path: "/var/www/uploads", hash: "sha256", process: "java", user: "deploy" } as Record<string, string>)[form.kind];
  const input = "h-9 rounded-lg border bg-background px-3 text-sm";
  return (
    <div className="space-y-4">
      {confirmDialog}
      <Card>
        <CardHeader><CardTitle className="text-base">{t("pagesSecurityCenterPage.addToWhitelist")}</CardTitle><CardDescription>{t("pagesSecurityCenterPage.whitelistedIpsAreNever")}</CardDescription></CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          <Select className={`w-auto ${input}`} value={form.kind} onChange={(event) => setForm({ ...form, kind: event.target.value })} aria-label={t("pagesSecurityCenterPage.kind")}>
            {["ip", "device", "rule", "user", "path", "hash", "process"].map((kind) => <option key={kind} value={kind}>{labels.whitelist(kind)}</option>)}
          </Select>
          <Input className={cn(input, "min-w-[14rem] flex-1 font-mono")} value={form.value} onChange={(event) => setForm({ ...form, value: event.target.value })} placeholder={placeholder} aria-label={t("pagesSecurityCenterPage.value2")} />
          <Select className={`w-auto ${input}`} value={form.hostId} onChange={(event) => setForm({ ...form, hostId: event.target.value })} aria-label={t("pagesSecurityCenterPage.scope")}>
            <option value="">{t("pagesSecurityCenterPage.allHosts")}</option>{hostIds.map((id) => <option key={id} value={id}>{hostLabel(id)}</option>)}
          </Select>
          <Input className={`w-auto ${cn(input, "min-w-[10rem]")}`} value={form.note} onChange={(event) => setForm({ ...form, note: event.target.value })} placeholder={t("pagesSecurityCenterPage.note")} maxLength={300} aria-label={t("pagesSecurityCenterPage.note")} />
          <Button onClick={() => void add()} disabled={saving || !form.value.trim()}>{saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("pagesSecurityCenterPage.add2")}</Button>
        </CardContent>
      </Card>
      <Card>
        <CardContent className="pt-5">
          {list.loading && !list.data ? <LoadingState className="py-8" /> : list.error ? <ErrorNotice error={list.error} onRetry={list.reload} compact /> : !list.data?.length ? <EmptyState title={t("pagesSecurityCenterPage.theWhitelistIsEmpty")} className="py-8" /> : (
            <div className="divide-y rounded-xl border">
              {list.data.map((entry) => (
                <div key={entry.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3 text-sm">
                  <Badge variant="secondary">{labels.whitelist(entry.kind)}</Badge>
                  <span className="min-w-0 flex-1 break-all font-mono text-xs">{entry.value}</span>
                  <span className="text-xs text-muted-foreground">{entry.hostId ? hostLabel(entry.hostId) : t("pagesSecurityCenterPage.allHosts")}</span>
                  {entry.note ? <span className="max-w-[16rem] truncate text-xs text-muted-foreground">{entry.note}</span> : null}
                  <span className="text-xs text-muted-foreground">{entry.createdBy} · {formatTimestamp(entry.createdAt)}</span>
                  <Button size="sm" variant="ghost" aria-label={t("pagesSecurityCenterPage.remove")} onClick={() => void remove(entry)}><Trash2 className="h-4 w-4" /></Button>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
