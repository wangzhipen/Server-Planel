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
  const { tx, t } = useI18n();
  const name = remediation.runbookName;
  const tasks = <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" onClick={() => onNavigate("/tasks")}>{tx("任务中心", "Tasks")}</Button>;
  const line = (icon: React.ReactNode, text: string, tone: string, extra?: React.ReactNode) => (
    <div className={cn("flex flex-wrap items-center gap-2 rounded-md px-2.5 py-2 text-sm", tone)}>{icon}<span className="min-w-0 flex-1">{text}</span>{extra}</div>
  );
  switch (remediation.status) {
    case "dryrun":
      return line(<Wrench className="h-4 w-4 text-muted-foreground" />, t("autonomy.dryRunLine", { note: bilingualText(remediation.note || "") }), "bg-muted/60");
    case "skipped":
      return line(<AlertTriangle className="h-4 w-4 text-warning" />, t("autonomy.skippedLine", { name: bilingualText(name), reason: bilingualText(remediation.note || "") }), "bg-warning/10");
    case "running":
      return line(<Loader2 className="h-4 w-4 animate-spin text-primary" />, tx("正在 {host} 上执行预案「{name}」…", "Running \"{name}\" on {host}…", { name, host: hostName(remediation.hostId) }), "bg-primary/5", tasks);
    case "verifying":
      return line(<Loader2 className="h-4 w-4 animate-spin text-primary" />, tx("预案已执行完，正在确认告警是否恢复（最多 10 分钟）", "The runbook finished; checking that the alert clears (up to 10 minutes)"), "bg-primary/5");
    case "verified":
      return line(<CheckCircle2 className="h-4 w-4 text-success" />, remediation.learned ? tx("已验证：执行「{name}」后告警恢复，这次处置已记入知识库", "Verified: the alert cleared after \"{name}\"; the fix is now in the knowledge base", { name }) : tx("已验证：执行「{name}」后告警恢复", "Verified: the alert cleared after \"{name}\"", { name }), "bg-success/10",
        <Button size="sm" variant="ghost" className="h-7 text-xs" onClick={() => askAI({ prompt: askPrompts.postmortem(event.title, `${event.firstAt} ${tx("告警触发", "alert fired")}: ${event.title}\n${remediation.startedAt} ${tx("执行预案", "ran runbook")} "${name}" @ ${hostName(remediation.hostId)}${remediation.auto ? tx("（自动）", " (automatic)") : ""}\n${event.resolvedAt || ""} ${tx("告警恢复", "alert cleared")}`), hostId: remediation.hostId || undefined })}><Sparkles className="h-3.5 w-3.5" />{tx("生成复盘", "Write a postmortem")}</Button>);
    case "unresolved":
      return line(<AlertTriangle className="h-4 w-4 text-warning" />, tx("「{name}」执行完成，但告警没有恢复", "\"{name}\" finished but the alert has not cleared", { name }), "bg-warning/10",
        <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => askAI({ prompt: askPrompts.alert(`${event.title}\n${event.text}\n\n${tx("已执行预案「{name}」，但告警仍未恢复。", "The runbook \"{name}\" ran but the alert is still firing.", { name })}`), hostId: remediation.hostId || undefined })}><Sparkles className="h-3.5 w-3.5" />{tx("让 AI 继续排查", "Ask AI to dig further")}</Button>);
    case "failed":
      return line(<XCircle className="h-4 w-4 text-destructive" />, tx("「{name}」执行失败，已回滚执行过的步骤", "\"{name}\" failed; its steps were rolled back", { name }), "bg-destructive/10", tasks);
    case "cancelled":
      return line(<XCircle className="h-4 w-4 text-muted-foreground" />, tx("「{name}」已取消", "\"{name}\" was cancelled", { name }), "bg-muted/60", tasks);
    default:
      return null;
  }
}

