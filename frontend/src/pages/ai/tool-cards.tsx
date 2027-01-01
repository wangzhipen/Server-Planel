// Tool calls in the conversation: cards to confirm, reject or undo them,
// grouped quiet reads, diffs, thinking and waiting lines.
import "@/i18n/pages/ai-changes";
import "@/i18n/pages/ai-tool-card";
import "@/i18n/pages/ai-permissions";
import "@/i18n/pages/ai-phone";
import { type ChangeStep, type ChangeSteps, batchPreview, skippedBatch, isPanelApproval, panelSteps, toolCardView } from "@/pages/ai/tool-card-view";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Brain, Check, CheckCheck, ChevronDown, Circle, CircleCheck, CircleDashed, CircleX, ListChecks, ChevronRight, Loader2, ShieldAlert, Wrench, Undo2, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ProjectActions } from "@/components/ai-project";
import { FanoutTable } from "@/pages/ai/fanout-table";
import { AgentTable } from "@/pages/ai/agent-table";
import { ReviewFindings } from "@/pages/ai/review-findings";
import { formatElapsed, modelWaitState } from "@/lib/ai-chat";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";
import { useServerText } from "@/components/ai-changes";
import { useI18n } from "@/i18n";
import { v8Api } from "@/api/v8";
import { type ChatItem, record, statusLabel, type ToolCall, toolLabel, type Tx, type UndoTarget, undoTargets } from "@/pages/ai/transcript";

