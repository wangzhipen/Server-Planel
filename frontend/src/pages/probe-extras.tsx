import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { StatusDomainField, cleanStatusDomain } from "@/pages/probe-status-domain";
import { useEffect, useState } from "react";
import { CheckCircle2, Copy, ExternalLink, Globe2, Import, Link2, ListPlus, Plus, RefreshCw, Trash2, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n, listSep, translate } from "@/i18n";
import "@/i18n/pages/probe-extras";
import { errorMessage, responseError } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { NoticeEditor, type Notice } from "./probe-api";
import { parseWebsiteList } from "@/pages/operations-pages";
import { NodePicker, fmtMs, inputClass, pct, type ProbeNode, type Tx } from "./probe-parts";
import { panelOrigin } from "@/lib/desktop";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import "@/i18n/pages/pages-probe-extras";

export type Window = { days?: number[]; start: string; end: string };
export type NodeStat = { node: string; name: string; runs: number; ok: number; availability: number; avgMs: number; p50Ms: number; p95Ms: number; p99Ms: number; maxMs: number };

const WEEKDAYS = [1, 2, 3, 4, 5, 6, 0];

function dayName(day: number, tx: Tx) {
  return [tx("日", "Sun"), tx("一", "Mon"), tx("二", "Tue"), tx("三", "Wed"), tx("四", "Thu"), tx("五", "Fri"), tx("六", "Sat")][day];
}

/** Describes a window in one line: 每天 03:00–04:00, 周六、日 23:00–次日 01:00. */
export function windowText(window: Window, tx: Tx) {
  const days = !window.days?.length ? tx("每天", "Daily") : window.days.length === 5 && [1, 2, 3, 4, 5].every((day) => window.days?.includes(day)) ? tx("工作日", "Weekdays") : window.days.length === 2 && window.days.includes(0) && window.days.includes(6) ? tx("周末", "Weekends") : tx("周", "") + [...window.days].sort((a, b) => (a || 7) - (b || 7)).map((day) => dayName(day, tx)).join(tx("、", ", "));
  const overnight = window.end <= window.start;
  return `${days} ${window.start}–${overnight ? tx("次日 ", "next day ") : ""}${window.end}`;
}

/** Maintenance windows of a check: no probes and no alerts while one is open. */
export function MaintenanceEditor({ value, onChange }: { value: Window[]; onChange: (value: Window[]) => void }) {
  const { t, tx } = useI18n();
  const set = (index: number, patch: Partial<Window>) => onChange(value.map((item, at) => (at === index ? { ...item, ...patch } : item)));
  const presets: Array<[string, number[] | undefined]> = [[t("pagesProbeExtras.daily"), undefined], [t("pagesProbeExtras.weekdays"), [1, 2, 3, 4, 5]], [t("pagesProbeExtras.weekends"), [0, 6]]];
  return (
    <div className="space-y-2 rounded-lg border p-3">
      <div className="flex items-center gap-2">
        <p className="text-sm font-medium">{t("pagesProbeExtras.maintenanceWindows")}</p>
        <Button type="button" size="sm" variant="ghost" className="ml-auto h-7" disabled={value.length >= 10} onClick={() => onChange([...value, { start: "03:00", end: "04:00" }])}><Plus className="h-3.5 w-3.5" />{t("pagesProbeExtras.add")}</Button>
      </div>
      <p className="text-xs text-muted-foreground">{t("pagesProbeExtras.noProbesNoAlerts")}</p>
      {value.map((window, index) => (
        <div key={index} className="space-y-2 rounded-lg bg-muted/40 p-2">
          <div className="flex flex-wrap items-center gap-1.5">
            {presets.map(([label, days]) => {
              const on = JSON.stringify(window.days || []) === JSON.stringify(days || []);
              return <PlainButton key={label} type="button" onClick={() => set(index, { days })} className={cn("h-7 rounded-full border px-3 text-xs", on ? "border-primary bg-primary/10 text-primary" : "text-muted-foreground")}>{label}</PlainButton>;
            })}
            <span className="mx-1 h-4 w-px bg-border" />
            {WEEKDAYS.map((day) => {
              const on = (window.days || []).includes(day);
              return <PlainButton key={day} type="button" aria-pressed={on} onClick={() => { const days = on ? (window.days || []).filter((item) => item !== day) : [...(window.days || []), day]; set(index, { days: days.length ? days : undefined }); }} className={cn("h-7 w-7 rounded-full border text-xs", on ? "border-primary bg-primary/10 text-primary" : "text-muted-foreground")}>{dayName(day, tx)}</PlainButton>;
            })}
          </div>
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <Input type="time" className={cn(inputClass, "h-8 w-28")} value={window.start} onChange={(event) => set(index, { start: event.target.value })} aria-label={t("pagesProbeExtras.start")} />
            <span>—</span>
            <Input type="time" className={cn(inputClass, "h-8 w-28")} value={window.end} onChange={(event) => set(index, { end: event.target.value })} aria-label={t("pagesProbeExtras.end")} />
            <span className="text-muted-foreground">{windowText(window, tx)}</span>
            <Button type="button" size="sm" variant="ghost" className="ml-auto h-7 text-destructive hover:text-destructive" onClick={() => onChange(value.filter((_, at) => at !== index))} aria-label={t("pagesProbeExtras.removeWindow")}><Trash2 className="h-3.5 w-3.5" /></Button>
          </div>
        </div>
      ))}
    </div>
  );
}

