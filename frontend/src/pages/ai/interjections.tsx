// Speaking up while the assistant works (DA7.5): the messages waiting for the
// running turn, above the message box, and a read one in the conversation.
import { X } from "lucide-react";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-interject";
import { PlainButton } from "@/components/ui/plain-button";
import type { QueuedInterjection } from "@/lib/ai-interject";
import { cn } from "@/lib/utils";

export function InterjectionQueue({ queued, onWithdraw }: { queued: QueuedInterjection[]; onWithdraw: (key: string) => void }) {
  const { t } = useI18n();
  if (!queued.length) return null;
  return (
    <ul data-testid="interjection-queue" className="space-y-1 px-3 pt-3">
      {queued.map((item) => (
        <li key={item.key} className="flex items-center gap-2 rounded-lg bg-muted/70 px-2.5 py-1.5 text-xs">
          <span className={cn("shrink-0 rounded px-1.5 py-0.5 text-micro", item.urgent && !item.late ? "bg-warning/15 text-warning" : "bg-primary/10 text-primary")}>{item.late ? t("aiInterject.later") : item.urgent ? t("aiInterject.urgent") : t("aiInterject.queued")}</span>
          <span className="min-w-0 flex-1 truncate" title={item.content}>{item.content}</span>
          <PlainButton type="button" onClick={() => onWithdraw(item.key)} className="shrink-0 rounded p-0.5 text-muted-foreground hover:bg-background hover:text-foreground md:min-h-0 md:min-w-0" aria-label={t("aiInterject.withdraw")} title={t("aiInterject.withdraw")}><X className="h-3.5 w-3.5" /></PlainButton>
        </li>
      ))}
    </ul>
  );
}

export function InterjectionBubble({ text }: { text: string }) {
  const { t } = useI18n();
  return (
    <div className="flex flex-col items-end" data-testid="interjection-read">
      <div className="min-w-0 max-w-[85%] whitespace-pre-wrap rounded-2xl rounded-br-md border border-dashed border-primary/40 bg-muted/60 px-4 py-2 text-sm leading-6 [overflow-wrap:anywhere]">{text}</div>
      <span className="mt-0.5 text-micro text-muted-foreground">{t("aiInterject.read")}</span>
    </div>
  );
}
