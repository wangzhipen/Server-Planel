import { LoadingState } from "@/components/ui/states";
import { useEffect, useRef, useState } from "react";
import { ChevronRight, CornerLeftUp, Folder, HardDrive } from "lucide-react";
import { v8FileURL } from "@/api/v8";
import { v8WebSocketURL } from "@/lib/network";
import { useI18n } from "@/i18n";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";

type Entry = { name?: string; path?: string; directory?: boolean };

import { absoluteDirectory, directoryCanonical, directoryJoin, directoryParent as parentOf, directoryWithin as within } from "@/lib/directory-path";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/directory-picker";

/** Browses a managed host's directories over the file WebSocket and returns
 * the chosen absolute path. Lists directories only, inside the roots the
 * host's Agent allows (an empty path shows those roots). */
export function DirectoryPicker({
  hostId,
  open,
  initialPath,
  onPick,
  onClose,
}: {
  hostId: string;
  open: boolean;
  initialPath?: string;
  onPick: (path: string) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [roots, setRoots] = useState<string[]>([]);
  const [path, setPath] = useState("");
  const [typed, setTyped] = useState(initialPath || "");
  const [entries, setEntries] = useState<Entry[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const socketRef = useRef<WebSocket | null>(null);
  const timeoutRef = useRef<ReturnType<typeof setTimeout>>();
  const waitingRef = useRef<((frame: Record<string, unknown>) => void) | null>(null);

  function request(body: Record<string, unknown>, done: (frame: Record<string, unknown>) => void) {
    const socket = socketRef.current;
    if (!socket || socket.readyState !== WebSocket.OPEN || waitingRef.current) return;
    setLoading(true);
    setError("");
    waitingRef.current = (frame) => { clearTimeout(timeoutRef.current); setLoading(false); done(frame); };
    timeoutRef.current = setTimeout(() => { waitingRef.current = null; socket.close(); setLoading(false); setError(t("directoryPicker.directoryRequestTimedOut")); }, 20000);
    socket.send(JSON.stringify({ type: "file", request: body }));
  }

  function failure(frame: Record<string, unknown>) {
    const payload = frame.payload;
    const message = String(frame.error || (payload && typeof payload === "object" ? (payload as Record<string, unknown>).error : "") || "");
    return message === "file path is denied"
      ? t("directoryPicker.thisDirectoryIsOutside")
      : message || t("directoryPicker.cannotReadThisDirectory");
  }

  function list(target: string) {
    if (waitingRef.current) return;
    if (!target) { setPath(""); setTyped(""); setError(""); return; }
    request({ action: "list", path: target }, (frame) => {
      const payload = frame.payload;
      if (frame.type === "error" || !Array.isArray(payload)) { setError(failure(frame)); return; }
      setPath(target);
      setTyped(target);
      setEntries((payload as Entry[]).filter((item) => item.directory).sort((a, b) => String(a.name).localeCompare(String(b.name))));
    });
  }

  useEffect(() => {
    if (!open || !hostId) return;
    const socket = new WebSocket(v8WebSocketURL(v8FileURL(hostId)));
    socketRef.current = socket;
    setEntries([]);
    setRoots([]);
    setPath("");
    setTyped(initialPath || "");
    setError("");
    setLoading(true);
    socket.onopen = () => { if (socketRef.current !== socket) return; request({ action: "drives" }, (frame) => {
      const values = Array.isArray(frame.payload) ? (frame.payload as unknown[]).map(String).filter(absoluteDirectory) : [];
      setRoots(values);
      const start = initialPath && values.some((root) => within(initialPath, root)) ? initialPath : values.length === 1 ? values[0] : "";
      if (start) list(start);
      else if (!values.length) setError(failure(frame));
    }); };
    socket.onmessage = (event) => {
      if (socketRef.current !== socket) return;
      try {
        const frame = JSON.parse(event.data) as Record<string, unknown>;
        if (frame.type !== "data" && frame.type !== "error") return;
        const waiting = waitingRef.current;
        waitingRef.current = null;
        waiting?.(frame);
      } catch {
        clearTimeout(timeoutRef.current);
        waitingRef.current = null;
        setLoading(false);
      }
    };
    socket.onclose = () => { if (socketRef.current === socket) { clearTimeout(timeoutRef.current); waitingRef.current = null; setLoading(false); setError(t("directoryPicker.fileChannelClosedReopen")); } };
    socket.onerror = () => { if (socketRef.current !== socket) return; clearTimeout(timeoutRef.current); waitingRef.current = null; setLoading(false); setError(t("directoryPicker.fileChannelFailedIs")); };
    return () => { clearTimeout(timeoutRef.current); socketRef.current = null; waitingRef.current = null; socket.close(); };
    // request/list are stable for the life of this socket.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, hostId]);

  // At an allowed root, "up" returns to the list of roots.
  const atRoot = roots.some(value => directoryCanonical(value) === directoryCanonical(path));
  const up = () => list(atRoot ? (roots.length > 1 ? "" : path) : parentOf(path));
  const root = roots.filter((value) => path && within(path, value)).sort((a, b) => b.length - a.length)[0] || "";
  const crumbs = root ? path.slice(root.replace(/[\\/]+$/, "").length).split(/[\\/]/).filter(Boolean) : [];
  return (
    <Dialog open={open} onOpenChange={(value) => !value && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{t("directoryPicker.chooseADirectory")}</DialogTitle>
          <DialogDescription>{t("directoryPicker.openFoldersToBrowse")}</DialogDescription>
        </DialogHeader>
        <form className="flex gap-2" onSubmit={(event) => { event.preventDefault(); if (!loading && absoluteDirectory(typed.trim()) && roots.some(value => within(typed.trim(), value))) list(typed.trim()); else if (!loading) setError(t("directoryPicker.enterAnAbsolutePath")); }}>
          <Input value={typed} onChange={(event) => setTyped(event.target.value)} placeholder={roots.some(value => /^[a-z]:/i.test(value)) ? "C:\\Backups" : "/var/www"} className="h-9 flex-1 rounded-lg border bg-background px-3 font-mono text-sm" />
          <Button type="submit" size="sm" variant="outline" disabled={loading}>{t("directoryPicker.go")}</Button>
        </form>
        <div className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground">
          {roots.length > 1 && <PlainButton type="button" className="rounded px-1.5 py-0.5 hover:bg-muted hover:text-foreground" onClick={() => list("")}>{t("directoryPicker.allLocations")}</PlainButton>}
          {root && <span className="flex items-center gap-1">{roots.length > 1 && <ChevronRight className="h-3 w-3" />}<PlainButton type="button" className="rounded px-1.5 py-0.5 font-mono hover:bg-muted hover:text-foreground" onClick={() => list(root)}>{root}</PlainButton></span>}
          {crumbs.map((part, index) => {
            const target = directoryJoin(root, crumbs.slice(0, index + 1));
            return <span key={target} className="flex items-center gap-1"><ChevronRight className="h-3 w-3" /><PlainButton type="button" className="rounded px-1.5 py-0.5 hover:bg-muted hover:text-foreground" onClick={() => list(target)}>{part}</PlainButton></span>;
          })}
        </div>
        <div className="h-72 overflow-y-auto rounded-xl border border-border/70">
          {path && !(atRoot && roots.length === 1) && <PlainButton type="button" onClick={up} className="flex w-full items-center gap-2 border-b border-border/50 px-3 py-2 text-left text-sm text-muted-foreground hover:bg-muted/60"><CornerLeftUp className="h-4 w-4" />{t("directoryPicker.up")}</PlainButton>}
          {loading ? <LoadingState />
            : error ? <p className="p-4 text-sm text-destructive">{error}</p>
            : !path ? roots.map((value) => (
              <PlainButton key={value} type="button" onClick={() => list(value)} className="flex w-full items-center gap-2 px-3 py-2 text-left text-sm hover:bg-muted/60"><HardDrive className="h-4 w-4 text-primary" /><span className="truncate font-mono">{value}</span></PlainButton>
            ))
            : entries.length ? entries.map((item) => {
              const target = item.path || directoryJoin(path, [String(item.name)]);
              return <PlainButton key={target} type="button" onClick={() => list(target)} className="flex w-full items-center gap-2 px-3 py-2 text-left text-sm hover:bg-muted/60"><Folder className="h-4 w-4 text-primary" /><span className="truncate">{item.name}</span></PlainButton>;
            })
            : <p className="p-4 text-sm text-muted-foreground">{t("directoryPicker.noSubdirectories")}</p>}
        </div>
        <div className="flex items-center justify-between gap-2">
          <span className="truncate font-mono text-xs text-muted-foreground">{path || t("directoryPicker.pickALocation")}</span>
          <div className="flex gap-2">
            <Button variant="outline" onClick={onClose}>{t("directoryPicker.cancel")}</Button>
            <Button onClick={() => { onPick(path); onClose(); }} disabled={loading || Boolean(error) || !path || path === "/"}>{t("directoryPicker.useThisDirectory")}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