/** RemedyPanel: what to do about an alert — the AI's verdict, similar cases and the runbooks that fit, with a reviewed one-click run and an automatic check that it worked. */
export function RemedyPanel({ event, isAdmin, hosts, hostName, onNavigate, onChanged }: { event: AlertEvent; isAdmin: boolean; hosts: HostOption[]; hostName: (id?: string) => string; onNavigate: (path: string) => void; onChanged: () => void }) {
  const { tx } = useI18n();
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
    <section className="space-y-2.5 rounded-md border border-primary/25 bg-background p-3" aria-label={tx("处置建议", "What to do")}>
      <div className="flex items-center gap-2">
        <Wrench className="h-4 w-4 text-primary" />
        <p className="text-sm font-medium">{tx("处置建议", "What to do")}</p>
        {result.loading && !result.data && <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" />}
      </div>
      {result.error && <ErrorNotice error={result.error} onRetry={result.reload} compact />}
      {remediation && <RemediationStatus remediation={remediation} event={live} hostName={hostName} onNavigate={onNavigate} />}

      <div className="space-y-1">
        <p className="text-xs text-muted-foreground">{tx("AI 判断", "AI verdict")}</p>
        {analysis ? <>
          <p className="text-sm">{analysis.summary || tx("（分析没有给出一句话结论）", "(no one-line verdict)")}</p>
          <PlainButton type="button" className="flex items-center gap-1 text-xs text-primary hover:underline" onClick={() => setShowAnalysis((value) => !value)} aria-expanded={showAnalysis}>
            <ChevronDown className={cn("h-3.5 w-3.5 transition-transform", showAnalysis && "rotate-180")} />{showAnalysis ? tx("收起分析过程", "Hide the analysis") : tx("查看证据和分析过程", "Show evidence and analysis")}
          </PlainButton>
          {showAnalysis && <pre className="max-h-80 overflow-y-auto whitespace-pre-wrap break-words rounded bg-muted/40 p-2 font-sans text-xs leading-relaxed">{analysis.content}</pre>}
        </> : (
          <div className="flex flex-wrap items-center gap-2">
            <p className="text-sm text-muted-foreground">{result.data ? tx("还没有 AI 分析。", "No AI analysis yet.") : "…"}</p>
            {result.data && <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => askAI({ prompt: askPrompts.alert(describe), hostId: hostId || undefined })}><Sparkles className="h-3.5 w-3.5" />{tx("让 AI 分析", "Ask AI")}</Button>}
          </div>
        )}
      </div>

      {knowledge.length > 0 && <div className="space-y-1">
        <p className="text-xs text-muted-foreground">{tx("相似案例", "Similar cases")}</p>
        <ul className="space-y-1">{knowledge.map((hit) => (
          <li key={hit.id} className="rounded bg-muted/40 px-2 py-1.5 text-xs">
            <p className="flex items-center gap-1.5"><BookOpen className="h-3.5 w-3.5 shrink-0 text-muted-foreground" /><span className="min-w-0 flex-1 truncate font-medium">{hit.problem}</span>{hit.confirmed ? <Badge variant="success" className="h-5">{tx("已验证", "Verified")}</Badge> : <Badge variant="secondary" className="h-5">{tx("AI 记录", "AI note")}</Badge>}</p>
            <p className="mt-0.5 break-words text-muted-foreground">{hit.solution}</p>
          </li>
        ))}</ul>
      </div>}

      {isAdmin && result.data && <div className="space-y-1">
        <p className="text-xs text-muted-foreground">{tx("匹配的预案", "Matching runbooks")}</p>
        {runbooks.length ? <ul className="space-y-1">{runbooks.map((book) => (
          <li key={book.id} className="flex flex-wrap items-center gap-2 rounded bg-muted/40 px-2 py-1.5">
            <div className="min-w-0 flex-1">
              <p className="flex items-center gap-1.5 text-sm font-medium"><span className="truncate">{bilingualText(book.name)}</span>{book.builtin && <Badge variant="secondary" className="h-5 shrink-0">{tx("内置", "Built-in")}</Badge>}</p>
              <p className="truncate text-xs text-muted-foreground">{book.description || (book.steps.length ? tx("{n} 个可执行步骤，失败自动回滚", "{n} executable steps, rolled back on failure", { n: book.steps.length }) : tx("文字步骤", "Written steps"))}</p>
            </div>
            {book.steps.length
              ? <Button size="sm" disabled={!firing || busy} title={!firing ? tx("告警已恢复", "The alert has cleared") : undefined} onClick={() => setRunning(book)}><Play className="h-3.5 w-3.5" />{tx("执行预案", "Run")}</Button>
              : <Button size="sm" variant="outline" onClick={() => askAI({ prompt: askPrompts.runbook(book.name, book.procedure || ""), hostId: hostId || undefined })}><Sparkles className="h-3.5 w-3.5" />{tx("让 AI 按预案处理", "Let AI follow it")}</Button>}
          </li>
        ))}</ul> : (
          <div className="flex flex-wrap items-center gap-2">
            <p className="text-sm text-muted-foreground">{tx("没有匹配的预案。", "No runbook fits.")}</p>
            <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => askAI({ prompt: tx("请为下面这类告警起草一份处置预案：先说明判断依据，再给出可执行步骤（每步包含命令、检查命令和回滚命令），只用 POSIX 命令。起草后我会在「AI 设置 → 预案」里保存它。告警：", "Draft a runbook for alerts like the one below: say how to confirm the cause, then give executable steps (each with a command, a check and a rollback), POSIX commands only. I will save it under AI settings → Runbooks. The alert:") + "\n```\n" + describe.slice(0, 2000) + "\n```", hostId: hostId || undefined })}><Sparkles className="h-3.5 w-3.5" />{tx("让 AI 起草预案", "Ask AI to draft one")}</Button>
          </div>
        )}
      </div>}

      {running && <RemediateDialog runbook={running} event={live} hosts={hosts} hostName={hostName} defaultHost={hostId} onClose={() => setRunning(null)} onStarted={() => { setRunning(null); setTick((value) => value + 1); onChanged(); }} />}
    </section>
  );
}