/** The long-task checklist the model keeps (todo_update). */
export function TaskChecklist({ tool, tx, live }: { tool: ToolCall; tx: Tx; live: boolean }) {
  const data = record(tool.result);
  const items = (Array.isArray(data.items) ? data.items : []).map((item) => record(item));
  const done = items.filter((item) => item.status === "done" || item.status === "skipped").length;
  return (
    <div className="w-full max-w-2xl rounded-xl border border-border/70 bg-muted/30 px-3 py-2.5 text-xs">
      <div className="flex items-center gap-2">
        <ListChecks className="h-3.5 w-3.5 shrink-0 text-primary" />
        <span className="font-medium">{tx("任务进度", "Task progress")}</span>
        <span className="ml-auto text-muted-foreground">{tx("{done}/{total} 已完成", "{done}/{total} done", { done, total: items.length })}</span>
      </div>
      <div className="mt-2 h-1 overflow-hidden rounded-full bg-border/60"><div className="h-full rounded-full bg-primary transition-all" style={{ width: `${items.length ? (done / items.length) * 100 : 0}%` }} /></div>
      <ol className="mt-2 space-y-1">
        {items.map((item, index) => {
          const status = String(item.status || "pending");
          return (
            <li key={index} className="flex items-start gap-2">
              {status === "done" ? <CircleCheck className="mt-0.5 h-3.5 w-3.5 shrink-0 text-success" /> : status === "in_progress" && live ? <Loader2 className="mt-0.5 h-3.5 w-3.5 shrink-0 animate-spin text-primary" /> : <Circle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground/60" />}
              <span className={cn("min-w-0 break-words", status === "done" ? "text-muted-foreground" : status === "skipped" ? "text-muted-foreground line-through" : status === "in_progress" ? "font-medium text-foreground" : "text-foreground/80")}>{String(item.title || "")}</span>
            </li>
          );
        })}
      </ol>
    </div>
  );
}

export function ToolCard({ canConfirm = true, onRetrySkipped, tool, hostName, tx, now, onConfirm, onAllowAlways, onReject, onUndo, onAsk, busy }: { canConfirm?: boolean; onRetrySkipped?: (tool: ToolCall) => void; onAsk?: (text: string) => void; tool: ToolCall; hostName: (id?: string) => string; tx: Tx; now: number; onConfirm: (tool: ToolCall) => void; onAllowAlways?: (tool: ToolCall) => void; onReject: (tool: ToolCall) => void; onUndo?: (tool: ToolCall, targets: UndoTarget[]) => void; busy: boolean }) {
  const { t } = useI18n();
  const serverText = useServerText();
  const undo = onUndo ? undoTargets(tool) : [];
  const [open, setOpen] = useState(false);
  const data = record(tool.result);
  const view = toolCardView(tool);
  const { pending, running, failed, summary, command, exitCode, destructive, firstLine, check } = view;
  const stopped = failed && /^(已停止|Stopped)$|用户中止/.test(String(data.error || ""));
  const hostLabel = hostName(view.hostId);
  const done = !pending && !running && !failed;
  // A rule the card can keep ("always allow this kind", DA6); never for L3.
  const offer = record(data.rule);
  const receipts = panelSteps(tool);
  const [incompleteOnly, setIncompleteOnly] = useState(false);
  const mixed = receipts.some((row) => row.status === "success") && receipts.some((row) => row.status !== "success");
  const awaitingResult = failed && receipts.some((row) => row.pending) && !receipts.some((row) => row.status === "failed");
  const preview = batchPreview(tool);
  const ruleText = !isPanelApproval(tool) && !destructive && onAllowAlways ? String(offer.rule || "") : "";
  const hooks = Array.isArray(data.hooks) ? data.hooks.map((item) => record(item)) : [];
  const hookTitle = [t("aiPermissions.hooksTitle"), ...hooks.map((item) => `$ ${String(item.command || "")}${item.output ? `\n${String(item.output)}` : ""}`)].join("\n");
  return (
    // Cards sit at the left like the answer text: as wide as their title
    // while folded, at most a readable column when opened or awaiting approval.
    <div className={cn("min-w-0 rounded-xl border text-xs", open || pending ? "w-full max-w-2xl" : "w-fit min-w-[min(100%,16rem)] max-w-[min(100%,36rem)]", pending ? (destructive ? "border-destructive/60 bg-destructive/5" : "border-warning/50 bg-warning/5") : awaitingResult ? "border-warning/50 bg-warning/5" : failed ? "border-destructive/40 bg-destructive/5" : "border-border/70 bg-muted/30")}>
      <PlainButton type="button" className="flex w-full min-w-0 flex-wrap items-center gap-2 px-3 py-2 text-left" onClick={() => setOpen((value) => !value)} aria-expanded={open}>
        {pending || awaitingResult ? <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-warning" /> : running ? <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-primary" /> : failed ? <X className="h-3.5 w-3.5 shrink-0 text-destructive" /> : <Wrench className="h-3.5 w-3.5 shrink-0 text-primary" />}
        <span className="font-medium">{toolLabel(tool.toolName, tx)}</span>
        {hostLabel && <span className="truncate text-muted-foreground">· {hostLabel}</span>}
        {/* A long command is cut here (full text when opened) so it never
            widens the card past its column. */}
        {command && !pending && <code className="min-w-0 max-w-[18rem] truncate rounded bg-background/70 px-1.5 py-0.5 font-mono text-micro" title={command}>{command}</code>}
        <span className="ml-auto flex shrink-0 items-center gap-2">
          {exitCode !== undefined && <Badge variant={exitCode === 0 ? "success" : "warning"}>exit {exitCode}</Badge>}
          {view.autoApproved && <Badge variant="secondary">{t("aiToolCard.autoRan")}</Badge>}
          {hooks.length > 0 && <Badge variant={hooks.some((item) => Number(item.exitCode || 0) !== 0 || item.error) ? "warning" : "secondary"} title={hookTitle}>{t("aiPermissions.hooksBadge", { n: hooks.length })}</Badge>}
          {check && !awaitingResult && <Badge variant={check.ok ? "success" : "warning"} title={check.detail ? t("aiChanges.verifiedTitle", { detail: serverText(check.detail) }) : undefined}>{check.ok ? t("aiChanges.verified") : t("aiChanges.verifyFailed")}</Badge>}
          {pending && destructive && <Badge variant="danger">{t("aiToolCard.l3")}</Badge>}
          {pending ? <Badge variant="warning">{t("aiToolCard.needsApproval")}</Badge> : running ? <Badge variant="secondary">{t("aiToolCard.running", { time: formatElapsed(Math.max(0, now - (tool.since || now))) })}</Badge> : tool.undone ? <Badge variant="secondary">{t("aiToolCard.undone")}</Badge> : tool.resolution === "expired" ? <Badge variant="secondary">{t("aiToolCard.expired")}</Badge> : tool.resolution === "rejected" ? <Badge variant="secondary">{t("aiToolCard.rejected")}</Badge> : awaitingResult ? <Badge variant="warning">{t("aiToolCard.unknownResult")}</Badge> : failed ? (stopped ? <Badge variant="secondary">{t("aiToolCard.stopped")}</Badge> : <Badge variant="danger">{t("aiToolCard.failed")}</Badge>) : tool.toolName === "host_job_start" ? <Badge variant="secondary">{t("aiToolCard.started")}</Badge> : <Badge variant="success">{t("aiToolCard.done")}</Badge>}
          {!pending && !running && (open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />)}
        </span>
      </PlainButton>
      {view.steps && !awaitingResult && <StepStrip steps={view.steps} autoApproved={view.autoApproved} />}
      {!pending && firstLine && (running || tool.resolution || view.autoApproved) && <p className="truncate border-t border-border/50 px-3 py-1.5 text-muted-foreground" title={firstLine}>{firstLine}</p>}
      {pending && (
        <div className="space-y-2 border-t border-warning/30 px-3 py-2.5">
          {preview.length ? (
            <div className="space-y-1">
              <p className="font-medium [overflow-wrap:anywhere]">{firstLine}</p>
              <ol data-testid="batch-preview" className="max-h-96 divide-y overflow-y-auto rounded-lg bg-background/80 px-2">
                {preview.map((step, index) => (
                  <li key={index} className="min-w-0 space-y-1 py-2">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="tabular-nums text-muted-foreground">{index + 1}</span>
                      <span className="min-w-0 flex-1 font-medium [overflow-wrap:anywhere]">{step.operation}</span>
                      <Badge variant={step.risk === "L3" ? "danger" : "secondary"}>{step.risk}</Badge>
                    </div>
                    {step.host && <p className="text-muted-foreground [overflow-wrap:anywhere]">{hostName(step.host) || step.host}</p>}
                    <pre className="whitespace-pre-wrap font-mono text-micro leading-5 [overflow-wrap:anywhere]">{step.detail}</pre>
                    {step.warning && <p className="text-destructive [overflow-wrap:anywhere]">{serverText(step.warning)}</p>}
                  </li>
                ))}
              </ol>
              <p className="text-warning">{t("aiToolCard.batchWarning")}</p>
            </div>
          ) : <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded-lg bg-background/80 p-2 font-mono text-micro leading-5 [overflow-wrap:anywhere]"><DiffText text={summary || tool.toolName} /></pre>}
          {view.undoPreview?.available === false && view.undoPreview.reason ? <p className="text-warning">{t("aiChanges.notUndoable", { reason: serverText(view.undoPreview.reason) })}</p> : view.undoPreview?.available ? <p className="text-muted-foreground">{t("aiChanges.undoAfter")}</p> : null}
          {destructive && <p className="font-medium text-destructive">{t("aiToolCard.l3Warning")}</p>}
          <div className="flex flex-wrap gap-2">
            <Button size="sm" onClick={() => onConfirm(tool)} disabled={busy || !canConfirm}><Check className="h-3.5 w-3.5" />{tool.toolName === "panel_api_batch" ? t("aiToolCard.approveBatch") : t("aiToolCard.approve")}</Button>
            {ruleText && onAllowAlways && <Button size="sm" variant="outline" onClick={() => onAllowAlways(tool)} disabled={busy} title={t("aiPermissions.allowAlwaysTitle", { rule: ruleText, scope: offer.scope === "workspace" ? t("aiPermissions.allowAlwaysWorkspace") : t("aiPermissions.allowAlwaysUser") })} data-testid="allow-always"><CheckCheck className="h-3.5 w-3.5" />{t("aiPermissions.allowAlways")}</Button>}
            <Button size="sm" variant="outline" onClick={() => onReject(tool)} disabled={busy}>{t("aiToolCard.reject")}</Button>
          </div>
        </div>
      )}
      {/* Opened, every card has the same parts: what changed, what came
          back, and the check made afterwards. */}
      {open && !pending && !running && (
        <div className="space-y-2 border-t px-3 py-2">
          {view.changes && <CardPart label={t("aiToolCard.changes")}><pre className="max-h-64 overflow-auto whitespace-pre-wrap break-words font-mono text-micro leading-5"><DiffText text={view.changes} /></pre></CardPart>}
          <CardPart label={t("aiToolCard.result")}><pre className="max-h-80 overflow-auto whitespace-pre-wrap break-words font-mono text-micro leading-5 text-muted-foreground">{view.result || "—"}</pre></CardPart>
          {check && <CardPart label={t("aiToolCard.check")}><p className={check.ok ? "text-success" : "text-warning"}>{check.ok ? t("aiToolCard.checkOk") : t("aiToolCard.checkFailed")}{check.detail ? ` · ${serverText(check.detail)}` : ""}</p></CardPart>}
          {view.changeId && <p className="font-mono text-micro text-muted-foreground">{t("aiToolCard.changeId", { id: view.changeId.slice(0, 8) })}</p>}
        </div>
      )}
      {receipts.length > 0 && (
        <div className="min-w-0 border-t px-3 py-2" data-testid="batch-receipts">
          <p className="mb-1 font-medium">{t("aiToolCard.batchResult", { done: receipts.filter((row) => row.status === "success").length, total: receipts.length })}</p>
          <ol className="max-h-72 divide-y overflow-y-auto">
            {receipts.filter((row) => !mixed || !incompleteOnly || row.status !== "success").map((row) => (
              <li key={row.index} className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)_auto] items-baseline gap-x-2 py-1.5">
                <span className="tabular-nums text-muted-foreground">{row.index}</span>
                <span className="min-w-0 [overflow-wrap:anywhere]">{row.operation}{row.taskId && <code className="ml-1">{row.taskId}</code>}{row.host && <span className="ml-1 text-muted-foreground">{hostName(row.host) || row.host}</span>}</span>
                <Badge variant={row.status === "success" ? "success" : row.status === "failed" ? "danger" : "secondary"}>
                  {t(row.status === "success" ? "aiToolCard.stepDone" : row.status === "failed" ? "aiToolCard.failed" : row.status === "skipped" ? "aiToolCard.stepSkipped" : "aiToolCard.unknownResult")}
                </Badge>
                {row.error && <p className={cn("col-span-2 col-start-2 [overflow-wrap:anywhere]", row.pending ? "text-warning" : "text-destructive")}>{serverText(row.error)}</p>}
              </li>
            ))}
          </ol>
          <div className="flex flex-wrap gap-2">
            {mixed && <Button size="sm" variant="outline" aria-pressed={incompleteOnly} onClick={() => setIncompleteOnly((value) => !value)}>{t(incompleteOnly ? "aiToolCard.allRows" : "aiToolCard.incompleteOnly")}</Button>}
            {canConfirm && onRetrySkipped && skippedBatch(tool) && <Button size="sm" variant="outline" disabled={busy} onClick={() => onRetrySkipped(tool)}>{t("aiToolCard.retrySkipped")}</Button>}
          </div>
        </div>
      )}
      {done && tool.toolName === "task_fanout" && <FanoutTable result={data} hostName={hostName} />}
      {done && tool.toolName === "agent_task" && <AgentTable result={data} />}
      {done && tool.toolName === "review_findings" && <ReviewFindings result={data} onAsk={onAsk} busy={busy} />}
      {done && (tool.toolName === "project_write" || tool.toolName === "project_deploy") && <ProjectActions result={record(data.result).projectId ? record(data.result) : data} onAsk={onAsk} busy={busy} />}
      {!open && check && !check.ok && check.detail && <p className="border-t border-warning/30 px-3 py-1.5 text-warning">{t("aiChanges.verifiedTitle", { detail: serverText(check.detail) })}</p>}
      {undo.length > 0 && onUndo && (
        <div className="flex items-center gap-2 border-t border-border/60 px-3 py-1.5">
          <span className="min-w-0 flex-1 truncate text-muted-foreground" title={undo.map((item) => serverText(item.path)).join("\n")}>{undo.length === 1 ? t("aiChanges.undoable", { summary: serverText(undo[0].path) }) : t("aiChanges.undoFiles", { count: undo.length })}</span>
          <Button size="sm" variant="outline" className="h-7 px-2 text-xs" disabled={busy} onClick={() => onUndo(tool, undo)}><Undo2 className="h-3.5 w-3.5" />{t("aiChanges.undo")}</Button>
        </div>
      )}
      {undo.length === 0 && view.notUndoable && <p className="truncate border-t border-border/60 px-3 py-1.5 text-muted-foreground" title={serverText(view.notUndoable)}>{t("aiChanges.notUndoable", { reason: serverText(view.notUndoable) })}</p>}
    </div>
  );
}

