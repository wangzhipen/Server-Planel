import { useEffect, useState, useSyncExternalStore } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { localize, useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { MAX_TEXT_BYTES, textReadError } from "@/lib/file-experience";
import { FileChannel, toBase64 } from "@/lib/file-channel";
import { onNativeEvent } from "@/desktop/native";
import "@/i18n/pages/local-edits";
import { translate } from "@/i18n";

// A remote text file opened in a program on this computer. The client keeps a
// copy and says when it is saved; each save goes back to the host, but only
// over the version it was opened from. If the host's copy changed meanwhile,
// the person decides.

type Edit = { id: string; hostId: string; path: string; name: string; baseline: string; revision?: string; busy: boolean; pending?: { content: string; overwrite: boolean } };
type Conflict = { id: string; name: string; content: string };
type Notice = { title: string; body?: string };

const edits = new Map<string, Edit>();
const channels = new Map<string, FileChannel>();
const opening = new Map<string, (problem: string) => void>();
let conflict: Conflict | null = null;
let notice: Notice | null = null;
const listeners = new Set<() => void>();
const changed = () => listeners.forEach((listener) => listener());
let installed = false;

function channelFor(hostId: string) {
  let channel = channels.get(hostId);
  if (!channel) {
    channel = new FileChannel(hostId);
    channels.set(hostId, channel);
  }
  return channel;
}

function tell(next: Notice) {
  notice = next;
  changed();
}

/** Reads a remote text file whole, or says why it can't be edited locally. */
async function readText(channel: FileChannel, path: string) {
  const read = await channel.request({ action: "read", path, offset: 0, length: MAX_TEXT_BYTES });
  if (typeof read.content !== "string" || read.eof === false) throw new Error("too large");
  const problem = textReadError(read.content, new TextEncoder().encode(read.content).length, read.eof);
  if (problem) throw new Error(problem);
  return { content: read.content, revision: typeof read.revision === "string" ? read.revision : undefined };
}

async function pushBack(edit: Edit, content: string, overwrite: boolean) {
  if (edit.busy) { edit.pending = { content, overwrite }; return; }
  edit.busy = true;
  try {
    const problem = textReadError(content, new TextEncoder().encode(content).length, true);
    if (problem) throw new Error(problem);
    const channel = channelFor(edit.hostId);
    const remote = await readText(channel, edit.path);
    if (!overwrite && remote.content !== edit.baseline) {
      conflict = { id: edit.id, name: edit.name, content };
      changed();
      return;
    }
    if (new TextEncoder().encode(content).length >= MAX_TEXT_BYTES) throw new Error(translate("localEdits.theFileIsOver"));
    const revision = overwrite ? remote.revision : edit.revision;
    if (!revision) throw new Error(translate("localEdits.thisExecutorHasNo"));
    await channel.request({ action: "write", path: edit.path, expectedRevision: revision, data: toBase64(new TextEncoder().encode(content)) });
    const check = await readText(channel, edit.path);
    if (check.content !== content) throw new Error(translate("localEdits.whatWasReadBack"));
    edit.baseline = content;
    edit.revision = check.revision;
    desktopPost({ t: "localEditSaved", id: edit.id, content });
    tell({ title: translate("localEdits.savedToTheServer").replace("{name}", edit.name), body: translate("localEdits.readBackAndVerified") });
  } catch (value) {
    const message = value instanceof Error ? value.message : String(value);
    tell({ title: translate("localEdits.couldnTSaveBack").replace("{name}", edit.name), body: message.includes("FILE_CONFLICT") ? translate("localEdits.theFileOnThe") : message });
  } finally {
    edit.busy = false;
    const pending = edit.pending;
    delete edit.pending;
    if (pending) {
      if (conflict?.id === edit.id) {
        conflict = { ...conflict, content: pending.content };
        changed();
      } else {
        await pushBack(edit, pending.content, pending.overwrite);
      }
    }
  }
}


function install() {
  if (installed) return;
  installed = true;
  onNativeEvent((event) => {
    if (event.t === "localEditOpened" && typeof event.id === "string") {
      opening.get(event.id)?.(typeof event.error === "string" ? event.error : "");
      opening.delete(event.id);
      return;
    }
    if (event.t !== "localEditChanged" || typeof event.id !== "string") return;
    const edit = edits.get(event.id);
    if (!edit) return;
    if (typeof event.error === "string") {
      tell({ title: translate("localEdits.couldnTSaveBack").replace("{name}", edit.name), body: event.error === "encoding" ? translate("localEdits.theFileIsnT") : translate("localEdits.theFileIsToo") });
      return;
    }
    if (typeof event.content === "string") void pushBack(edit, event.content, false);
  });
}

/** Opens a remote file in a program on this computer; resolves to a problem, or "" when it opened. */
export async function editLocally(hostId: string, path: string, name: string, choose: boolean): Promise<string> {
  install();
  const channel = channelFor(hostId);
  let remote;
  try {
    remote = await readText(channel, path);
  } catch (value) {
    return value instanceof Error ? value.message : String(value);
  }
  const id = `e${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
  edits.set(id, { id, hostId, path, name, baseline: remote.content, revision: remote.revision, busy: false });
  const answer = new Promise<string>((resolve) => {
    opening.set(id, resolve);
    window.setTimeout(() => { if (opening.delete(id)) resolve("no answer"); }, 10_000);
  });
  desktopPost({ t: "editLocal", id, name, content: remote.content, on: choose });
  const problem = await answer;
  if (problem) edits.delete(id);
  return problem;
}

/** The dialogs and notices of local editing, mounted once per window. */
export function LocalEdits() {
  const { t } = useI18n();
  const { toast } = useToast();
  useEffect(install, []);
  const snapshot = useSyncExternalStore(
    (listener) => { listeners.add(listener); return () => { listeners.delete(listener); }; },
    () => conflict ?? notice,
  );
  const [shown, setShown] = useState<Notice | null>(null);
  useEffect(() => {
    if (notice && notice !== shown) {
      setShown(notice);
      toast(notice.title, notice.body);
    }
  }, [snapshot]); // eslint-disable-line react-hooks/exhaustive-deps
  const current = conflict;
  const close = () => { conflict = null; changed(); };
  return (
    <Dialog open={Boolean(current)} onOpenChange={(open) => { if (!open) close(); }}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{t("localEdits.theFileChangedOn")}</DialogTitle>
          <DialogDescription>{t("localEdits.wasChangedBySomeone", { name: current?.name || "" })}</DialogDescription>
        </DialogHeader>
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="outline" onClick={close}>{t("localEdits.dropThisSave")}</Button>
          <Button variant="destructive" onClick={() => {
            const edit = current && edits.get(current.id);
            const content = current?.content;
            close();
            if (edit && content !== undefined) void pushBack(edit, content, true);
          }}>{t("localEdits.overwriteWithMine")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
