import { useState } from "react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import "@/i18n/pages/changes";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { PlainButton } from "@/components/ui/plain-button";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Checkbox } from "@/components/ui/checkbox";

export type ChangeAnswerResult = { securityEventId?: string };

/** The request that answers "was this you" for a change made outside the panel. */
export function answerChange(hostId: string, changeId: string, answer: "mine" | "not_mine", note = "", ignoreFuture = false) {
  return v8Api.call<ChangeAnswerResult>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/asset-changes/${encodeURIComponent(changeId)}/ack`, { answer, note: note.trim() || undefined, ignoreFuture: ignoreFuture || undefined });
}

/**
 * "That was me / not me" for a change found outside the panel. "That was me"
 * opens a one-line reason (required on the business profile, the server
 * says so) and "stop asking about this kind"; "not me" asks once more, then
 * files a security event.
 */
export function ChangeAnswer({ hostId, changeId, onDone, compact }: { hostId: string; changeId: string; onDone: () => void; compact?: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [open, setOpen] = useState<"" | "mine" | "not_mine">("");
  const [note, setNote] = useState("");
  const [ignore, setIgnore] = useState(false);
  const [busy, setBusy] = useState(false);
  const send = async (answer: "mine" | "not_mine") => {
    setBusy(true);
    try {
      const result = await answerChange(hostId, changeId, answer, note, answer === "mine" && ignore);
      toast(t(result?.securityEventId ? "changes.reported" : "changes.answered"));
      setOpen("");
      onDone();
    } catch (error) {
      toast(t("changes.answerFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const link = "shrink-0 text-xs hover:underline disabled:opacity-50";
  if (!open) {
    return (
      <span className="inline-flex shrink-0 items-center gap-2">
        <PlainButton type="button" className={`${link} text-primary`} onClick={() => setOpen("mine")}>{t("changes.mine")}</PlainButton>
        <PlainButton type="button" className={`${link} text-destructive`} onClick={() => setOpen("not_mine")}>{t("changes.notMine")}</PlainButton>
      </span>
    );
  }
  return (
    <div className={compact ? "basis-full space-y-2 rounded-lg bg-muted/50 p-2" : "space-y-2 rounded-lg bg-muted/50 p-2"}>
      {open === "mine" ? (
        <>
          <Input aria-label={t("changes.note")} placeholder={t("changes.noteOptional")} value={note} maxLength={300} onChange={(event) => setNote(event.target.value)} className="h-8 text-xs" />
          <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={ignore} onChange={(event) => setIgnore(event.target.checked)} />{t("changes.ignoreFuture")}</label>
        </>
      ) : (
        <p className="text-xs text-muted-foreground">{t("changes.notMineConfirm")}</p>
      )}
      <div className="flex justify-end gap-2">
        <Button size="sm" variant="ghost" disabled={busy} onClick={() => setOpen("")}>{t("changes.cancel")}</Button>
        <Button size="sm" variant={open === "not_mine" ? "destructive" : "default"} loading={busy} onClick={() => void send(open)}>{open === "mine" ? t("changes.submit") : t("changes.notMine")}</Button>
      </div>
    </div>
  );
}
