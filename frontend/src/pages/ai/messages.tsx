// The assistant's answers: the message, its rating, saving a case and
// compressing a long conversation.
import { useState } from "react";
import { Copy, FileText, Loader2, RotateCcw, Shrink, Sparkles, ThumbsDown, ThumbsUp } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { Popover } from "@/components/ui/popover";
import { useToast } from "@/components/ui/toast";
import { AIMessageContent } from "@/components/ai-message";
import { formatTimestamp } from "@/lib/formatters";
import { formatElapsed } from "@/lib/ai-chat";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { type ChatItem, displayText, statusLabel, tokenLabel, type Tx } from "@/pages/ai/transcript";
import { ThinkingBlock, WaitingLine } from "@/pages/ai/tool-cards";
import { ProviderPauseLine } from "@/pages/ai/provider-pause";

export type CaseTarget = "report" | "knowledge" | "both";

export type CaseState = { conversationId: string; status: "ask" | "running" | "done" | "failed"; target?: CaseTarget; title?: string; savedReport?: boolean; savedKnowledge?: boolean; message?: string };

/** Writes a task up as a process record, on request: its background, goal,
 * steps, problems met, what was solved and the outcome. */
export function CaseCard({ state, tx, onRun, onDismiss, onOpen }: { state: CaseState; tx: Tx; onRun: (target: CaseTarget) => void; onDismiss: () => void; onOpen: () => void }) {
  return (
    <div className="ml-10 max-w-2xl rounded-xl border border-primary/30 bg-primary/5 p-3 text-sm">
      <p className="flex items-center gap-2 font-medium"><FileText className="h-4 w-4 text-primary" />{state.status === "done" ? tx("处理记录已生成", "Process record written") : tx("整理成处理记录", "Write up as a process record")}</p>
      {state.status === "ask" && (
        <>
          <p className="mt-1 text-xs text-muted-foreground">{tx("会根据整段对话和工具记录，生成包含背景、立项（目标与范围）、处理步骤、过程中遇到的问题、已解决的问题、最终结论和验证方式的完整记录。存入报告便于回顾，存入知识库后，以后遇到类似问题 AI 会先检索到它。", "From the whole chat and its tool records: background, goal and scope, each step, problems met, what was solved, the conclusion and how it was verified. Reports keep the record; the knowledge base lets the assistant find it for similar problems.")}</p>
          <div className="mt-2 flex flex-wrap gap-2">
            <Button size="sm" onClick={() => onRun("both")}>{tx("报告和知识库都存", "Save to both")}</Button>
            <Button size="sm" variant="outline" onClick={() => onRun("report")}>{tx("汇总到报告", "To reports")}</Button>
            <Button size="sm" variant="outline" onClick={() => onRun("knowledge")}>{tx("汇总到知识库", "To knowledge")}</Button>
            <Button size="sm" variant="ghost" onClick={onDismiss}>{tx("取消", "Cancel")}</Button>
          </div>
        </>
      )}
      {state.status === "running" && <p className="mt-1.5 flex items-center gap-2 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{tx("正在整理整段处理过程，通常需要 30～90 秒…", "Writing up the whole task; this usually takes 30 to 90 seconds…")}</p>}
      {state.status === "done" && (
        <>
          <p className="mt-1 text-xs text-muted-foreground">{[state.title ? `《${state.title}》` : "", state.savedReport ? tx("已存入报告", "saved to reports") : "", state.savedKnowledge ? tx("已存入知识库", "saved to the knowledge base") : ""].filter(Boolean).join(" · ")}</p>
          <div className="mt-2 flex gap-2">
            <Button size="sm" variant="outline" onClick={onOpen}>{tx("在 AI 运维中心查看", "Open in AI operations")}</Button>
            <Button size="sm" variant="ghost" onClick={onDismiss}>{tx("关闭", "Close")}</Button>
          </div>
        </>
      )}
      {state.status === "failed" && (
        <>
          <p className="mt-1 text-xs text-destructive">{state.message}</p>
          <div className="mt-2 flex gap-2">
            <Button size="sm" variant="outline" onClick={() => onRun(state.target || "both")}>{tx("重试", "Retry")}</Button>
            <Button size="sm" variant="ghost" onClick={onDismiss}>{tx("关闭", "Close")}</Button>
          </div>
        </>
      )}
    </div>
  );
}

interface CompressionStats {
  compressions: number;
  autoCompressions: number;
  coveredMessages: number;
  lastBeforeTokens: number;
  lastAfterTokens: number;
  savedTokens: number;
  requests: number;
  lastAt?: string;
  messages: number;
  summary?: string;
}

/** Context compression for the open conversation: what the summary replaces,
 * what that has saved, and a button to compress now. */
export function CompressionControl({ conversationId, version, busy, tx, onCompressed }: { conversationId: string; version: number; busy: boolean; tx: Tx; onCompressed: (stats: CompressionStats) => void }) {
  const { toast } = useToast();
  const [open, setOpen] = useState(false);
  const [running, setRunning] = useState(false);
  const [showSummary, setShowSummary] = useState(false);
  const path = `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}/compression`;
  const query = useV8Query(`ai-compression-${conversationId}`, () => v8Api.call<{ compression: CompressionStats }>("GET", path), [conversationId, version], { retry: 0 });
  const stats = query.data?.compression;
  const percent = stats && stats.lastBeforeTokens > 0 ? Math.max(0, Math.round((1 - stats.lastAfterTokens / stats.lastBeforeTokens) * 100)) : 0;
  const compressed = Boolean(stats && (stats.compressions || stats.autoCompressions));
  async function compress() {
    setRunning(true);
    try {
      const result = await v8Api.call<{ compression: CompressionStats }>("POST", path);
      const next = result.compression;
      toast(tx("上下文已压缩", "Context compressed"), tx("≈{before} → ≈{after} tokens", "≈{before} → ≈{after} tokens", { before: tokenLabel(next.lastBeforeTokens), after: tokenLabel(next.lastAfterTokens) }));
      onCompressed(next);
      query.reload();
    } catch (error) {
      toast(tx("压缩失败", "Compression failed"), error instanceof Error ? error.message : String(error));
    } finally {
      setRunning(false);
    }
  }
  const row = (label: string, value: string) => (
    <div className="flex items-baseline justify-between gap-4 py-0.5"><span className="text-muted-foreground">{label}</span><span className="tabular-nums">{value}</span></div>
  );
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      trigger={
        <PlainButton type="button" className="inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-md px-2 text-micro text-muted-foreground hover:bg-muted hover:text-foreground" title={tx("上下文压缩", "Context compression")} aria-label={tx("上下文压缩", "Context compression")}>
          <Shrink className="h-4 w-4" />
          {stats && stats.savedTokens > 0 && <span className="tabular-nums">{tx("省 ≈{n}", "saved ≈{n}", { n: tokenLabel(stats.savedTokens) })}</span>}
        </PlainButton>
      }
    >
      <div className="w-80 space-y-2 p-3 text-xs">
        <p className="text-sm font-medium">{tx("上下文压缩", "Context compression")}</p>
        <p className="text-muted-foreground">{tx("较早的对话改由模型写的摘要代替发送，最近 4 条消息始终完整保留。长对话每隔几轮会自动压缩，也可以立即压缩。", "Older turns are sent as a model-written summary; the last 4 messages always go in full. Long chats compress every few turns, or compress now.")}</p>
        {stats ? (
          <div className="rounded-lg border border-border/70 bg-muted/30 px-2.5 py-1.5">
            {row(tx("对话消息", "Messages"), String(stats.messages))}
            {row(tx("摘要已覆盖", "Covered by the summary"), compressed ? tx("{n} 条", "{n}", { n: stats.coveredMessages }) : tx("尚未压缩", "Not yet"))}
            {compressed && row(tx("上次压缩", "Last compression"), `≈${tokenLabel(stats.lastBeforeTokens)} → ≈${tokenLabel(stats.lastAfterTokens)}${percent ? ` (−${percent}%)` : ""}`)}
            {row(tx("累计节省", "Saved so far"), stats.savedTokens > 0 ? tx("≈{n} tokens（{r} 次请求）", "≈{n} tokens ({r} requests)", { n: tokenLabel(stats.savedTokens), r: stats.requests }) : "—")}
            {compressed && row(tx("压缩次数", "Compressions"), tx("手动 {m} · 自动 {a}", "manual {m} · auto {a}", { m: stats.compressions, a: stats.autoCompressions }))}
            {stats.lastAt && compressed && row(tx("最近一次", "Latest"), formatTimestamp(stats.lastAt))}
          </div>
        ) : (
          <p className="text-muted-foreground">{query.loading ? tx("读取中…", "Loading…") : tx("暂时无法读取压缩状态", "Compression status unavailable")}</p>
        )}
        {stats?.summary && (
          <div>
            <PlainButton type="button" className="text-primary hover:underline" onClick={() => setShowSummary((value) => !value)}>{showSummary ? tx("收起摘要", "Hide summary") : tx("查看当前摘要", "Show the summary")}</PlainButton>
            {showSummary && <pre className="mt-1 max-h-48 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-muted/50 p-2 text-micro leading-5">{stats.summary}</pre>}
          </div>
        )}
        <Button size="sm" className="w-full" disabled={running || busy || !stats || stats.messages <= 5} onClick={() => void compress()}>
          {running ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Shrink className="h-3.5 w-3.5" />}
          {running ? tx("正在压缩…", "Compressing…") : tx("立即压缩", "Compress now")}
        </Button>
        {stats && stats.messages <= 5 && <p className="text-center text-micro text-muted-foreground">{tx("对话还很短，暂不需要压缩", "This chat is still too short to compress")}</p>}
      </div>
    </Popover>
  );
}