/** Plan → preview → run → read-back, each with its state, on every change card. */
function StepStrip({ steps, autoApproved }: { steps: ChangeSteps; autoApproved: boolean }) {
  const { t } = useI18n();
  const items: Array<{ key: keyof ChangeSteps; label: string; note?: string }> = [
    { key: "plan", label: t("aiToolCard.stepPlan") },
    { key: "preview", label: t("aiToolCard.stepPreview"), note: autoApproved && steps.preview === "skipped" ? t("aiToolCard.previewSkipped") : undefined },
    { key: "run", label: t("aiToolCard.stepRun") },
    { key: "readBack", label: t("aiToolCard.stepReadBack"), note: steps.readBack === "skipped" && steps.run === "done" ? t("aiToolCard.readBackSkipped") : undefined },
  ];
  const stateText: Record<ChangeStep, string> = { done: t("aiToolCard.stepDone"), current: t("aiToolCard.stepCurrent"), failed: t("aiToolCard.stepFailed"), skipped: t("aiToolCard.stepSkipped"), waiting: t("aiToolCard.stepWaiting") };
  return (
    <ol className="flex flex-wrap items-center gap-x-1 gap-y-0.5 border-t border-border/50 px-3 py-1.5 text-micro" aria-label={t("aiToolCard.stepsLabel")} data-testid="change-steps">
      {items.map((item, index) => {
        const state = steps[item.key];
        return (
          <li key={item.key} className="flex items-center gap-1" title={`${item.label}: ${stateText[state]}${item.note ? ` · ${item.note}` : ""}`} data-state={state}>
            {index > 0 && <ChevronRight className="h-3 w-3 text-muted-foreground/50" aria-hidden />}
            {state === "done" ? <CircleCheck className="h-3 w-3 text-success" /> : state === "current" ? <Loader2 className="h-3 w-3 animate-spin text-primary" /> : state === "failed" ? <CircleX className="h-3 w-3 text-destructive" /> : state === "skipped" ? <CircleDashed className="h-3 w-3 text-muted-foreground/60" /> : <Circle className="h-3 w-3 text-muted-foreground/40" />}
            <span className={cn(state === "current" ? "font-medium text-foreground" : state === "failed" ? "text-destructive" : state === "done" ? "text-foreground/80" : "text-muted-foreground")}>{item.label}</span>
            <span className="sr-only">{stateText[state]}</span>
          </li>
        );
      })}
    </ol>
  );
}

