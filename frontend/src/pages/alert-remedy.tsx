import { ErrorNotice } from "@/components/error-notice";
import "@/i18n/pages/autonomy";
import { uiLocale } from "@/lib/formatters";
import { useEffect, useRef, useState } from "react";
import { AlertTriangle, BookOpen, CheckCircle2, ChevronDown, Loader2, Play, Sparkles, Wrench, XCircle } from "lucide-react";

import { v8Api } from "@/api/v8";
import type { V8AlertCenterEvent, V8AlertCenterSilence } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { errorMessage } from "@/errors";
import { bilingualText } from "@/pages/task-format";
import { useI18n } from "@/i18n";
import { askAI } from "@/lib/ask-ai";
import { askPrompts } from "@/lib/ask-prompts";
import { cn } from "@/lib/utils";
import { HostLink } from "@/components/host-link";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/alert-remedy";

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;
type HostOption = { id: string; name?: string; address?: string };
type Step = { title: string; command: string; check?: string; rollback?: string };
type RemedyRunbook = { id: string; name: string; description?: string; procedure?: string; steps: Step[]; score: number; builtin?: boolean };
type Analysis = { id: string; summary?: string; content: string; status: string; createdAt: string };
type KnowledgeHit = { id: string; problem: string; solution: string; confirmed: boolean };
type Suggestions = { analysis?: Analysis; knowledge?: KnowledgeHit[]; runbooks?: RemedyRunbook[] };
export type Remediation = { taskId: string; runbookId: string; runbookName: string; hostId: string; status: string; startedAt: string; learned?: boolean; auto?: boolean; note?: string };
export type AlertEvent = Omit<V8AlertCenterEvent, "members" | "remediation"> & { members?: AlertEvent[]; remediation?: Remediation };

