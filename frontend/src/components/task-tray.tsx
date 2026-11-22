import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import "@/i18n/pages/ai-runs";
import "@/i18n/pages/ai-sessions";
import { CheckCircle2, ChevronDown, Hand, ListChecks, Loader2, Pause, Play, Square, X, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useToast } from "@/components/ui/toast";
import { Progress } from "@/components/ui/progress";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { desktopPost, isDesktop } from "@/lib/desktop";
import { activeSplit, isActiveStatus, isFailedStatus, newlyFinished, toTrayTask, trayView, type TrayTask } from "@/lib/task-tray";
import { cn } from "@/lib/utils";
import { openAIConversation } from "@/lib/ask-ai";
import { parseRuns, runActions, runToTray, type AIRunTask } from "@/lib/ai-runs";
import { watchingConversation } from "@/lib/ai-sessions";
import { bilingualText, taskSourceLabel, taskTitle } from "@/pages/task-format";
import { PlainButton } from "@/components/ui/plain-button";

const POLL_MS = 5000;

function aiRun(task: TrayTask) {
  return (task as Partial<AIRunTask>).run;
}

/**
 * Bottom-right summary of long-running work from every module: what is still
 * running, with progress and cancel, and what just finished. A finish is
 * announced once, natively when the client window is in the background.
 */
