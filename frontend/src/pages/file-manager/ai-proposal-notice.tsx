// The Agent's waiting file changes for the folder or file in view (plan CA5):
// a line naming the file, its diff on request, and a way to the card where
// the change is approved. Nothing is written from here.
import "@/i18n/pages/ai-file-proposal";
import { useState } from "react";
import { FileDiff } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { openAIConversation } from "@/lib/ask-ai";
import { cn } from "@/lib/utils";
import { proposalDiff, proposalsFor, useFileProposals, type FileProposal } from "@/lib/ai-file-proposals";

function baseName(path: string) {
  return path.split(/[\\/]/).filter(Boolean).pop() || path;
}

export function AIProposalNotice({ hostId, folder, file, className }: { hostId: string; folder: string; file?: string; className?: string }) {
  const { t } = useI18n();
  const proposals = proposalsFor(useFileProposals(), hostId, folder, file);
  const [viewing, setViewing] = useState<FileProposal | null>(null);
  if (!hostId || !proposals.length) return null;
  const [first, ...rest] = proposals;
  const diff = viewing ? proposalDiff(viewing.summary) : "";
  return (
    <div className={cn("flex flex-wrap items-center gap-2 rounded-md border border-warning/40 bg-warning/5 px-3 py-2 text-xs", className)} role="note">
      <FileDiff className="h-4 w-4 shrink-0 text-warning" />
      <span className="min-w-0 flex-1 truncate" title={first.path}>
        {t(first.created ? "aiFileProposal.create" : "aiFileProposal.edit", { name: baseName(first.path) })}
        {rest.length > 0 && ` · ${t("aiFileProposal.more", { n: rest.length })}`}
      </span>
      <Button size="sm" variant="outline" onClick={() => setViewing(first)}>{t("aiFileProposal.view")}</Button>
      <Button size="sm" onClick={() => openAIConversation(first.conversationId)}>{t("aiFileProposal.review")}</Button>
      <Dialog open={Boolean(viewing)} onOpenChange={(open) => { if (!open) setViewing(null); }}>
        <DialogContent className="max-w-3xl">
          <DialogHeader>
            <DialogTitle className="break-all">{viewing ? t("aiFileProposal.title", { path: viewing.path }) : ""}</DialogTitle>
            <DialogDescription>{t("aiFileProposal.hint")}</DialogDescription>
          </DialogHeader>
          <pre className="max-h-[60vh] overflow-auto rounded-md border bg-muted/30 p-2 font-mono text-micro leading-5">
            {diff ? diff.split("\n").map((line, index) => <div key={index} className={cn("whitespace-pre-wrap break-all", line.startsWith("+") ? "bg-success/10 text-success" : line.startsWith("-") ? "bg-destructive/10 text-destructive" : line.startsWith("@@") ? "text-primary" : "")}>{line || " "}</div>) : t("aiFileProposal.noDiff")}
          </pre>
          {proposals.length > 1 && (
            <div className="flex flex-wrap gap-1.5">
              {proposals.map((item) => <Button key={item.token} size="sm" variant={item.token === viewing?.token ? "secondary" : "ghost"} onClick={() => setViewing(item)}>{baseName(item.path)}</Button>)}
            </div>
          )}
          <div className="flex justify-end">
            <Button size="sm" onClick={() => { if (viewing) openAIConversation(viewing.conversationId); setViewing(null); }}>{t("aiFileProposal.review")}</Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