/** Helpful or not, with an optional note on what was wrong. */
function AnswerRating({ rating, tx, onRate }: { rating?: string; tx: Tx; onRate: (rating: string, note?: string) => Promise<boolean> }) {
  const [noting, setNoting] = useState(false);
  const [note, setNote] = useState("");
  const [saving, setSaving] = useState(false);
  async function rate(next: string, text?: string) {
    if (saving) return;
    setSaving(true);
    const ok = await onRate(next, text);
    setSaving(false);
    if (!ok) return;
    setNoting(next === "down" && text === undefined);
    if (text !== undefined) setNote("");
  }
  const button = "inline-flex h-7 w-7 items-center justify-center rounded-md hover:bg-muted hover:text-foreground disabled:opacity-50";
  return (
    <>
      <PlainButton type="button" disabled={saving} aria-pressed={rating === "up"} onClick={() => void rate(rating === "up" ? "" : "up")} className={cn(button, rating === "up" && "text-primary")} title={rating === "up" ? tx("取消评价", "Take back rating") : tx("有帮助", "Helpful")}><ThumbsUp className={cn("h-3.5 w-3.5", rating === "up" && "fill-current")} /></PlainButton>
      <PlainButton type="button" disabled={saving} aria-pressed={rating === "down"} onClick={() => void rate(rating === "down" ? "" : "down")} className={cn(button, rating === "down" && "text-destructive")} title={rating === "down" ? tx("取消评价", "Take back rating") : tx("没帮助", "Not helpful")}><ThumbsDown className={cn("h-3.5 w-3.5", rating === "down" && "fill-current")} /></PlainButton>
      {noting && rating === "down" && (
        <form className="flex w-full items-center gap-1.5 pt-1 sm:w-auto sm:pt-0" onSubmit={(event) => { event.preventDefault(); void rate("down", note.trim()); }}>
          <Input autoFocus value={note} maxLength={500} onChange={(event) => setNote(event.target.value)} onKeyDown={(event) => { if (event.key === "Escape") setNoting(false); }} placeholder={tx("哪里不对？（可选，回车提交）", "What was wrong? (optional, Enter to send)")} className="h-7 min-w-0 flex-1 rounded-md border border-input bg-background px-2 text-xs text-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring sm:w-64" />
          <PlainButton type="button" onClick={() => setNoting(false)} className="h-7 rounded-md px-1.5 hover:bg-muted hover:text-foreground">{tx("跳过", "Skip")}</PlainButton>
        </form>
      )}
    </>
  );
}

