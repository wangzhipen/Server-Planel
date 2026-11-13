import { Sparkles } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { aiEntryBlock, useHostAIAccess } from "@/lib/ai-access";
import { askAI } from "@/lib/ask-ai";
import { cn } from "@/lib/utils";

/** Hands the surrounding context to the floating AI assistant. */
export function AskAIButton({ prompt, hostId, label, compact, className }: {
  prompt: string | (() => string);
  hostId?: string;
  label?: string;
  compact?: boolean;
  className?: string;
}) {
  const { t, tx } = useI18n();
  const text = label || tx("问 AI", "Ask AI");
  // Unavailable on a host the AI may not use, with the reason (plan I12).
  const block = aiEntryBlock(useHostAIAccess(hostId), "read");
  return (
    <Button
      type="button"
      size="sm"
      variant="outline"
      title={block ? t(block) : tx("让 AI 助手分析这里的内容", "Let the AI assistant look at this")}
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