function CardPart({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <p className="mb-0.5 text-micro font-medium uppercase tracking-wide text-muted-foreground/80">{label}</p>
      {children}
    </div>
  );
}

/** A read that finished normally: nothing to decide, so runs of them fold. */
export function isQuietRead(item?: ChatItem) {
  const tool = item?.tool;
  return Boolean(item?.role === "tool" && tool && tool.toolName !== "todo_update" && tool.toolName !== "task_fanout" && tool.toolName !== "agent_task" && tool.toolName !== "review_findings" && tool.toolName !== "task_budget" && tool.toolName !== "user_interjection" && tool.toolName !== "plan_present" && tool.status === "success" && !tool.resolution && record(tool.result).autoApproved !== true);
}

/** Several checks in a row, folded to one line the reader can open. */
export function ToolGroup({ tools, tx, render }: { tools: ChatItem[]; tx: Tx; render: (item: ChatItem) => ReactNode }) {
  const [open, setOpen] = useState(false);
  const names = Array.from(new Set(tools.map((item) => toolLabel(item.tool?.toolName || "", tx))));
  return (
    <div className="min-w-0 max-w-2xl">
      <PlainButton type="button" onClick={() => setOpen((value) => !value)} aria-expanded={open} className="inline-flex max-w-full items-center gap-1.5 rounded-md py-1 text-left text-xs text-muted-foreground hover:text-foreground">
        <Wrench className="h-3.5 w-3.5 shrink-0 text-primary" />
        <span className="truncate">{tx("已查询 {count} 项：{names}", "Checked {count} items: {names}", { count: tools.length, names: names.slice(0, 4).join(tx("、", ", ")) + (names.length > 4 ? tx(" 等", " and more") : "") })}</span>
        {open ? <ChevronDown className="h-3.5 w-3.5 shrink-0" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0" />}
      </PlainButton>
      {open && <div className="mt-1.5 space-y-2">{tools.map((item) => <div key={item.key}>{render(item)}</div>)}</div>}
    </div>
  );
}

/** Colours diff lines ("+ " added, "- " removed, "@@" hunk headers) in a
 * confirmation summary; other lines render as plain text. */
function DiffText({ text }: { text: string }) {
  return (
    <>
      {text.split("\n").map((line, index) => (
        <span key={index} className={cn("block", line.startsWith("+ ") ? "bg-success/10 text-success" : line.startsWith("- ") ? "bg-destructive/10 text-destructive" : line.startsWith("@@") ? "text-muted-foreground" : "")}>{line || "\u00a0"}</span>
      ))}
    </>
  );
}

/** The model's reasoning: open while it streams, folded once the answer starts. */
export function ThinkingBlock({ item, tx, now }: { item: ChatItem; tx: Tx; now: number }) {
  const active = Boolean(item.pending && item.reasoning && !item.content);
  const [open, setOpen] = useState<boolean | null>(null);
  const expanded = open ?? active;
  // Counted from the request, like "thought for N seconds" in Claude: the
  // model is reasoning before its first visible reasoning token arrives.
  const start = item.startedAt || item.reasoningAt || now;
  const end = item.reasoningEndAt || item.firstTokenAt || item.finishedAt || now;
  const seconds = formatElapsed(Math.max(0, (active ? now : end) - start));
  const bodyRef = useRef<HTMLDivElement>(null);
  const { language, t: tr } = useI18n();
  // GPT models write their reasoning in English whatever the language. Once
  // it has streamed, opening it in the Chinese UI shows it translated (the
  // light model does it, so the answer is never held up); "原文" goes back.
  const foreign = language !== "en-US" && !active && reasoningNeedsTranslation(item.reasoning || "");
  const [translation, setTranslation] = useState<{ source: string; text?: string; error?: string; loading?: boolean } | null>(null);
  const [showOriginal, setShowOriginal] = useState(false);
  const current = translation?.source === item.reasoning ? translation : null;
  useEffect(() => {
    if (!foreign || !expanded || showOriginal || current || !item.reasoning) return;
    const source = item.reasoning;
    setTranslation({ source, loading: true });
    v8Api.call("POST", "/api/v8/ai/reasoning/translate", { text: source })
      .then((result) => setTranslation({ source, text: String((result as { text?: unknown })?.text || "") || undefined }))
      .catch((error: unknown) => setTranslation({ source, error: error instanceof Error ? error.message : String(error) }));
  }, [foreign, expanded, showOriginal, current, item.reasoning]);
  useEffect(() => {
    if (active && bodyRef.current) bodyRef.current.scrollTop = bodyRef.current.scrollHeight;
  }, [active, item.reasoning]);
  if (!item.reasoning) return null;
  const translated = foreign && !showOriginal ? current : null;
  return (
    // Like the tool cards: at the left, as wide as its title while folded,
    // a readable column when open.
    <div className={cn("mb-3 rounded-xl border border-border/70 bg-muted/30", expanded ? "w-full max-w-2xl" : "w-fit min-w-[12rem] max-w-[min(100%,36rem)]")}>
      <PlainButton type="button" onClick={() => setOpen(!expanded)} aria-expanded={expanded} className="flex w-full items-center gap-2 px-3 py-2 text-left text-xs text-muted-foreground hover:text-foreground">
        <Brain className={cn("h-3.5 w-3.5", active ? "animate-pulse text-primary" : "")} />
        <span className="font-medium">{active ? tx("思考中… {time}", "Thinking… {time}", { time: seconds }) : tx("已思考 {time}", "Thought for {time}", { time: seconds })}</span>
        <ChevronDown className={cn("ml-auto h-3.5 w-3.5 transition-transform", expanded ? "" : "-rotate-90")} />
      </PlainButton>
      {expanded && (
        <div ref={bodyRef} className="max-h-72 overflow-y-auto whitespace-pre-wrap break-words border-t border-border/60 px-3 py-2.5 text-xs leading-6 text-muted-foreground">
          {foreign && (
            <div className="mb-1.5 flex flex-wrap items-center gap-2 text-micro">
              {translated?.loading && <span className="flex items-center gap-1"><Loader2 className="h-3 w-3 animate-spin" />{tr("aiPhone.translating")}</span>}
              {translated?.error && <span className="text-warning">{tr("aiPhone.translateFailed", { error: translated.error })}</span>}
              <PlainButton type="button" className="text-primary hover:underline" onClick={() => setShowOriginal(!showOriginal)}>{showOriginal ? tr("aiPhone.showTranslation") : tr("aiPhone.showOriginal")}</PlainButton>
            </div>
          )}
          {translated?.text || item.reasoning}
        </div>
      )}
    </div>
  );
}

/** True when reasoning is mostly Latin letters: written in English (or
 * another non-Chinese language) and worth translating for a Chinese reader. */
export function reasoningNeedsTranslation(text: string): boolean {
  let han = 0;
  let letters = 0;
  for (const char of text.slice(0, 4000)) {
    if (/\p{Script=Han}/u.test(char)) { han++; letters++; } else if (/\p{L}/u.test(char)) letters++;
  }
  return letters >= 20 && han * 3 < letters;
}

/** What is happening before the first token arrives, with a live timer. */
export function WaitingLine({ item, tx, now }: { item: ChatItem; tx: Tx; now: number }) {
  const waited = now - (item.startedAt || now);
  const { waitingModel, level } = modelWaitState(item.status, now, item.statusAt, item.startedAt);
  return (
    <div className="space-y-1.5" aria-live="polite">
      <div className="flex items-center gap-2 text-sm text-muted-foreground">
        <span className="relative flex h-2.5 w-2.5">
          <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-primary/60" />
          <span className="relative inline-flex h-2.5 w-2.5 rounded-full bg-primary" />
        </span>
        <span className="ai-shimmer font-medium">{(item.modelRound || 0) > 1 && waitingModel ? tx("第 {n} 轮 · {status}", "Round {n} · {status}", { n: item.modelRound || 1, status: statusLabel(item.status || "accepted", tx) }) : statusLabel(item.status || "accepted", tx)}</span>
        <span className="num text-xs tabular-nums">{formatElapsed(waited)}</span>
      </div>
      {level !== "normal" && (
        <p className={cn("text-xs", level === "stalled" ? "text-warning" : "text-muted-foreground")}>
          {level === "slow"
            ? tx("模型首字响应较慢，仍在等待，请稍候…", "The model is slow to produce its first token; still waiting…")
            : tx("本轮模型响应较慢，可继续等待，或停止后切换模型。", "This model round is taking a while. Keep waiting, or stop and switch models.")}
        </p>
      )}
    </div>
  );
}
