import { Suspense, lazy, useCallback, useEffect, useState, type DragEvent } from "react";
import { ArrowLeftRight, ArrowUp, File as FileIcon, Folder, FolderPlus, HardDrive, Loader2, RefreshCw, Trash2, Upload, X } from "lucide-react";
import "@/i18n/pages/dir-sync";
import { useDesktopRequest } from "@/lib/desktop-request";
import { Button } from "@/components/ui/button";
import { useNativeEvent } from "@/desktop/native";
import { localize, useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { formatBytes } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { LOCAL_DRAG, REMOTE_DRAG, fromThisPanel, localParent, type LocalEntry, type LocalRoot, type RemoteDrag } from "@/lib/local-files";
import type { SyncFileEntry } from "@/lib/dir-sync-diff";
import { PlainButton } from "@/components/ui/plain-button";

const DirSyncDialog = lazy(() => import("@/pages/file-manager/dir-sync-dialog"));

/**
 * This computer's side of the file manager, in the Windows client. It opens
 * only folders picked in the system's folder dialog. Drag a file from here to
 * the remote list to upload it, or a remote file here to download it.
 */
export function LocalPane({ onUpload, onDownload, uploadDisabled, onClose, remotePath, remoteFiles }: { onUpload: (root: string, entry: LocalEntry) => void; onDownload: (drag: RemoteDrag, root: string, dir: string) => void; uploadDisabled?: string; onClose?: () => void; remotePath?: string; remoteFiles?: SyncFileEntry[] }) {
  const { t } = useI18n();
  const request = useDesktopRequest();
  const [roots, setRoots] = useState<LocalRoot[]>([]);
  const [root, setRoot] = useState("");
  const [dir, setDir] = useState("");
  const [entries, setEntries] = useState<LocalEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [over, setOver] = useState(false);
  const [syncOpen, setSyncOpen] = useState(false);

  const loadRoots = useCallback(async (select?: string) => {
    try {
      const response = await fetch("/__local/files", { credentials: "same-origin" });
      const value = (await response.json()) as { roots?: LocalRoot[] };
      const list = Array.isArray(value.roots) ? value.roots : [];
      setRoots(list);
      setRoot((current) => {
        const next = select && list.some((item) => item.id === select) ? select : list.some((item) => item.id === current) ? current : list[0]?.id || "";
        if (next !== current) setDir("");
        return next;
      });
    } catch {
      setError(localize("读取本机文件夹失败", "Could not read the local folders"));
    }
  }, []);

  const load = useCallback(async () => {
    if (!root) {
      setEntries([]);
      return;
    }
    setLoading(true);
    setError("");
    try {
      const response = await fetch(`/__local/files?root=${encodeURIComponent(root)}&path=${encodeURIComponent(dir)}`, { credentials: "same-origin" });
      const value = (await response.json()) as { entries?: LocalEntry[]; error?: string };
      if (!response.ok) throw new Error(value.error || response.statusText);
      setEntries(Array.isArray(value.entries) ? value.entries : []);
    } catch (problem) {
      setEntries([]);
      setError(problem instanceof Error ? problem.message : String(problem));
    } finally {
      setLoading(false);
    }
  }, [root, dir]);

  useEffect(() => { void loadRoots(); }, [loadRoots]);
  useEffect(() => { void load(); }, [load]);
  useNativeEvent("localRoots", (event) => { void loadRoots(typeof event.added === "string" ? event.added : undefined); });
  // A download that lands here shows up without a refresh.
  useNativeEvent("saveFile", (event) => { if (event.state === "done") void load(); });

  const current = roots.find((item) => item.id === root);
  const crumbs = dir ? dir.split("/") : [];

  function dragOver(event: DragEvent<HTMLDivElement>) {
    if (!event.dataTransfer.types.includes(REMOTE_DRAG) || !root) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "copy";
    setOver(true);
  }
  function drop(event: DragEvent<HTMLDivElement>) {
    setOver(false);
    const raw = event.dataTransfer.getData(REMOTE_DRAG);
    if (!raw || !root) return;
    event.preventDefault();
    // Another panel's files are not this panel's to download.
    if (!fromThisPanel(event.dataTransfer)) return;
    try {
      const items = JSON.parse(raw) as RemoteDrag[];
      for (const item of items) onDownload(item, root, dir);
    } catch {
      /* not ours */
    }
  }

  return (
    <section
      aria-label={localize("本机文件", "Local files")}
      className={cn("flex h-full min-h-[24rem] min-w-0 flex-col rounded-xl border bg-card text-card-foreground shadow-sm", over && "outline-dashed outline-2 outline-offset-2 outline-primary")}
      onDragOver={dragOver}
      onDragLeave={(event) => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOver(false); }}
      onDrop={drop}
    >
      <header className="flex items-center gap-1 border-b px-3 py-2">
        <HardDrive className="h-4 w-4 text-primary" />
        <span className="text-sm font-medium">{localize("本机", "This computer")}</span>
        <span className="flex-1" />
        <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={localize("刷新", "Refresh")} onClick={() => void load()} disabled={!root || loading}><RefreshCw className={cn("h-3.5 w-3.5", loading && "animate-spin")} /></Button>
        {remoteFiles && (
          <Button size="icon" variant="ghost" className="h-7 w-7" title={t("dirSync.button")} aria-label={t("dirSync.button")} onClick={() => setSyncOpen(true)} disabled={!root || !remotePath}>
            <ArrowLeftRight className="h-3.5 w-3.5" />
          </Button>
        )}
        <Button size="icon" variant="ghost" className="h-7 w-7" title={localize("添加本机文件夹", "Add a local folder")} aria-label={localize("添加本机文件夹", "Add a local folder")} onClick={() => request({ t: "localRootAdd" })}><FolderPlus className="h-3.5 w-3.5" /></Button>
        {roots.length > 0 && (
          <Button
            size="icon"
            variant="ghost"
            className="h-7 w-7 text-muted-foreground hover:text-destructive"
            title={localize("清空已选本机文件夹（不会删除本地文件）", "Clear selected local folders (no files are deleted)")}
            aria-label={localize("清空已选本机文件夹", "Clear selected local folders")}
            onClick={() => { roots.forEach((item) => desktopPost({ t: "localRootRemove", id: item.id })); }}
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        )}
        {onClose && (
          <Button
            size="icon"
            variant="ghost"
            className="h-7 w-7 text-muted-foreground hover:text-foreground"
            title={localize("关闭本机面板", "Close local panel")}
            aria-label={localize("关闭本机面板", "Close local panel")}
            onClick={onClose}
          >
            <X className="h-3.5 w-3.5" />
          </Button>
        )}
      </header>
      {roots.length > 0 && (
        <div className="flex flex-wrap gap-1 border-b px-2 py-1.5">
          {roots.map((item) => (
            <span key={item.id} className={cn("group inline-flex max-w-full items-center gap-1 rounded-md border px-2 py-0.5 text-xs", item.id === root ? "border-primary bg-primary/10" : "text-muted-foreground hover:bg-muted")}>
              <PlainButton type="button" className="truncate" title={item.path} onClick={() => { setRoot(item.id); setDir(""); }}>{item.name || item.path}</PlainButton>
              <PlainButton type="button" className="opacity-60 transition-opacity hover:opacity-100 hover:text-destructive" aria-label={localize("移除 {name}", "Remove {name}", { name: item.name })} title={localize("不再在本机栏中显示（不会删除文件）", "Stop showing it here (no files are deleted)")} onClick={() => desktopPost({ t: "localRootRemove", id: item.id })}><X className="h-3 w-3" /></PlainButton>
            </span>
          ))}
        </div>
      )}
      {current && (
        <nav aria-label={localize("本机路径", "Local path")} className="flex flex-wrap items-center gap-1 px-3 py-1.5 font-mono text-xs text-muted-foreground">
          <Button size="icon" variant="ghost" className="h-6 w-6" aria-label={localize("上一级", "Up")} disabled={!dir} onClick={() => setDir(localParent(dir))}><ArrowUp className="h-3.5 w-3.5" /></Button>
          <PlainButton type="button" className="hover:text-foreground" onClick={() => setDir("")}>{current.name || current.path}</PlainButton>
          {crumbs.map((part, index) => <span key={index}>/ <PlainButton type="button" className="hover:text-foreground" onClick={() => setDir(crumbs.slice(0, index + 1).join("/"))}>{part}</PlainButton></span>)}
        </nav>
      )}
      <div className="min-h-0 flex-1 overflow-auto px-1 pb-2">
        {!roots.length ? (
          <div className="grid h-full place-items-center p-6 text-center text-sm text-muted-foreground">
            <div className="space-y-3">
              <p>{localize("选一个本机文件夹，就能在这里和服务器之间拖拽互传。客户端只读写你选中的文件夹。", "Pick a folder on this computer to drag files between it and the server. The client only reads and writes the folders you pick.")}</p>
              <Button size="sm" onClick={() => request({ t: "localRootAdd" })}><FolderPlus className="h-4 w-4" />{localize("选择文件夹", "Choose a folder")}</Button>
            </div>
          </div>
        ) : loading && !entries.length ? (
          <div className="flex justify-center py-8"><Loader2 className="h-4 w-4 animate-spin" /></div>
        ) : error ? (
          <p role="alert" className="p-3 text-sm text-destructive">{error}</p>
        ) : !entries.length ? (
          <p className="p-6 text-center text-sm text-muted-foreground">{localize("空文件夹。把服务器上的文件拖到这里即可下载。", "Empty folder. Drag files from the server here to download them.")}</p>
        ) : (
          <ul className="text-sm">
            {entries.map((entry) => (
              <li
                key={entry.path}
                draggable={!entry.dir}
                onDragStart={(event) => {
                  event.dataTransfer.setData(LOCAL_DRAG, JSON.stringify({ root, entry }));
                  event.dataTransfer.effectAllowed = "copy";
                }}
                onDoubleClick={() => { if (entry.dir) setDir(entry.path); }}
                className="group flex items-center gap-2 rounded-md px-2 py-1 hover:bg-muted"
                title={entry.dir ? localize("双击打开", "Double-click to open") : localize("拖到右侧上传", "Drag to the right to upload")}
              >
                {entry.dir ? <Folder className="h-4 w-4 shrink-0 text-amber-500" /> : <FileIcon className="h-4 w-4 shrink-0 text-muted-foreground" />}
                {entry.dir
                  ? <PlainButton type="button" className="min-w-0 flex-1 truncate text-left" onClick={() => setDir(entry.path)}>{entry.name}</PlainButton>
                  : <span className="min-w-0 flex-1 truncate">{entry.name}</span>}
                {!entry.dir && <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{formatBytes(entry.size)}</span>}
                {!entry.dir && <PlainButton type="button" className="grid h-6 w-6 shrink-0 place-items-center rounded opacity-0 hover:bg-background group-hover:opacity-100 disabled:opacity-30" disabled={Boolean(uploadDisabled)} title={uploadDisabled || localize("上传到服务器当前目录", "Upload to the server's current folder")} aria-label={localize("上传 {name}", "Upload {name}", { name: entry.name })} onClick={() => onUpload(root, entry)}><Upload className="h-3.5 w-3.5" /></PlainButton>}
              </li>
            ))}
          </ul>
        )}
      </div>
      {syncOpen && remoteFiles && current && (
        <Suspense fallback={null}>
          <DirSyncDialog
            open={syncOpen}
            onOpenChange={setSyncOpen}
            rootId={root}
            localLabel={dir ? `${current.path}\\${dir.replace(/\//g, "\\")}` : current.path}
            localDir={dir}
            localEntries={entries}
            remotePath={remotePath || ""}
            remoteFiles={remoteFiles}
            uploadDisabled={uploadDisabled}
            onUpload={onUpload}
            onDownload={onDownload}
          />
        </Suspense>
      )}
    </section>
  );
}
