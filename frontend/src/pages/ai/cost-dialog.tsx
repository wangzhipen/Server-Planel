// /cost (DA11): what each model spent on this conversation with its
// estimated cost, and the conversation's own budget, warned at 80% and
// stopped at the ceiling.
import "@/i18n/pages/ai-task";
import { useEffect, useState } from "react";
import { Coins } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { QueryState } from "@/components/ui/states";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatNumber } from "@/lib/formatters";
import { budgetShare, costText, parseCostRows, parseSpend, type CostRow, type TaskSpend } from "@/lib/ai-task-budget";
import { tokenLabel } from "@/pages/ai/transcript";
import { cn } from "@/lib/utils";

export type CostSample = { usage: CostRow[]; budget: TaskSpend };

const PURPOSE_KEYS: Record<string, string> = { chat: "aiTask.purposeChat", agent: "aiTask.purposeAgent", summary: "aiTask.purposeSummary", task: "aiTask.purposeTask", fanout: "aiTask.purposeFanout" };

export function CostDialog({ open, onOpenChange, conversationId, sample }: { open: boolean; onOpenChange: (open: boolean) => void; conversationId: string; sample?: CostSample }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const query = useV8Query(`ai-cost:${conversationId}`, async () => {
    if (sample) return sample;
    const base = `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}`;
    const [usage, budget] = await Promise.all([v8Api.call<{ usage?: unknown }>("GET", `${base}/usage`), v8Api.call<{ budget?: unknown }>("GET", `${base}/budget`)]);
    return { usage: parseCostRows(usage.usage), budget: parseSpend(budget.budget) };
  }, [conversationId, open, Boolean(sample)], { enabled: open && Boolean(conversationId), retry: 0 });
  const rows = query.data?.usage || [];
  const spend = query.data?.budget;
  const [tokens, setTokens] = useState("");
  const [cost, setCost] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!spend) return;
    setTokens(spend.maxTokens ? String(spend.maxTokens) : "");
    setCost(spend.maxCost ? String(spend.maxCost) : "");
  }, [spend]);
  const currency = spend?.currency || "";
  const share = spend ? budgetShare(spend) : 0;

  async function save() {
    const maxTokens = Math.max(0, Math.floor(Number(tokens) || 0));
    const maxCost = Math.max(0, Number(cost) || 0);
    if (sample) return;
    setBusy(true);
    try {
      await v8Api.call("PUT", `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}/budget`, { maxTokens, maxCost });
      toast(maxTokens || maxCost ? t("aiTask.budgetSaved") : t("aiTask.budgetCleared"));
      query.reload();
    } catch (error) {
      toast(t("aiTask.budgetFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-xl" data-testid="cost-dialog">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Coins className="h-4 w-4 text-primary" />{t("aiTask.costTitle")}</DialogTitle>
          <DialogDescription>{t("aiTask.costHint")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-5">
          <QueryState loading={query.loading && !query.data} empty={false} error={query.error} onRetry={query.reload} compact>
            {rows.length === 0 ? <p className="text-xs text-muted-foreground">{t("aiTask.costNone")}</p> : (
              <div className="overflow-x-auto rounded-lg border border-border/70">
                <table className="w-full text-xs" data-testid="cost-rows">
                  <thead className="bg-muted/40 text-muted-foreground">
                    <tr>
                      <th className="px-2 py-1.5 text-left font-medium">{t("aiTask.costModel")}</th>
                      <th className="px-2 py-1.5 text-left font-medium">{t("aiTask.costPurpose")}</th>
                      <th className="px-2 py-1.5 text-right font-medium">{t("aiTask.costRequests")}</th>
                      <th className="px-2 py-1.5 text-right font-medium">{t("aiTask.costTokens")}</th>
                      <th className="px-2 py-1.5 text-right font-medium">{t("aiTask.costCost")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border/60">
                    {rows.map((row) => (
                      <tr key={`${row.providerId}/${row.model}/${row.purpose}`}>
                        <td className="max-w-[12rem] truncate px-2 py-1.5 font-mono" title={row.providerId ? `${row.providerId} · ${row.model}` : row.model}>{row.model || "—"}</td>
                        <td className="px-2 py-1.5">{PURPOSE_KEYS[row.purpose] ? t(PURPOSE_KEYS[row.purpose]) : row.purpose}</td>
                        <td className="px-2 py-1.5 text-right tabular-nums">{formatNumber(row.requests)}</td>
                        <td className="px-2 py-1.5 text-right tabular-nums">{tokenLabel(row.tokens)}</td>
                        <td className="px-2 py-1.5 text-right tabular-nums">{row.cost === undefined ? "—" : costText(row.cost, currency)}</td>
                      </tr>
                    ))}
                  </tbody>
                  {spend && (
                    <tfoot className="border-t border-border/70 font-medium">
                      <tr>
                        <td className="px-2 py-1.5" colSpan={3}>{t("aiTask.costTotal")}</td>
                        <td className="px-2 py-1.5 text-right tabular-nums">{tokenLabel(spend.tokens)}</td>
                        <td className="px-2 py-1.5 text-right tabular-nums">{costText(spend.cost, currency)}</td>
                      </tr>
                    </tfoot>
                  )}
                </table>
              </div>
            )}
            {spend && spend.unpriced > 0 && <p className="text-micro text-muted-foreground">{t("aiTask.costUnpriced", { n: spend.unpriced })}</p>}

            <section className="space-y-2" data-testid="task-budget-form">
              <div className="flex items-center gap-2">
                <h3 className="text-sm font-medium">{t("aiTask.budgetTitle")}</h3>
                <span className={cn("ml-auto text-xs tabular-nums", share >= 1 ? "text-destructive" : share >= 0.8 ? "text-warning" : "text-muted-foreground")}>{spend && (spend.maxTokens || spend.maxCost) ? t("aiTask.budgetUsed", { percent: Math.floor(share * 100) }) : t("aiTask.budgetNone")}</span>
              </div>
              <p className="text-micro leading-4 text-muted-foreground">{t("aiTask.budgetHint")}</p>
              <form className="flex flex-wrap items-end gap-2" onSubmit={(event) => { event.preventDefault(); void save(); }}>
                <label className="grid gap-1 text-micro text-muted-foreground">
                  {t("aiTask.budgetTokens")}
                  <Input type="number" min={0} step={10000} inputMode="numeric" value={tokens} onChange={(event) => setTokens(event.target.value)} placeholder="0" className="h-8 w-36 text-xs tabular-nums" />
                </label>
                <label className="grid gap-1 text-micro text-muted-foreground">
                  {t("aiTask.budgetCost", { currency: currency || "—" })}
                  <Input type="number" min={0} step={0.01} inputMode="decimal" value={cost} onChange={(event) => setCost(event.target.value)} placeholder="0" className="h-8 w-28 text-xs tabular-nums" />
                </label>
                <Button type="submit" size="sm" loading={busy} disabled={busy}>{t("aiTask.budgetSave")}</Button>
              </form>
            </section>
          </QueryState>
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}
