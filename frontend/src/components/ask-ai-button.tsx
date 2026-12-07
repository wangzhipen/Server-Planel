import { Sparkles } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { aiEntryBlock, useHostAIAccess } from "@/lib/ai-access";
import { askAI } from "@/lib/ask-ai";
import { cn } from "@/lib/utils";
import "@/i18n/pages/ask-ai-button";

/** Hands the surrounding context to the floating AI assistant. */
export function AskAIButton({ prompt, hostId, label, compact, className }: {
  prompt: string | (() => string);
  hostId?: string;
  label?: string;
  compact?: boolean;
  className?: string;
}) {
  const { t } = useI18n();
  const text = label || t("askAiButton.askAi");
  // Unavailable on a host the AI may not use, with the reason (plan I12).
  const block = aiEntryBlock(useHostAIAccess(hostId), "read");
  return (
    <Button
      type="button"
      size="sm"
      variant="outline"
      title={block ? t(block) : t("askAiButton.letTheAiAssistant")}
      disabled={Boolean(block)}
      aria-label={text}
      className={cn(compact && "h-7 px-2 text-xs", className)}
      onClick={(event) => {
        event.stopPropagation();
        askAI({ prompt: typeof prompt === "function" ? prompt() : prompt, hostId });
      }}
    >
      <Sparkles className="h-3.5 w-3.5" />
      {text}
    </Button>
  );
}
