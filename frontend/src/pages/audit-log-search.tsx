// Operational log search (log audit LA3): search the logs Agents collect,
// follow them live, group them into messages, see the website attack
// summary, and (administrators) choose what each host collects.
import "@/i18n/pages/log-search";
import { useEffect, useMemo, useRef, useState } from "react";
import { Copy, Loader2, Plus, Settings, ShieldAlert, Sparkles, Trash2 } from "lucide-react";
import { askAI } from "@/lib/ask-ai";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { ErrorNotice } from "@/components/error-notice";
import { FilterBar } from "@/components/page-shell";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Segmented } from "@/components/ui/segmented";
import { Select } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { VirtualList } from "@/components/ui/virtual-list";
import { useToast } from "@/components/ui/toast";
import { copyText } from "@/lib/clipboard";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { useRemembered } from "@/lib/remembered";
import { cn } from "@/lib/utils";
import { BlockButton } from "@/pages/audit-detect";

type LogLine = { id: string; hostId: string; source: string; seq: number; at: string; level: string; message: string };
type SearchResponse = { lines: LogLine[]; next?: string; partial?: boolean; scanned: number; clusters?: Cluster[]; clustered?: number };
type Cluster = { pattern: string; count: number; sample: string };
type Attacker = { hostId: string; client: string; requests: number; notFound: number; serverErrors: number; signatures: Record<string, number>; paths: string[]; lastAt: string; flagged: boolean };
type AttackSummary = { days: Array<{ day: string; requests: number; notFound: number; signatures: number; clients: number }>; attackers: Attacker[]; sources: number };
type Source = { kind: string; target: string; lastAt?: string; lines: number; dropped: number; error?: string };
type SourcesResponse = { sources: Source[]; supported: boolean; platform: string };
type Usage = { bytes: number; lines: number; capBytes: number; perHost: Record<string, number> };
type SettingsResponse = { settings: { retentionDays: number; capBytes: number }; usage: Usage };

const ranges = { "1h": 3600e3, "24h": 86400e3, "7d": 7 * 86400e3, "14d": 14 * 86400e3 } as const;
type RangeKey = keyof typeof ranges;
const followEvery = 3000;
const followKeep = 1000;
const kinds = ["service", "file", "docker", "access", "pod"] as const;
const panelKinds = new Set(["k8s-events"]);
const linuxLogRoots = ["/var/log/", "/www/", "/srv/", "/opt/", "/home/", "/data/"];

/** validSource mirrors the panel's check (logship.ValidOpsSource) so a bad
 * target is caught before saving. */
