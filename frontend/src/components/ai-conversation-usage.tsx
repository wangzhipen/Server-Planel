// The conversation's token count, opening to what each model spent on it and
// for what (plan A10): a long task shows its strong and light model apart.
import "@/i18n/pages/ai-model-usage";
import { useState } from "react";
import { v8Api } from "@/api/v8";
import { Popover } from "@/components/ui/popover";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";
import { formatNumber } from "@/lib/formatters";
import { tokenLabel } from "@/pages/ai/transcript";

export type ModelUsage = { providerId: string; model: string; purpose: string; requests: number; tokens: number };

const purposes = ["chat", "task", "fanout", "summary", "draft", "case", "probe", "eval"] as const;

/** Rows from the server, cleaned: known purposes only, the most tokens first. */
export function usageRows(raw: unknown): ModelUsage[] {
  const list = Array.isArray(raw) ? raw : [];
  return list
    .map((item) => {
      const row = item && typeof item === "object" ? item as Record<string, unknown> : {};
      const purpose = String(row.purpose || "chat");
      return {
        providerId: String(row.providerId || ""),
        model: String(row.model || ""),
        purpose: (purposes as readonly string[]).includes(purpose) ? purpose : "chat",
        requests: Number(row.requests) || 0,
        tokens: Number(row.tokens) || 0,
      };
    })
    .sort((left, right) => right.tokens - left.tokens);
}

export function ConversationUsageChip({ conversationId, tokens }: { conversationId: string; tokens: number }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [state, setState] = useState<{ rows?: ModelUsage[]; failed?: boolean }>({});
  function toggle() {
    const next = !open;
    setOpen(next);
    if (!next) return;
    setState({});
    v8Api.call<{ usage?: unknown }>("GET", `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}/usage`)
      .then((result) => setState({ rows: usageRows(result.usage) }))
      .catch(() => setState({ failed: true }));
  }
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      className="w-72 p-3"
      trigger={<PlainButton type="button" className="shrink-0 whitespace-nowrap rounded-full bg-muted px-2 py-0.5 text-micro tabular-nums text-muted-foreground hover:text-foreground" title={t("aiModelUsage.chip.title")} aria-expanded={open} onClick={toggle}>{tokenLabel(tokens)} tokens</PlainButton>}
    >
      <p className="mb-2 text-xs font-medium text-muted-foreground">{t("aiModelUsage.chip.heading")}</p>
      {state.failed ? <p className="text-xs text-destructive">{t("aiModelUsage.chip.failed")}</p>
        : !state.rows ? <p className="text-xs text-muted-foreground">{t("aiModelUsage.chip.loading")}</p>
          : !state.rows.length ? <p className="text-xs text-muted-foreground">{t("aiModelUsage.chip.none")}</p>
            : (
              <ul className="space-y-1.5" data-testid="conversation-usage">
                {state.rows.map((row) => (
                  <li key={`${row.providerId}/${row.model}/${row.purpose}`} className="flex items-baseline gap-2 text-xs">
                    <span className="min-w-0 flex-1 truncate font-mono" title={row.providerId ? `${row.providerId} · ${row.model}` : row.model}>{row.model || "—"}</span>
                    <span className="shrink-0 rounded bg-muted px-1.5 text-micro">{t(`aiModelUsage.purpose.${row.purpose}`)}</span>
                    <span className="shrink-0 tabular-nums text-muted-foreground">{t("aiModelUsage.chip.row", { requests: formatNumber(row.requests), tokens: tokenLabel(row.tokens) })}</span>
                  </li>
                ))}
              </ul>
            )}
    </Popover>
  );
}
