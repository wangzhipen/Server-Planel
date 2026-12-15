import { EmptyState, LoadingState } from "@/components/ui/states";
import { ModuleTabs } from "@/components/ui/module-tabs";
import { ErrorNotice } from "@/components/error-notice";
import { HostLink, HostName } from "@/components/host-link";
import { FilterBar, PageActions } from "@/components/page-shell";
import { uiLocale } from "@/lib/formatters";
import { useRemembered } from "@/lib/remembered";
import { lazy, Suspense, useEffect, useMemo, useState } from "react";
import { Bot, Copy, Download, FileText, Globe, HardDrive, KeyRound, Loader2, Package, RefreshCw, Search, Settings, ShieldCheck, Terminal, X, Archive, Activity, Server, type LucideIcon } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8AuditVerification } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { Select } from "@/components/ui/select";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { copyText } from "@/lib/clipboard";
import { cn } from "@/lib/utils";
import { auditCategories, auditCategory, auditChannel, auditTitle, failed, isCommand, messageFields, outcomeLabel, usefulMessage, type AuditCategory, type AuditEvent } from "@/pages/audit-describe";
import { isSensitiveAction } from "@/pages/audit-format";
import { PlainButton } from "@/components/ui/plain-button";
import { AuditTimeline } from "@/pages/audit-timeline";
import { DeletionCardButton, isDeleteAction } from "@/components/deletion-card";
import "@/i18n/pages/log-search";
import "@/i18n/pages/audit-detect";
import "@/i18n/pages/audit-keep";
import { FeatureOffCard } from "@/components/feature-off-card";
import { usePanelModules } from "@/lib/panel-modules";
import "@/i18n/pages/audit-page";

const LogSearch = lazy(() => import("@/pages/audit-log-search").then((module) => ({ default: module.LogSearch })));
const AuditDetect = lazy(() => import("@/pages/audit-detect").then((module) => ({ default: module.AuditDetect })));
const AuditKeep = lazy(() => import("@/pages/audit-keep").then((module) => ({ default: module.AuditKeep })));
const AuditHealthLine = lazy(() => import("@/pages/audit-keep").then((module) => ({ default: module.AuditHealthLine })));

type Summary = { total: number; failed: number; logins: number; users: number; hosts: number; changes: number; sensitive?: number };

const categoryStyle: Record<AuditCategory, { icon: LucideIcon; tone: string }> = {
  account: { icon: KeyRound, tone: "bg-sky-500/12 text-sky-600 dark:text-sky-400" },
  host: { icon: Server, tone: "bg-emerald-500/12 text-emerald-600 dark:text-emerald-400" },
  terminal: { icon: Terminal, tone: "bg-violet-500/12 text-violet-600 dark:text-violet-400" },
  files: { icon: FileText, tone: "bg-amber-500/12 text-amber-600 dark:text-amber-400" },
  website: { icon: Globe, tone: "bg-cyan-500/12 text-cyan-600 dark:text-cyan-400" },
  software: { icon: Package, tone: "bg-indigo-500/12 text-indigo-600 dark:text-indigo-400" },
  security: { icon: ShieldCheck, tone: "bg-rose-500/12 text-rose-600 dark:text-rose-400" },
  backup: { icon: Archive, tone: "bg-teal-500/12 text-teal-600 dark:text-teal-400" },
  ai: { icon: Bot, tone: "bg-primary/12 text-primary" },
  system: { icon: Settings, tone: "bg-muted text-muted-foreground" },
  other: { icon: Activity, tone: "bg-muted text-muted-foreground" },
};

const ranges = [
  { key: "24h", label: ["24 小时", "24 hours"] },
  { key: "7d", label: ["7 天", "7 days"] },
  { key: "30d", label: ["30 天", "30 days"] },
  { key: "", label: ["全部", "All"] },
] as const;

const pageSize = 100;

function dayKey(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "" : date.toLocaleDateString(uiLocale(), { year: "numeric", month: "2-digit", day: "2-digit" });
}