/** Short "until" time: today's as HH:mm, a later day's with its date. */
export function untilText(value?: string) {
  if (!value) return "";
  const date = new Date(value);
  const sameDay = date.toDateString() === new Date().toDateString();
  return sameDay ? date.toLocaleTimeString(uiLocale(), { hour: "2-digit", minute: "2-digit" }) : date.toLocaleString(uiLocale(), { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

/** The badge on an alert's row while or after a fix ran for it. */
export function remediationBadge(remediation: Remediation | undefined, tx: Tx, t?: (key: string) => string) {
  if (!remediation) return null;
  switch (remediation.status) {
    case "dryrun":
      return t ? <Badge variant="secondary">{t("autonomy.dryRunBadge")}</Badge> : null;
    case "skipped":
      return t ? <Badge variant="secondary">{t("autonomy.skippedBadge")}</Badge> : null;
    case "running":
    case "verifying":
      return <Badge variant="secondary"><Loader2 className="h-3 w-3 animate-spin" />{tx("处置中", "Fixing")}</Badge>;
    case "verified":
      return <Badge variant="success">{tx("已处置", "Fixed")}</Badge>;
    case "unresolved":
      return <Badge variant="warning">{tx("处置未奏效", "Fix did not help")}</Badge>;
    case "failed":
      return <Badge variant="danger">{tx("处置失败", "Fix failed")}</Badge>;
    default:
      return null;
  }
}

function RemediationStatus({ remediation, event, hostName, onNavigate }: { remediation: Remediation; event: AlertEvent; hostName: (id?: string) => string; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const name = remediation.runbookName;
  const tasks = <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" onClick={() => onNavigate("/tasks")}>{t("alertRemedy.tasks")}</Button>;
  const line = (icon: React.ReactNode, text: string, tone: string, extra?: React.ReactNode) => (
    <div className={cn("flex flex-wrap items-center gap-2 rounded-md px-2.5 py-2 text-sm", tone)}>{icon}<span className="min-w-0 flex-1">{text}</span>{extra}</div>
  );
  switch (remediation.status) {
    case "dryrun":
      return line(<Wrench className="h-4 w-4 text-muted-foreground" />, t("autonomy.dryRunLine", { note: bilingualText(remediation.note || "") }), "bg-muted/60");
    case "skipped":
      return line(<AlertTriangle className="h-4 w-4 text-warning" />, t("autonomy.skippedLine", { name: bilingualText(name), reason: bilingualText(remediation.note || "") }), "bg-warning/10");
    case "running":
      return line(<Loader2 className="h-4 w-4 animate-spin text-primary" />, t("alertRemedy.runningOn", { name, host: hostName(remediation.hostId) }), "bg-primary/5", tasks);
    case "verifying":
      return line(<Loader2 className="h-4 w-4 animate-spin text-primary" />, t("alertRemedy.theRunbookFinishedChecking"), "bg-primary/5");
    case "verified":
      return line(<CheckCircle2 className="h-4 w-4 text-success" />, remediation.learned ? t("alertRemedy.verifiedTheAlertCleared", { name }) : t("alertRemedy.verifiedTheAlertCleared2", { name }), "bg-success/10",
        <Button size="sm" variant="ghost" className="h-7 text-xs" onClick={() => askAI({ prompt: askPrompts.postmortem(event.title, `${event.firstAt} ${t("alertRemedy.alertFired")}: ${event.title}\n${remediation.startedAt} ${t("alertRemedy.ranRunbook")} "${name}" @ ${hostName(remediation.hostId)}${remediation.auto ? t("alertRemedy.automatic") : ""}\n${event.resolvedAt || ""} ${t("alertRemedy.alertCleared")}`), hostId: remediation.hostId || undefined })}><Sparkles className="h-3.5 w-3.5" />{t("alertRemedy.writeAPostmortem")}</Button>);
    case "unresolved":
      return line(<AlertTriangle className="h-4 w-4 text-warning" />, t("alertRemedy.finishedButTheAlert", { name }), "bg-warning/10",
        <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => askAI({ prompt: askPrompts.alert(`${event.title}\n${event.text}\n\n${t("alertRemedy.theRunbookRanBut", { name })}`), hostId: remediation.hostId || undefined })}><Sparkles className="h-3.5 w-3.5" />{t("alertRemedy.askAiToDig")}</Button>);
    case "failed":
      return line(<XCircle className="h-4 w-4 text-destructive" />, t("alertRemedy.failedItsStepsWere", { name }), "bg-destructive/10", tasks);
    case "cancelled":
      return line(<XCircle className="h-4 w-4 text-muted-foreground" />, t("alertRemedy.wasCancelled", { name }), "bg-muted/60", tasks);
    default:
      return null;
  }
}

/** RemedyPanel: what to do about an alert — the AI's verdict, similar cases and the runbooks that fit, with a reviewed one-click run and an automatic check that it worked. */
export function RemedyPanel({ event, isAdmin, hosts, hostName, onNavigate, onChanged }: { event: AlertEvent; isAdmin: boolean; hosts: HostOption[]; hostName: (id?: string) => string; onNavigate: (path: string) => void; onChanged: () => void }) {
  const { t } = useI18n();
  const [tick, setTick] = useState(0);
  const [showAnalysis, setShowAnalysis] = useState(false);
  const [running, setRunning] = useState<RemedyRunbook | null>(null);
  const result = useV8Query<{ suggestions?: Suggestions; event?: AlertEvent }>((signal) => v8Api.call("GET", `/api/v8/alert-center/events/${encodeURIComponent(event.id)}/remedy`, undefined, { signal }), [event.id], { passSignal: true, refresh: tick, staleWhileRevalidate: true, dedupKey: `alert-remedy-${event.id}` });
  const live = result.data?.event || event;
  const remediation = live.remediation;
  const busy = remediation?.status === "running" || remediation?.status === "verifying";
  useEffect(() => {
    if (!busy) return;
    const timer = window.setTimeout(() => setTick((value) => value + 1), 5000);
    return () => window.clearTimeout(timer);
  }, [busy, tick]);
  const wasBusy = useRef(busy);
  useEffect(() => {
    if (wasBusy.current && !busy) onChanged();
    wasBusy.current = busy;
  }, [busy]); // eslint-disable-line react-hooks/exhaustive-deps

  const suggestions = result.data?.suggestions;
  const analysis = suggestions?.analysis?.status === "success" ? suggestions.analysis : undefined;
  const knowledge = suggestions?.knowledge || [];
  const runbooks = suggestions?.runbooks || [];
  const firing = live.state === "firing";
  const hostId = live.hostId || live.members?.find((member) => member.hostId)?.hostId || "";
  const describe = `${live.title}\n${live.text}${live.members?.length ? "\n\n" + live.members.map((member) => `• ${member.title}`).join("\n") : ""}`;

  return (
    <section className="space-y-2.5 rounded-md border border-primary/25 bg-background p-3" aria-label={t("alertRemedy.whatToDo")}>
      <div className="flex items-center gap-2">
        <Wrench className="h-4 w-4 text-primary" />
        <p className="text-sm font-medium">{t("alertRemedy.whatToDo")}</p>
        {result.loading && !result.data && <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" />}
      </div>
      {result.error && <ErrorNotice error={result.error} onRetry={result.reload} compact />}
      {remediation && <RemediationStatus remediation={remediation} event={live} hostName={hostName} onNavigate={onNavigate} />}

      <div className="space-y-1">
        <p className="text-xs text-muted-foreground">{t("alertRemedy.aiVerdict")}</p>
        {analysis ? <>
          <p className="text-sm">{analysis.summary || t("alertRemedy.noOneLineVerdict")}</p>
          <PlainButton type="button" className="flex items-center gap-1 text-xs text-primary hover:underline" onClick={() => setShowAnalysis((value) => !value)} aria-expanded={showAnalysis}>
            <ChevronDown className={cn("h-3.5 w-3.5 transition-transform", showAnalysis && "rotate-180")} />{showAnalysis ? t("alertRemedy.hideTheAnalysis") : t("alertRemedy.showEvidenceAndAnalysis")}
          </PlainButton>
          {showAnalysis && <pre className="max-h-80 overflow-y-auto whitespace-pre-wrap break-words rounded bg-muted/40 p-2 font-sans text-xs leading-relaxed">{analysis.content}</pre>}
        </> : (
          <div className="flex flex-wrap items-center gap-2">
            <p className="text-sm text-muted-foreground">{result.data ? t("alertRemedy.noAiAnalysisYet") : "…"}</p>
            {result.data && <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => askAI({ prompt: askPrompts.alert(describe), hostId: hostId || undefined })}><Sparkles className="h-3.5 w-3.5" />{t("alertRemedy.askAi")}</Button>}
          </div>
        )}
      </div>

      {knowledge.length > 0 && <div className="space-y-1">
        <p className="text-xs text-muted-foreground">{t("alertRemedy.similarCases")}</p>
        <ul className="space-y-1">{knowledge.map((hit) => (
          <li key={hit.id} className="rounded bg-muted/40 px-2 py-1.5 text-xs">
            <p className="flex items-center gap-1.5"><BookOpen className="h-3.5 w-3.5 shrink-0 text-muted-foreground" /><span className="min-w-0 flex-1 truncate font-medium">{hit.problem}</span>{hit.confirmed ? <Badge variant="success" className="h-5">{t("alertRemedy.verified")}</Badge> : <Badge variant="secondary" className="h-5">{t("alertRemedy.aiNote")}</Badge>}</p>
            <p className="mt-0.5 break-words text-muted-foreground">{hit.solution}</p>
          </li>
        ))}</ul>
      </div>}

      {isAdmin && result.data && <div className="space-y-1">
        <p className="text-xs text-muted-foreground">{t("alertRemedy.matchingRunbooks")}</p>
        {runbooks.length ? <ul className="space-y-1">{runbooks.map((book) => (
          <li key={book.id} className="flex flex-wrap items-center gap-2 rounded bg-muted/40 px-2 py-1.5">
            <div className="min-w-0 flex-1">
              <p className="flex items-center gap-1.5 text-sm font-medium"><span className="truncate">{bilingualText(book.name)}</span>{book.builtin && <Badge variant="secondary" className="h-5 shrink-0">{t("alertRemedy.builtIn")}</Badge>}</p>
              <p className="truncate text-xs text-muted-foreground">{book.description || (book.steps.length ? t("alertRemedy.executableStepsRolledBack", { n: book.steps.length }) : t("alertRemedy.writtenSteps"))}</p>
            </div>
            {book.steps.length
              ? <Button size="sm" disabled={!firing || busy} title={!firing ? t("alertRemedy.theAlertHasCleared") : undefined} onClick={() => setRunning(book)}><Play className="h-3.5 w-3.5" />{t("alertRemedy.run")}</Button>
              : <Button size="sm" variant="outline" onClick={() => askAI({ prompt: askPrompts.runbook(book.name, book.procedure || ""), hostId: hostId || undefined })}><Sparkles className="h-3.5 w-3.5" />{t("alertRemedy.letAiFollowIt")}</Button>}
          </li>
        ))}</ul> : (
          <div className="flex flex-wrap items-center gap-2">
            <p className="text-sm text-muted-foreground">{t("alertRemedy.noRunbookFits")}</p>
            <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => askAI({ prompt: t("alertRemedy.draftARunbookFor") + "\n```\n" + describe.slice(0, 2000) + "\n```", hostId: hostId || undefined })}><Sparkles className="h-3.5 w-3.5" />{t("alertRemedy.askAiToDraft")}</Button>
          </div>
        )}
      </div>}

      {running && <RemediateDialog runbook={running} event={live} hosts={hosts} hostName={hostName} defaultHost={hostId} onClose={() => setRunning(null)} onStarted={() => { setRunning(null); setTick((value) => value + 1); onChanged(); }} />}
    </section>
  );
}

function RemediateDialog({ runbook, event, hosts, hostName, defaultHost, onClose, onStarted }: { runbook: RemedyRunbook; event: AlertEvent; hosts: HostOption[]; hostName: (id?: string) => string; defaultHost: string; onClose: () => void; onStarted: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [hostId, setHostId] = useState(defaultHost);
  const [approved, setApproved] = useState(false);
  const [busy, setBusy] = useState(false);
  // The alert's own hosts first, then the rest.
  const own = new Set([event.hostId, ...(event.members || []).map((member) => member.hostId)].filter(Boolean) as string[]);
  const choices = [...hosts.filter((host) => own.has(host.id)), ...hosts.filter((host) => !own.has(host.id))];
  async function run() {
    setBusy(true);
    try {
      await v8Api.call("POST", `/api/v8/alert-center/events/${encodeURIComponent(event.id)}/remediate`, { runbookId: runbook.id, hostId, steps: runbook.steps.length, confirm: true });
      toast(t("alertRemedy.fixStarted"), t("alertRemedy.theAlertIsChecked"));
      onStarted();
    } catch (error) {
      toast(t("alertRemedy.couldNotStartThe"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("alertRemedy.run2", { name: bilingualText(runbook.name) })}</DialogTitle>
          <DialogDescription>{t("alertRemedy.forTheAlert", { title: event.title })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          <label className="flex flex-wrap items-center gap-2 text-sm">{t("alertRemedy.runOn")}
            <Select className="h-9 min-w-48 rounded-md border bg-background px-2 text-sm" value={hostId} onChange={(event) => { setHostId(event.target.value); setApproved(false); }}>
              <option value="">{t("alertRemedy.pickAHost")}</option>
              {choices.map((host) => <option key={host.id} value={host.id}>{host.name || host.address || host.id}{own.has(host.id) ? t("alertRemedy.alerting") : ""}</option>)}
            </Select>
          </label>
          <ol className="max-h-[45vh] space-y-2 overflow-y-auto">
            {runbook.steps.map((step, index) => (
              <li key={index} className="rounded-md border p-2">
                <p className="text-sm font-medium"><span className="num mr-1.5 text-muted-foreground">{index + 1}.</span>{step.title}</p>
                <pre className="mt-1 whitespace-pre-wrap break-all rounded bg-muted/50 p-2 font-mono text-xs">{step.command}</pre>
                {step.check && <p className="mt-1 break-all text-xs text-muted-foreground">{t("alertRemedy.check")}<code className="font-mono">{step.check}</code></p>}
                {step.rollback && <p className="mt-0.5 break-all text-xs text-muted-foreground">{t("alertRemedy.rollback")}<code className="font-mono">{step.rollback}</code></p>}
              </li>
            ))}
          </ol>
          <p className="rounded-md bg-warning/10 px-3 py-2 text-xs">{t("alertRemedy.theseCommandsRunIn")}</p>
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={approved} disabled={!hostId} onChange={(event) => setApproved(event.target.checked)} />{t("alertRemedy.iReviewedTheseSteps", { n: runbook.steps.length, host: hostId ? hostName(hostId) : "…" })}</label>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>{t("alertRemedy.cancel")}</Button>
          <Button onClick={() => void run()} disabled={busy || !approved || !hostId}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{t("alertRemedy.run3")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type ManagedSilence = V8AlertCenterSilence & { kind?: string };

/** Hosts in maintenance or in a change right now, above the alert list. */
export function MaintenanceBar({ silences, hostName, isAdmin, onEnd }: { silences: ManagedSilence[]; hostName: (id?: string) => string; isAdmin: boolean; onEnd: (hostId: string) => void }) {
  const { t } = useI18n();
  const active = silences.filter((item) => item.active && item.kind && item.hostIds?.length === 1);
  if (!active.length) return null;
  return (
    <div className="flex flex-wrap gap-2">
      {active.map((item) => {
        const hostId = item.hostIds?.[0] || "";
        const text = item.kind === "change"
          ? t("alertRemedy.alertsStayQuietUntil", { host: hostName(hostId), name: item.name, until: untilText(item.endsAt) })
          : t("alertRemedy.until", { host: hostName(hostId), name: item.name, until: untilText(item.endsAt) });
        return (
          <span key={item.id} className="inline-flex items-center gap-1.5 rounded-full border border-primary/30 bg-primary/5 py-1 pl-3 pr-1.5 text-xs">
            <Wrench className="h-3.5 w-3.5 text-primary" />{text}
            {isAdmin && item.kind === "maintenance" ? <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={() => onEnd(hostId)}>{t("alertRemedy.end")}</Button> : <span className="w-1" />}
          </span>
        );
      })}
    </div>
  );
}

const durations = [30, 60, 120, 240, 1440];

/** HostMaintenance: put one host into maintenance (its alerts are recorded but not sent) or take it out. */
export function HostMaintenance({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [tick, setTick] = useState(0);
  const [open, setOpen] = useState(false);
  const [minutes, setMinutes] = useState(60);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
  const silences = useV8Query<{ silences?: ManagedSilence[] }>((signal) => v8Api.call("GET", "/api/v8/alert-center/silences", undefined, { signal }), [], { passSignal: true, refresh: tick, dedupKey: "alert-silences" });
  const current = (silences.data?.silences || []).find((item) => item.active && item.kind && item.hostIds?.length === 1 && item.hostIds[0] === hostId);
  if (!isAdmin && !current) return null;
  async function start() {
    setBusy(true);
    try {
      await v8Api.call("POST", "/api/v8/alert-center/maintenance", { hostId, minutes, note: note.trim() });
      toast(t("alertRemedy.inMaintenance"), t("alertRemedy.alertsOnThisHost"));
      setOpen(false);
      setNote("");
      setTick((value) => value + 1);
    } catch (error) {
      toast(t("alertRemedy.couldNotStartMaintenance"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  async function end() {
    setBusy(true);
    try {
      await v8Api.call("DELETE", `/api/v8/alert-center/maintenance/${encodeURIComponent(hostId)}`);
      toast(t("alertRemedy.maintenanceEnded"), t("alertRemedy.alertsStillFiringAre"));
      setTick((value) => value + 1);
    } catch (error) {
      toast(t("alertRemedy.couldNotEndMaintenance"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  if (current) {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full border border-primary/30 bg-primary/5 py-1 pl-3 pr-1.5 text-xs">
        <Wrench className="h-3.5 w-3.5 text-primary" />
        {current.kind === "change" ? t("alertRemedy.alertsQuietUntil", { name: current.name, until: untilText(current.endsAt) }) : t("alertRemedy.until2", { name: current.name, until: untilText(current.endsAt) })}
        {isAdmin && current.kind === "maintenance" ? <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" disabled={busy} onClick={() => void end()}>{t("alertRemedy.end")}</Button> : <span className="w-1" />}
      </span>
    );
  }
  return <>
    <Button size="sm" variant="outline" onClick={() => setOpen(true)}><Wrench className="h-4 w-4" />{t("alertRemedy.maintenance")}</Button>
    <Dialog open={open} onOpenChange={(value) => !busy && setOpen(value)}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("alertRemedy.startMaintenance")}</DialogTitle>
          <DialogDescription>{t("alertRemedy.duringMaintenanceTheHost")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          <div className="flex flex-wrap gap-2">{durations.map((value) => (
            <Button key={value} size="sm" variant={minutes === value ? "default" : "outline"} onClick={() => setMinutes(value)}>{value < 60 ? t("alertRemedy.min", { n: value }) : t("alertRemedy.h", { n: value / 60 })}</Button>
          ))}</div>
          <Input className="h-10 w-full rounded-md border bg-background px-3 text-sm" maxLength={60} value={note} onChange={(event) => setNote(event.target.value)} placeholder={t("alertRemedy.whatForOptionalE")} />
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)} disabled={busy}>{t("alertRemedy.cancel")}</Button>
          <Button onClick={() => void start()} disabled={busy}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("alertRemedy.start")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </>;
}

type NoiseItem = { source: string; key: string; title: string; hostId?: string; count: number; brief: number; notified: number; kind: "flapping" | "frequent"; last: string };

/** NoiseCard: alerts of the last 30 days that fire often and mostly clear by themselves, with a way to quiet them. */
export function NoiseCard({ refresh, hostName, onRules, onChanged }: { refresh: number; hostName: (id?: string) => string; onRules: () => void; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const result = useV8Query<{ items?: NoiseItem[] }>((signal) => v8Api.call("GET", "/api/v8/alert-center/noise", undefined, { signal }), [refresh], { passSignal: true, dedupKey: "alert-noise" });
  const items = result.data?.items || [];
  if (!items.length) return null;
  async function silence(item: NoiseItem) {
    try {
      const ends = new Date(Date.now() + 7 * 86_400_000).toISOString();
      await v8Api.call("POST", "/api/v8/alert-center/silences", { name: t("alertRemedy.quiet7Days", { title: item.title.slice(0, 50) }), sources: [item.source], hostIds: item.hostId ? [item.hostId] : [], match: item.key.length <= 200 ? item.key : "", endsAt: ends, enabled: true });
      toast(t("alertRemedy.quietFor7Days"), t("alertRemedy.itIsStillRecorded"));
      onChanged();
    } catch (error) {
      toast(t("alertRemedy.couldNotSilence"), errorMessage(error, t));
    }
  }
  return (
    <section className="space-y-2 rounded-xl border border-warning/30 bg-warning/[0.04] p-3" aria-label={t("alertRemedy.noise")}>
      <p className="text-sm font-medium">{t("alertRemedy.worthTuningTheseAlerts")}</p>
      <ul className="divide-y rounded-lg border bg-background">
        {items.map((item) => (
          <li key={`${item.source}-${item.key}`} className="flex flex-wrap items-center gap-2 px-3 py-2">
            <div className="min-w-0 flex-1 basis-64">
              <p className="truncate text-sm">{item.title}{item.hostId ? <span className="text-muted-foreground"> · <HostLink hostId={item.hostId} name={hostName(item.hostId)} /></span> : null}</p>
              <p className="text-xs text-muted-foreground">{item.kind === "flapping"
                ? t("alertRemedy.timesIn30Days", { n: item.count, b: item.brief })
                : t("alertRemedy.timesIn30Days2", { n: item.count })}</p>
            </div>
            {item.source === "monitor" && <Button size="sm" variant="outline" onClick={onRules}>{t("alertRemedy.tuneTheRule")}</Button>}
            <Button size="sm" variant="ghost" onClick={() => void silence(item)}>{t("alertRemedy.quiet7Days2")}</Button>
          </li>
        ))}
      </ul>
    </section>
  );
}
