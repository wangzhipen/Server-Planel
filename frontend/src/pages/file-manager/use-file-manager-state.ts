// The file manager's state: the host, the session socket, the listing, the
// selection, dialogs and transfers.
import { useWorkspaceRoute } from "@/lib/workspace-leave";
import { useWorkbenchEmbedded } from "@/layouts/workbench-context";
import { useEffect, useMemo, useRef, useState } from "react";
import { File } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { isDesktop, desktopPost } from "@/lib/desktop";
import { isLinuxHost, linuxPath, loadFavourites } from "@/lib/file-tools";
import { type Entry, type FileEditor, type PendingFileRequest, type UploadItem, driveRoot, fileFrameError, requireSuccess, useFileHost } from "@/pages/file-manager/shared";
import type { FileManagerProps } from "@/pages/file-manager-page";

export function useFileManagerState(props: FileManagerProps) {
  const {
    hostId: preferredHostId,
    hostReady: requestedReady,
    hostReadyMessage: requestedMessage,
    compact = false,
    clipboardFiles = [],
    onClipboardFilesConsumed,
    desktopClipboard = false,
  } = props;
  const { t } = useI18n();
  const { toast } = useToast();
  const host = useFileHost(preferredHostId);
  const embedded = useWorkbenchEmbedded();
  const ready = requestedReady ?? host.ready;
  const message = requestedMessage || host.message;
  const [socket, setSocket] = useState<WebSocket | null>(null);
  const socketRef = useRef<WebSocket | null>(null);
  const socketGenerationRef = useRef(0);
  const pendingRef = useRef<PendingFileRequest[]>([]);
  const editorRef = useRef<FileEditor | null>(null);
  const editorInputRef = useRef<HTMLTextAreaElement>(null);
  const uploadInputRef = useRef<HTMLInputElement>(null);
  const [dropping, setDropping] = useState(false);
  // The client's local pane, beside the remote list.
  const [localOpen, setLocalOpen] = useState(() => {
    try { return isDesktop() && window.localStorage.getItem("server-panel:files-local-pane") === "1"; } catch { return false; }
  });
  const toggleLocal = () => setLocalOpen((value) => {
    try { window.localStorage.setItem("server-panel:files-local-pane", value ? "0" : "1"); } catch { /* only for this visit */ }
    return !value;
  });
  const [uploads, setUploads] = useState<UploadItem[]>([]);
  // The taskbar shows the same progress when the window is behind others.
  const uploadShare = useMemo(() => {
    const active = uploads.filter((item) => item.status === "uploading" || item.status === "pending");
    const total = active.reduce((sum, item) => sum + item.size, 0);
    return active.length && total > 0 ? active.reduce((sum, item) => sum + item.uploaded, 0) / total : null;
  }, [uploads]);
  useEffect(() => { desktopPost({ t: "uploadProgress", progress: uploadShare }); }, [uploadShare]);
  useEffect(() => () => desktopPost({ t: "uploadProgress", progress: null }), []);
  const routeScope = useWorkspaceRoute();
  const operationRef = useRef<symbol | null>(null);
  const queueRef = useRef<Promise<unknown>>(Promise.resolve());
  const listGeneration = useRef(0);
  const [listing, setListing] = useState(false);
  const [connecting, setConnecting] = useState(false);
  const [creation, setCreation] = useState<"file" | "directory" | null>(null);
  const [newName, setNewName] = useState("");
  const [nameError, setNameError] = useState("");
  const [moveMode, setMoveMode] = useState(false);
  const [overwriteAction, setOverwriteAction] = useState<(() => void) | null>(null);
  const [overwriteNames, setOverwriteNames] = useState<string[]>([]);
  const [leaveAction, setLeaveAction] = useState<(() => void) | null>(null);
  const [deleteResults, setDeleteResults] = useState<{ item: Entry; success: boolean; error?: string }[]>([]);
  const [resultVerb, setResultVerb] = useState<"delete" | "copy" | "move">("delete");
  const [clipboard, setClipboard] = useState<{ mode: "copy" | "cut"; items: Entry[]; from: string } | null>(null);
  const [search, setSearch] = useState<{ query: string; results: Entry[]; base: string } | null>(null);
  const [searchDraft, setSearchDraft] = useState("");
  const [pathDraft, setPathDraft] = useState<string | null>(null);
  const [archiveDraft, setArchiveDraft] = useState<{ mode: "create"; items: Entry[]; name: string; format: "zip" | "tar.gz" } | { mode: "extract"; item: Entry; name: string } | null>(null);
  const [archiveError, setArchiveError] = useState("");
  const [downloadProgress, setDownloadProgress] = useState<{ bytes: number; total?: number; stage: string; name: string; native?: boolean } | null>(null);
  const [roots, setRoots] = useState<string[]>([]);
  const [path, setPath] = useState("");
  const [entries, setEntries] = useState<Entry[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [remoteClipboardFiles, setRemoteClipboardFiles] = useState<Entry[]>([]);
  const [editor, setEditor] = useState<FileEditor | null>(null);
  const [conflictContent, setConflictContent] = useState<string | null>(null);
  const [permissionEntry, setPermissionEntry] = useState<Entry | null>(null);
  const [permissionMode, setPermissionMode] = useState("");
  const [permissionError, setPermissionError] = useState("");
  const [fileCapabilities, setFileCapabilities] = useState<Record<string, unknown>>({});
  // Folder sizes are counted only when asked: a big tree takes a while.
  const [dirSizes, setDirSizes] = useState<Record<string, { size: number; files: number; partial: boolean; virtual: boolean }>>({});
  const [pendingDelete, setPendingDelete] = useState<Entry[] | null>(null);
  const [pendingRename, setPendingRename] = useState<Entry | null>(null);
  const [pendingServerCancel, setPendingServerCancel] = useState<string | null>(
    null,
  );
  const [renameName, setRenameName] = useState("");
  const [trashOpen, setTrashOpen] = useState(false);
  const [grepOpen, setGrepOpen] = useState(false);
  const [bulkPermissions, setBulkPermissions] = useState<string[] | null>(null);
  const [versionsOpen, setVersionsOpen] = useState(false);
  const [sendPaths, setSendPaths] = useState<string[] | null>(null);
  const [useTrash, setUseTrash] = useState(true);
  const [archiveTask, setArchiveTask] = useState(false);
  const [favourites, setFavourites] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const uploadFilesRef = useRef(new Map<string, File>());
  const uploadCancelRef = useRef(false);
  const retryRef = useRef<(() => void) | null>(null);
  const downloadRef = useRef<{ chunks: Blob[]; name: string; bytes: number; sequence: number; progressFrame?: number } | null>(
    null,
  );
  const serverTransfers = useV8Query(
    (signal) =>
      host.hostId
        ? v8Api
            .listTransfers({ signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [host.hostId, t],
    {
      enabled: Boolean(host.hostId && ready),
      passSignal: true,
      dedupKey: host.hostId
        ? "file-transfer-recovery:" + host.hostId
        : undefined,
    },
  );
  const recoveredTransfers = useMemo<UploadItem[]>(
    () =>
      (serverTransfers.data?.tasks || [])
        .filter((task) => {
          const sourceHostId = String(task.sourceHostId || "");
          const destinationHostId = String(task.destinationHostId || "");
          // Only transfers that still need attention come back here:
          // unfinished ones, and failures from the last day. Finished
          // transfers live in the task center.
          const status = String(task.status || "").toLowerCase();
          const updated = Date.parse(String(task.updatedAt || task.createdAt || ""));
          const open = ["pending", "queued", "running", "paused", "interrupted"].includes(status) || (status === "failed" && Number.isFinite(updated) && Date.now() - updated < 86_400_000);
          return open && (
            !host.hostId ||
            sourceHostId === host.hostId ||
            destinationHostId === host.hostId
          );
        })
        .slice(0, 20)
        .map((task, index) => {
          const status = String(task.status || "").toLowerCase();
          const normalizedStatus: UploadItem["status"] =
            status === "success"
              ? "success"
              : status === "failed"
                ? "failed"
                : status === "cancelled"
                  ? "cancelled"
                  : status === "interrupted"
                    ? "interrupted"
                    : status === "paused"
                    ? "paused"
                    : status === "running"
                      ? "uploading"
                      : "pending";
          const size = Number(task.size || 0);
          const uploaded = Number(task.transferred || 0);
          const pathName = String(
            task.destinationPath || task.sourcePath || "",
          ).split(/[\\/]/).pop();
          return {
            id: "server-" + String(task.id || index),
            taskId: String(task.id || ""),
            name: pathName || String(task.id || t("core.transferTask")),
            size: Number.isFinite(size) ? size : 0,
            uploaded: Number.isFinite(uploaded) ? uploaded : 0,
            speed: Number(task.speed || task.rate || 0),
            status: normalizedStatus,
            source: "server",
            // Why it stopped (B4-04): a failed or interrupted transfer says so.
            error: status === "failed" || status === "interrupted" ? fileFrameError(String(task.error || "")) || undefined : undefined,
          };
        }),
    [host.hostId, serverTransfers.data?.tasks, t],
  );
  useTaskPolling({
    enabled: Boolean(
      host.hostId &&
        ready &&
        recoveredTransfers.some((item) =>
          ["pending", "uploading", "paused"].includes(item.status),
        ),
    ),
    intervalMs: 5000,
    onPoll: () => {
      serverTransfers.reload();
    },
  });
  const dirty = Boolean(editor && !editor.readOnly && (editor.content !== editor.baseline || editor.converted));
  // The recycle bin, content search, bulk permissions and background
  // archive jobs run through the panel's Linux tools.
  const linuxTools = Boolean(host.hostId && isLinuxHost(host.host?.os) && linuxPath(path));
  useEffect(() => { setFavourites(host.hostId ? loadFavourites(host.hostId) : []); }, [host.hostId]);
  // An upload in progress or waiting for a retry is a hidden ".name.sp-upload"
  // file next to its target; it is not shown as a file of its own.
  const visibleEntries = useMemo(() => (search ? search.results : entries).filter((entry) => !/^\..+\.sp-upload$/.test(entry.name || "")), [search, entries]);
  const allSelected = visibleEntries.length > 0 && visibleEntries.every((entry) => entry.path && selected.includes(entry.path));
  const parent =
    driveRoot(path.replace(/[\\/]+$/, "").replace(/[\\/][^\\/]+$/, "")) ||
    roots[0] ||
    path;
  return { preferredHostId, requestedReady, requestedMessage, compact, clipboardFiles, onClipboardFilesConsumed, desktopClipboard, t, toast, host, embedded, ready, message, socket, setSocket, socketRef, socketGenerationRef, pendingRef, editorRef, editorInputRef, uploadInputRef, dropping, setDropping, localOpen, setLocalOpen, toggleLocal, uploads, setUploads, uploadShare, routeScope, operationRef, queueRef, listGeneration, listing, setListing, connecting, setConnecting, creation, setCreation, newName, setNewName, nameError, setNameError, moveMode, setMoveMode, overwriteAction, setOverwriteAction, overwriteNames, setOverwriteNames, leaveAction, setLeaveAction, deleteResults, setDeleteResults, resultVerb, setResultVerb, clipboard, setClipboard, search, setSearch, searchDraft, setSearchDraft, pathDraft, setPathDraft, archiveDraft, setArchiveDraft, archiveError, setArchiveError, downloadProgress, setDownloadProgress, roots, setRoots, path, setPath, entries, setEntries, selected, setSelected, remoteClipboardFiles, setRemoteClipboardFiles, editor, setEditor, conflictContent, setConflictContent, permissionEntry, setPermissionEntry, permissionMode, setPermissionMode, permissionError, setPermissionError, fileCapabilities, setFileCapabilities, dirSizes, setDirSizes, pendingDelete, setPendingDelete, pendingRename, setPendingRename, pendingServerCancel, setPendingServerCancel, renameName, setRenameName, trashOpen, setTrashOpen, grepOpen, setGrepOpen, bulkPermissions, setBulkPermissions, versionsOpen, setVersionsOpen, sendPaths, setSendPaths, useTrash, setUseTrash, archiveTask, setArchiveTask, favourites, setFavourites, error, setError, busy, setBusy, uploadFilesRef, uploadCancelRef, retryRef, downloadRef, serverTransfers, recoveredTransfers, dirty, linuxTools, visibleEntries, allSelected, parent };
}