export function validSource(kind: string, target: string, platform: string) {
  if (!target || target.length > 512) return false;
  if (kind === "service") return platform !== "windows" && /^[A-Za-z0-9@._:\-]{1,120}$/.test(target);
  if (kind === "docker") return /^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/.test(target);
  if (kind === "pod") return platform !== "windows" && /^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/.test(target);
  if (!/\.(log|out|err|txt)$/i.test(target)) return false;
  if (platform === "windows") return /^[A-Za-z]:\\[^<>:"|?*]+$/.test(target) && !target.includes("\\..") && !target.includes("..\\");
  const parts = target.split("/");
  if (!target.startsWith("/") || target.endsWith("/") || parts.slice(1).some((part) => part === "" || part === "." || part === "..")) return false;
  return linuxLogRoots.some((root) => target.startsWith(root));
}

function levelTone(level: string) {
  if (level === "error") return "text-destructive";
  if (level === "warning") return "text-warning";
  return "text-muted-foreground";
}

function clock(value: string) {
  const at = new Date(value);
  return `${at.toLocaleDateString(undefined, { month: "2-digit", day: "2-digit" })} ${at.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false })}`;
}

export function LogSearch({ hostNames, isAdmin }: { hostNames: Map<string, string>; isAdmin: boolean }) {
  const { t } = useI18n();
  // A link such as /audit?view=logs&source=pod:default&q=web-1/ (the K8s
  // logs' stored lines) opens with that search.
  const [linked] = useState(() => new URLSearchParams(window.location.search));
  const [text, setText] = useState(() => linked.get("q") || "");
  const [q, setQ] = useState(() => (linked.get("q") || "").trim());
  const [hostId, setHostId] = useState("");
  const [source, setSource] = useState(() => linked.get("source") || "");
  const [level, setLevel] = useState("");
  const [range, setRange] = useRemembered<RangeKey>("logSearch.range", "24h");
  const [mode, setMode] = useState<"lines" | "clusters">("lines");
  const [follow, setFollow] = useState(false);
  const [older, setOlder] = useState<LogLine[]>([]);
  const [next, setNext] = useState<string | undefined>();
  const [loadingMore, setLoadingMore] = useState(false);
  const [contextOf, setContextOf] = useState<LogLine | null>(null);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [stamp, setStamp] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setTimeout(() => setQ(text.trim()), 350);
    return () => window.clearTimeout(timer);
  }, [text]);
  const base = useMemo(() => {
    const params = new URLSearchParams();
    if (q) params.set("q", q);
    if (hostId) params.set("hosts", hostId);
    if (source.trim()) params.set("sources", source.trim());
    if (level) params.set("level", level);
    return params;
  }, [q, hostId, source, level]);
  const query = useMemo(() => {
    const params = new URLSearchParams(base);
    params.set("from", new Date(stamp - ranges[range]).toISOString());
    params.set("limit", "100");
    if (mode === "clusters") params.set("cluster", "1");
    return params.toString();
  }, [base, range, mode, stamp]);
  const first = useV8Query((signal) => (follow ? Promise.resolve(null) : v8Api.call<SearchResponse>("GET", `/api/v8/log-search?${query}`, undefined, { signal })), [query, follow], { passSignal: true });
  useEffect(() => {
    setOlder([]);
    setNext(undefined);
  }, [query]);
  const lines = useMemo(() => [...(first.data?.lines || []), ...older], [first.data, older]);
  const cursor = older.length ? next : first.data?.next;
  const loadMore = async () => {
    if (!cursor) return;
    setLoadingMore(true);
    try {
      const page = new URLSearchParams(query);
      page.set("before", cursor);
      const response = await v8Api.call<SearchResponse>("GET", `/api/v8/log-search?${page.toString()}`);
      setOlder((current) => [...current, ...(response.lines || [])]);
      setNext(response.next || "");
    } finally {
      setLoadingMore(false);
    }
  };
  const attacks = useV8Query((signal) => v8Api.call<{ summary: AttackSummary }>("GET", `/api/v8/log-search/attacks?days=7${hostId ? `&hosts=${encodeURIComponent(hostId)}` : ""}`, undefined, { signal }), [hostId], { passSignal: true });
  const field = "h-9 w-auto max-w-[12rem]";
  const showSources = !lines.length && !first.loading && !follow;
  return (
    <div className="space-y-4">
      <p className="text-sm text-muted-foreground">{t("logSearch.intro")}</p>
      <AttackCard summary={attacks.data?.summary} hostNames={hostNames} isAdmin={isAdmin} />
      <FilterBar label={t("logSearch.view")} className="bg-card" search={<Input value={text} onChange={(event) => setText(event.target.value)} placeholder={t("logSearch.search")} aria-label={t("logSearch.search")} className="h-9" />}
        end={<>
          <label className="flex items-center gap-2 text-sm"><Switch size="sm" checked={follow} onCheckedChange={(value) => { setFollow(value); if (value) setMode("lines"); }} aria-label={t("logSearch.follow")} />{t("logSearch.follow")}</label>
          {isAdmin && <Button variant="outline" size="sm" onClick={() => setSettingsOpen(true)}><Settings className="h-4 w-4" />{t("logSearch.settings")}</Button>}
        </>}>
        <Select className={field} value={hostId} onChange={(event) => setHostId(event.target.value)} aria-label={t("logSearch.host")}>
          <option value="">{t("logSearch.allHosts")}</option>
          {[...hostNames].map(([id, name]) => <option key={id} value={id}>{name}</option>)}
        </Select>
        <Input className="h-9 w-44" value={source} onChange={(event) => setSource(event.target.value)} placeholder={t("logSearch.sources")} aria-label={t("logSearch.sources")} />
        <Select className={field} value={level} onChange={(event) => setLevel(event.target.value)} aria-label={t("logSearch.levelAll")}>
          <option value="">{t("logSearch.levelAll")}</option>
          <option value="warning">{t("logSearch.levelWarning")}</option>
          <option value="error">{t("logSearch.levelError")}</option>
        </Select>
        {!follow && <Segmented label={t("logSearch.range")} value={range} onValueChange={(value) => { setRange(value); setStamp(Date.now()); }} options={(Object.keys(ranges) as RangeKey[]).map((key) => ({ value: key, label: t(`logSearch.range_${key}`) }))} />}
        {!follow && <Segmented label={t("logSearch.mode")} value={mode} onValueChange={setMode} options={[{ value: "lines", label: t("logSearch.modeLines") }, { value: "clusters", label: t("logSearch.modeClusters") }]} />}
      </FilterBar>
      {follow ? <FollowView params={base} hostNames={hostNames} onOpen={setContextOf} />
        : first.error ? <ErrorNotice error={first.error} onRetry={first.reload} compact />
        : first.loading && !first.data ? <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin text-muted-foreground" />
        : mode === "clusters" ? <ClusterView data={first.data || undefined} />
        : (
          <div className="space-y-3">
            {first.data?.partial && <p className="text-xs text-warning">{t("logSearch.partial")}</p>}
            {showSources ? <EmptyState isAdmin={isAdmin} attacks={attacks.data?.summary} onSettings={() => setSettingsOpen(true)} />
              : <LineList lines={lines} hostNames={hostNames} onOpen={setContextOf} />}
            {cursor && <div className="flex justify-center"><Button variant="outline" size="sm" loading={loadingMore} onClick={() => void loadMore()}>{t("logSearch.loadMore")}</Button></div>}
          </div>
        )}
      {contextOf && <ContextDialog line={contextOf} hostNames={hostNames} onClose={() => setContextOf(null)} />}
      {settingsOpen && <CollectionDialog hostNames={hostNames} initialHost={hostId} onClose={() => { setSettingsOpen(false); setStamp(Date.now()); attacks.reload(); }} />}
    </div>
  );
}

