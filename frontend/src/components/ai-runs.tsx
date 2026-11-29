// AI runs in the task center (plan I6): every run the server recorded, with
// its checklist, the step it is on, operations waiting for confirmation and
// usage, and pause, continue and stop.
import "@/i18n/pages/ai-runs";
import "@/i18n/pages/ai-changes";
import { useState } from "react";
import { Bot, ChevronDown, ChevronRight, MessageSquare, Pause, Play, Square } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { PlainButton } from "@/components/ui/plain-button";
import { Progress } from "@/components/ui/progress";
import { useToast } from "@/components/ui/toast";
import { useServerText } from "@/components/ai-changes";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import type { Translator } from "@/i18n";
import { openAIConversation } from "@/lib/ask-ai";
import { parseRuns, runActions, runChecklist, runState, type AIRun, type AIRunStep } from "@/lib/ai-runs";
import { formatNumber, formatTimestamp } from "@/lib/formatters";
import { isFailedStatus } from "@/lib/task-tray";
import { taskDuration } from "@/pages/task-format";

const LIMIT = 30;
// The card sits above the task list: the latest few, the rest on request.
const SHORT = 5;

export type RunAction = "pause" | "resume" | "cancel";

/** Pause, continue and stop for one run; continuing opens its conversation
 * so the user sees it work. */
