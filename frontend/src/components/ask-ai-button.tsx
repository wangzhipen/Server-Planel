import { Sparkles } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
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
  const { tx } = useI18n();
  const text = label || tx("问 AI", "Ask AI");
  return (
    <Button
      type="button"
      size="sm"
      variant="outline"
      title={tx("让 AI 助手分析这里的内容", "Let the AI assistant look at this")}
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