function RemediateDialog({ runbook, event, hosts, hostName, defaultHost, onClose, onStarted }: { runbook: RemedyRunbook; event: AlertEvent; hosts: HostOption[]; hostName: (id?: string) => string; defaultHost: string; onClose: () => void; onStarted: () => void }) {
  const { tx, t } = useI18n();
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
      toast(tx("已开始处置", "Fix started"), tx("执行完后会自动确认告警是否恢复", "The alert is checked automatically once it finishes"));
      onStarted();
    } catch (error) {
      toast(tx("无法开始处置", "Could not start the fix"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{tx("执行预案「{name}」", "Run \"{name}\"", { name: bilingualText(runbook.name) })}</DialogTitle>
          <DialogDescription>{tx("针对告警：{title}", "For the alert: {title}", { title: event.title })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          <label className="flex flex-wrap items-center gap-2 text-sm">{tx("在哪台主机上执行", "Run on")}
            <Select className="h-9 min-w-48 rounded-md border bg-background px-2 text-sm" value={hostId} onChange={(event) => { setHostId(event.target.value); setApproved(false); }}>
              <option value="">{tx("选择主机", "Pick a host")}</option>
              {choices.map((host) => <option key={host.id} value={host.id}>{host.name || host.address || host.id}{own.has(host.id) ? tx("（告警主机）", " (alerting)") : ""}</option>)}
            </Select>
          </label>
          <ol className="max-h-[45vh] space-y-2 overflow-y-auto">
            {runbook.steps.map((step, index) => (
              <li key={index} className="rounded-md border p-2">
                <p className="text-sm font-medium"><span className="num mr-1.5 text-muted-foreground">{index + 1}.</span>{step.title}</p>
                <pre className="mt-1 whitespace-pre-wrap break-all rounded bg-muted/50 p-2 font-mono text-xs">{step.command}</pre>
                {step.check && <p className="mt-1 break-all text-xs text-muted-foreground">{tx("检查：", "Check: ")}<code className="font-mono">{step.check}</code></p>}
                {step.rollback && <p className="mt-0.5 break-all text-xs text-muted-foreground">{tx("回滚：", "Rollback: ")}<code className="font-mono">{step.rollback}</code></p>}
              </li>
            ))}
          </ol>
          <p className="rounded-md bg-warning/10 px-3 py-2 text-xs">{tx("这些命令会以 root 身份依次执行；任一步失败，已执行的步骤会按相反顺序回滚。执行完后面板会在 10 分钟内确认告警是否恢复，恢复了就把这次处置记进知识库。", "These commands run in order as root; if a step fails, the steps already run are rolled back in reverse. Afterwards the panel checks for up to 10 minutes that the alert clears, and records the fix in the knowledge base if it does.")}</p>
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={approved} disabled={!hostId} onChange={(event) => setApproved(event.target.checked)} />{tx("我已核对以上 {n} 个步骤，在 {host} 上执行", "I reviewed these {n} steps; run them on {host}", { n: runbook.steps.length, host: hostId ? hostName(hostId) : "…" })}</label>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>{tx("取消", "Cancel")}</Button>
          <Button onClick={() => void run()} disabled={busy || !approved || !hostId}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{tx("执行", "Run")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type ManagedSilence = V8AlertCenterSilence & { kind?: string };

/** Hosts in maintenance or in a change right now, above the alert list. */
export function MaintenanceBar({ silences, hostName, isAdmin, onEnd }: { silences: ManagedSilence[]; hostName: (id?: string) => string; isAdmin: boolean; onEnd: (hostId: string) => void }) {
  const { tx } = useI18n();
  const active = silences.filter((item) => item.active && item.kind && item.hostIds?.length === 1);
  if (!active.length) return null;
  return (
    <div className="flex flex-wrap gap-2">
      {active.map((item) => {
        const hostId = item.hostIds?.[0] || "";
        const text = item.kind === "change"
          ? tx("{host} · {name}，告警暂不通知，至 {until}", "{host} · {name}; alerts stay quiet until {until}", { host: hostName(hostId), name: item.name, until: untilText(item.endsAt) })
          : tx("{host} · {name}，至 {until}", "{host} · {name} until {until}", { host: hostName(hostId), name: item.name, until: untilText(item.endsAt) });
        return (
          <span key={item.id} className="inline-flex items-center gap-1.5 rounded-full border border-primary/30 bg-primary/5 py-1 pl-3 pr-1.5 text-xs">
            <Wrench className="h-3.5 w-3.5 text-primary" />{text}
            {isAdmin && item.kind === "maintenance" ? <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={() => onEnd(hostId)}>{tx("结束维护", "End")}</Button> : <span className="w-1" />}
          </span>
        );
      })}
    </div>
  );
}

const durations = [30, 60, 120, 240, 1440];

/** HostMaintenance: put one host into maintenance (its alerts are recorded but not sent) or take it out. */
export function HostMaintenance({ hostId }: { hostId: string }) {
  const { tx, t } = useI18n();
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
      toast(tx("已进入维护", "In maintenance"), tx("这台主机的告警照常记录，但不会通知", "Alerts on this host are recorded but not sent"));
      setOpen(false);
      setNote("");
      setTick((value) => value + 1);
    } catch (error) {
      toast(tx("无法进入维护", "Could not start maintenance"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  async function end() {
    setBusy(true);
    try {
      await v8Api.call("DELETE", `/api/v8/alert-center/maintenance/${encodeURIComponent(hostId)}`);
      toast(tx("已结束维护", "Maintenance ended"), tx("仍在告警的问题会在 1 分钟内补发通知", "Alerts still firing are sent within a minute"));
      setTick((value) => value + 1);
    } catch (error) {
      toast(tx("无法结束维护", "Could not end maintenance"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  if (current) {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full border border-primary/30 bg-primary/5 py-1 pl-3 pr-1.5 text-xs">
        <Wrench className="h-3.5 w-3.5 text-primary" />
        {current.kind === "change" ? tx("{name}，告警暂不通知，至 {until}", "{name}; alerts quiet until {until}", { name: current.name, until: untilText(current.endsAt) }) : tx("{name}，至 {until}", "{name} until {until}", { name: current.name, until: untilText(current.endsAt) })}
        {isAdmin && current.kind === "maintenance" ? <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" disabled={busy} onClick={() => void end()}>{tx("结束维护", "End")}</Button> : <span className="w-1" />}
      </span>
    );
  }
  return <>
    <Button size="sm" variant="outline" onClick={() => setOpen(true)}><Wrench className="h-4 w-4" />{tx("进入维护", "Maintenance")}</Button>
    <Dialog open={open} onOpenChange={(value) => !busy && setOpen(value)}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{tx("进入维护", "Start maintenance")}</DialogTitle>
          <DialogDescription>{tx("维护期间这台主机的告警照常记录，但不会通知，也不会触发 AI 分析。结束后仍在告警的问题会补发通知。", "During maintenance the host's alerts are recorded but neither sent nor analysed. Alerts still firing when it ends are sent then.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          <div className="flex flex-wrap gap-2">{durations.map((value) => (
            <Button key={value} size="sm" variant={minutes === value ? "default" : "outline"} onClick={() => setMinutes(value)}>{value < 60 ? tx("{n} 分钟", "{n} min", { n: value }) : tx("{n} 小时", "{n} h", { n: value / 60 })}</Button>
          ))}</div>
          <Input className="h-10 w-full rounded-md border bg-background px-3 text-sm" maxLength={60} value={note} onChange={(event) => setNote(event.target.value)} placeholder={tx("做什么（可选），例如：升级内核", "What for (optional), e.g. kernel upgrade")} />
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)} disabled={busy}>{tx("取消", "Cancel")}</Button>
          <Button onClick={() => void start()} disabled={busy}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("开始维护", "Start")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </>;
}

type NoiseItem = { source: string; key: string; title: string; hostId?: string; count: number; brief: number; notified: number; kind: "flapping" | "frequent"; last: string };

/** NoiseCard: alerts of the last 30 days that fire often and mostly clear by themselves, with a way to quiet them. */
export function NoiseCard({ refresh, hostName, onRules, onChanged }: { refresh: number; hostName: (id?: string) => string; onRules: () => void; onChanged: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const result = useV8Query<{ items?: NoiseItem[] }>((signal) => v8Api.call("GET", "/api/v8/alert-center/noise", undefined, { signal }), [refresh], { passSignal: true, dedupKey: "alert-noise" });
  const items = result.data?.items || [];
  if (!items.length) return null;
  async function silence(item: NoiseItem) {
    try {
      const ends = new Date(Date.now() + 7 * 86_400_000).toISOString();
      await v8Api.call("POST", "/api/v8/alert-center/silences", { name: tx("降噪 7 天：{title}", "Quiet 7 days: {title}", { title: item.title.slice(0, 50) }), sources: [item.source], hostIds: item.hostId ? [item.hostId] : [], match: item.key.length <= 200 ? item.key : "", endsAt: ends, enabled: true });
      toast(tx("已静默 7 天", "Quiet for 7 days"), tx("这条告警照常记录，只是不再通知", "It is still recorded, just not sent"));
      onChanged();
    } catch (error) {
      toast(tx("静默失败", "Could not silence"), errorMessage(error, t));
    }
  }
  return (
    <section className="space-y-2 rounded-xl border border-warning/30 bg-warning/[0.04] p-3" aria-label={tx("降噪建议", "Noise")}>
      <p className="text-sm font-medium">{tx("降噪建议：这些告警最近经常触发，多半很快自己恢复", "Worth tuning: these alerts fire often and mostly clear by themselves")}</p>
      <ul className="divide-y rounded-lg border bg-background">
        {items.map((item) => (
          <li key={`${item.source}-${item.key}`} className="flex flex-wrap items-center gap-2 px-3 py-2">
            <div className="min-w-0 flex-1 basis-64">
              <p className="truncate text-sm">{item.title}{item.hostId ? <span className="text-muted-foreground"> · <HostLink hostId={item.hostId} name={hostName(item.hostId)} /></span> : null}</p>
              <p className="text-xs text-muted-foreground">{item.kind === "flapping"
                ? tx("30 天触发 {n} 次，其中 {b} 次 5 分钟内自己恢复。建议把持续时间调长（如 5 → 15 分钟）或调高阈值。", "{n} times in 30 days, {b} cleared within 5 minutes. Lengthen the duration (say 5 → 15 minutes) or raise the threshold.", { n: item.count, b: item.brief })
                : tx("30 天触发 {n} 次。如果它反映的是正常负载，调高阈值；如果是真问题，给它写个预案。", "{n} times in 30 days. If it is normal load, raise the threshold; if it is a real problem, give it a runbook.", { n: item.count })}</p>
            </div>
            {item.source === "monitor" && <Button size="sm" variant="outline" onClick={onRules}>{tx("调整规则", "Tune the rule")}</Button>}
            <Button size="sm" variant="ghost" onClick={() => void silence(item)}>{tx("静默 7 天", "Quiet 7 days")}</Button>
          </li>
        ))}
      </ul>
    </section>
  );
}
