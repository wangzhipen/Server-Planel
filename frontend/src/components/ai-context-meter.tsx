// How much of what the model may carry the current run uses (AG2): the
// "context" stream event, sent before every model request.
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-context";
import { tokenLabel } from "@/pages/ai/transcript";
import { cn } from "@/lib/utils";

export type ContextUsage = { tokens: number; window: number; working: number; compactions: number; notes: number };

export function contextUsageFrom(value: unknown): ContextUsage | null {
  if (!value || typeof value !== "object") return null;
  const row = value as Record<string, unknown>;
  const usage = { tokens: Number(row.tokens || 0), window: Number(row.window || 0), working: Number(row.working || 0), compactions: Number(row.compactions || 0), notes: Number(row.notes || 0) };
  return usage.working > 0 ? usage : null;
}

export function ContextMeter({ usage }: { usage: ContextUsage }) {
  const { t } = useI18n();
  const percent = Math.min(100, Math.round((usage.tokens / usage.working) * 100));
  const extra = [usage.compactions > 0 ? t("aiContext.compactions", { n: usage.compactions }) : "", usage.notes > 0 ? t("aiContext.notes", { n: usage.notes }) : ""].filter(Boolean).join(" · ");
  const title = t("aiContext.title", { tokens: tokenLabel(usage.tokens), working: tokenLabel(usage.working), window: tokenLabel(usage.window) }) + (extra ? `\n${extra}` : "");
  return (
    <span className="flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full bg-muted px-2 py-0.5 text-micro tabular-nums text-muted-foreground" title={title} data-testid="context-meter">
      <span className="h-1.5 w-10 overflow-hidden rounded-full bg-foreground/10" aria-hidden>
        <span className={cn("block h-full rounded-full", percent >= 75 ? "bg-warning" : "bg-primary/70")} style={{ width: `${percent}%` }} />
      </span>
      {t("aiContext.chip", { percent })}
      {usage.compactions > 0 && <span>· {usage.compactions}×</span>}
    </span>
  );
}