function EmptyState({ isAdmin, attacks, onSettings }: { isAdmin: boolean; attacks?: AttackSummary; onSettings: () => void }) {
  const { t } = useI18n();
  const collecting = (useV8Query((signal) => v8Api.call<SettingsResponse>("GET", "/api/v8/log-search/settings", undefined, { signal }), [], { passSignal: true }).data?.usage.lines || 0) > 0 || Boolean(attacks?.sources);
  if (collecting) return <p className="py-12 text-center text-sm text-muted-foreground">{t("logSearch.empty")}</p>;
  return (
    <div className="space-y-3 py-10 text-center text-sm text-muted-foreground">
      <p>{t("logSearch.emptyNoSources")}</p>
      {isAdmin && <><p>{t("logSearch.emptyNoSourcesAdmin")}</p><Button variant="outline" size="sm" onClick={onSettings}><Settings className="h-4 w-4" />{t("logSearch.settings")}</Button></>}
    </div>
  );
}

function LineList({ lines, hostNames, onOpen, highlight, compact }: { lines: LogLine[]; hostNames: Map<string, string>; onOpen?: (line: LogLine) => void; highlight?: string; compact?: boolean }) {
  return (
    <ol className="divide-y divide-border/50 overflow-hidden rounded-xl border border-border/70 font-mono text-xs">
      {lines.map((line) => {
        const body = (
          <>
            <span className="shrink-0 tabular-nums text-muted-foreground">{clock(line.at)}</span>
            {!compact && <span className="hidden max-w-[10rem] shrink-0 truncate text-muted-foreground sm:inline">{hostNames.get(line.hostId) || line.hostId.slice(0, 13)}</span>}
            {!compact && <span className="hidden max-w-[12rem] shrink-0 truncate text-muted-foreground md:inline" title={line.source}>{line.source}</span>}
            <span className={cn("min-w-0 flex-1 whitespace-pre-wrap break-all", levelTone(line.level), line.level === "info" && "text-foreground")}>{line.message}</span>
          </>
        );
        return (
          <li key={line.id} className={cn(highlight === line.id && "bg-primary/10")}>
            {onOpen ? <PlainButton className="flex w-full items-start gap-3 px-3 py-1.5 text-left hover:bg-muted/50" onClick={() => onOpen(line)}>{body}</PlainButton>
              : <div className="flex items-start gap-3 px-3 py-1">{body}</div>}
          </li>
        );
      })}
    </ol>
  );
}