/** `docked`: the pill sits in the client status bar instead of floating over the page. */
export function TaskTray({ onNavigate, className, docked = false }: { onNavigate: (path: string) => void; className?: string; docked?: boolean }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [tasks, setTasks] = useState<TrayTask[]>([]);
  const [open, setOpen] = useState(false);
  const [dismissed, setDismissed] = useState<ReadonlySet<string>>(() => new Set());
  const [now, setNow] = useState(() => Date.now());
  const [cancelling, setCancelling] = useState("");
  const seenActive = useRef<Set<string> | null>(null);
  const seenWaiting = useRef<Set<string> | null>(null);
  const inFlight = useRef<AbortController | null>(null);

  const announce = useCallback((task: TrayTask) => {
    const failed = isFailedStatus(task.status);
    const cancelled = task.status === "cancelled";
    const title = failed ? tx("任务失败：{name}", "Task failed: {name}", { name: taskTitle(task.name) }) : cancelled ? tx("任务已取消：{name}", "Task cancelled: {name}", { name: taskTitle(task.name) }) : tx("任务完成：{name}", "Task done: {name}", { name: taskTitle(task.name) });
    const body = bilingualText(failed ? task.errorMessage || task.message || "" : task.message || "");
    const background = typeof document !== "undefined" && (document.hidden || !document.hasFocus());
    const run = aiRun(task);
    if (run) {
      // A run that ends in the chat the person watches needs no notice; one
      // that ends in another conversation opens it from the notice (DA5).
      if (watchingConversation(run.conversationId)) return;
      const name = taskTitle(task.name);
      const aiTitle = failed ? t("aiSessions.failedTitle", { name }) : cancelled ? title : t("aiSessions.doneTitle", { name });
      if (isDesktop() && background) desktopPost({ t: "notify", title: aiTitle, body, severity: failed ? "critical" : "info", path: run.conversationId ? `/ai?conversation=${encodeURIComponent(run.conversationId)}` : "/tasks", tag: `task:${task.id}` });
      else if (!cancelled) toast(aiTitle, body || undefined);
      return;
    }
    if (isDesktop() && background) desktopPost({ t: "notify", title, body, severity: failed ? "critical" : "info", path: `/tasks?task=${encodeURIComponent(task.id)}`, tag: `task:${task.id}` });
    else toast(title, body || undefined);
  }, [toast, tx, t]);

  // A run that stopped on a confirmation card waits for the person (DA5).
  const announceWaiting = useCallback((task: TrayTask) => {
    const run = aiRun(task);
    if (!run || watchingConversation(run.conversationId)) return;
    const title = t("aiSessions.waitingTitle", { name: taskTitle(task.name) });
    const background = typeof document !== "undefined" && (document.hidden || !document.hasFocus());
    if (isDesktop() && background) desktopPost({ t: "notify", title, body: t("aiSessions.waitingBody"), severity: "warning", path: run.conversationId ? `/ai?conversation=${encodeURIComponent(run.conversationId)}` : "/tasks", tag: `ai-waiting:${run.id}` });
    else toast(title, t("aiSessions.waitingBody"));
  }, [toast, t]);

  const load = useCallback(async () => {
    inFlight.current?.abort();
    const controller = new AbortController();
    inFlight.current = controller;
    try {
      // AI runs (plan I6) sit next to the tasks; the tray works without them.
      const [response, runs] = await Promise.all([
        v8Api.listTasks({ signal: controller.signal, query: { limit: 30 } } as Parameters<typeof v8Api.listTasks>[0]),
        v8Api.call<unknown>("GET", "/api/v8/ai/run-history?limit=10").then(parseRuns).catch(() => []),
      ]);
      if (controller.signal.aborted || !response?.success) return;
      const at = Date.now();
      const next = [...(response.tasks || []).map((item) => toTrayTask(item as Record<string, unknown>)).filter((item): item is TrayTask => Boolean(item)), ...runs.map((run) => runToTray(run, at))];
      // The first load only learns what is running; nothing is announced.
      if (seenActive.current) newlyFinished(seenActive.current, next).forEach(announce);
      seenActive.current = new Set(next.filter((item) => isActiveStatus(item.status)).map((item) => item.id));
      const waitingNow = next.filter((item) => aiRun(item) && item.status === "waiting");
      if (seenWaiting.current) waitingNow.filter((item) => !seenWaiting.current?.has(item.id)).forEach(announceWaiting);
      seenWaiting.current = new Set(waitingNow.map((item) => item.id));
      setTasks(next);
      setNow(Date.now());
    } catch {
      /* Offline or signed out: keep what is shown. */
    } finally {
      if (inFlight.current === controller) inFlight.current = null;
    }
  }, [announce, announceWaiting]);

  useEffect(() => {
    void load();
    return () => inFlight.current?.abort();
  }, [load]);

  // Task events refresh at once (bundled); polling covers a dropped event stream.
  useEffect(() => {
    let timer = 0;
    const onEvent = (event: Event) => {
      const type = (event as CustomEvent<{ type?: string }>).detail?.type || "";
      if (!type.startsWith("task.")) return;
      window.clearTimeout(timer);
      timer = window.setTimeout(() => void load(), 400);
    };
    window.addEventListener("server-panel:runtime-event", onEvent);
    return () => {
      window.removeEventListener("server-panel:runtime-event", onEvent);
      window.clearTimeout(timer);
    };
  }, [load]);

  const view = useMemo(() => trayView(tasks, dismissed, now), [tasks, dismissed, now]);
  const busy = view.active.length > 0;
  useEffect(() => {
    if (!busy && !view.recent.length) return;
    const timer = window.setInterval(() => (busy ? void load() : setNow(Date.now())), busy ? POLL_MS : 30_000);
    return () => window.clearInterval(timer);
  }, [busy, view.recent.length, load]);

  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => { if (event.key === "Escape") setOpen(false); };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open]);

  async function cancel(task: TrayTask, action: "cancel" | "pause" | "resume" = "cancel") {
    setCancelling(task.id);
    try {
      const run = aiRun(task);
      if (run) {
        const result = await v8Api.call<{ success?: boolean; message?: string }>("POST", `/api/v8/ai/runs/${encodeURIComponent(run.id)}/${action}`, {});
        if (result && result.success === false) throw new Error(result.message || "");
        if (action === "resume" && run.conversationId) openAIConversation(run.conversationId);
      } else await v8Api.cancelTask(task.id);
      await load();
    } catch {
      toast(tx("取消失败", "Could not cancel"), tx("任务可能已经结束，请到任务中心查看", "It may have finished already; see the task center"));
    } finally {
      setCancelling("");
    }
  }

  if (!busy && !view.recent.length) return null;
  const failures = view.recent.filter((task) => isFailedStatus(task.status)).length;
  // Runs that stopped on a card are waiting on the person, not running.
  const { running, waiting } = activeSplit(view.active);
  const openTask = (task: TrayTask) => {
    setOpen(false);
    const run = aiRun(task);
    if (run?.conversationId) return openAIConversation(run.conversationId);
    if (run) return onNavigate("/tasks");
    onNavigate(`/tasks?task=${encodeURIComponent(task.id)}`);
  };
  const dismissAll = () => {
    setDismissed((current) => new Set([...current, ...view.recent.map((task) => task.id)]));
    if (!busy) setOpen(false);
  };

  return (
    <div className={cn(docked ? "flex" : "pointer-events-none fixed bottom-4 right-[5.5rem] z-40 flex max-w-[calc(100vw-7rem)] flex-col items-end gap-2 max-md:bottom-20", className)} data-task-tray>
      {open && (
        <div role="dialog" aria-label={tx("后台任务", "Background tasks")} className={cn("pointer-events-auto w-[min(24rem,calc(100vw-2rem))] overflow-hidden rounded-2xl border bg-card shadow-2xl", docked && "fixed bottom-9 right-2 z-[60]")}>
          <div className="flex items-center justify-between border-b px-4 py-2.5">
            <span className="text-sm font-semibold">{tx("后台任务", "Background tasks")}</span>
            <div className="flex items-center gap-1">
              <PlainButton type="button" className="rounded-md px-2 py-1 text-xs text-primary hover:bg-accent" onClick={() => { setOpen(false); onNavigate("/tasks"); }}>{tx("任务中心", "Task center")}</PlainButton>
              <PlainButton type="button" aria-label={tx("收起", "Collapse")} className="rounded-md p-1 text-muted-foreground hover:bg-accent" onClick={() => setOpen(false)}><ChevronDown className="h-4 w-4" /></PlainButton>
            </div>
          </div>
          <ul className="max-h-[min(60vh,28rem)] divide-y overflow-y-auto">
            {view.active.map((task) => {
              const run = aiRun(task);
              const actions = run ? runActions(run) : undefined;
              const note = run && task.status === "waiting" && run.waiting > 0 ? t("aiRuns.waiting", { n: run.waiting }) : task.message ? bilingualText(task.message) : "";
              return (
              <li key={task.id} className="space-y-1.5 px-4 py-3">
                <div className="flex items-start gap-2">
                  {task.status === "waiting" ? <Hand className="mt-0.5 h-4 w-4 shrink-0 text-warning" /> : task.status === "paused" ? <Pause className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" /> : <Loader2 className="mt-0.5 h-4 w-4 shrink-0 animate-spin text-primary" />}
                  <PlainButton type="button" className="min-w-0 flex-1 text-left" onClick={() => openTask(task)}>
                    <p className="truncate text-sm font-medium hover:underline">{taskTitle(task.name)}</p>
                    <p className="truncate text-xs text-muted-foreground">{taskSourceLabel(task.source)} · {task.status === "waiting" ? t("aiRuns.awaitingConfirm") : statusLabel(task.status, t)}{note ? ` · ${note}` : ""}</p>
                  </PlainButton>
                  {actions?.pause && (
                    <PlainButton type="button" aria-label={t("aiRuns.pause")} title={t("aiRuns.pause")} disabled={cancelling === task.id} className="rounded-md p-1 text-muted-foreground hover:bg-accent disabled:opacity-50" onClick={() => void cancel(task, "pause")}><Pause className="h-3.5 w-3.5" /></PlainButton>
                  )}
                  {actions?.resume && (
                    <PlainButton type="button" aria-label={t("aiRuns.resume")} title={t("aiRuns.resume")} disabled={cancelling === task.id} className="rounded-md p-1 text-primary hover:bg-accent disabled:opacity-50" onClick={() => void cancel(task, "resume")}><Play className="h-3.5 w-3.5" /></PlainButton>
                  )}
                  {task.status !== "cancelling" && (!actions || actions.cancel) && (
                    <PlainButton type="button" aria-label={tx("取消任务", "Cancel task")} title={tx("取消任务", "Cancel task")} disabled={cancelling === task.id} className="rounded-md p-1 text-muted-foreground hover:bg-accent hover:text-destructive disabled:opacity-50" onClick={() => void cancel(task)}>
                      {cancelling === task.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Square className="h-3.5 w-3.5" />}
                    </PlainButton>
                  )}
                </div>
                {task.progress !== undefined && <div className="flex items-center gap-2 pl-6"><Progress value={task.progress} className="h-1.5 flex-1" /><span className="num w-9 text-right text-xs text-muted-foreground">{task.progress}%</span></div>}
              </li>
              );
            })}
            {view.recent.map((task) => {
              const failed = isFailedStatus(task.status);
              return (
                <li key={task.id} className="flex items-start gap-2 px-4 py-3">
                  {failed ? <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" /> : task.status === "cancelled" ? <Square className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" /> : <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-success" />}
                  <PlainButton type="button" className="min-w-0 flex-1 text-left" onClick={() => openTask(task)}>
                    <p className="truncate text-sm hover:underline">{taskTitle(task.name)}</p>
                    <p className={cn("line-clamp-2 text-xs", failed ? "text-destructive" : "text-muted-foreground")}>{taskSourceLabel(task.source)} · {statusLabel(task.status, t)}{(failed ? task.errorMessage || task.message : task.message) ? ` · ${bilingualText((failed ? task.errorMessage || task.message : task.message) || "")}` : ""}</p>
                  </PlainButton>
                  <PlainButton type="button" aria-label={tx("移除", "Dismiss")} className="rounded-md p-1 text-muted-foreground hover:bg-accent" onClick={() => setDismissed((current) => new Set([...current, task.id]))}><X className="h-3.5 w-3.5" /></PlainButton>
                </li>
              );
            })}
          </ul>
          {view.recent.length > 0 && <PlainButton type="button" className="w-full border-t px-4 py-2 text-left text-xs text-muted-foreground hover:bg-accent" onClick={dismissAll}>{tx("清除已结束的任务", "Clear finished")}</PlainButton>}
        </div>
      )}
      <PlainButton
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
        className={cn(docked ? "dt-status-item" : "pointer-events-auto flex items-center gap-2 rounded-full border bg-background/95 px-3.5 py-2 text-xs font-medium shadow-lg backdrop-blur transition hover:border-primary/40", docked && open && "dt-status-on", failures > 0 && !busy && (docked ? "text-destructive" : "border-destructive/50 text-destructive"))}
      >
        {running ? <Loader2 className={cn("animate-spin text-primary", docked ? "h-3 w-3" : "h-3.5 w-3.5")} /> : waiting ? <Hand className={cn("text-warning", docked ? "h-3 w-3" : "h-3.5 w-3.5")} /> : failures ? <XCircle className={docked ? "h-3 w-3" : "h-3.5 w-3.5"} /> : <ListChecks className={cn("text-success", docked ? "h-3 w-3" : "h-3.5 w-3.5")} />}
        {busy && waiting
          ? running ? t("aiRuns.trayMixed", { running, waiting }) : t("aiRuns.trayWaiting", { n: waiting })
          : busy
          ? tx("{n} 个任务进行中", "{n} running", { n: view.active.length })
          : failures
            ? tx("{n} 个任务失败", "{n} failed", { n: failures })
            : tx("{n} 个任务已完成", "{n} done", { n: view.recent.length })}
      </PlainButton>
    </div>
  );
}