/** Availability and the response time distribution per node over 24 hours. */
export function NodeStatsTable({ stats }: { stats: NodeStat[] }) {
  const { t } = useI18n();
  if (!stats.length) return <p className="text-sm text-muted-foreground">{t("pagesProbeExtras.noDataInThe")}</p>;
  const head = "text-right";
  return (
    <div className="overflow-x-auto">
      <Table className="min-w-[640px]">
        <TableHeader><TableRow><TableHead className={cn(head, "text-left")}>{t("pagesProbeExtras.node")}</TableHead><TableHead className={head}>{t("pagesProbeExtras.availability")}</TableHead><TableHead className={head}>{t("pagesProbeExtras.runs")}</TableHead><TableHead className={head}>{t("pagesProbeExtras.avg")}</TableHead><TableHead className={head}>P50</TableHead><TableHead className={head}>P95</TableHead><TableHead className={head}>P99</TableHead><TableHead className={head}>{t("pagesProbeExtras.max")}</TableHead></TableRow></TableHeader>
        <TableBody className="tabular-nums">
          {stats.map((stat) => (
            <TableRow key={stat.node} className={cn(stat.node === "*" && "bg-muted/20 font-medium")}>
              <TableCell>{stat.name || stat.node}</TableCell>
              <TableCell className={cn("text-right", stat.availability >= 0 && stat.availability < 99 && "text-warning", stat.availability >= 0 && stat.availability < 95 && "text-destructive")}>{pct(stat.availability)}</TableCell>
              <TableCell className="text-right text-muted-foreground">{stat.ok}/{stat.runs}</TableCell>
              <TableCell className="text-right">{stat.ok ? fmtMs(stat.avgMs) : "—"}</TableCell>
              <TableCell className="text-right">{stat.ok ? fmtMs(stat.p50Ms) : "—"}</TableCell>
              <TableCell className="text-right">{stat.ok ? fmtMs(stat.p95Ms) : "—"}</TableCell>
              <TableCell className="text-right">{stat.ok ? fmtMs(stat.p99Ms) : "—"}</TableCell>
              <TableCell className="text-right">{stat.ok ? fmtMs(stat.maxMs) : "—"}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

type BatchKind = "http" | "ssl" | "tcp" | "ping" | "dns";
type Line = { target: string; name: string; status: "pending" | "ok" | "failed"; message?: string };

/** Turns one pasted line into a target and an optional name ("官网 https://…" or "https://…"). */
function parseLine(line: string): { name: string; target: string } {
  const parts = line.trim().split(/\s+/);
  if (parts.length > 1) return { name: parts.slice(0, -1).join(" "), target: parts[parts.length - 1] };
  return { name: "", target: parts[0] || "" };
}

function hostOf(target: string) {
  return target.replace(/^https?:\/\//, "").split(/[/:?#]/)[0];
}

/** Adds many checks at once, optionally from the panel's websites. */
export function BatchAdd({ nodes, onClose, onDone }: { nodes: ProbeNode[]; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [text, setText] = useState("");
  const [kind, setKind] = useState<BatchKind>("http");
  const [port, setPort] = useState(443);
  const [withCert, setWithCert] = useState(true);
  const [selected, setSelected] = useState<string[]>(["panel"]);
  const [interval, setInterval] = useState(300);
  const [lines, setLines] = useState<Line[]>([]);
  const [busy, setBusy] = useState(false);
  const [importHost, setImportHost] = useState("");
  const [importing, setImporting] = useState(false);
  const hostNodes = nodes.filter((node) => node.kind === "host");
  const importSites = async () => {
    if (!importHost) return;
    setImporting(true);
    try {
      const response = await v8Api.runHostOperation(importHost, "website", { area: "website", action: "list" } as never);
      const result = (response as unknown as { result?: Record<string, unknown> }).result || {};
      const output = typeof result.output === "string" ? result.output : "";
      const sites = parseWebsiteList(output).sites.filter((site) => site.enabled);
      if (!sites.length) { toast(t("pagesProbeExtras.noEnabledSitesOn")); return; }
      const urls = sites.map((site) => `${site.domain} ${site.port === 443 ? `https://${site.domain}/` : site.port === 80 || !site.port ? `http://${site.domain}/` : `http://${site.domain}:${site.port}/`}`);
      setKind("http");
      setText((current) => [current.trim(), ...urls].filter(Boolean).join("\n"));
      toast(t("pagesProbeExtras.importedSites", { n: sites.length }));
    } catch (error) {
      toast(t("pagesProbeExtras.couldNotReadThe"), errorMessage(error, t));
    } finally {
      setImporting(false);
    }
  };
  const run = async () => {
    const entries = text.split("\n").map(parseLine).filter((entry) => entry.target);
    if (!entries.length) return;
    // An https site also gets a certificate check when asked.
    const jobs: Array<{ name: string; spec: Record<string, unknown>; label: string }> = [];
    for (const entry of entries) {
      const name = entry.name || (kind === "http" ? hostOf(entry.target) : entry.target);
      if (kind === "http") {
        jobs.push({ name, spec: { kind: "http", target: entry.target }, label: entry.target });
        if (withCert && /^https:\/\//.test(entry.target)) jobs.push({ name: t("pagesProbeExtras.certificate", { n: name }), spec: { kind: "ssl", target: hostOf(entry.target), port: 443 }, label: t("pagesProbeExtras.certificate2", { t: hostOf(entry.target) }) });
      } else if (kind === "tcp" || kind === "ssl") {
        jobs.push({ name, spec: { kind, target: entry.target, port }, label: `${entry.target}:${port}` });
      } else {
        jobs.push({ name, spec: { kind, target: entry.target }, label: entry.target });
      }
    }
    if (jobs.length > 100) { toast(t("pagesProbeExtras.atMost100At")); return; }
    setBusy(true);
    const state: Line[] = jobs.map((job) => ({ target: job.label, name: job.name, status: "pending" }));
    setLines([...state]);
    for (let index = 0; index < jobs.length; index++) {
      const job = jobs[index];
      try {
        const response = await v8Api.createProbeCheck({ name: job.name, spec: job.spec, nodes: selected, interval, rules: { failCount: 2, quorum: "majority", certDays: 14 }, enabled: true, endAt: "" });
        if (!response.success) throw responseError(response, t);
        state[index] = { ...state[index], status: "ok" };
      } catch (error) {
        state[index] = { ...state[index], status: "failed", message: errorMessage(error, t) };
      }
      setLines([...state]);
    }
    setBusy(false);
    const failed = state.filter((line) => line.status === "failed").length;
    toast(failed ? t("pagesProbeExtras.doneFailed", { f: failed }) : t("pagesProbeExtras.addedProbes", { n: state.length }));
    onDone();
  };
  const kinds: Array<[BatchKind, string]> = [["http", t("pagesProbeExtras.website")], ["ssl", t("pagesProbeExtras.ssl")], ["tcp", "TCP"], ["ping", "PING"], ["dns", "DNS"]];
  const done = lines.length > 0 && !busy;
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-2xl grid-cols-[minmax(0,1fr)] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><ListPlus className="h-4 w-4" />{t("pagesProbeExtras.addProbesInBulk")}</DialogTitle>
          <DialogDescription>{t("pagesProbeExtras.oneTargetPerLine")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <TabBar className="flex-wrap">
            {kinds.map(([value, label]) => <TabBarItem key={value} active={kind === value} onClick={() => { setKind(value); if (value === "ssl") setPort(443); }}>{label}</TabBarItem>)}
          </TabBar>
          <Textarea className="min-h-[140px] w-full rounded-lg border bg-background px-3 py-2 font-mono text-sm" value={text} disabled={busy} onChange={(event) => setText(event.target.value)} placeholder={kind === "http" ? t("pagesProbeExtras.siteHttpsWwwExample") : kind === "dns" ? "example.com\nmail.example.com" : "db.example.com\n203.0.113.10"} />
          {hostNodes.length > 0 && kind === "http" && (
            <div className="flex flex-wrap items-center gap-2 rounded-lg border border-dashed p-2 text-xs">
              <Globe2 className="h-4 w-4 text-muted-foreground" />
              <span className="text-muted-foreground">{t("pagesProbeExtras.importThePanelS")}</span>
              <Select className={cn(inputClass, "h-8 w-40")} value={importHost} onChange={(event) => setImportHost(event.target.value)} aria-label={t("pagesProbeExtras.host")}>
                <option value="">{t("pagesProbeExtras.chooseAHost")}</option>
                {hostNodes.map((node) => <option key={node.id} value={node.id}>{node.name}</option>)}
              </Select>
              <Button type="button" size="sm" variant="outline" className="h-8" disabled={!importHost || importing || busy} onClick={() => void importSites()}>{importing ? <RefreshCw className="h-3.5 w-3.5 animate-spin" /> : <Import className="h-3.5 w-3.5" />}{t("pagesProbeExtras.import")}</Button>
            </div>
          )}
          <div className="grid gap-3 sm:grid-cols-2">
            {(kind === "tcp" || kind === "ssl") && <label className="space-y-1 text-xs text-muted-foreground">{t("pagesProbeExtras.port")}<Input className={`w-auto ${inputClass}`} inputMode="numeric" value={port || ""} onChange={(event) => setPort(Number(event.target.value) || 0)} /></label>}
            <label className="space-y-1 text-xs text-muted-foreground">{t("pagesProbeExtras.every")}
              <Select className={`w-auto ${inputClass}`} value={interval} onChange={(event) => setInterval(Number(event.target.value))}>{[60, 300, 600, 1800, 3600].map((value) => <option key={value} value={value}>{value < 3600 ? t("pagesProbeExtras.min", { n: value / 60 }) : t("pagesProbeExtras.n1Hour")}</option>)}</Select>
            </label>
          </div>
          {kind === "http" && <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={withCert} onChange={(event) => setWithCert(event.target.checked)} />{t("pagesProbeExtras.alsoAddACertificate")}</label>}
          <div className="space-y-1.5"><p className="text-xs text-muted-foreground">{t("pagesProbeExtras.nodes")}</p><NodePicker nodes={nodes} value={selected} onChange={(value) => setSelected(value.length ? value : ["panel"])} kind={kind} /></div>
          {lines.length > 0 && (
            <div className="max-h-56 divide-y overflow-y-auto rounded-lg border text-xs">
              {lines.map((line, index) => (
                <div key={index} className="flex items-center gap-2 px-3 py-1.5">
                  {line.status === "ok" ? <CheckCircle2 className="h-3.5 w-3.5 text-success" /> : line.status === "failed" ? <XCircle className="h-3.5 w-3.5 text-destructive" /> : <RefreshCw className={cn("h-3.5 w-3.5 text-muted-foreground", busy && "animate-spin")} />}
                  <span className="font-medium">{line.name}</span>
                  <span className="min-w-0 flex-1 truncate font-mono text-muted-foreground">{line.target}</span>
                  {line.message && <span className="max-w-[45%] truncate text-destructive" title={line.message}>{line.message}</span>}
                </div>
              ))}
            </div>
          )}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={onClose} disabled={busy}>{done ? t("pagesProbeExtras.done") : t("common.cancel")}</Button>
            {!done && <Button onClick={() => void run()} disabled={busy || !text.trim()}>{busy && <RefreshCw className="h-4 w-4 animate-spin" />}{t("pagesProbeExtras.add2", { n: text.split("\n").filter((line) => line.trim()).length })}</Button>}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

export type StatusPageItem = { id: string; token: string; title: string; description?: string; checks: string[]; showTargets: boolean; enabled: boolean; domain?: string; notices?: Notice[]; createdAt: string; updatedAt: string };

function pageURL(token: string) {
  return `${panelOrigin()}/status/${token}`;
}

/** Public, read-only status pages built from chosen checks. */
export function StatusPages({ checks }: { checks: Array<{ id: string; name: string; spec: { target: string } }> }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [pages, setPages] = useState<StatusPageItem[] | null>(null);
  const [editing, setEditing] = useState<Partial<StatusPageItem> | null>(null);
  const [busy, setBusy] = useState("");
  const load = () => v8Api.call<{ success: boolean; pages: StatusPageItem[] }>("GET", "/api/v8/probe/status-pages").then((response) => setPages(response.pages || [])).catch((error) => { setPages([]); toast(t("pagesProbeExtras.loadFailed"), errorMessage(error, t)); });
  useEffect(() => { void load(); }, []); // eslint-disable-line react-hooks/exhaustive-deps
  const save = async (page: Partial<StatusPageItem>, rotate = false) => {
    setBusy(page.id || "new");
    try {
      const body = { title: page.title || "", description: page.description || "", checks: page.checks || [], showTargets: Boolean(page.showTargets), enabled: page.enabled !== false, rotate, domain: cleanStatusDomain(page.domain || "") ?? "", notices: (page.notices || []).filter((notice) => notice.title.trim()) };
      await (page.id ? v8Api.call("PUT", `/api/v8/probe/status-pages/${encodeURIComponent(page.id)}`, body) : v8Api.call("POST", "/api/v8/probe/status-pages", body));
      toast(rotate ? t("pagesProbeExtras.newLinkIssuedThe") : t("pagesProbeExtras.saved"));
      setEditing(null);
      await load();
    } catch (error) {
      toast(t("pagesProbeExtras.couldNotSave"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const remove = async (page: StatusPageItem) => {
    if (!await confirm(t("pagesProbeExtras.deleteTheStatusPage", { n: page.title }), { title: t("pagesProbeExtras.deleteStatusPage"), confirmLabel: t("pagesProbeExtras.delete"), destructive: true })) return;
    setBusy(page.id);
    try {
      await v8Api.call("DELETE", `/api/v8/probe/status-pages/${encodeURIComponent(page.id)}`);
      await load();
    } catch (error) {
      toast(t("pagesProbeExtras.couldNotDelete"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const copy = async (page: StatusPageItem) => {
    try { await navigator.clipboard.writeText(pageURL(page.token)); toast(t("pagesProbeExtras.linkCopied")); } catch { toast(pageURL(page.token)); }
  };
  const names = Object.fromEntries(checks.map((check) => [check.id, check.name]));
  return (
    <div className="space-y-4">
      {confirmDialog}
      <Card>
        <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
          <div><CardTitle className="flex items-center gap-2 text-base"><Link2 className="h-4 w-4 text-primary" />{t("pagesProbeExtras.statusPages")}</CardTitle><CardDescription>{t("pagesProbeExtras.turnChosenProbesInto")}</CardDescription></div>
          <Button size="sm" onClick={() => setEditing({ title: "", checks: [], showTargets: false, enabled: true })} disabled={!checks.length}><Plus className="h-4 w-4" />{t("pagesProbeExtras.newStatusPage")}</Button>
        </CardHeader>
        <CardContent>
          {!checks.length ? <p className="text-sm text-muted-foreground">{t("pagesProbeExtras.createScheduledProbesFirst")}</p>
            : pages === null ? <RefreshCw className="mx-auto my-6 h-5 w-5 animate-spin" />
            : !pages.length ? <p className="text-sm text-muted-foreground">{t("pagesProbeExtras.noStatusPagesYet")}</p>
            : (
              <div className="divide-y rounded-lg border">
                {pages.map((page) => (
                  <div key={page.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
                    <div className="min-w-[14rem] flex-1">
                      <p className="flex flex-wrap items-center gap-2 text-sm font-medium">{page.enabled ? <Badge variant="success">{t("pagesProbeExtras.public")}</Badge> : <Badge variant="secondary">{t("pagesProbeExtras.off")}</Badge>}{page.title}{(page.notices || []).some((notice) => !notice.resolved) && <Badge variant="warning">{t("pagesProbeExtras.openNotices", { n: (page.notices || []).filter((notice) => !notice.resolved).length })}</Badge>}</p>
                      <p className="mt-0.5 truncate text-xs text-muted-foreground">{page.checks.map((id) => names[id] || t("pagesProbeExtras.deletedProbe")).join(listSep())}{page.showTargets ? t("pagesProbeExtras.targetsShown") : ""}</p>
                      <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">{pageURL(page.token)}</p>
                      {page.domain && <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">https://{page.domain}/</p>}
                    </div>
                    <span className="text-xs text-muted-foreground">{formatTimestamp(page.updatedAt)}</span>
                    <div className="flex gap-1">
                      <Button size="sm" variant="ghost" title={t("pagesProbeExtras.copyLink")} aria-label={t("pagesProbeExtras.copyLink")} onClick={() => void copy(page)}><Copy className="h-3.5 w-3.5" /></Button>
                      <Button size="sm" variant="ghost" title={translate("probe-extras.copyMarkdownSvgBadge")} onClick={() => { const md = `![${page.title}](${pageURL(page.token)}/badge.svg)`; navigator.clipboard.writeText(md).then(() => toast(translate("probe-extras.badgeMarkdownCopied"))).catch(() => toast(md)); }}>{translate("probe-extras.badge")}</Button>
                      <a className="inline-flex h-8 items-center rounded-md px-2 text-xs text-muted-foreground hover:bg-muted hover:text-foreground" href={`${pageURL(page.token)}/summary.json`} target="_blank" rel="noreferrer" title={translate("probe-extras.jsonSummary")}>JSON</a>
                      <a className="inline-flex h-8 items-center rounded-md px-2 text-muted-foreground hover:bg-muted hover:text-foreground" href={pageURL(page.token)} target="_blank" rel="noreferrer" title={t("pagesProbeExtras.open")} aria-label={t("pagesProbeExtras.open")}><ExternalLink className="h-3.5 w-3.5" /></a>
                      <Button size="sm" variant="ghost" onClick={() => setEditing(page)}>{t("pagesProbeExtras.edit")}</Button>
                      <Button size="sm" variant="ghost" disabled={busy === page.id} onClick={async () => { if (await confirm(t("pagesProbeExtras.afterRotatingTheOld"), { title: t("pagesProbeExtras.rotateLink"), confirmLabel: t("pagesProbeExtras.rotate") })) void save(page, true); }}>{t("pagesProbeExtras.rotate2")}</Button>
                      <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" disabled={busy === page.id} onClick={() => void remove(page)} aria-label={t("pagesProbeExtras.delete")}><Trash2 className="h-3.5 w-3.5" /></Button>
                    </div>
                  </div>
                ))}
              </div>
            )}
        </CardContent>
      </Card>
      {editing && (
        <Dialog open onOpenChange={(open) => !open && !busy && setEditing(null)}>
          <DialogContent className="max-w-lg grid-cols-[minmax(0,1fr)] overflow-y-auto">
            <DialogHeader><DialogTitle>{editing.id ? t("pagesProbeExtras.editStatusPage") : t("pagesProbeExtras.newStatusPage")}</DialogTitle><DialogDescription>{t("pagesProbeExtras.thePageRefreshesEvery")}</DialogDescription></DialogHeader>
            <div className="space-y-3">
              <Input className={`w-auto ${inputClass}`} value={editing.title || ""} maxLength={80} placeholder={t("pagesProbeExtras.titleEGService")} onChange={(event) => setEditing({ ...editing, title: event.target.value })} />
              <Textarea className="min-h-[60px] w-full rounded-lg border bg-background px-3 py-2 text-sm" value={editing.description || ""} maxLength={500} placeholder={t("pagesProbeExtras.descriptionOptional")} onChange={(event) => setEditing({ ...editing, description: event.target.value })} />
              <div className="space-y-1.5">
                <p className="text-xs text-muted-foreground">{t("pagesProbeExtras.probesOnThePage")}</p>
                <div className="max-h-56 space-y-1 overflow-y-auto rounded-lg border p-2">
                  {checks.map((check) => {
                    const on = (editing.checks || []).includes(check.id);
                    return <label key={check.id} className="flex items-center gap-2 text-sm"><Checkbox checked={on} onChange={() => setEditing({ ...editing, checks: on ? (editing.checks || []).filter((id) => id !== check.id) : [...(editing.checks || []), check.id] })} /><span className="font-medium">{check.name}</span><span className="truncate font-mono text-xs text-muted-foreground">{check.spec.target}</span></label>;
                  })}
                </div>
              </div>
              <div className="space-y-1.5"><p className="text-xs text-muted-foreground">{t("pagesProbeExtras.notices")}</p><NoticeEditor value={editing.notices || []} onChange={(notices) => setEditing({ ...editing, notices })} /></div>
              <StatusDomainField value={editing.domain || ""} onChange={(domain) => setEditing({ ...editing, domain })} />
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={Boolean(editing.showTargets)} onChange={(event) => setEditing({ ...editing, showTargets: event.target.checked })} />{t("pagesProbeExtras.showTargetsOnThe")}</label>
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={editing.enabled !== false} onChange={(event) => setEditing({ ...editing, enabled: event.target.checked })} />{t("pagesProbeExtras.publicWhenOffThe")}</label>
              <div className="flex justify-end gap-2">
                <Button variant="outline" onClick={() => setEditing(null)} disabled={Boolean(busy)}>{t("common.cancel")}</Button>
                <Button onClick={() => void save(editing)} disabled={Boolean(busy) || !editing.title?.trim() || !(editing.checks || []).length || cleanStatusDomain(editing.domain || "") === null}>{busy && <RefreshCw className="h-4 w-4 animate-spin" />}{t("pagesProbeExtras.save")}</Button>
              </div>
            </div>
          </DialogContent>
        </Dialog>
      )}
    </div>
  );
}
