// Every change the assistant made for this account, with its check and an
// undo button where the server keeps a way back (plan A6).
import "@/i18n/pages/ai-changes";
import "@/i18n/pages/ai-change-list";
import { useState } from "react";
import { History, Undo2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { DataTable } from "@/components/data-table";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { PlainButton } from "@/components/ui/plain-button";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";

export type AIChange = {
  id: string;
  hostId?: string;
  tool: string;
  summary: string;
  risk: string;
  source: string;
  verified: string;
  verifyDetail?: string;
  undoAvailable: boolean;
  undoSummary?: string;
  undoReason?: string;
  status: string;
  detail?: string;
  createdAt: string;
  undoneAt?: string;
};

/** Reads a check result or undo reason the server wrote in the user's
 * language, when it is one the panel knows. */
export function useServerText() {
  const { language } = useI18n();
  return (text = "") => (language === "en-US" ? englishServerMessage(text) || text : text);
}

/** The check badge of one change: passed, failed, or none (with why). */
export function changeCheck(change: Pick<AIChange, "verified">): "ok" | "failed" | "none" {
  return change.verified === "ok" ? "ok" : change.verified === "failed" ? "failed" : "none";
}

/** Whether the undo button is offered: the server kept a way back and the
 * change was not undone yet (a failed undo may be tried again). */
export function canUndo(change: Pick<AIChange, "undoAvailable" | "status">) {
  return change.undoAvailable && (change.status === "done" || change.status === "undo_failed");
}

export function AIChangesPanel({ hostName }: { hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const serverText = useServerText();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const changes = useV8Query("ai-changes", () => v8Api.call<{ changes?: AIChange[] }>("GET", "/api/v8/ai/changes?limit=200").then((response) => response.changes || []), []);
  async function undo(change: AIChange) {
    const ok = await confirm(t("aiChangeList.undoConfirm", { summary: serverText(change.undoSummary || change.summary) }), { title: t("aiChangeList.undoTitle"), confirmLabel: t("aiChanges.undo"), destructive: change.risk.toUpperCase() === "L3" });
    if (!ok) return;
    setBusy(change.id);
    try {
      const result = await v8Api.call<{ success?: boolean; message?: string }>("POST", `/api/v8/ai/changes/${encodeURIComponent(change.id)}/undo`, {});
      if (!result.success) throw new Error(result.message || t("aiChanges.undoFailed"));
      toast(t("aiChanges.undoneNote", { summary: serverText(change.undoSummary || change.summary) }));
    } catch (error) {
      toast(t("aiChanges.undoFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
      changes.reload();
    }
  }
  const statusBadge = (change: AIChange) => {
    if (change.status === "undone") return <Badge variant="secondary">{t("aiChanges.undone")}</Badge>;
    if (change.status === "undo_failed") return <Badge variant="danger" title={serverText(change.detail)}>{t("aiChanges.undoFailed")}</Badge>;
    const check = changeCheck(change);
    return <Badge variant={check === "ok" ? "success" : check === "failed" ? "warning" : "secondary"} title={change.verifyDetail ? serverText(change.verifyDetail) : undefined}>{check === "ok" ? t("aiChanges.verified") : check === "failed" ? t("aiChanges.verifyFailed") : t("aiChanges.unverified")}</Badge>;
  };
  return (
    <>
      {confirmDialog}
      <DataTable
        id="ai-changes"
        rows={changes.data}
        rowKey={(change) => change.id}
        loading={changes.loading}
        error={changes.error}
        onRetry={changes.reload}
        paged={false}
        searchText={(change) => `${change.summary} ${change.tool} ${hostName(change.hostId)}`}
        filters={[{ key: "status", label: t("aiChangeList.status"), value: (change) => change.status, options: [{ value: "done", label: t("aiChangeList.done") }, { value: "undone", label: t("aiChanges.undone") }, { value: "undo_failed", label: t("aiChanges.undoFailed") }] }]}
        emptyTitle={t("aiChangeList.empty")}
        emptyHint={t("aiChangeList.emptyHint")}
        columns={[
          { key: "time", header: t("aiChangeList.time"), width: 200, value: (change) => change.createdAt, cell: (change) => <span className="text-muted-foreground">{formatTimestamp(change.createdAt)}</span> },
          { key: "summary", header: t("aiChangeList.change"), required: true, value: (change) => change.summary, cell: (change) => (
            // A long command is cut to the column; status and undo stay in view.
            <div className="min-w-0 max-w-[min(24rem,38vw)]">
              <p className="truncate font-medium" title={serverText(change.summary)}>{serverText(change.summary.split("\n", 1)[0])}</p>
              <p className="truncate text-xs text-muted-foreground">{[change.tool, change.hostId ? hostName(change.hostId) : "", t(`aiChangeList.source.${change.source}`)].filter(Boolean).join(" · ")}</p>
            </div>
          ) },
          { key: "check", header: t("aiChangeList.status"), width: 120, value: (change) => change.status + change.verified, cell: statusBadge },
          { key: "undo", header: t("aiChangeList.undo"), align: "right", required: true, cell: (change) => canUndo(change)
            ? <Button size="sm" variant="outline" loading={busy === change.id} disabled={Boolean(busy)} title={serverText(change.undoSummary)} onClick={() => void undo(change)}><Undo2 className="h-3.5 w-3.5" />{t("aiChanges.undo")}</Button>
            : change.status === "undone" ? <span className="text-xs text-muted-foreground">{formatTimestamp(change.undoneAt)}</span>
              : <span className="block max-w-[12rem] truncate text-xs text-muted-foreground" title={serverText(change.undoReason)}>{change.undoReason ? t("aiChanges.notUndoable", { reason: serverText(change.undoReason) }) : ""}</span> },
        ]}
      />
    </>
  );
}

/** The sidebar entry and the window it opens. */
export function AIChangesButton({ hostName, iconOnly, className }: { hostName: (id?: string) => string; iconOnly?: boolean; className?: string }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  return (
    <>
      <PlainButton type="button" onClick={() => setOpen(true)} title={iconOnly ? t("aiChangeList.title") : undefined} aria-label={iconOnly ? t("aiChangeList.title") : undefined} className={className || "flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-body-sm text-foreground/80 hover:bg-foreground/[0.05]"}>
        <History className="h-4 w-4 text-primary" />
        {!iconOnly && <span className="flex-1">{t("aiChangeList.title")}</span>}
      </PlainButton>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="max-w-5xl overflow-y-auto md:h-[min(48rem,calc(var(--panel-viewport-height,100dvh)-3rem))]">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2"><History className="h-4 w-4 text-primary" />{t("aiChangeList.title")}</DialogTitle>
            <DialogDescription>{t("aiChangeList.description")}</DialogDescription>
          </DialogHeader>
          {open && <AIChangesPanel hostName={hostName} />}
        </DialogContent>
      </Dialog>
    </>
  );
}
