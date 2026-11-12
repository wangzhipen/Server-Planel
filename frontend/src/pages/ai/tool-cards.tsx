// Tool calls in the conversation: cards to confirm, reject or undo them,
// grouped quiet reads, diffs, thinking and waiting lines.
import "@/i18n/pages/ai-changes";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Brain, Check, ChevronDown, Circle, CircleCheck, ListChecks, ChevronRight, Loader2, ShieldAlert, Wrench, Undo2, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ProjectActions } from "@/components/ai-project";
import { formatElapsed, modelWaitState } from "@/lib/ai-chat";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";
import { useServerText } from "@/components/ai-changes";
import { useI18n } from "@/i18n";
import { changeFacts, type ChatItem, record, resultText, statusLabel, type ToolCall, toolLabel, type Tx, type UndoTarget, undoTargets } from "@/pages/ai/transcript";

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

export function ToolCard({ tool, hostName, tx, now, onConfirm, onReject, onUndo, onAsk, busy }: { onAsk?: (text: string) => void; tool: ToolCall; hostName: (id?: string) => string; tx: Tx; now: number; onConfirm: (tool: ToolCall) => void; onReject: (tool: ToolCall) => void; onUndo?: (tool: ToolCall, targets: UndoTarget[]) => void; busy: boolean }) {
  const { t } = useI18n();
  const serverText = useServerText();
  const undo = onUndo ? undoTargets(tool) : [];
  const facts = changeFacts(tool);
  const [open, setOpen] = useState(false);
  const data = record(tool.result);
  const pending = tool.status === "confirmation_required" && !tool.resolution;
  const running = tool.resolution === "running";
  const failed = tool.status === "failed" || tool.resolution === "failed";
  const stopped = failed && /^(已停止|Stopped)$|用户中止/.test(String(data.error || ""));
  const summary = typeof data.summary === "string" ? data.summary : "";
  const command = typeof data.command === "string" ? data.command : "";
  const exitCode = typeof data.exitCode === "number" ? data.exitCode : undefined;
  const text = pending || running ? "" : (failed && typeof data.detail === "string" && data.detail) || resultText(tool.result);
  const hostLabel = hostName(String(data.hostId || tool.host || ""));
  const destructive = String(data.risk || "").toUpperCase() === "L3";
  const firstLine = summary.split("\n", 1)[0];
  return (
    // Cards sit at the left like the answer text: as wide as their title
    // while folded, at most a readable column when opened or awaiting approval.
    <div className={cn("min-w-0 rounded-xl border text-xs", open || pending ? "w-full max-w-2xl" : "w-fit min-w-[16rem] max-w-[min(100%,36rem)]", pending ? (destructive ? "border-destructive/60 bg-destructive/5" : "border-warning/50 bg-warning/5") : failed ? "border-destructive/40 bg-destructive/5" : "border-border/70 bg-muted/30")}>
      <PlainButton type="button" className="flex w-full items-center gap-2 px-3 py-2 text-left" onClick={() => setOpen((value) => !value)} aria-expanded={open}>
        {pending ? <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-warning" /> : running ? <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-primary" /> : failed ? <X className="h-3.5 w-3.5 shrink-0 text-destructive" /> : <Wrench className="h-3.5 w-3.5 shrink-0 text-primary" />}
        <span className="font-medium">{toolLabel(tool.toolName, tx)}</span>
        {hostLabel && <span className="truncate text-muted-foreground">· {hostLabel}</span>}
        {/* A long command is cut here (full text when opened) so it never
            widens the card past its column. */}
        {command && !pending && <code className="min-w-0 max-w-[18rem] truncate rounded bg-background/70 px-1.5 py-0.5 font-mono text-micro" title={command}>{command}</code>}
        <span className="ml-auto flex shrink-0 items-center gap-2">
          {exitCode !== undefined && <Badge variant={exitCode === 0 ? "success" : "warning"}>exit {exitCode}</Badge>}
          {data.autoApproved === true && <Badge variant="secondary">{tx("自动执行", "Ran automatically")}</Badge>}
          {!pending && !running && !failed && facts.verified !== undefined && <Badge variant={facts.verified ? "success" : "warning"} title={facts.verification ? t("aiChanges.verifiedTitle", { detail: serverText(facts.verification) }) : undefined}>{facts.verified ? t("aiChanges.verified") : t("aiChanges.verifyFailed")}</Badge>}
          {pending && destructive && <Badge variant="danger">{tx("高危 L3", "High risk L3")}</Badge>}
          {pending ? <Badge variant="warning">{tx("待确认", "Needs approval")}</Badge> : running ? <Badge variant="secondary">{tx("执行中 {time}", "Running {time}", { time: formatElapsed(Math.max(0, now - (tool.since || now))) })}</Badge> : tool.undone ? <Badge variant="secondary">{tx("已撤销", "Undone")}</Badge> : tool.resolution === "expired" ? <Badge variant="secondary">{tx("已失效", "Expired")}</Badge> : tool.resolution === "rejected" ? <Badge variant="secondary">{tx("已拒绝", "Rejected")}</Badge> : failed ? (stopped ? <Badge variant="secondary">{tx("已停止", "Stopped")}</Badge> : <Badge variant="danger">{tx("失败", "Failed")}</Badge>) : tool.toolName === "host_job_start" ? <Badge variant="secondary">{tx("已在后台启动", "Started")}</Badge> : <Badge variant="success">{tx("完成", "Done")}</Badge>}
          {!pending && !running && (open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />)}
        </span>
      </PlainButton>
      {!pending && firstLine && (running || tool.resolution) && <p className="truncate border-t border-border/50 px-3 py-1.5 text-muted-foreground" title={firstLine}>{firstLine}</p>}
      {pending && (
        <div className="space-y-2 border-t border-warning/30 px-3 py-2.5">
          <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-background/80 p-2 font-mono text-micro leading-5"><DiffText text={summary || tool.toolName} /></pre>
          {record(data.undo).available === false && typeof record(data.undo).reason === "string" ? <p className="text-warning">{t("aiChanges.notUndoable", { reason: serverText(String(record(data.undo).reason)) })}</p> : record(data.undo).available === true ? <p className="text-muted-foreground">{t("aiChanges.undoAfter")}</p> : null}
          {destructive && <p className="font-medium text-destructive">{tx("高危操作：可能删除数据、中断服务或断开连接，且难以恢复。请逐字核对，确认时还需二次确认。", "High-risk action: it can delete data, stop services or cut access and is hard to undo. Check it carefully; approving asks a second time.")}</p>}
          <div className="flex gap-2">
            <Button size="sm" onClick={() => onConfirm(tool)} disabled={busy}><Check className="h-3.5 w-3.5" />{tx("确认执行", "Approve and run")}</Button>
            <Button size="sm" variant="outline" onClick={() => onReject(tool)} disabled={busy}>{tx("拒绝", "Reject")}</Button>
          </div>
        </div>
      )}
      {open && !pending && !running && <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-words border-t px-3 py-2 font-mono text-micro leading-5 text-muted-foreground">{text || "—"}</pre>}
      {!pending && !running && !failed && (tool.toolName === "project_write" || tool.toolName === "project_deploy") && <ProjectActions result={record(data.result).projectId ? record(data.result) : data} onAsk={onAsk} busy={busy} />}
      {!pending && !running && !failed && facts.verified === false && facts.verification && <p className="border-t border-warning/30 px-3 py-1.5 text-warning">{t("aiChanges.verifiedTitle", { detail: serverText(facts.verification) })}</p>}
      {undo.length > 0 && onUndo && (
        <div className="flex items-center gap-2 border-t border-border/60 px-3 py-1.5">
          <span className="min-w-0 flex-1 truncate text-muted-foreground" title={undo.map((item) => serverText(item.path)).join("\n")}>{undo.length === 1 ? t("aiChanges.undoable", { summary: serverText(undo[0].path) }) : t("aiChanges.undoFiles", { count: undo.length })}</span>
          <Button size="sm" variant="outline" className="h-7 px-2 text-xs" disabled={busy} onClick={() => onUndo(tool, undo)}><Undo2 className="h-3.5 w-3.5" />{t("aiChanges.undo")}</Button>
        </div>
      )}
      {!pending && !running && !failed && !tool.undone && undo.length === 0 && facts.undoReason && <p className="truncate border-t border-border/60 px-3 py-1.5 text-muted-foreground" title={serverText(facts.undoReason)}>{t("aiChanges.notUndoable", { reason: serverText(facts.undoReason) })}</p>}
    </div>
  );
}

/** A read that finished normally: nothing to decide, so runs of them fold. */
export function isQuietRead(item?: ChatItem) {
  const tool = item?.tool;
  return Boolean(item?.role === "tool" && tool && tool.toolName !== "todo_update" && tool.status === "success" && !tool.resolution && record(tool.result).autoApproved !== true);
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
  useEffect(() => {
    if (active && bodyRef.current) bodyRef.current.scrollTop = bodyRef.current.scrollHeight;
  }, [active, item.reasoning]);
  if (!item.reasoning) return null;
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
          {item.reasoning}
        </div>
      )}
    </div>
  );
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
