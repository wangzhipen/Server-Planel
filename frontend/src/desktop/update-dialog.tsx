import { useEffect, useSyncExternalStore } from "react";
import { Download, Loader2 } from "lucide-react";
import "@/i18n/pages/client-update";
import { localize, useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useNativeState, type ReleaseNote } from "@/desktop/native";
import "@/i18n/pages/inspection-fixes";
import "@/i18n/pages/update-dialog";

/* A newer client is offered with what changed since this one. Taking it
   downloads, verifies and switches to it in a few seconds; the window and
   its place come back by themselves. */

let open = false;
const listeners = new Set<() => void>();
function setOpen(value: boolean) {
  open = value;
  listeners.forEach((listener) => listener());
}

export function openUpdateDialog() {
  setOpen(true);
}

const PROMPTED_KEY = "sp.update.prompted";

/**
 * A new version opens the dialog by itself, once: the status bar button is
 * easy to miss, and without it the update only seemed to arrive on restart.
 */
export function shouldPromptUpdate(state: string, version: string | undefined, prompted: string | null) {
  return state === "available" && Boolean(version) && version !== prompted;
}

function readPrompted() {
  try {
    return window.localStorage.getItem(PROMPTED_KEY);
  } catch {
    return null;
  }
}

function writePrompted(version: string) {
  try {
    window.localStorage.setItem(PROMPTED_KEY, version);
  } catch {
    // Blocked storage: it may open again after a restart, which is harmless.
  }
}

/** "client" items first: they are what this program does differently. */
export function sortNoteItems(note: ReleaseNote) {
  return [...note.items].sort((a, b) => (a.area === "client" ? 0 : 1) - (b.area === "client" ? 0 : 1));
}

export function UpdateDialog() {
  const { t } = useI18n();
  const shown = useSyncExternalStore((listener) => { listeners.add(listener); return () => listeners.delete(listener); }, () => open);
  const { update } = useNativeState();
  const notes = update.notes || [];
  // Waiting on downloads is not busy: the dialog can be closed meanwhile.
  const busy = update.state === "downloading" || (update.state === "ready" && !update.waitingFor);
  const canTake = update.state === "available" || (update.state === "failed" && update.downloadFailed);
  useEffect(() => {
    if (!shouldPromptUpdate(update.state, update.version, readPrompted())) return;
    writePrompted(update.version || "");
    setOpen(true);
  }, [update.state, update.version]);
  return (
    <Dialog open={shown} onOpenChange={(value) => { if (!busy) setOpen(value); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("updateDialog.newClientVersion", { version: update.version || "" })}</DialogTitle>
          <DialogDescription>{t("updateDialog.youHaveAfterThe", { current: window.__SP_DESKTOP__?.version || "" })}</DialogDescription>
        </DialogHeader>
        <div className="max-h-[50vh] space-y-3 overflow-y-auto text-sm">
          {notes.length === 0 && update.notesFailed && <p className="text-muted-foreground">{t("inspectionFixes.notesFailed")}</p>}
          {notes.length === 0 && !update.notesFailed && <p className="text-muted-foreground">{t("updateDialog.thisVersionCameWithout")}</p>}
          {notes.map((note) => (
            <section key={note.release}>
              <h4 className="text-xs font-medium text-muted-foreground">r{note.release} · {note.date}</h4>
              <ul className="mt-1 list-disc space-y-1 pl-5">
                {sortNoteItems(note).map((item, index) => <li key={index}>{item.area === "client" && <span className="mr-1 rounded bg-primary/10 px-1 text-micro text-primary">{t("updateDialog.client")}</span>}{localize(item.zh, item.en)}</li>)}
              </ul>
            </section>
          ))}
        </div>
        {update.state === "ready" && Boolean(update.waitingFor) && <p role="status" className="text-xs text-muted-foreground">{t("clientUpdate.waiting", { count: update.waitingFor ?? 0 })}</p>}
        {update.state === "failed" && update.downloadFailed && <p role="alert" className="text-xs text-destructive">{t("updateDialog.theDownloadOrIts")}</p>}
        <div className="flex justify-end gap-2">
          <Button variant="outline" disabled={busy} onClick={() => setOpen(false)}>{t("updateDialog.later")}</Button>
          {busy
            ? <Button disabled><Loader2 className="h-4 w-4 animate-spin" />{update.state === "ready" ? t("updateDialog.switchingToTheNew") : t("updateDialog.downloadingAndVerifying")}</Button>
            : <Button disabled={!canTake} onClick={() => desktopPost({ t: "downloadUpdate" })}><Download className="h-4 w-4" />{update.state === "failed" ? t("updateDialog.retry") : t("updateDialog.downloadAndUpdate")}</Button>}
        </div>
      </DialogContent>
    </Dialog>
  );
}
