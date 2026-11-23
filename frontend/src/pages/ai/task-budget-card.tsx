// The conversation's budget in the transcript (DA11): a note at 80%, and at
// the ceiling the stop with "raise by half and continue".
import "@/i18n/pages/ai-task";
import { useState } from "react";
import { Coins, Play } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { costText, parseBudgetEntry, parseSpend, raisedBudget } from "@/lib/ai-task-budget";
import type { ToolCall } from "@/pages/ai/transcript";
import { tokenLabel } from "@/pages/ai/transcript";
import { cn } from "@/lib/utils";

export function TaskBudgetCard({ tool, conversationId, latest, busy, onAsk, onOpen }: { tool: ToolCall; conversationId: string; latest: boolean; busy: boolean; onAsk: (text: string) => void; onOpen: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [working, setWorking] = useState(false);
  const entry = parseBudgetEntry(tool.result);
  if (!entry) return null;
  const reached = entry.level === "reached";

  async function raiseAndContinue() {
    setWorking(true);
    try {
      const base = `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}/budget`;
      const current = await v8Api.call<{ budget?: unknown }>("GET", base);
      await v8Api.call("PUT", base, raisedBudget(parseSpend(current.budget)));
      toast(t("aiTask.raised"));
      onAsk(t("aiTask.continueWord"));
    } catch (error) {
      toast(t("aiTask.budgetFailed"), errorMessage(error, t));
    } finally {
      setWorking(false);
    }
  }

  return (
    <div className={cn("w-full max-w-xl rounded-lg border px-3 py-2 text-xs", reached ? "border-destructive/40 bg-destructive/5" : "border-warning/40 bg-warning/5")} data-testid="task-budget-card">
      <p className="flex items-center gap-2 font-medium">
        <Coins className={cn("h-3.5 w-3.5 shrink-0", reached ? "text-destructive" : "text-warning")} />
        {reached ? t("aiTask.reachedTitle") : t("aiTask.warningTitle", { percent: entry.percent })}
      </p>
      <p className="mt-1 tabular-nums text-muted-foreground">
        {entry.maxTokens > 0 && <span>{t("aiTask.budgetLine", { tokens: tokenLabel(entry.tokens), maxTokens: tokenLabel(entry.maxTokens) })}</span>}
        {entry.maxTokens > 0 && entry.maxCost !== undefined && <span> · </span>}
        {entry.maxCost !== undefined && <span>{t("aiTask.budgetCostLine", { cost: costText(entry.cost || 0, ""), maxCost: costText(entry.maxCost, ""), currency: entry.currency || "" })}</span>}
      </p>
      <div className="mt-2 flex flex-wrap gap-1.5">
        {reached && latest && conversationId && <Button size="sm" className="h-7" loading={working} disabled={busy || working} onClick={() => void raiseAndContinue()}><Play className="h-3.5 w-3.5" />{t("aiTask.raiseContinue")}</Button>}
        <Button size="sm" variant="outline" className="h-7" disabled={!conversationId} onClick={onOpen}>{t("aiTask.openBudget")}</Button>
      </div>
    </div>
  );
}