function clock(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "" : date.toLocaleTimeString(uiLocale(), { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
}

function fullTime(value?: string) {
  if (!value) return "";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString(uiLocale(), { hour12: false });
}

function duration(event: AuditEvent) {
  const fields = messageFields(event.message || "");
  if (fields.duration) {
    const ms = Number(fields.duration.replace(/ms$/, ""));
    if (Number.isFinite(ms)) return ms >= 1000 ? `${(ms / 1000).toFixed(1)} s` : `${ms} ms`;
  }
  if (event.startedAt && event.completedAt) {
    const ms = new Date(event.completedAt).getTime() - new Date(event.startedAt).getTime();
    if (Number.isFinite(ms) && ms >= 0) return ms >= 1000 ? `${(ms / 1000).toFixed(1)} s` : `${ms} ms`;
  }
  return "";
}

/** Who did what, where and when: a filterable timeline of what people (and
 * the AI acting for them) did in the panel, each with a full detail view. */
const exportLimit = 5000;

// A cell starting with = + - @ would run as a formula when opened in a spreadsheet.
function csvCell(value: unknown) {
  const text = String(value ?? "");
  const safe = /^[=+\-@\t\r]/.test(text) ? `'${text}` : text;
  return `"${safe.replace(/"/g, '""')}"`;
}

export function ProductAuditPage() {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [exporting, setExporting] = useState(false);
  const session = useV8Query(() => v8Api.getCurrentSession(), [], { dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
  // An auditor reads everything audited, like an administrator, and changes nothing.
  const seesAll = isAdmin || session.data?.user?.role === "auditor";
  // Audit keeping (archive, seals, evidence) is an advanced feature a
  // personal panel keeps folded away; the records and seals are made anyway.
  const { modules } = usePanelModules();
  const showKeep = seesAll && modules.auditKeep;
  const [integrity, setIntegrity] = useState<V8AuditVerification | null>(null);
  const [verifying, setVerifying] = useState(false);
  const verify = async () => {
    setVerifying(true);
    try {
      setIntegrity(await v8Api.call<V8AuditVerification>("GET", "/api/v8/audit/verify"));
    } catch (error) {
      toast(t("auditPage.theCheckFailed"), errorMessage(error, t));
    } finally {
      setVerifying(false);
    }
  };
  const [rememberedView, setView] = useRemembered<string>("audit.view", "operations");
  // A remembered view of audit keeping, now folded away, opens the first tab;
  // only a link that asks for it shows the "turned off" card.
  const view = rememberedView === "protect" && !showKeep && new URLSearchParams(window.location.search).get("view") !== "protect" ? "operations" : rememberedView;
  // A link such as /audit?view=detect (the duty card's rule hits) opens that view.
  useEffect(() => {
    const linked = new URLSearchParams(window.location.search).get("view");
    if (linked && ["operations", "timeline", "logs", "detect", "protect"].includes(linked)) setView(linked);
  }, [setView]);
  const [range, setRange] = useRemembered<string>("audit.range", "7d");
  const [category, setCategory] = useRemembered("audit.category", "");
  const [outcome, setOutcome] = useRemembered("audit.outcome", "");
  const [hostId, setHostId] = useState("");
  const [search, setSearch] = useRemembered("audit.search", "");
  const [query, setQuery] = useState("");
  const [system, setSystem] = useRemembered("audit.system", false);
  const [userId, setUserId] = useState("");
  const [sensitive, setSensitive] = useState(false);
  const [pages, setPages] = useState(1);
  const [selected, setSelected] = useState<AuditEvent | null>(null);
  useEffect(() => {
    const timer = window.setTimeout(() => setQuery(search.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [search]);
  // A link from the error hotspots (/audit?q=…&outcome=failed&system=1&range=7d)
  // opens the list already filtered to that failure.
  useEffect(() => {
    const linked = new URLSearchParams(window.location.search);
    const q = linked.get("q");
    if (q === null) return;
    setView("operations");
    setSearch(q);
    setCategory("");
    setOutcome(linked.get("outcome") || "");
    if (linked.get("system") === "1") setSystem(true);
    const span = linked.get("range");
    if (span) setRange(span);
  }, [setView, setSearch, setCategory, setOutcome, setSystem, setRange]);
  useEffect(() => setPages(1), [range, category, outcome, hostId, query, system, userId, sensitive]);
  const params = new URLSearchParams({ limit: String(pageSize * pages), summary: "1" });
  if (range) params.set("since", range);
  if (category) params.set("category", category);
  if (outcome) params.set("outcome", outcome);
  if (hostId) params.set("hostId", hostId);
  if (query) params.set("q", query);
  if (system) params.set("system", "1");
  if (userId) params.set("userId", userId);
  if (sensitive) params.set("sensitive", "1");
  const queryString = `?${params.toString()}`;
  const audit = useV8Query((signal) => v8Api.listAudit({ signal, query: queryString }), [queryString], { passSignal: true, dedupKey: `audit:${queryString}` });
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list", cacheTtlMs: 30_000 });
  const users = useV8Query((signal) => v8Api.listUsers({ signal }).catch(() => undefined), [], { passSignal: true, dedupKey: "audit-users", cacheTtlMs: 60_000 });
  const hostNames = useMemo(() => new Map((hosts.data?.hosts || []).map((host) => [host.id, host.name || host.address])), [hosts.data]);
  const userNames = useMemo(() => {
    const list = ((users.data as { users?: Array<{ id: string; username?: string; name?: string }> } | undefined)?.users) || [];
    return new Map(list.map((user) => [user.id, user.username || user.name || user.id]));
  }, [users.data]);
  const events = ((audit.data?.events || []) as unknown as AuditEvent[]);
  const summary = (audit.data as { summary?: Summary } | undefined)?.summary;
  const groups = useMemo(() => {
    const out: Array<{ day: string; items: AuditEvent[] }> = [];
    for (const event of events) {
      const day = dayKey(event.createdAt);
      if (out[out.length - 1]?.day !== day) out.push({ day, items: [] });
      out[out.length - 1].items.push(event);
    }
    return out;
  }, [events]);
  const actor = (event: AuditEvent) => event.username || userNames.get(event.userId) || (event.userId && !event.userId.includes(":") && !/^(agent|alert-engine|security-engine|probe-engine|update-engine|image-watch|site-staging|system)/.test(event.userId) ? event.userId : event.userId ? t("auditPage.system") : t("auditPage.system"));
  const field = "h-9 w-auto max-w-[12rem]";
  const exportCsv = async () => {
    setExporting(true);
    try {
      const rows: AuditEvent[] = [];
      let more = true;
      // The server answers at most 500 entries at a time.
      while (more && rows.length < exportLimit) {
        const page = new URLSearchParams(params);
        page.set("limit", "500");
        page.set("offset", String(rows.length));
        page.delete("summary");
        const response = await v8Api.listAudit({ query: `?${page.toString()}` });
        const events = (response.events || []) as unknown as AuditEvent[];
        rows.push(...events);
        more = Boolean(response.hasMore) && events.length > 0;
      }
      const lines = [[t("auditPage.when"), t("auditPage.by"), t("auditPage.host"), t("auditPage.action"), t("auditPage.actionCode"), t("auditPage.target"), t("auditPage.outcome"), t("auditPage.message")].map(csvCell).join(",")];
      for (const event of rows) {
        lines.push([fullTime(event.createdAt), actor(event), event.hostId ? hostNames.get(event.hostId) || event.hostId : "", auditTitle(event), event.action, event.target, outcomeLabel(event.outcome), event.message].map(csvCell).join(","));
      }
      // The byte order mark tells spreadsheets the file is UTF-8.
      const url = URL.createObjectURL(new Blob(["\ufeff" + lines.join("\r\n")], { type: "text/csv;charset=utf-8" }));
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = `audit-${new Date().toISOString().slice(0, 10)}.csv`;
      anchor.click();
      URL.revokeObjectURL(url);
      if (more) toast(t("auditPage.onlyTheLatestEntries", { n: exportLimit }), t("auditPage.narrowTheTimeRange"));
    } catch (error) {
      toast(t("auditPage.exportFailed"), errorMessage(error, t));
    } finally {
      setExporting(false);
    }
  };
  return (
    <div className="space-y-5">
      <ModuleTabs label={t("auditTimeline.viewTimeline")} value={view} onValueChange={setView} items={[{ value: "operations", label: t("auditTimeline.viewOperations") }, { value: "timeline", label: t("auditTimeline.viewTimeline") }, { value: "logs", label: t("logSearch.view") }, { value: "detect", label: t("auditDetect.view") }, ...(showKeep ? [{ value: "protect", label: t("auditKeep.view") }] : [])]} />
      <div className="flex flex-col justify-between gap-3 md:flex-row md:items-end">
        <div className="space-y-1">
          {view === "operations" && <p className="text-sm text-muted-foreground">{t("auditPage.onlyWhatPeopleAnd")}</p>}
          {showKeep && <Suspense fallback={null}><AuditHealthLine onOpen={() => setView("protect")} /></Suspense>}
        </div>
        <PageActions>
          {seesAll && <Button variant="outline" size="sm" disabled={verifying} onClick={() => void verify()}>{verifying ? <Loader2 className="h-4 w-4 animate-spin" /> : <ShieldCheck className="h-4 w-4" />}{t("auditPage.checkIntegrity")}</Button>}
          <Button variant="outline" size="sm" disabled={exporting || !events.length} onClick={() => void exportCsv()}>{exporting ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}{t("auditPage.exportCsv")}</Button>
          <Button variant="outline" size="sm" onClick={() => audit.reload()}><RefreshCw className={cn("h-4 w-4", audit.loading && "animate-spin")} />{t("common.refresh")}</Button>
        </PageActions>
      </div>
      {view === "protect" && seesAll ? (
        showKeep ? (
          <Suspense fallback={<LoadingState />}>
            <AuditKeep hostNames={hostNames} isAdmin={isAdmin} />
          </Suspense>
        ) : (
          <FeatureOffCard feature="auditKeep" />
        )
      ) : view === "detect" ? (
        <Suspense fallback={<LoadingState />}>
          <AuditDetect hostNames={hostNames} isAdmin={isAdmin} canRead={seesAll} />
        </Suspense>
      ) : view === "logs" ? (
        <Card>
          <CardContent className="pt-5">
            <Suspense fallback={<LoadingState />}>
              <LogSearch hostNames={hostNames} isAdmin={isAdmin} />
            </Suspense>
          </CardContent>
        </Card>
      ) : view === "timeline" ? (
        <Card>
          <CardContent className="pt-5">
            <AuditTimeline hostNames={hostNames} userNames={userNames} isAdmin={isAdmin} onOpenPanel={setSelected} />
          </CardContent>
        </Card>
      ) : <>
      {integrity && (integrity.intact ? (
        <p role="status" className="flex items-center gap-2 text-sm text-success"><ShieldCheck className="h-4 w-4" />{t("auditPage.theAuditLogIs", { n: integrity.checked })}{integrity.unchained ? " " + t("auditPage.olderEntriesPredateThe", { m: integrity.unchained }) : ""}</p>
      ) : (
        <div role="alert" className="rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm text-destructive">
          <p className="font-medium">{t("auditPage.theAuditLogFailed")}</p>
          <p>{t("auditPage.theHashChainBreaks", { n: integrity.brokenAt ?? 0, reason: integrity.reason || "" })}</p>
        </div>
      ))}

      <div className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(120px,1fr))]">
        {[
          { label: t("auditPage.entries"), value: summary?.total },
          { label: t("auditPage.changes"), value: summary?.changes },
          { label: t("auditPage.failedDenied"), value: summary?.failed, tone: summary?.failed ? "text-destructive" : "" },
          { label: t("auditPage.sensitive"), value: summary?.sensitive, tone: summary?.sensitive ? "text-warning" : "" },
          { label: t("auditPage.signIns"), value: summary?.logins },
          { label: t("auditPage.usersHosts"), value: summary ? `${summary.users} / ${summary.hosts}` : undefined },
        ].map((item) => (
          <div key={item.label} className="rounded-xl border bg-card px-4 py-3">
            <p className="text-xs text-muted-foreground">{item.label}</p>
            <p className={cn("mt-1 text-xl font-semibold tabular-nums", item.tone)}>{item.value ?? "—"}</p>
          </div>
        ))}
      </div>

      <Card>
        <CardContent className="space-y-4 pt-5">
          <FilterBar
            label={t("auditPage.filters")}
            className="bg-card"
            search={(
              <label className="relative block">
                <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
                <Input value={search} onChange={(event) => setSearch(event.target.value)} aria-label={t("auditPage.search")} placeholder={t("auditPage.searchUserServiceCommand")} className="pl-8" />
              </label>
            )}
            end={(
              <>
                <label className="flex h-9 cursor-pointer items-center gap-2 whitespace-nowrap text-xs text-muted-foreground" title={t("auditPage.apiRequestsInventoryRefreshes")}>
                  <Checkbox checked={system} onChange={(event) => setSystem(event.target.checked)} />{t("auditPage.includeSystemEvents")}
                </label>
                <label className="flex h-9 cursor-pointer items-center gap-2 whitespace-nowrap text-xs text-muted-foreground" title={t("auditPage.deletingAccountsAndPasswords")}>
                  <Checkbox checked={sensitive} onChange={(event) => setSensitive(event.target.checked)} />{t("auditPage.sensitiveOnly")}
                </label>
              </>
            )}
          >
            <Segmented label={t("auditPage.timeRange")} value={range} onValueChange={setRange} options={ranges.map((item) => ({ value: item.key, label: tx(item.label[0], item.label[1]) }))} />
            <Select className={field} value={category} onChange={(event) => setCategory(event.target.value)} aria-label={t("auditPage.category")}>
              <option value="">{t("auditPage.allCategories")}</option>
              {auditCategories.map((item) => <option key={item.key} value={item.key}>{tx(item.label[0], item.label[1])}</option>)}
            </Select>
            <Select className={field} value={hostId} onChange={(event) => setHostId(event.target.value)} aria-label={t("auditPage.host")}>
              <option value="">{t("auditPage.allHosts")}</option>
              {(hosts.data?.hosts || []).map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}
            </Select>
            {userNames.size > 0 && (
              <Select className={field} value={userId} onChange={(event) => setUserId(event.target.value)} aria-label={t("auditPage.by")}>
                <option value="">{t("auditPage.anyone")}</option>
                {[...userNames].sort((a, b) => a[1].localeCompare(b[1])).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
              </Select>
            )}
            <Select className={field} value={outcome} onChange={(event) => setOutcome(event.target.value)} aria-label={t("auditPage.outcome")}>
              <option value="">{t("auditPage.anyOutcome")}</option>
              <option value="success">{t("auditPage.succeeded")}</option>
              <option value="failed">{t("auditPage.failedOrDenied")}</option>
            </Select>
          </FilterBar>

          {audit.error ? <ErrorNotice error={audit.error} onRetry={audit.reload} compact />
            : audit.loading && !events.length ? <LoadingState />
            : !events.length ? <EmptyState title={t("auditPage.noEntriesInThis")} />
            : (
              <div className="space-y-5">
                {groups.map((group) => (
                  <section key={group.day}>
                    <p className="sticky top-0 z-10 mb-1.5 bg-card/95 py-1 text-xs font-medium text-muted-foreground backdrop-blur">{group.day}</p>
                    <ol className="divide-y divide-border/60 rounded-xl border border-border/70">
                      {group.items.map((event) => {
                        const style = categoryStyle[auditCategory(event.action)];
                        const Icon = style.icon;
                        const host = event.hostId ? hostNames.get(event.hostId) || event.hostId.slice(0, 13) : "";
                        const message = usefulMessage(event);
                        return (
                          <li key={event.id}>
                            <PlainButton type="button" onClick={() => setSelected(event)} className="flex w-full items-start gap-3 px-3.5 py-2.5 text-left transition-colors hover:bg-muted/50">
                              <span className={cn("mt-0.5 grid h-7 w-7 shrink-0 place-items-center rounded-lg", style.tone)}><Icon className="h-3.5 w-3.5" /></span>
                              <span className="min-w-0 flex-1">
                                <span className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                                  <span className="truncate text-sm font-medium">{auditTitle(event)}</span>
                                  {failed(event) ? <span className="rounded-full bg-destructive/10 px-2 py-0.5 text-micro text-destructive">{outcomeLabel(event.outcome)}</span> : null}
                                  {isSensitiveAction(event.action) ? <span className="rounded-full bg-warning/15 px-2 py-0.5 text-micro text-warning">{t("auditPage.sensitive2")}</span> : null}
                                </span>
                                <span className="mt-0.5 flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
                                  <span>{actor(event)}</span>
                                  {host ? <><span aria-hidden>·</span><span className="inline-flex items-center gap-1"><HardDrive className="h-3 w-3" /><HostName hostId={event.hostId || ""} name={host} /></span></> : null}
                                  {isCommand(event) && event.target ? <><span aria-hidden>·</span><code className="max-w-[28rem] truncate rounded bg-muted px-1.5 font-mono text-micro text-foreground/80">{event.target}</code></> : null}
                                  {message ? <><span aria-hidden>·</span><span className="max-w-[28rem] truncate">{message}</span></> : null}
                                </span>
                              </span>
                              <span className="shrink-0 pt-0.5 text-xs tabular-nums text-muted-foreground">{clock(event.createdAt)}</span>
                            </PlainButton>
                          </li>
                        );
                      })}
                    </ol>
                  </section>
                ))}
                {audit.data?.hasMore ? <div className="flex justify-center"><Button variant="outline" size="sm" disabled={audit.loading} onClick={() => setPages((value) => value + 1)}>{audit.loading ? <Loader2 className="h-4 w-4 animate-spin" /> : null}{t("auditPage.loadOlderEntries")}</Button></div> : null}
              </div>
            )}
        </CardContent>
      </Card>
      </>}
      <AuditDetail event={selected} actor={selected ? actor(selected) : ""} host={selected?.hostId ? hostNames.get(selected.hostId) || "" : ""} onClose={() => setSelected(null)} />
    </div>
  );
}

function AuditDetail({ event, actor, host, onClose }: { event: AuditEvent | null; actor: string; host: string; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  if (!event) return null;
  const style = categoryStyle[auditCategory(event.action)];
  const Icon = style.icon;
  const fields = messageFields(event.message || "");
  const command = isCommand(event) ? event.target || "" : "";
  const message = usefulMessage(event);
  const took = duration(event);
  const rows: Array<[string, React.ReactNode]> = [
    [t("auditPage.by"), <span key="who">{actor}{event.role ? <span className="ml-1.5 text-xs text-muted-foreground">{event.role === "admin" ? t("auditPage.administrator") : event.role}</span> : null}</span>],
    [t("auditPage.when"), fullTime(event.createdAt)],
    [t("auditPage.host"), event.hostId ? <span key="host"><HostLink hostId={event.hostId} name={host || "—"} /><span className="ml-1.5 font-mono text-micro text-muted-foreground">{event.hostId}</span></span> : t("auditPage.thePanelItself")],
    [t("auditPage.target"), !command && event.target ? <span key="target" className="break-all font-mono text-xs">{event.target}</span> : "—"],
    [t("auditPage.through"), auditChannel(event)],
    [t("auditPage.outcome"), <span key="outcome" className={failed(event) ? "text-destructive" : "text-success"}>{outcomeLabel(event.outcome)}{fields.exit !== undefined ? ` · ${t("auditPage.exitCode", { c: fields.exit })}` : ""}</span>],
    ...(took ? [[t("auditPage.took"), took] as [string, React.ReactNode]] : []),
    ...(event.model ? [[t("auditPage.aiModel"), `${event.model}${event.providerId ? ` · ${event.providerId}` : ""}`] as [string, React.ReactNode]] : []),
    [t("auditPage.actionCode"), <code key="code" className="font-mono text-xs text-muted-foreground">{event.action}</code>],
  ];
  return (
    <Drawer open onOpenChange={(open) => !open && onClose()}>
      <DrawerContent className="w-full max-w-lg overflow-y-auto">
        <div className="flex items-start gap-3">
          <span className={cn("grid h-9 w-9 shrink-0 place-items-center rounded-lg", style.tone)}><Icon className="h-4 w-4" /></span>
          <div className="min-w-0 flex-1">
            <p className="text-base font-semibold leading-snug">{auditTitle(event)}</p>
            <p className="mt-0.5 text-xs text-muted-foreground">{actor} · {fullTime(event.createdAt)}</p>
          </div>
          <PlainButton type="button" onClick={onClose} className="rounded p-1 text-muted-foreground hover:bg-muted" aria-label={t("auditPage.close")}><X className="h-4 w-4" /></PlainButton>
        </div>
        <dl className="mt-5 divide-y divide-border/60 rounded-xl border border-border/70 text-sm">
          {rows.map(([label, value]) => (
            <div key={label} className="grid grid-cols-[6.5rem_1fr] gap-3 px-3.5 py-2.5">
              <dt className="text-xs text-muted-foreground">{label}</dt>
              <dd className="min-w-0 break-words">{value}</dd>
            </div>
          ))}
        </dl>
        {command ? (
          <div className="mt-4">
            <p className="mb-1.5 text-xs font-medium text-muted-foreground">{t("auditPage.command")}</p>
            <pre className="max-h-72 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-muted/50 p-3 font-mono text-xs leading-relaxed">{command}</pre>
          </div>
        ) : null}
        {message ? (
          <div className="mt-4">
            <p className="mb-1.5 text-xs font-medium text-muted-foreground">{failed(event) ? t("auditPage.whyItFailed") : t("auditPage.details")}</p>
            <p className="whitespace-pre-wrap break-words rounded-lg border border-border/70 p-3 text-sm">{message}</p>
          </div>
        ) : null}
        <div className="mt-5 flex flex-wrap justify-end gap-2">
          {event.hostId && event.target && isDeleteAction(event.action) && <DeletionCardButton request={{ hostId: event.hostId, target: event.target, at: event.createdAt, actor, action: event.action }} />}
          <Button variant="outline" size="sm" onClick={() => void copyText(JSON.stringify(event, null, 2)).then(() => toast(t("auditPage.copied")))}><Copy className="h-3.5 w-3.5" />{t("auditPage.copyRawEntry")}</Button>
        </div>
      </DrawerContent>
    </Drawer>
  );
}