export function AssistantMessage({ item, tx, now, last, busy, continued, turnEnd, turnText, question, rating, onRate, onCopy, onRegenerate, onTrace }: { item: ChatItem; tx: Tx; now: number; last: boolean; busy: boolean; continued: boolean; turnEnd: boolean; turnText: string; question: string; rating?: string; onRate?: (rating: string, note?: string) => Promise<boolean>; onCopy: (text: string) => void; onRegenerate: () => void; onTrace?: (requestId: string) => void }) {
  const shown = displayText(item.content);
  const waiting = item.pending && !item.content && !item.reasoning;
  const firstToken = item.firstTokenAt && item.startedAt ? item.firstTokenAt - item.startedAt : undefined;
  const total = item.finishedAt && item.startedAt ? item.finishedAt - item.startedAt : undefined;
  return (
    <div className="group flex gap-3">
      {continued ? <span className="w-7 shrink-0" aria-hidden /> : <span className="mt-0.5 grid h-7 w-7 shrink-0 place-items-center rounded-full bg-primary/10 text-primary"><Sparkles className="h-3.5 w-3.5" /></span>}
      <div className="min-w-0 flex-1 pt-0.5">
        <ThinkingBlock item={item} tx={tx} now={now} />
        {waiting ? (
          <WaitingLine item={item} tx={tx} now={now} />
        ) : shown ? (
          <div className={cn("ai-answer text-title leading-7", item.pending ? "ai-streaming" : "")}>
            <AIMessageContent content={shown} bare />
          </div>
        ) : item.pending ? (
          <p className="flex items-center gap-2 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin text-primary" />{statusLabel(item.status || "reasoning", tx)}</p>
        ) : null}
        {item.pending && item.status === "provider_paused" && <ProviderPauseLine item={item} now={now} />}
        {item.pending && item.content && item.status && !["first_delta", "generating", "reasoning", "provider_paused"].includes(item.status) && (
          <p className="mt-1 flex items-center gap-1.5 text-micro text-muted-foreground"><Loader2 className="h-3 w-3 animate-spin" />{statusLabel(item.status, tx)}</p>
        )}
        {!item.pending && item.traceId && onTrace && (
          <PlainButton type="button" onClick={() => onTrace(item.traceId as string)} className="mt-1 inline-flex h-7 items-center gap-1 rounded-md px-1.5 text-micro text-primary hover:bg-muted">{tx("查看请求追踪（{id}）", "View request trace ({id})", { id: item.traceId.slice(0, 8) })}</PlainButton>
        )}
        {!item.pending && item.content && turnEnd && (
          <div className={cn("mt-1.5 flex flex-wrap items-center gap-1 text-micro text-muted-foreground transition-opacity", last ? "opacity-100" : "opacity-60 group-hover:opacity-100 focus-within:opacity-100")}>
            {displayText(turnText) && <PlainButton type="button" onClick={() => onCopy(displayText(turnText))} className="inline-flex h-7 items-center gap-1 rounded-md px-1.5 hover:bg-muted hover:text-foreground" title={tx("复制回答", "Copy answer")}><Copy className="h-3.5 w-3.5" />{tx("复制", "Copy")}</PlainButton>}
            {displayText(turnText) && question && <PlainButton type="button" onClick={() => onCopy(`${tx("提问", "Question")}：\n${question}\n\n${tx("回答", "Answer")}：\n${displayText(turnText)}`)} className="inline-flex h-7 items-center gap-1 rounded-md px-1.5 hover:bg-muted hover:text-foreground" title={tx("复制这一轮的提问和回答", "Copy this question and its answer")}><Copy className="h-3.5 w-3.5" />{tx("复制问答", "Copy Q&A")}</PlainButton>}
            {onRate && !item.failed && <AnswerRating rating={rating} tx={tx} onRate={onRate} />}
            {last && <PlainButton type="button" disabled={busy} onClick={onRegenerate} className="inline-flex h-7 items-center gap-1 rounded-md px-1.5 hover:bg-muted hover:text-foreground disabled:opacity-50" title={tx("重新生成", "Regenerate")}><RotateCcw className="h-3.5 w-3.5" />{tx("重新生成", "Regenerate")}</PlainButton>}
            {(firstToken !== undefined || total !== undefined || item.model || item.tokens) && (
              <span className="ml-1 truncate">
                {[item.model, firstToken !== undefined ? tx("首字 {time}", "first token {time}", { time: formatElapsed(firstToken) }) : "", total !== undefined ? tx("用时 {time}", "total {time}", { time: formatElapsed(total) }) : "", item.tokens ? `${item.estimatedTokens ? "≈" : ""}${tokenLabel(item.tokens)} tokens` : "", item.savedContext ? tx("上下文压缩省 ≈{n} tokens", "context compression saved ≈{n} tokens", { n: tokenLabel(item.savedContext) }) : ""].filter(Boolean).join(" · ")}
              </span>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
