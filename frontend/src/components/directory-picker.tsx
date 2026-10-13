import { useEffect, useRef, useState } from "react";
import { ChevronRight, CornerLeftUp, Folder, Loader2 } from "lucide-react";
import { v8FileURL } from "@/api/v8";
import { v8WebSocketURL } from "@/lib/network";
import { useI18n } from "@/i18n";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";

type Entry = { name?: string; path?: string; directory?: boolean };

function parentOf(path: string) {
  if (path === "/" || !path.startsWith("/")) return "/";
  const trimmed = path.replace(/\/+$/, "");
  const index = trimmed.lastIndexOf("/");
  return index <= 0 ? "/" : trimmed.slice(0, index);
}

/** Browses a managed host's directories over the file WebSocket and returns
 * the chosen absolute path. Lists directories only. */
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
  const { tx } = useI18n();
  const [path, setPath] = useState(initialPath || "/");
  const [typed, setTyped] = useState(initialPath || "/");
  const [entries, setEntries] = useState<Entry[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const socketRef = useRef<WebSocket | null>(null);
  const waitingRef = useRef<((frame: Record<string, unknown>) => void) | null>(null);

  function list(target: string) {
    const socket = socketRef.current;
    if (!socket || socket.readyState !== WebSocket.OPEN) return;
    setLoading(true);
    setError("");
    waitingRef.current = (frame) => {
      setLoading(false);
      const payload = frame.payload;
      if (frame.type === "error" || !Array.isArray(payload)) {
        const message = String(frame.error || (payload && typeof payload === "object" ? (payload as Record<string, unknown>).error : "") || tx("无法读取该目录", "Cannot read this directory"));
        setError(message);
        return;
      }
      setPath(target);
      setTyped(target);
      setEntries((payload as Entry[]).filter((item) => item.directory).sort((a, b) => String(a.name).localeCompare(String(b.name))));
    };
    socket.send(JSON.stringify({ type: "file", request: { action: "list", path: target } }));
  }

  useEffect(() => {
    if (!open || !hostId) return;
    const start = initialPath && initialPath.startsWith("/") ? initialPath : "/";
    const socket = new WebSocket(v8WebSocketURL(v8FileURL(hostId)));
    socketRef.current = socket;
    setEntries([]);
    setError("");
    setLoading(true);
    socket.onopen = () => list(start);
    socket.onmessage = (event) => {
      try {
        const frame = JSON.parse(event.data) as Record<string, unknown>;
        if (frame.type !== "data" && frame.type !== "error") return;
        const waiting = waitingRef.current;
        waitingRef.current = null;
        waiting?.(frame);
      } catch {
        setLoading(false);
      }
    };
    socket.onerror = () => { setLoading(false); setError(tx("文件通道连接失败，请确认主机在线", "File channel failed; is the host online?")); };
    return () => { socket.close(); socketRef.current = null; waitingRef.current = null; };
    // list is stable for the life of this socket.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, hostId]);

  const crumbs = path === "/" ? [] : path.split("/").filter(Boolean);
  return (
    <Dialog open={open} onOpenChange={(value) => !value && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{tx("选择目录", "Choose a directory")}</DialogTitle>
          <DialogDescription>{tx("点进文件夹浏览，确认后使用当前所在目录。", "Open folders to browse; confirm to use the current one.")}</DialogDescription>
        </DialogHeader>
        <form className="flex gap-2" onSubmit={(event) => { event.preventDefault(); if (typed.startsWith("/")) list(typed.trim()); }}>
          <input value={typed} onChange={(event) => setTyped(event.target.value)} className="h-9 flex-1 rounded-lg border bg-background px-3 font-mono text-sm" />
          <Button type="submit" size="sm" variant="outline">{tx("前往", "Go")}</Button>
        </form>
        <div className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground">
          <button type="button" className="rounded px-1.5 py-0.5 hover:bg-muted hover:text-foreground" onClick={() => list("/")}>/</button>
          {crumbs.map((part, index) => {
            const target = "/" + crumbs.slice(0, index + 1).join("/");
            return <span key={target} className="flex items-center gap-1"><ChevronRight className="h-3 w-3" /><button type="button" className="rounded px-1.5 py-0.5 hover:bg-muted hover:text-foreground" onClick={() => list(target)}>{part}</button></span>;
          })}
        </div>
        <div className="h-72 overflow-y-auto rounded-xl border border-border/70">
          {path !== "/" && <button type="button" onClick={() => list(parentOf(path))} className="flex w-full items-center gap-2 border-b border-border/50 px-3 py-2 text-left text-sm text-muted-foreground hover:bg-muted/60"><CornerLeftUp className="h-4 w-4" />{tx("上一级", "Up")}</button>}
          {loading ? <div className="grid h-40 place-items-center"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div>
            : error ? <p className="p-4 text-sm text-destructive">{error}</p>
            : entries.length ? entries.map((item) => {
              const target = item.path || (path === "/" ? `/${item.name}` : `${path}/${item.name}`);
              return <button key={target} type="button" onClick={() => list(target)} className="flex w-full items-center gap-2 px-3 py-2 text-left text-sm hover:bg-muted/60"><Folder className="h-4 w-4 text-primary" /><span className="truncate">{item.name}</span></button>;
            })
            : <p className="p-4 text-sm text-muted-foreground">{tx("没有子目录", "No subdirectories")}</p>}
        </div>
        <div className="flex items-center justify-between gap-2">
          <span className="truncate font-mono text-xs text-muted-foreground">{path}</span>
          <div className="flex gap-2">
            <Button variant="outline" onClick={onClose}>{tx("取消", "Cancel")}</Button>
            <Button onClick={() => { onPick(path); onClose(); }} disabled={path === "/"}>{tx("使用此目录", "Use this directory")}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