export function useAIRunAction(onDone: () => void) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  async function act(run: AIRun, action: RunAction) {
    if (action === "cancel" && !(await confirm(t("aiRuns.stopConfirm", { title: run.title }), { title: t("aiRuns.stopTitle"), confirmLabel: t("aiRuns.stop"), destructive: true }))) return;
    setBusy(run.id);
    try {
      const result = await v8Api.call<{ success?: boolean; message?: string }>("POST", `/api/v8/ai/runs/${encodeURIComponent(run.id)}/${action}`, {});
      if (result && result.success === false) throw new Error(result.message || t("aiRuns.actionFailed"));
      toast(action === "pause" ? t("aiRuns.paused") : action === "resume" ? t("aiRuns.resumed") : t("aiRuns.stopped"));
      if (action === "resume" && run.conversationId) openAIConversation(run.conversationId);
    } catch (error) {
      toast(t("aiRuns.actionFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
      onDone();
    }
  }
  return { act, busy, confirmDialog };
}

// A run or step that is "waiting" waits for the user to confirm a change; the
// shared status word for it reads "waiting for a connection".
export function runStatusWord(status: string, t: Translator) {
  return String(status).toLowerCase() === "waiting" ? t("aiRuns.awaitingConfirm") : statusLabel(status, t);
}

/** The status word of a run; "attention" has its own. */
export function useRunStatusText() {
  const { t } = useI18n();
  return (run: AIRun, now: number) => (String(run.status).toLowerCase() === "attention" ? t("aiRuns.attention") : runStatusWord(runState(run, now), t));
}

function RunSteps({ run }: { run: AIRun }) {
  const { t } = useI18n();
  const serverText = useServerText();
  const detail = useV8Query(`ai-run-${run.id}-${run.updatedAt}`, () => v8Api.call<{ steps?: AIRunStep[] }>("GET", `/api/v8/ai/runs/${encodeURIComponent(run.id)}/detail`).then((response) => response.steps || []), [run.id, run.updatedAt]);
  const list = runChecklist(run);
  return (
    <div className="space-y-3 pb-1 pl-6 text-xs">
      {String(run.status).toLowerCase() === "attention" && <p className="text-warning">{t("aiRuns.attentionHint")}</p>}
      {run.error && <p className="text-destructive">{serverText(run.error)}</p>}
      {list && (
        <div>
          <p className="mb-1 text-muted-foreground">{t("aiRuns.checklist")}</p>
          <ul className="space-y-0.5">
            {list.items.map((item, index) => <li key={index} className={item.status === "done" || item.status === "skipped" ? "text-muted-foreground line-through" : item.status === "in_progress" ? "font-medium" : ""}>{item.title}</li>)}
          </ul>
        </div>
      )}
      <div>
        <p className="mb-1 text-muted-foreground">{t("aiRuns.stepList")}</p>
        {detail.loading && !detail.data ? <p className="text-muted-foreground">…</p> : !detail.data?.length ? <p className="text-muted-foreground">{t("aiRuns.noSteps")}</p> : (
          <ul className="space-y-1">
            {detail.data.map((step) => (
              <li key={step.seq} className="flex min-w-0 items-center gap-2">
                <span className="num w-6 shrink-0 text-right text-muted-foreground">{step.seq}</span>
                <span className={step.tool === "confirmed_action" ? "truncate" : "truncate font-mono"}>{step.tool === "confirmed_action" ? t("aiRuns.confirmedAction") : step.tool}</span>
                {step.mutating && <Badge variant="outline">{t("aiRuns.change")}</Badge>}
                {step.verified === "completed" && <Badge variant="success">{t("aiChanges.verified")}</Badge>}
                {step.verified === "failed" && <Badge variant="warning">{t("aiChanges.verifyFailed")}</Badge>}
                <span className={isFailedStatus(step.status) ? "text-destructive" : "text-muted-foreground"}>{runStatusWord(step.status, t)}</span>
                {step.summary && <span className="min-w-0 truncate text-muted-foreground" title={serverText(step.summary)}>{serverText(step.summary)}</span>}
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}

/** The task center's AI card; nothing when the user has no runs. */
export function AIRunsCard({ hostName }: { hostName: (id?: string) => string | undefined }) {
  const { t } = useI18n();
  const statusText = useRunStatusText();
  const [open, setOpen] = useState("");
  const runs = useV8Query("ai-run-history", () => v8Api.call<unknown>("GET", `/api/v8/ai/run-history?limit=${LIMIT}`).then(parseRuns), []);
  const { act, busy, confirmDialog } = useAIRunAction(runs.reload);
  const [all, setAll] = useState(false);
  const list = runs.data || [];
  const shown = all ? list : list.filter((run, index) => index < SHORT || ["running", "waiting", "paused", "attention"].includes(String(run.status).toLowerCase()));
  if (!list.length) return null;
  const now = Date.now();
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Bot className="h-4 w-4 text-primary" />{t("aiRuns.title")}</CardTitle>
        <CardDescription>{t("aiRuns.description")}</CardDescription>
      </CardHeader>
      <CardContent className="divide-y">
        {shown.map((run) => {
          const state = runState(run, now);
          const actions = runActions(run);
          const checklist = runChecklist(run);
          const failed = isFailedStatus(state);
          const meta = [hostName(run.hostId), formatTimestamp(run.startedAt), taskDuration(run.startedAt, run.finishedAt || run.updatedAt), t("aiRuns.steps", { n: run.steps }), run.tokens ? t("aiRuns.tokens", { n: formatNumber(run.tokens) }) : ""].filter(Boolean).join(" · ");
          return (
            <div key={run.id} className="space-y-2 py-2.5">
              <div className="flex items-start gap-2">
                <PlainButton type="button" aria-expanded={open === run.id} className="flex min-w-0 flex-1 items-start gap-2 text-left" onClick={() => setOpen(open === run.id ? "" : run.id)}>
                  {open === run.id ? <ChevronDown className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" /> : <ChevronRight className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" />}
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm font-medium" title={run.title}>{run.title || run.id}</span>
                    <span className="block truncate text-xs text-muted-foreground">{meta}</span>
                  </span>
                </PlainButton>
                {run.waiting > 0 && state === "waiting" && <Badge variant="warning">{t("aiRuns.waiting", { n: run.waiting })}</Badge>}
                <Badge variant={failed ? "danger" : state === "running" ? "default" : state === "completed" ? "success" : "secondary"}>{statusText(run, now)}</Badge>
                <div className="flex shrink-0 items-center gap-1">
                  {run.conversationId && <Button size="sm" variant="ghost" title={t("aiRuns.open")} aria-label={t("aiRuns.open")} onClick={() => openAIConversation(run.conversationId || "")}><MessageSquare className="h-3.5 w-3.5" /></Button>}
                  {actions.pause && <Button size="sm" variant="ghost" title={t("aiRuns.pause")} aria-label={t("aiRuns.pause")} disabled={Boolean(busy)} onClick={() => void act(run, "pause")}><Pause className="h-3.5 w-3.5" /></Button>}
                  {actions.resume && <Button size="sm" variant="outline" loading={busy === run.id} disabled={Boolean(busy)} onClick={() => void act(run, "resume")}><Play className="h-3.5 w-3.5" />{t("aiRuns.resume")}</Button>}
                  {actions.cancel && <Button size="sm" variant="ghost" title={t("aiRuns.stop")} aria-label={t("aiRuns.stop")} disabled={Boolean(busy)} onClick={() => void act(run, "cancel")}><Square className="h-3.5 w-3.5" /></Button>}
                </div>
              </div>
              {checklist && (state === "running" || state === "waiting" || state === "paused") && (
                <div className="flex items-center gap-2 pl-6">
                  <Progress value={(checklist.done / checklist.total) * 100} className="h-1.5 flex-1" />
                  <span className="num shrink-0 text-xs text-muted-foreground">{checklist.done}/{checklist.total}</span>
                  {checklist.current && <span className="min-w-0 max-w-[50%] truncate text-xs text-muted-foreground" title={checklist.current}>{t("aiRuns.current", { step: checklist.current })}</span>}
                </div>
              )}
              {open === run.id && <RunSteps run={run} />}
            </div>
          );
        })}
        {all && list.length >= LIMIT && <p className="pt-2 text-xs text-muted-foreground">{t("aiRuns.more", { n: LIMIT })}</p>}
        {(all || shown.length < list.length) && (
          <div className="pt-2"><Button size="sm" variant="ghost" aria-expanded={all} onClick={() => setAll(!all)}>{all ? t("aiRuns.showLatest") : t("aiRuns.showAll", { n: list.length })}</Button></div>
        )}
      </CardContent>
    </Card>
  );
}