function FollowView({ params, hostNames, onOpen }: { params: URLSearchParams; hostNames: Map<string, string>; onOpen: (line: LogLine) => void }) {
  const { t } = useI18n();
  const [lines, setLines] = useState<LogLine[]>([]);
  const [error, setError] = useState<unknown>(null);
  const key = params.toString();
  useEffect(() => {
    let stopped = false;
    let newest = "";
    const seen = new Set<string>();
    let timer = 0;
    setLines([]);
    const tick = async () => {
      try {
        const page = new URLSearchParams(key);
        page.set("follow", "1");
        page.set("limit", "200");
        if (newest) page.set("from", newest);
        const response = await v8Api.call<SearchResponse>("GET", `/api/v8/log-search?${page.toString()}`);
        if (stopped) return;
        const fresh = (response.lines || []).filter((line) => !seen.has(line.id));
        fresh.forEach((line) => seen.add(line.id));
        if (fresh.length) {
          newest = fresh[fresh.length - 1].at;
          setLines((current) => [...current, ...fresh].slice(-followKeep));
        }
        setError(null);
      } catch (cause) {
        if (!stopped) setError(cause);
      }
      if (!stopped) timer = window.setTimeout(() => void tick(), followEvery);
    };
    void tick();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [key]);
  return (
    <div className="space-y-2">
      <p className="flex items-center gap-2 text-xs text-muted-foreground"><span className="h-2 w-2 animate-pulse rounded-full bg-success" />{t("logSearch.following")}</p>
      {error ? <ErrorNotice error={error} compact /> : null}
      {lines.length ? (
        <VirtualList
          items={lines}
          itemHeight={28}
          followBottom
          className="max-h-[calc(var(--panel-viewport-height,100dvh)-16rem)] divide-y divide-border/50 overflow-y-auto rounded-xl border border-border/70 font-mono text-xs"
          renderItem={(line) => (
            <PlainButton key={line.id} className="flex w-full items-start gap-3 px-3 py-1.5 text-left hover:bg-muted/50" onClick={() => onOpen(line)}>
              <span className="shrink-0 tabular-nums text-muted-foreground">{clock(line.at)}</span>
              <span className="hidden max-w-[10rem] shrink-0 truncate text-muted-foreground sm:inline">{hostNames.get(line.hostId) || line.hostId.slice(0, 13)}</span>
              <span className="hidden max-w-[12rem] shrink-0 truncate text-muted-foreground md:inline" title={line.source}>{line.source}</span>
              <span className={cn("min-w-0 flex-1 whitespace-pre-wrap break-all", levelTone(line.level), line.level === "info" && "text-foreground")}>{line.message}</span>
            </PlainButton>
          )}
        />
      ) : (
        <p className="py-10 text-center text-sm text-muted-foreground">{t("logSearch.empty")}</p>
      )}
    </div>
  );
}

function ClusterView({ data }: { data?: SearchResponse }) {
  const { t } = useI18n();
  const clusters = data?.clusters || [];
  if (!clusters.length) return <p className="py-12 text-center text-sm text-muted-foreground">{t("logSearch.empty")}</p>;
  return (
    <div className="space-y-2">
      <p className="text-xs text-muted-foreground">{t("logSearch.clustered", { n: data?.clustered || 0, m: clusters.length })}{data?.partial ? ` · ${t("logSearch.partial")}` : ""}</p>
      <ol className="divide-y divide-border/50 overflow-hidden rounded-xl border border-border/70">
        {clusters.map((cluster, index) => (
          <li key={index} className="flex items-start gap-3 px-3 py-2">
            <Badge variant="secondary" className="shrink-0 tabular-nums">{t("logSearch.clusterCount", { n: cluster.count })}</Badge>
            <div className="min-w-0 flex-1 space-y-0.5">
              <p className="break-all font-mono text-xs">{cluster.pattern}</p>
              {cluster.sample !== cluster.pattern && <p className="break-all font-mono text-micro text-muted-foreground">{cluster.sample}</p>}
            </div>
            <Button
              type="button"
              size="sm"
              variant="ghost"
              className="h-7 shrink-0 gap-1 px-2 text-xs"
              onClick={() => askAI({ prompt: t("logSearch.clusterAskPrompt", { n: cluster.count, pattern: cluster.pattern, sample: cluster.sample }) })}
            >
              <Sparkles className="h-3.5 w-3.5 text-primary" />
              {t("logSearch.clusterAskAI")}
            </Button>
          </li>
        ))}
      </ol>
    </div>
  );
}

function ContextDialog({ line, hostNames, onClose }: { line: LogLine; hostNames: Map<string, string>; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const context = useV8Query((signal) => v8Api.call<{ lines: LogLine[] }>("GET", `/api/v8/log-search/context/${encodeURIComponent(line.id)}?n=50`, undefined, { signal }), [line.id], { passSignal: true });
  const centre = useRef<HTMLDivElement>(null);
  useEffect(() => {
    centre.current?.querySelector(".bg-primary\\/10")?.scrollIntoView({ block: "center" });
  }, [context.data]);
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-4xl">
        <DialogHeader>
          <DialogTitle>{t("logSearch.contextTitle")}</DialogTitle>
          <DialogDescription>{hostNames.get(line.hostId) || line.hostId} · {line.source} · {formatTimestamp(line.at)} · {t("logSearch.contextHint")}</DialogDescription>
        </DialogHeader>
        <div ref={centre} className="min-h-0 overflow-y-auto">
          {context.error ? <ErrorNotice error={context.error} compact />
            : !context.data ? <Loader2 className="mx-auto my-8 h-5 w-5 animate-spin text-muted-foreground" />
            : <LineList lines={context.data.lines} hostNames={hostNames} highlight={line.id} compact />}
        </div>
        <div className="flex justify-end gap-2">
          <Button variant="outline" size="sm" onClick={() => void copyText((context.data?.lines || [line]).map((item) => `${item.at} ${item.message}`).join("\n")).then(() => toast(t("logSearch.copied")))}><Copy className="h-4 w-4" />{t("logSearch.copy")}</Button>
          <Button size="sm" onClick={onClose}>{t("logSearch.close")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function AttackCard({ summary, hostNames, isAdmin }: { summary?: AttackSummary; hostNames: Map<string, string>; isAdmin: boolean }) {
  const { t } = useI18n();
  const [open, setOpen] = useState<string | null>(null);
  if (!summary || !summary.sources) return null;
  const totals = summary.days.reduce((sum, day) => ({ requests: sum.requests + day.requests, notFound: sum.notFound + day.notFound, signatures: sum.signatures + day.signatures }), { requests: 0, notFound: 0, signatures: 0 });
  const flagged = summary.attackers.filter((item) => item.flagged).length;
  return (
    <Card>
      <CardContent className="space-y-3 pt-5">
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <h3 className="flex items-center gap-2 text-sm font-medium"><ShieldAlert className="h-4 w-4 text-warning" />{t("logSearch.attacks")}</h3>
          <p className="text-xs text-muted-foreground">{t("logSearch.attacksIntro")}</p>
        </div>
        <div className="grid grid-cols-2 gap-3 text-sm sm:grid-cols-4">
          {[[t("logSearch.attackRequests"), totals.requests], [t("logSearch.attack404"), totals.notFound], [t("logSearch.attackSignatures"), totals.signatures], [t("logSearch.attackFlagged"), flagged]].map(([label, value]) => (
            <div key={String(label)} className="rounded-lg bg-muted/40 px-3 py-2"><p className="text-micro text-muted-foreground">{label}</p><p className="text-lg font-semibold tabular-nums">{Number(value).toLocaleString()}</p></div>
          ))}
        </div>
        {!summary.attackers.length ? <p className="text-sm text-muted-foreground">{t("logSearch.attacksNone")}</p> : (
          <ol className="divide-y divide-border/50 rounded-xl border border-border/70 text-sm">
            {summary.attackers.slice(0, 8).map((item) => {
              const key = item.hostId + item.client;
              return (
                <li key={key}>
                  <PlainButton className="flex w-full flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-left hover:bg-muted/50" onClick={() => setOpen(open === key ? null : key)} aria-expanded={open === key}>
                    <span className="font-mono">{item.client}</span>
                    {item.flagged && <Badge variant="danger">{t("logSearch.attackFlagged")}</Badge>}
                    <span className="text-xs text-muted-foreground">{hostNames.get(item.hostId) || item.hostId.slice(0, 13)}</span>
                    <span className="flex flex-wrap gap-1">{Object.entries(item.signatures).map(([name, hits]) => <Badge key={name} variant="warning">{t(`logSearch.sig_${name}`)} {hits}</Badge>)}</span>
                    <span className="ml-auto text-xs tabular-nums text-muted-foreground">{t("logSearch.attackRequests")} {item.requests} · 404 {item.notFound}</span>
                  </PlainButton>
                  {open === key && (item.paths.length > 0 || isAdmin) && (
                    <div className="space-y-1 px-3 pb-3">
                      {item.paths.length > 0 && <p className="text-micro text-muted-foreground">{t("logSearch.attackPaths")}</p>}
                      {item.paths.map((path) => <p key={path} className="break-all font-mono text-xs">{path}</p>)}
                      {isAdmin && <div className="pt-1.5"><BlockButton hostId={item.hostId} ip={item.client} hostName={hostNames.get(item.hostId) || item.hostId} /></div>}
                    </div>
                  )}
                </li>
              );
            })}
          </ol>
        )}
      </CardContent>
    </Card>
  );
}

function CollectionDialog({ hostNames, initialHost, onClose }: { hostNames: Map<string, string>; initialHost: string; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [hostId, setHostId] = useState(initialHost || [...hostNames.keys()][0] || "");
  const [draft, setDraft] = useState<Array<{ kind: string; target: string }> | null>(null);
  const [kind, setKind] = useState<string>("service");
  const [target, setTarget] = useState("");
  const [invalid, setInvalid] = useState(false);
  const [saving, setSaving] = useState(false);
  const sources = useV8Query((signal) => (hostId ? v8Api.call<SourcesResponse>("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/log-sources`, undefined, { signal }) : Promise.resolve(null)), [hostId], { passSignal: true });
  const settings = useV8Query((signal) => v8Api.call<SettingsResponse>("GET", "/api/v8/log-search/settings", undefined, { signal }), [], { passSignal: true });
  const [retention, setRetention] = useState("");
  const [cap, setCap] = useState("");
  useEffect(() => {
    setDraft(null);
    setInvalid(false);
  }, [hostId]);
  useEffect(() => {
    if (!settings.data) return;
    setRetention(String(settings.data.settings.retentionDays));
    setCap(String(Math.round(settings.data.settings.capBytes / 2 ** 30)));
  }, [settings.data]);
  const platform = sources.data?.platform || "linux";
  // The panel's own sources (K8s Warning events) are not collected by the
  // Agent and can't be removed here.
  const list = draft ?? (sources.data?.sources || []).filter((item) => !panelKinds.has(item.kind)).map((item) => ({ kind: item.kind, target: item.target }));
  const stored = new Map((sources.data?.sources || []).map((item) => [`${item.kind}:${item.target}`, item]));
  const allowedKinds = kinds.filter((item) => platform !== "windows" || (item !== "service" && item !== "pod"));
  useEffect(() => {
    if (!allowedKinds.includes(kind as (typeof kinds)[number])) setKind(allowedKinds[0]);
  }, [platform]); // eslint-disable-line react-hooks/exhaustive-deps
  const add = () => {
    const value = target.trim();
    if (!value || list.some((item) => item.kind === kind && item.target === value)) return;
    if (!validSource(kind, value, platform)) {
      setInvalid(true);
      return;
    }
    setDraft([...list, { kind, target: value }]);
    setTarget("");
  };
  const saveSources = async () => {
    setSaving(true);
    try {
      await v8Api.call("PUT", `/api/v8/hosts/${encodeURIComponent(hostId)}/log-sources`, { sources: list });
      toast(t("logSearch.saved"));
      setDraft(null);
      sources.reload();
    } catch (error) {
      toast(t("logSearch.saveFailed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  };
  const saveStorage = async () => {
    setSaving(true);
    try {
      await v8Api.call("PUT", "/api/v8/log-search/settings", { retentionDays: Number(retention), capBytes: Number(cap) * 2 ** 30 });
      toast(t("logSearch.saved"));
      settings.reload();
    } catch (error) {
      toast(t("logSearch.saveFailed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  };
  const usage = settings.data?.usage;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("logSearch.settingsTitle")}</DialogTitle>
          <DialogDescription>{t("logSearch.settingsIntro")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <Field label={t("logSearch.host")}>
            <Select value={hostId} onChange={(event) => setHostId(event.target.value)}>
              {!hostId && <option value="">{t("logSearch.pickHost")}</option>}
              {[...hostNames].map(([id, name]) => <option key={id} value={id}>{name}</option>)}
            </Select>
          </Field>
          {sources.error ? <ErrorNotice error={sources.error} compact /> : sources.data && (
            <>
              {!sources.data.supported && <p className="rounded-lg bg-warning/10 px-3 py-2 text-xs text-warning">{t("logSearch.unsupported")}</p>}
              {!list.length ? <p className="text-sm text-muted-foreground">{t("logSearch.noSources")}</p> : (
                <ul className="divide-y divide-border/50 rounded-xl border border-border/70 text-sm">
                  {list.map((item) => {
                    const state = stored.get(`${item.kind}:${item.target}`);
                    return (
                      <li key={`${item.kind}:${item.target}`} className="flex items-center gap-3 px-3 py-2">
                        <Badge variant="secondary" className="shrink-0">{t(`logSearch.kind_${item.kind}`)}</Badge>
                        <div className="min-w-0 flex-1">
                          <p className="break-all font-mono text-xs">{item.target}</p>
                          {state && (state.lines > 0 || state.error) && (
                            <p className={cn("text-micro", state.error ? "text-destructive" : "text-muted-foreground")}>
                              {state.error || [t("logSearch.sourceLines", { n: state.lines }), state.lastAt ? t("logSearch.sourceLast", { time: formatTimestamp(state.lastAt) }) : "", state.dropped ? t("logSearch.sourceDropped", { n: state.dropped }) : ""].filter(Boolean).join(" · ")}
                            </p>
                          )}
                        </div>
                        <Button variant="ghost" size="sm" aria-label={t("logSearch.remove")} onClick={() => setDraft(list.filter((other) => other !== item))}><Trash2 className="h-4 w-4" /></Button>
                      </li>
                    );
                  })}
                </ul>
              )}
              {/* Fixed columns: an auto-width kind picker resized with each
                  choice and pushed the input and button onto other lines. */}
              <div className="grid gap-2 sm:grid-cols-[11rem_minmax(0,1fr)_auto] sm:items-center">
                <Select className="h-9 w-full" value={kind} onChange={(event) => { setKind(event.target.value); setInvalid(false); }} aria-label={t("logSearch.kind")}>
                  {allowedKinds.map((item) => <option key={item} value={item}>{t(`logSearch.kind_${item}`)}</option>)}
                </Select>
                <Input className="h-9 w-full min-w-0" value={target} aria-invalid={invalid || undefined} onChange={(event) => { setTarget(event.target.value); setInvalid(false); }} onKeyDown={(event) => event.key === "Enter" && add()} placeholder={t(`logSearch.targetHint_${kind}`)} aria-label={t("logSearch.target")} />
                <Button variant="outline" size="sm" className="h-9 justify-self-start" disabled={!target.trim() || list.length >= 16} onClick={add}><Plus className="h-4 w-4" />{t("logSearch.add")}</Button>
              </div>
              {invalid && <p role="alert" className="text-xs text-destructive">{t(`logSearch.invalid_${kind}`)}</p>}
              {platform === "windows" && <p className="text-micro text-muted-foreground">{t("logSearch.windowsNoService")}</p>}
              <div className="flex justify-end"><Button size="sm" disabled={!draft} loading={saving} onClick={() => void saveSources()}>{t("logSearch.save")}</Button></div>
            </>
          )}
          <div className="space-y-3 border-t border-border/60 pt-4">
            <p className="text-sm font-medium">{t("logSearch.storage")}</p>
            {usage && <p className="text-xs text-muted-foreground">{t("logSearch.usage", { used: formatBytes(usage.bytes), cap: formatBytes(usage.capBytes), lines: usage.lines.toLocaleString() })}</p>}
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t("logSearch.retention")}><Input type="number" min={1} max={90} value={retention} onChange={(event) => setRetention(event.target.value)} /></Field>
              <Field label={t("logSearch.cap")}><Input type="number" min={1} max={500} value={cap} onChange={(event) => setCap(event.target.value)} /></Field>
            </div>
            <p className="text-micro text-muted-foreground">{t("logSearch.storageHint")}</p>
            <div className="flex justify-end gap-2">
              <Button variant="outline" size="sm" loading={saving} disabled={!retention || !cap} onClick={() => void saveStorage()}>{t("logSearch.saveStorage")}</Button>
              <Button size="sm" onClick={onClose}>{t("logSearch.close")}</Button>
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
