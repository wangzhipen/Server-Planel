// "Go back here" beside a user message (DA7): undo the file changes made
// since, cut the conversation from it, or both.
import { useState } from "react";
import { FileClock, History, MessageSquareX, RotateCcw } from "lucide-react";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-review";
import { MenuLabel, Popover } from "@/components/ui/popover";
import { PlainButton } from "@/components/ui/plain-button";

export type RewindChoice = "both" | "files" | "conversation";

const CHOICES: Array<{ choice: RewindChoice; icon: typeof History; label: string; hint: string }> = [
  { choice: "both", icon: History, label: "aiReview.rewindBoth", hint: "aiReview.rewindBothHint" },
  { choice: "files", icon: FileClock, label: "aiReview.rewindFiles", hint: "aiReview.rewindFilesHint" },
  { choice: "conversation", icon: MessageSquareX, label: "aiReview.rewindConversation", hint: "aiReview.rewindConversationHint" },
];

/** What the rewind request asks for. */
export function rewindRequest(choice: RewindChoice, target: { messageId?: string; requestId?: string }) {
  return { ...(target.messageId ? { messageId: target.messageId } : { requestId: target.requestId }), files: choice !== "conversation", conversation: choice !== "files" };
}

export function RewindMenu({ disabled, onPick }: { disabled?: boolean; onPick: (choice: RewindChoice) => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side="bottom"
      align="end"
      className="w-72"
      trigger={
        <PlainButton type="button" disabled={disabled} data-testid="rewind" onClick={() => setOpen((next) => !next)} aria-expanded={open} aria-haspopup="menu" className="inline-flex h-6 items-center gap-1 rounded-md px-1.5 hover:bg-muted hover:text-foreground disabled:opacity-50" title={t("aiReview.rewindTitle")}>
          <RotateCcw className="h-3 w-3" />{t("aiReview.rewind")}
        </PlainButton>
      }
    >
      <MenuLabel>{t("aiReview.rewindTitle")}</MenuLabel>
      {CHOICES.map(({ choice, icon: Icon, label, hint }) => (
        <PlainButton key={choice} type="button" role="menuitem" data-testid={`rewind-${choice}`} onClick={() => { setOpen(false); onPick(choice); }} className="flex min-h-10 w-full items-start gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors hover:bg-muted">
          <Icon className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" />
          <span className="min-w-0 flex-1">
            <span className="block">{t(label)}</span>
            <span className="block text-micro leading-4 text-muted-foreground">{t(hint)}</span>
          </span>
        </PlainButton>
      ))}
    </Popover>
  );
}
