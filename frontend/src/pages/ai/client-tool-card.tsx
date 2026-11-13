// The card of a tool that runs on the user's own computer (plan CA2): what it
// will do, and, while it waits, Run and Skip. In the client a fresh card runs
// by itself behind the client's own question; in a browser it can only be
// skipped.
import "@/i18n/pages/ai-client-tool";
import { useState } from "react";
import { ChevronDown, ChevronRight, Laptop, Loader2, Play } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { clientToolHost, pendingClientCall, type PendingClientCall } from "@/lib/client-tools";
import { record, resultText, type ToolCall, toolLabel, type Tx } from "@/pages/ai/transcript";

export function ClientToolCard({ tool, tx, busy, onRun, onSkip }: { tool: ToolCall; tx: Tx; busy: boolean; onRun: (call: PendingClientCall) => void; onSkip: (call: PendingClientCall, reason: "refused" | "unavailable") => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const call = pendingClientCall(tool);
  const data = record(tool.result);
  const summary = String(data.summary || "");
  const running = tool.resolution === "running";
  const canRun = Boolean(call && clientToolHost()?.tools.includes(call.tool));
  const error = typeof data.error === "string" ? data.error : "";
  const state = call
    ? <Badge variant="warning">{t("aiClientTool.waiting")}</Badge>
    : running ? <Badge variant="secondary">{t("aiClientTool.running")}</Badge>
    : tool.resolution === "expired" ? <Badge variant="secondary">{t("aiClientTool.expired")}</Badge>
    : tool.resolution === "rejected" ? <Badge variant="secondary">{t("aiClientTool.skipped")}</Badge>
    : tool.resolution === "failed" ? <Badge variant="danger" title={error}>{t("aiClientTool.failed", { error: error.slice(0, 40) })}</Badge>
    : <Badge variant="success">{t("aiClientTool.ran")}</Badge>;
  const result = tool.resolution === "confirmed" ? resultText(tool.result) : "";
  return (
    <div className={cn("min-w-0 rounded-xl border text-xs", call ? "w-full max-w-2xl border-warning/50 bg-warning/5" : "w-fit min-w-[16rem] max-w-[min(100%,36rem)] border-border/70 bg-muted/30")}>
      <PlainButton type="button" className="flex w-full items-center gap-2 px-3 py-2 text-left" onClick={() => setOpen((value) => !value)} aria-expanded={open} disabled={!result}>
        {running ? <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-primary" /> : <Laptop className="h-3.5 w-3.5 shrink-0 text-primary" />}
        <span className="font-medium">{toolLabel(tool.toolName, tx)}</span>
        <span className="truncate text-muted-foreground">· {t("aiClientTool.onThisComputer")}</span>
        <span className="ml-auto flex shrink-0 items-center gap-2">
          {state}
          {result && (open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />)}
        </span>
      </PlainButton>
      {summary && !open && <p className="truncate border-t border-border/50 px-3 py-1.5 text-muted-foreground" title={summary}>{summary}</p>}
      {open && result && <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-words border-t px-3 py-2 font-mono text-micro leading-5 text-muted-foreground">{result}</pre>}
      {call && (
        <div className="space-y-2 border-t border-warning/30 px-3 py-2.5">
          <p className="text-muted-foreground">{canRun ? t("aiClientTool.askedInClient") : t("aiClientTool.needsClient")}</p>
          <div className="flex gap-2">
            {canRun && <Button size="sm" onClick={() => onRun(call)} disabled={busy}><Play className="h-3.5 w-3.5" />{t("aiClientTool.run")}</Button>}
            <Button size="sm" variant="outline" onClick={() => onSkip(call, canRun ? "refused" : "unavailable")} disabled={busy}>{t("aiClientTool.skip")}</Button>
          </div>
        </div>
      )}
    </div>
  );
}
