// The context size the person wants the assistant to work with. The choice
// is a preference of this browser or client, so it holds for the open
// conversation and every new one.
import { useState } from "react";
import { Check, ChevronDown, Layers } from "lucide-react";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-context";
import { Input } from "@/components/ui/input";
import { MenuLabel, MenuSeparator, Popover } from "@/components/ui/popover";
import { PlainButton } from "@/components/ui/plain-button";
import { cn } from "@/lib/utils";

/** What a new composer starts with: one million tokens. */
export const DEFAULT_CONTEXT_WINDOW = 1_000_000;
export const MIN_CONTEXT_WINDOW = 8_000;
export const MAX_CONTEXT_WINDOW = 100_000_000;

const PRESETS = [128_000, 256_000, 512_000, 1_000_000, 2_000_000];

/** "1M", "256K", "1.5M". */
export function contextSizeLabel(tokens: number) {
  if (tokens >= 1_000_000) return `${Number((tokens / 1_000_000).toFixed(2))}M`;
  return `${Math.round(tokens / 1000)}K`;
}

/** A stored choice made usable: 0 is automatic, anything else is clamped. */
export function normalizeContextWindow(value: unknown): number {
  if (value === undefined || value === null || value === "") return DEFAULT_CONTEXT_WINDOW;
  const tokens = Number(value);
  if (!Number.isFinite(tokens) || tokens < 0) return DEFAULT_CONTEXT_WINDOW;
  if (tokens === 0) return 0;
  return Math.min(MAX_CONTEXT_WINDOW, Math.max(MIN_CONTEXT_WINDOW, Math.round(tokens)));
}

/** Reads a custom size typed in thousands of tokens; null when unusable. */
export function parseCustomContext(text: string): number | null {
  const thousands = Number(text.trim());
  if (!Number.isFinite(thousands) || thousands <= 0) return null;
  return normalizeContextWindow(thousands * 1000);
}

export function ContextSizePicker({ value, onChange, disabled, compact }: { value: number; onChange: (tokens: number) => void; disabled?: boolean; compact?: boolean }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [custom, setCustom] = useState("");
  const pick = (tokens: number) => {
    setOpen(false);
    setCustom("");
    onChange(tokens);
  };
  const customValue = parseCustomContext(custom);
  const isPreset = value === 0 || PRESETS.includes(value);
  const label = value === 0 ? t("aiContext.windowAuto") : contextSizeLabel(value);
  const row = (tokens: number, title: string, hint?: string) => (
    <PlainButton key={tokens} type="button" role="menuitemradio" aria-checked={value === tokens} onClick={() => pick(tokens)} className={cn("flex min-h-8 w-full items-center gap-2.5 rounded-lg px-2.5 text-left text-sm transition-colors", value === tokens ? "bg-primary/10" : "hover:bg-muted")}>
      <span className="min-w-0 flex-1">
        <span className="block">{title}</span>
        {hint && <span className="block text-micro text-muted-foreground">{hint}</span>}
      </span>
      {value === tokens && <Check className="h-3.5 w-3.5 shrink-0 text-primary" />}
    </PlainButton>
  );
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side="top"
      align="start"
      className="w-64"
      trigger={
        <PlainButton type="button" disabled={disabled} onClick={() => setOpen((next) => !next)} aria-expanded={open} aria-haspopup="menu" title={t("aiContext.sizeTitle")} data-testid="context-size" className="inline-flex h-8 min-w-0 items-center gap-1 rounded-lg px-2 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:opacity-50">
          <Layers className="h-3.5 w-3.5 shrink-0" />
          {!compact && <span className="shrink-0">{t("aiContext.size")}</span>}
          <span className="shrink-0 tabular-nums text-foreground">{label}</span>
          <ChevronDown className="h-3.5 w-3.5 shrink-0" />
        </PlainButton>
      }
    >
      <MenuLabel>{t("aiContext.sizeTitle")}</MenuLabel>
      {PRESETS.map((tokens) => row(tokens, contextSizeLabel(tokens), tokens === DEFAULT_CONTEXT_WINDOW ? t("aiContext.sizeDefault") : undefined))}
      {!isPreset && row(value, contextSizeLabel(value), t("aiContext.sizeCustomNow"))}
      {row(0, t("aiContext.windowAuto"), t("aiContext.sizeAutoHint"))}
      <MenuSeparator />
      <form
        className="flex items-center gap-1.5 px-1 pb-1"
        onSubmit={(event) => {
          event.preventDefault();
          if (customValue) pick(customValue);
        }}
      >
        <Input type="number" min={8} max={100000} value={custom} onChange={(event) => setCustom(event.target.value)} placeholder={t("aiContext.sizeCustom")} aria-label={t("aiContext.sizeCustom")} className="h-8 min-w-0 flex-1 text-xs" />
        <span className="text-micro text-muted-foreground">K</span>
        <PlainButton type="submit" disabled={!customValue} className="h-8 rounded-lg bg-primary px-2.5 text-xs text-primary-foreground disabled:opacity-50">{t("aiContext.sizeApply")}</PlainButton>
      </form>
      <p className="px-2 pb-1 text-micro leading-4 text-muted-foreground">{t("aiContext.sizeHint")}</p>
    </Popover>
  );
}
