import { PageBarActions } from "@/components/page-bar-actions";
import { AskAIButton } from "@/components/ask-ai-button";
import { askPrompts } from "@/lib/ask-ai";
import { useWorkspaceRoute, type LeaveDetail } from "@/lib/workspace-leave";
import { useWorkbenchVisible, useWorkbenchEmbedded } from "@/layouts/workbench-context";
import { fileNameError, textReadError, MAX_TEXT_BYTES, runFileBatch } from "@/lib/file-experience";
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type ChangeEvent, type DragEvent,
} from "react";
import {
  Archive,
  ClipboardPaste,
  Copy,
  FileArchive,
  FolderInput,
  CornerLeftUp,
  Download,
  File,
  Folder,
  FolderOpen,
  Image,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Scissors,
  Search,
  Trash2,
  Upload,
  X,
  MonitorUp,
  HardDrive,
  History,
  KeyRound,
  Send,
  TextSearch,
  Recycle,
} from "lucide-react";
import { openContextMenu } from "@/lib/context-menu";
import { copyItem } from "@/lib/entity-menus";

import { v8Api, v8FileURL, type V8Host } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogBody,
  DialogFooter,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useI18n, localize } from "@/i18n";
import { errorMessage } from "@/errors";
import { ErrorNotice } from "@/components/error-notice";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { formatBytes, formatRate, formatTimestamp } from "@/lib/formatters";
import { isDesktop, desktopPost } from "@/lib/desktop";
import { editLocally } from "@/desktop/local-edits";
import { cn } from "@/lib/utils";
import { ClientDownloads, saveWithClient } from "@/lib/client-downloads";
import {
  hostAvailabilityMessage,
  resolveHostAvailability,
  readHostStatus,
} from "@/lib/host-availability";
import { v8WebSocketURL } from "@/lib/network";
import { isLinuxHost, linuxPath, loadFavourites, toggleFavourite } from "@/lib/file-tools";
import { parentPath, peekFiles, PENDING_FILES_EVENT, takeFiles } from "@/lib/pending-files";
import { LOCAL_DRAG, REMOTE_DRAG, parseLocalDrag, readLocalFile, type LocalEntry, type RemoteDrag } from "@/lib/local-files";
import { LocalPane } from "@/pages/local-pane";
import { BulkPermissionsDialog, ContentSearchDialog, FavouriteFolders, keepVersion, moveToTrash, SendToHostDialog, startArchiveTask, TrashDialog, VersionsDialog } from "@/pages/file-tools";

type Entry = {
  name?: string;
  path?: string;
  directory?: boolean;
  size?: number;
  modifiedAt?: string;
  permissions?: string;
  mode?: string;
  type?: string;
};
type FileEditor = { path: string; content: string; name: string; baseline: string; revision?: string; generation: number };
type Frame = Record<string, unknown>;
type PendingFileRequest = {
  resolve: (frame: Frame) => void;
  reject: (error: Error) => void;
  timer: number;
};
type UploadItem = {
  id: string;
  name: string;
  size: number;
  uploaded: number;
  status:
    | "pending"
    | "uploading"
    | "paused"
    | "success"
    | "failed"
    | "cancelled";
  source?: "browser" | "server";
  taskId?: string;
  speed?: number;
  error?: string;
};
function object(value: unknown): Frame {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Frame)
    : {};
}
function stringValue(value: unknown, fallback = "—") {
  return value === undefined || value === null || value === ""
    ? fallback
    : String(value);
}
// A bare Windows drive ("C:") means that drive's current directory; the root
// keeps its backslash.
function driveRoot(value: string) {
  return /^[A-Za-z]:$/.test(value) ? `${value}\\` : value;
}
export function successfulFileResponse(frame: Frame) {
  const payload = object(frame.payload);
  return (
    frame.type !== "error" &&
    payload.error === undefined &&
    payload.success !== false
  );
}
const wsURL = v8WebSocketURL;
function base64(bytes: ArrayBuffer) {
  const data = new Uint8Array(bytes);
  let binary = "";
  for (const byte of data) binary += String.fromCharCode(byte);
  return btoa(binary);
}
function fromBase64(value: string): ArrayBuffer {
  const native = (Uint8Array as typeof Uint8Array & { fromBase64?: (value: string) => Uint8Array<ArrayBuffer> }).fromBase64;
  if (native) return native(value).buffer;
  const binary = atob(value);
  const data = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1)
    data[index] = binary.charCodeAt(index);
  return data.buffer;
}

function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function useFileHost(preferredHostId?: string) {
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const visible = useWorkbenchVisible();
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const hostId = preferredHostId || selectedHostId;
  useEffect(() => {
    if (!visible) return;
    if (preferredHostId && preferredHostId !== selectedHostId)
      setSelectedHostId(preferredHostId, { syncUrl: false });
    else if (!hostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hostId, hosts.data, preferredHostId, selectedHostId, setSelectedHostId, visible]);
  const host = hosts.data?.hosts.find((item) => item.id === hostId);
  const capabilities = useV8Query(
    (signal) =>
      hostId
        ? v8Api
            .getHostCapabilities(hostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId, t],
    {
      enabled: Boolean(hostId && hosts.data && host),
      passSignal: true,
      dedupKey: hostId ? `host-capabilities:${hostId}` : undefined,
      cacheTtlMs: 5000,
    },
  );
  const mode = String(host?.connectionMode || "agent").toLowerCase();
  const ready = Boolean(
    hostId &&
    capabilities.data &&
    !capabilities.error &&
    (mode === "direct" || capabilities.data.agent.status === "online") &&
    (mode === "direct" ||
      hasCapability(capabilities.data.agent.capabilities, "files")),
  );
  const availabilityState = resolveHostAvailability({
    hostsLoaded: hosts.data !== undefined,
    hostsCount: hosts.data?.hosts.length ?? 0,
    selectedHostId: hostId,
    selectedHostExists: hostId ? Boolean(host) : undefined,
    connectionMode: mode,
    hostStatus: readHostStatus(host),
    agentStatus: capabilities.data?.agent.status,
    capabilityReady: ready,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const message = capabilities.loading
    ? t("core.loading")
    : capabilities.error
    ? hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "files", connectionMode: mode }) || errorMessage(capabilities.error, t)
      : hostAvailabilityMessage(availabilityState, t, {
          isAdmin: true,
          capability: "files",
          connectionMode: mode,
        });
  return {
    hosts,
    host,
    hostId,
    setSelectedHostId,
    ready,
    message,
    mode,
    availabilityState,
  };
}

// The Agent reports file errors in English.
function fileFrameError(message: string) {
  if (message === "this is a system directory and cannot be deleted or moved here") return localize("这是系统目录，不能在这里删除或移动", "This is a system directory and cannot be deleted or moved here");
  if (message === "file path is denied") return localize("该路径不在主机允许访问的范围内", "This path is outside the host's allowed roots");
  if (message.endsWith("target already exists")) return localize("目标已存在，未做任何更改", "The target already exists; nothing was changed");
  if (message.endsWith("the directory does not exist")) return localize("目录不存在", "The directory does not exist");
  if (message === "directory removal failed") return localize("目录不为空或无法删除", "The directory is not empty or cannot be removed");
  if (message.startsWith("FILE_CONFLICT")) return localize("文件已被其他人修改，请重新读取后再保存", "The file changed on the host; reload before saving");
  return message;
}

export function FileManagerPage({
  hostId: preferredHostId,
  hostReady: requestedReady,
  hostReadyMessage: requestedMessage,
  compact = false,
  clipboardFiles = [],
  onClipboardFilesConsumed,
  desktopClipboard = false,
}: { hostId?: string; hostReady?: boolean; hostReadyMessage?: string; compact?: boolean; clipboardFiles?: File[]; onClipboardFilesConsumed?: () => void; desktopClipboard?: boolean } = {}) {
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
                  : status === "paused" || status === "interrupted"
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
            error: status === "failed" ? String(task.error || "") : undefined,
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
  const dirty = Boolean(editor && editor.content !== editor.baseline);
  // The recycle bin, content search, bulk permissions and background
  // archive jobs run through the panel's Linux tools.
  const linuxTools = Boolean(host.hostId && isLinuxHost(host.host?.os) && linuxPath(path));
  useEffect(() => { setFavourites(host.hostId ? loadFavourites(host.hostId) : []); }, [host.hostId]);
  function recordError(value: unknown) {
    if (value instanceof Error && value.name === "AbortError") return;
    setError(errorMessage(value, t));
  }
  function beginOperation() {
    if (operationRef.current) return null;
    const id = Symbol(); operationRef.current = id; setBusy(true); return id;
  }
  function finishOperation(id: symbol) {
    if (operationRef.current === id) { operationRef.current = null; setBusy(false); }
  }
  function askLeave(action: () => void) {
    if (dirty || operationRef.current) setLeaveAction(() => action);
    else action();
  }
  function closeEditor() { askLeave(() => { editorRef.current = null; setEditor(null); }); }
  useEffect(() => { editorRef.current = editor; }, [editor]);
  useEffect(() => {
    const beforeLeave = (event: Event) => {
      const request = event as CustomEvent<LeaveDetail>;
      if (request.detail.path !== routeScope || !dirty && !busy) return;
      event.preventDefault(); askLeave(request.detail.proceed);
    };
    const unload = (event: BeforeUnloadEvent) => { if (dirty || busy) { event.preventDefault(); event.returnValue = ""; } };
    window.addEventListener("server-panel:before-leave", beforeLeave);
    window.addEventListener("beforeunload", unload);
    return () => { window.removeEventListener("server-panel:before-leave", beforeLeave); window.removeEventListener("beforeunload", unload); };
  }, [dirty, busy, routeScope]);
  useEffect(() => {
    socketGenerationRef.current++;
    listGeneration.current++;
    const aborted = new DOMException(localize("主机已切换", "Host switched"), "AbortError");
    rejectPendingFileRequests(aborted);
    socketRef.current?.close(); socketRef.current = null;
    queueRef.current = Promise.resolve(); operationRef.current = null;
    setSocket(null); setConnecting(false); setBusy(false); setListing(false);
    setPath(""); setRoots([]); setEntries([]); setSelected([]); setDirSizes({});
    setEditor(null); editorRef.current = null; setUploads([]); uploadFilesRef.current.clear();
    downloadRef.current = null; setDownloadProgress(null); setError(""); retryRef.current = null;
    setPendingRename(null); setPendingDelete(null); setCreation(null); setLeaveAction(null); setOverwriteAction(null); setDeleteResults([]);
  }, [host.hostId]);
  function send(request: Frame) {
    if (socketRef.current?.readyState !== WebSocket.OPEN) return false;
    socketRef.current.send(JSON.stringify({ type: "file", request }));
    return true;
  }
  function requestFile(request: Frame, timeout = 30_000, owner?: symbol) {
    const generation = socketGenerationRef.current;
    const execute = () => new Promise<Frame>((resolve, reject) => {
      if (owner && operationRef.current !== owner || generation !== socketGenerationRef.current) { reject(new DOMException(localize("连接已变更", "Connection changed"), "AbortError")); return; }
      const pending: PendingFileRequest = { resolve, reject, timer: 0 };
      pendingRef.current.push(pending);
      pending.timer = window.setTimeout(() => {
        // No correlation IDs in this protocol: do not associate a late reply with another operation.
        rejectPendingFileRequests(new Error(localize("请求超时，结果尚未核验；请重新连接并查询后再决定是否重试", "Request timed out and the result is unverified; reconnect and check before retrying")));
        socketGenerationRef.current++; socketRef.current?.close(); socketRef.current = null;
        setSocket(null); setConnecting(false);
      }, timeout);
      if (!send(request)) { pendingRef.current.pop(); window.clearTimeout(pending.timer); reject(new Error(t("core.disconnected"))); }
    });
    const response = queueRef.current.then(execute, execute);
    queueRef.current = response.catch(() => undefined);
    return response;
  }
  function settleFileRequest(frame: Frame) {
    const pending = pendingRef.current.shift();
    if (!pending) return false;
    window.clearTimeout(pending.timer);
    if (successfulFileResponse(frame)) pending.resolve(frame);
    else
      pending.reject(
        new Error(
          fileFrameError(stringValue(
            frame.error,
            stringValue(object(frame.payload).error, t("core.operationFailed")),
          )),
        ),
      );
    return true;
  }
  function rejectPendingFileRequests(value: unknown) {
    const message =
      value instanceof Error
        ? value
        : new Error(String(value || t("core.sessionFailed")));
    for (const pending of pendingRef.current.splice(0)) {
      window.clearTimeout(pending.timer);
      pending.reject(message);
    }
  }
  function updateUpload(id: string, patch: Partial<UploadItem>) {
    setUploads((items) =>
      items.map((item) => (item.id === id ? { ...item, ...patch } : item)),
    );
  }
  async function loadPath(nextPath: string, clearError = true) {
    const version = ++listGeneration.current;
    const generation = socketGenerationRef.current;
    setListing(true); setSelected([]);
    try {
      const frame = await requestFile({ action: "list", path: nextPath });
      if (generation !== socketGenerationRef.current || version !== listGeneration.current) return;
      if (!Array.isArray(frame.payload)) throw new Error(t("core.serverResponse"));
      setPath(nextPath); setEntries(frame.payload as Entry[]); setSearch(null); setPathDraft(null); if (clearError) setError("");
    } catch (value) { if (generation === socketGenerationRef.current) recordError(value); }
    finally { if (generation === socketGenerationRef.current && version === listGeneration.current) setListing(false); }
  }
  function connect() {
    if (!host.hostId || !ready || connecting) return;
    setConnecting(true);
    socketGenerationRef.current += 1;
    rejectPendingFileRequests(new Error(t("core.disconnected")));
    socketRef.current?.close();
    setError("");
    const next = new WebSocket(wsURL(v8FileURL(host.hostId, host.mode)));
    const generation = ++socketGenerationRef.current;
    socketRef.current = next;
    // The server drops a file session after 90s without inbound frames; keep
    // idle sessions (e.g. while a file is open in the editor) alive.
    let keepalive: number | undefined;
    next.onopen = () => {
      if (generation !== socketGenerationRef.current || socketRef.current !== next) return;
      keepalive = window.setInterval(() => {
        if (next.readyState === WebSocket.OPEN) next.send(JSON.stringify({ type: "ping" }));
      }, 30_000);
      setSocket(next);
      setConnecting(false);
      setFileCapabilities({});
      void requestFile({ action: "capabilities" }).then(frame => {
        if (generation === socketGenerationRef.current) setFileCapabilities(object(frame.payload));
      }).catch(() => { if (generation === socketGenerationRef.current) setFileCapabilities({}); });
      void requestFile({ action: "drives" }).then((frame) => {
        if (generation !== socketGenerationRef.current) return;
        if (!Array.isArray(frame.payload)) throw new Error(t("core.serverResponse"));
        const values = frame.payload as string[]; setRoots(values);
        // Open the first root that exists: a fresh server often has no
        // /var/www, and older Agents list roots in their configured order.
        // A link from another page (e.g. a site's config folder) opens there once.
        const linked = typeof window !== "undefined" ? new URLSearchParams(window.location.search).get("path") : null;
        if (linked && !path) {
          const url = new URL(window.location.href);
          url.searchParams.delete("path");
          window.history.replaceState(window.history.state, "", url.pathname + url.search);
          void loadPath(linked);
        } else if (path) void loadPath(path);
        else if (values.length) void (async () => {
          for (const root of values) {
            try {
              await requestFile({ action: "stat", path: root });
              if (generation === socketGenerationRef.current) void loadPath(root);
              return;
            } catch { /* try the next root */ }
          }
          if (generation === socketGenerationRef.current) void loadPath(values[0]);
        })();
        const draft = editorRef.current;
        if (draft) void requestFile({ action: "read", path: draft.path, offset: 0, length: MAX_TEXT_BYTES }).then((read) => {
          if (generation !== socketGenerationRef.current) return;
          const value = object(read.payload);
          if (textReadError(value.content, undefined, value.eof) || value.content !== draft.baseline) throw new Error(localize("重连后远端文件已变化或无法完整读取；草稿已保留，请复制草稿并重新核对，未执行覆盖", "After reconnecting, the remote file changed or could not be fully read. Your draft is kept; copy it and re-check. Nothing was overwritten"));
          setEditor((current) => current?.path === draft.path ? { ...current, generation, revision: typeof value.revision === "string" ? value.revision : undefined } : current);
        }).catch(recordError);
      }).catch(recordError);
    };
    next.onclose = () => {
      window.clearInterval(keepalive);
      if (generation !== socketGenerationRef.current || socketRef.current !== next) return;
      rejectPendingFileRequests(new Error(t("core.sessionFailed")));
      setSocket(null); setConnecting(false);
      if (socketRef.current === next) socketRef.current = null;
    };
    next.onerror = () => {
      if (generation === socketGenerationRef.current && socketRef.current === next) setError(t("core.sessionFailed"));
    };
    next.onmessage = (event) => {
      if (generation !== socketGenerationRef.current || socketRef.current !== next) return;
      try {
        const frame = object(JSON.parse(event.data));
        if (frame.type === "error") {
          if (!settleFileRequest(frame))
            setError(fileFrameError(stringValue(frame.error, t("core.operationFailed"))));
          return;
        }
        if (frame.type !== "data") return;
        const streamed = object(frame.payload);
        if (streamed.action === "download.chunk") {
          if (typeof streamed.data === "string" && downloadRef.current) {
            const chunk = fromBase64(streamed.data);
            if (downloadRef.current.bytes + chunk.byteLength > 8 * 1024 * 1024) throw new Error(localize("文件超过页面内存下载上限，请刷新大小后使用浏览器原生下载", "The file exceeds the in-page download limit; refresh its size and use the browser download"));
            const transfer = downloadRef.current;
            if (Number(streamed.sequence || 0) !== transfer.sequence || Number(streamed.offset || 0) !== transfer.bytes) throw new Error(localize("下载块顺序不一致，未确认结果", "Download chunks arrived out of order; result not confirmed"));
            transfer.sequence++; transfer.bytes += chunk.byteLength;
            transfer.chunks.push(new Blob([chunk]));
            if (!transfer.progressFrame) transfer.progressFrame = requestAnimationFrame(() => {
              transfer.progressFrame = undefined;
              if (downloadRef.current === transfer) setDownloadProgress((v) => v ? { ...v, bytes: transfer.bytes, stage: localize("正在接收", "Receiving") } : v);
            });
          }
          return;
        }
        if (settleFileRequest(frame)) return;
      } catch (value) {
        rejectPendingFileRequests(value instanceof Error ? value : new Error(t("core.serverResponse")));
        socketGenerationRef.current++; next.close(); socketRef.current = null; setSocket(null);
        recordError(value);
      }
    };
  }
  useEffect(
    () => () => {
      rejectPendingFileRequests(t("core.sessionFailed"));
      socketRef.current?.close();
    },
    [],
  );
  // Open the file session once per host as soon as it is ready; the
  // connect button stays for reconnecting after a drop.
  const autoConnectedHost = useRef("");
  useEffect(() => {
    if (!ready || !host.hostId || autoConnectedHost.current === host.hostId) return;
    autoConnectedHost.current = host.hostId;
    connect();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready, host.hostId]);
  // In the client: the file opens in a program on this computer and each save comes back here.
  async function editOnComputer(entry: Entry, choose: boolean) {
    if (!entry.path || entry.directory || !host.hostId) return;
    if (entry.size !== undefined && entry.size > MAX_TEXT_BYTES) { setError(localize("文件超过 256 KiB，不能用本机程序编辑", "The file is larger than 256 KiB and can't be edited on this computer")); return; }
    setError("");
    const problem = await editLocally(host.hostId, entry.path, entry.name || entry.path, choose);
    if (!problem) toast(localize("已在本机打开 {name}", "Opened {name} on this computer").replace("{name}", entry.name || entry.path), localize("保存后会自动传回服务器并核验", "Each save goes back to the server and is verified"));
    else setError(problem === "too large" ? localize("文件超过可编辑范围或不是完整文本", "The file is too large or isn't complete text") : localize("没能在本机打开：{p}", "Couldn't open it on this computer: {p}").replace("{p}", problem));
  }
  async function measureFolders(targets: Entry[]) {
    const folders = targets.filter((entry) => entry.directory && entry.path);
    if (!folders.length) return;
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    try {
      for (const entry of folders) {
        const payload = object((await request({ action: "dirsize", path: entry.path }, 45_000)).payload);
        setDirSizes((value) => ({ ...value, [entry.path as string]: { size: Number(payload.size) || 0, files: Number(payload.files) || 0, partial: payload.partial === true, virtual: payload.virtual === true } }));
      }
    } catch (value) {
      recordError(value);
    } finally {
      finishOperation(operation);
    }
  }
  async function openFile(entry: Entry) {
    if (!entry.path || entry.directory || operationRef.current) return;
    if (entry.size !== undefined && entry.size > MAX_TEXT_BYTES) { setError(localize("文件超过 256 KiB，请下载查看；不会打开截断编辑器", "The file is larger than 256 KiB; download it to view. A truncated editor is never opened")); return; }
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    const nextEditor = {
      path: entry.path,
      content: "",
      name: entry.name || entry.path, baseline: "", generation: socketGenerationRef.current,
    };
    editorRef.current = nextEditor;
    setEditor(nextEditor);
    try {
      const frame = await request({
        action: "read",
        path: entry.path,
        offset: 0,
        length: 256 * 1024,
      });
      const item = object(frame.payload);
      const invalid = textReadError(item.content, entry.size, item.eof);
      if (invalid) throw new Error(invalid);
      if (nextEditor.generation !== socketGenerationRef.current) return;
      const loaded = { ...nextEditor, content: item.content as string, baseline: item.content as string, revision: typeof item.revision === "string" ? item.revision : undefined };
      editorRef.current = loaded;
      setEditor(loaded);
    } catch (value) {
      if (nextEditor.generation !== socketGenerationRef.current) return;
      setEditor(null);
      editorRef.current = null;
      recordError(value);
    } finally {
      finishOperation(operation);
    }
  }
  function removeSelected() {
    const values = (search ? search.results : entries).filter(
      (entry) => entry.path && selected.includes(entry.path),
    );
    if (values.length) setPendingDelete(values);
  }
  function beginRename(entry: Entry | null, move = false) {
    if (!entry?.path) return;
    setPendingRename(entry);
    setMoveMode(move);
    setNameError("");
    setRenameName(move ? entry.path : entry.name || "");
  }
  async function confirmRename() {
    if (!pendingRename?.path || !renameName.trim() || !path) return;
    const invalid = moveMode ? (!/^(\/|[A-Za-z]:[\\/])/.test(renameName) ? localize("移动目标必须是允许根内的完整路径", "The move target must be a full path inside an allowed root") : "") : fileNameError(renameName);
    if (invalid) { setNameError(invalid); return; }
    const target = moveMode ? renameName : `${path.replace(/[\\/]$/, "")}/${renameName}`;
    if (target === pendingRename.path) { setNameError(localize("名称或路径未改变", "The name or path did not change")); return; }
    if (entries.some((e) => e.path === target)) { setNameError(localize("目标已存在；重命名或移动不会覆盖现有文件", "The target exists; rename and move never overwrite existing files")); return; }
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    try {
      // The move destination may be outside the displayed directory. Check its
      // parent through the same authorized channel rather than guessing.
      const separator = Math.max(target.lastIndexOf("/"), target.lastIndexOf("\\"));
      const parentPath = target.slice(0, separator) || "/";
      const destination = await request({ action: "list", path: parentPath });
      if (!Array.isArray(destination.payload)) throw new Error(localize("无法核对目标目录，未执行移动", "Unable to check the target directory; nothing was moved"));
      if ((destination.payload as Entry[]).some((e) => e.path === target || e.name === target.slice(separator + 1))) throw new Error(localize("目标已存在，未覆盖现有文件", "The target exists; the existing file was not overwritten"));
      await request({ action: moveMode ? "move" : "rename", path: pendingRename.path, target });
      setPendingRename(null);
      setRenameName("");
      loadPath(path);
      toast(t("core.operationSuccess"));
    } catch (value) {
      setNameError(value instanceof Error ? value.message : localize("操作失败，输入已保留", "The operation failed; your input is kept")); recordError(value);
    } finally {
      finishOperation(operation);
    }
  }
  async function confirmRemove() {
    if (!pendingDelete) return;
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    try {
      if (linuxTools && useTrash && host.hostId) {
        const response = await moveToTrash(host.hostId, pendingDelete.map((entry) => entry.path || ""));
        if (operationRef.current !== operation) return;
        const failures = new Map((response.failed || []).map((item) => [item.path, item.error]));
        const results = pendingDelete.map((item) => ({ item, success: !failures.has(item.path || ""), error: failures.get(item.path || "") }));
        setResultVerb("delete"); setDeleteResults(results.filter((item) => !item.success)); setPendingDelete(null); setSelected([]);
        void loadPath(path, false);
        if (failures.size) setError(localize("{ok} 项已移到回收站，{failed} 项失败，请查看逐项结果", "{ok} moved to the recycle bin, {failed} failed; see the per-item results", { ok: results.length - failures.size, failed: failures.size }));
        else toast(localize("已移到回收站", "Moved to the recycle bin"), localize("7 天内可以在回收站还原", "Restore them from the recycle bin within 7 days"));
        return;
      }
      const results = await runFileBatch(pendingDelete, async (entry) => {
        if (!entry.path) throw new Error(localize("文件路径缺失", "File path missing"));
        await request({ action: entry.directory ? (fileCapabilities.deleteTree === true ? "delete_tree" : "rmdir") : "delete", path: entry.path }, entry.directory ? 300_000 : undefined);
      });
      if (operationRef.current !== operation) return;
      setResultVerb("delete"); setDeleteResults(results); setPendingDelete(null); setSelected([]);
      void loadPath(path, false);
      const failed = results.filter((item) => !item.success).length;
      if (failed) setError(localize("删除完成：{ok} 项成功，{failed} 项失败，请查看逐项结果", "Delete finished: {ok} succeeded, {failed} failed; see the per-item results", { ok: results.length - failed, failed }));
      else toast(localize("所选项目已删除并返回确认结果", "The selected items were deleted and confirmed"));
    } catch (value) {
      recordError(value);
    } finally {
      finishOperation(operation);
    }
  }
  async function changePermissions() {
    if (!permissionEntry?.path || operationRef.current) return;
    if (!/^[0-7]{3}$/.test(permissionMode)) { setPermissionError(localize("请输入三位八进制权限，例如 640；不支持特殊权限位", "Enter a three-digit octal mode, e.g. 640; special bits are not supported")); return; }
    const operation = beginOperation(); if (!operation) return;
    const target = permissionEntry.path;
    setPermissionError("");
    try {
      await requestFile({ action: "chmod", path: target, mode: permissionMode }, undefined, operation);
      const readback = object((await requestFile({ action: "stat", path: target }, undefined, operation)).payload);
      if (readback.mode !== permissionMode) throw new Error(localize("权限读回不一致，不能确认修改成功", "The mode read back differs; the change cannot be confirmed"));
      setPermissionEntry(null);
      toast(localize("权限已修改并读回核验", "Permissions changed and verified"));
      void loadPath(path);
    } catch (value) { setPermissionError(value instanceof Error ? value.message : localize("权限修改失败", "Failed to change permissions")); }
    finally { finishOperation(operation); }
  }
  async function saveFile(overwrite = false) {
    if (!editor || operationRef.current) return false;
    const current = editor;
    if (current.generation !== socketGenerationRef.current) { setError(localize("连接已变化，需先重连并核对远端版本；草稿已保留", "The connection changed; reconnect and check the remote version first. Your draft is kept")); return false; }
    const bytes = new TextEncoder().encode(current.content);
    if (bytes.length >= MAX_TEXT_BYTES) { setError(localize("文本达到 256 KiB 边界，无法保证完整读回；草稿已保留", "The text reaches the 256 KiB limit and cannot be fully read back; your draft is kept")); return false; }
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    retryRef.current = null;
    try {
      const beforeWrite = object((await request({ action: "read", path: current.path, offset: 0, length: MAX_TEXT_BYTES })).payload);
      const invalid = textReadError(beforeWrite.content, undefined, beforeWrite.eof);
      if (invalid) throw new Error(invalid + localize("；草稿已保留", "; your draft is kept"));
      if (!overwrite && beforeWrite.content !== current.baseline) {
        setConflictContent(beforeWrite.content as string);
        setOverwriteNames([current.name + localize("（远端内容已改变）", " (remote content changed)")]);
        setOverwriteAction(() => () => void saveFile(true));
        return false;
      }
      if (typeof beforeWrite.revision !== "string" || (!overwrite && !current.revision)) throw new Error(localize("当前执行器未提供版本保护，请更新 Agent 后保存；草稿已保留", "This executor has no version protection; update the Agent before saving. Your draft is kept"));
      if (host.hostId && typeof beforeWrite.content === "string" && beforeWrite.content !== current.content) await keepVersion(host.hostId, current.path, beforeWrite.content);
      await request({
        action: "write",
        expectedRevision: overwrite ? beforeWrite.revision : current.revision,
        path: current.path,
        data: base64(bytes.buffer),
      });
      const verification = await request({ action: "read", path: current.path, offset: 0, length: MAX_TEXT_BYTES });
      const readback = object(verification.payload);
      if (readback.content !== current.content) throw new Error(localize("写入已返回，但内容核验不一致；草稿已保留，请重新读取确认", "The write returned but the content does not match; your draft is kept. Reload to check"));
      if (current.generation !== socketGenerationRef.current) return false;
      setEditor((value) => value && value.path === current.path ? { ...value, baseline: current.content, revision: typeof readback.revision === "string" ? readback.revision : undefined } : value);
      toast(localize("文件已保存，读回内容核验一致", "File saved and verified"));
      retryRef.current = null;
      void loadPath(path);
      return true;
    } catch (value) {
      retryRef.current = () => void saveFile();
      if (value instanceof Error && value.message.includes("FILE_CONFLICT")) {
        try {
          const latest = object((await request({ action: "read", path: current.path, offset: 0, length: MAX_TEXT_BYTES })).payload);
          if (!textReadError(latest.content, undefined, latest.eof)) setConflictContent(latest.content as string);
        } catch { setConflictContent(null); }
        setOverwriteNames([current.name + localize("（保存时远端版本发生变化，草稿已保留）", " (the remote version changed while saving; your draft is kept)")]);
        setOverwriteAction(() => () => void saveFile(true));
      }
      recordError(value);
      return false;
    } finally {
      finishOperation(operation);
    }
  }
  async function transferUpload(
    item: UploadItem,
    file: File,
    directory: string,
    owner: symbol,
  ) {
    const request = (value: Frame) => requestFile(value, undefined, owner);
    const target = `${directory.replace(/[\\/]$/, "")}/${file.name}`;
    updateUpload(item.id, {
      status: "uploading",
      uploaded: 0,
      error: undefined,
    });
    let sequence = 0;
    const startedAt = Date.now();
    try {
      await request({
        action: "upload.begin",
        path: target,
        size: file.size,
        offset: 0,
      });
      const chunkSize = 64 * 1024;
      for (let offset = 0; offset < file.size; offset += chunkSize) {
        if (uploadCancelRef.current) {
          await request({ action: "upload.cancel", path: target });
          updateUpload(item.id, { status: "cancelled" });
          return false;
        }
        const chunk = await file.slice(offset, Math.min(offset + chunkSize, file.size)).arrayBuffer();
        await request({
          action: "upload.chunk",
          path: target,
          offset,
          sequence,
          data: base64(chunk),
        });
        sequence += 1;
        const uploaded = Math.min(offset + chunk.byteLength, file.size);
        updateUpload(item.id, {
          uploaded,
          speed: uploaded / Math.max((Date.now() - startedAt) / 1000, 0.001),
        });
      }
      if (uploadCancelRef.current) {
        await request({ action: "upload.cancel", path: target });
        updateUpload(item.id, { status: "cancelled" });
        return false;
      }
      await request({
        action: "upload.finalize",
        path: target,
        size: file.size,
        sequence,
      });
      updateUpload(item.id, { status: "success", uploaded: file.size });
      return true;
    } catch (value) {
      updateUpload(item.id, {
        status: "failed",
        error: errorMessage(value, t),
      });
      return false;
    }
  }
  function upload(event: ChangeEvent<HTMLInputElement>) {
    const files = Array.from(event.target.files || []); event.target.value = "";
    startUpload(files);
  }
  const dropEnabled = Boolean(socket && path) && !busy && !listing;
  function dropFiles(event: DragEvent<HTMLDivElement>) {
    event.preventDefault();
    setDropping(false);
    if (!dropEnabled) { setError(localize("现在不能上传：等当前操作结束，或确认已连接到主机", "Cannot upload right now: wait for the current action to finish, or check the host connection")); return; }
    const items = Array.from(event.dataTransfer.items || []) as DataTransferItem[];
    if (items.some((item) => item.webkitGetAsEntry?.()?.isDirectory)) { setError(localize("暂不支持拖入文件夹，请先压缩或逐个拖入文件；没有上传任何内容", "Folders cannot be dropped yet. Compress it or drop its files; nothing was uploaded")); return; }
    startUpload(Array.from(event.dataTransfer.files));
  }
  // A path (and files to upload into it) handed over from another page, such
  // as a file dropped on a terminal or a path Ctrl+clicked in its output. A
  // path that is not a folder opens its folder with the file selected.
  const [pendingTick, setPendingTick] = useState(0);
  const pendingTriedRef = useRef<{ path: string; parent: boolean } | null>(null);
  useEffect(() => {
    const onPending = () => { pendingTriedRef.current = null; setPendingTick((value) => value + 1); };
    window.addEventListener(PENDING_FILES_EVENT, onPending);
    return () => window.removeEventListener(PENDING_FILES_EVENT, onPending);
  }, []);
  useEffect(() => {
    const waiting = host.hostId ? peekFiles(host.hostId) : null;
    // Wait for the first folder to open, or that load would replace this one.
    if (!waiting || !socket || !path || listing || busy) return;
    const wanted = waiting.path.replace(/(.)\/+$/, "$1");
    const tried = pendingTriedRef.current;
    const current = path.replace(/(.)\/+$/, "$1");
    if (current === wanted || (tried?.parent && current === parentPath(wanted))) {
      takeFiles(host.hostId);
      pendingTriedRef.current = null;
      if (current !== wanted) {
        setSelected([wanted]);
        if (waiting.files?.length) { setError(localize("{path} 不是文件夹，没有上传任何文件", "{path} is not a folder; nothing was uploaded", { path: wanted })); return; }
      }
      if (waiting.files?.length) startUpload(waiting.files);
      return;
    }
    if (!tried) {
      pendingTriedRef.current = { path: wanted, parent: false };
      void loadPath(wanted, false);
    } else if (!tried.parent) {
      pendingTriedRef.current = { path: wanted, parent: true };
      void loadPath(parentPath(wanted));
    } else {
      // Neither the path nor its folder could be opened; the error is shown.
      takeFiles(host.hostId);
      pendingTriedRef.current = null;
    }
    // startUpload and loadPath are recreated each render; the state they read is listed.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pendingTick, host.hostId, socket, listing, busy, path]);
  async function uploadLocal(root: string, entry: LocalEntry) {
    if (!dropEnabled) { setError(localize("现在不能上传：等当前操作结束，或确认已连接到主机", "Cannot upload right now: wait for the current action to finish, or check the host connection")); return; }
    try {
      startUpload([await readLocalFile(root, entry)]);
    } catch (value) {
      setError(localize("读取本机文件失败：{error}", "Could not read the local file: {error}", { error: value instanceof Error ? value.message : String(value) }));
    }
  }
  function downloadToLocal(drag: RemoteDrag, root: string, dir: string) {
    if (!host.hostId) return;
    if ((drag.size ?? 0) > 256 * 1024 * 1024) { setError(localize("{name} 超过 256 MiB，请用服务器间传输或分卷压缩后下载", "{name} is over 256 MiB; use a server transfer or split it first", { name: drag.name })); return; }
    saveWithClient(host.hostId, drag.path, drag.name, drag.size, { root, dir });
  }
  function startUpload(files: File[], copyAfter = false) {
    if (!files.length || operationRef.current) return;
    const conflicts = files.filter((f) => entries.some((e) => e.name === f.name));
    if (files.some((f) => fileNameError(f.name)) || conflicts.some((f) => entries.some((e) => e.name === f.name && e.directory))) { setError(localize("上传名称不合法或与目录冲突，请更名后重试", "An upload name is invalid or clashes with a directory; rename and retry")); return; }
    if (conflicts.length) { setOverwriteNames(conflicts.map((f) => f.name)); setOverwriteAction(() => () => void uploadFiles(files, copyAfter)); }
    else void uploadFiles(files, copyAfter);
  }
  async function uploadFiles(files: File[], copyAfter = false) {
    if (!files.length || !path || busy) return;
    const items = files.map((file, index) => ({
      id: `${Date.now()}-${index}-${file.name}`,
      name: file.name,
      size: file.size,
      uploaded: 0,
      status: "pending" as const,
    }));
    for (const item of items)
      uploadFilesRef.current.set(item.id, files[items.indexOf(item)]);
    setUploads(items);
    uploadCancelRef.current = false;
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    let succeeded = false;
    const uploadedPaths: string[] = [];
    try {
      for (const item of items) {
        if (uploadCancelRef.current) {
          updateUpload(item.id, { status: "cancelled" });
          continue;
        }
        const file = uploadFilesRef.current.get(item.id);
        if (file) {
          const complete = await transferUpload(item, file, path, operation);
          if (complete) uploadedPaths.push(`${path.replace(/[\\/]$/, "")}/${file.name}`);
          succeeded = complete || succeeded;
        }
      }
      if (succeeded) {
        if (desktopClipboard && copyAfter && fileCapabilities.clipboardFiles === true && uploadedPaths.length === files.length) {
          await request({ action: "clipboard.write", paths: uploadedPaths });
          toast(localize("文件已上传并复制，可在远程资源管理器中粘贴", "Files uploaded and copied; paste them in remote Explorer"));
        }
        toast(localize("上传完成；请查看每个文件的确认结果，失败项不会计为成功", "Upload finished; check each file's result. Failed items are not counted as uploaded"));
        void loadPath(path);
      }
    } catch (value) {
      recordError(value);
    } finally {
      finishOperation(operation);

    }
  }
  async function copyToDesktopClipboard() {
    const paths = visibleEntries.filter(entry => entry.path && selected.includes(entry.path)).map(entry => entry.path!);
    if (!paths.length || paths.length > 64) return;
    const operation = beginOperation(); if (!operation) return;
    try { await requestFile({ action: "clipboard.write", paths }, undefined, operation); toast(localize("已复制，可在远程资源管理器中粘贴", "Copied; paste in remote Explorer")); }
    catch (value) { recordError(value); }
    finally { finishOperation(operation); }
  }
  async function readDesktopClipboard() {
    const operation = beginOperation(); if (!operation) return;
    try {
      const response = await requestFile({ action: "clipboard.read" }, undefined, operation);
      const payload = object(response.payload);
      if (!Array.isArray(payload.entries)) throw new Error(t("core.serverResponse"));
      setRemoteClipboardFiles(payload.entries as Entry[]);
      if (!payload.entries.length) toast(localize("远程剪贴板没有文件", "No files in the remote clipboard"));
    } catch (value) { recordError(value); }
    finally { finishOperation(operation); }
  }
  function cancelUpload() {
    uploadCancelRef.current = true;
  }
  async function resumeServerTransfer(item: UploadItem) {
    if (!item.taskId || busy) return;
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    try {
      const response =
        item.status === "pending"
          ? await v8Api.startTransfer(item.taskId)
          : await v8Api.resumeTransfer(item.taskId);
      requireSuccess(response, t("core.operationFailed"));
      serverTransfers.reload();
    } catch (value) {
      recordError(value);
    } finally {
      finishOperation(operation);
    }
  }
  async function confirmServerCancel() {
    if (!pendingServerCancel || busy) return;
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    try {
      requireSuccess(
        await v8Api.cancelTransfer(pendingServerCancel),
        t("core.operationFailed"),
      );
      setPendingServerCancel(null);
      serverTransfers.reload();
      toast(t("core.cancelled"));
    } catch (value) {
      recordError(value);
    } finally {
      finishOperation(operation);
    }
  }
  async function retryUpload(item: UploadItem) {
    const file = uploadFilesRef.current.get(item.id);
    if (!file || busy) return;
    uploadCancelRef.current = false;
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    try {
      if (await transferUpload(item, file, path, operation)) loadPath(path);
    } finally {
      finishOperation(operation);
    }
  }
  async function download(entry: Entry) {
    if (!entry.path || operationRef.current) return;
    if (isDesktop() && (entry.size ?? 0) <= 256 * 1024 * 1024) {
      saveWithClient(host.hostId, entry.path, entry.name || "download", entry.size);
      return;
    }
    if ((entry.size ?? 0) > 256 * 1024 * 1024) {
      setError(localize("当前受控下载最多支持 256 MiB；此文件超过上限，请使用产品支持的其他传输方式。", "Managed downloads support up to 256 MiB; this file is larger. Use another supported transfer method."));
      return;
    }
    if ((entry.size ?? 0) > 8 * 1024 * 1024) {
      const anchor = document.createElement("a");
      anchor.href = `/api/v8/hosts/${encodeURIComponent(host.hostId)}/files/download?path=${encodeURIComponent(entry.path)}`;
      anchor.download = entry.name || "download";
      anchor.click();
      setDownloadProgress({ name: entry.name || "download", bytes: 0, total: entry.size, native: true, stage: localize("已请求浏览器下载；服务端先准备并校验文件，保存进度与取消请使用浏览器下载管理。失败时不会生成完整文件，不自动重试。", "Browser download requested; the server prepares and checks the file first. Use the browser's download manager for progress and cancel. A failed download never produces a complete file and is not retried.") });
      return;
    }
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    downloadRef.current = { chunks: [], name: entry.name || "download", bytes: 0, sequence: 0 };
    setDownloadProgress({ name: entry.name || "download", bytes: 0, total: entry.size, stage: localize("准备下载", "Preparing download") });
    try {
      const final = await request({ action: "download", path: entry.path, offset: 0, length: 64 * 1024, sequence: 0 }, 120_000);
      if (object(final.payload).action !== "download.finalize") throw new Error(localize("未收到下载完成事件，不能确认结果", "No completion event received; the result cannot be confirmed"));
      const result = downloadRef.current;
      if (!result) throw new Error(localize("下载连接已失效", "The download connection is gone"));
      const received = result.bytes;
      if (Number(object(final.payload).sequence || 0) !== result.sequence) throw new Error(localize("下载完成序号不一致，未生成文件", "The completion sequence does not match; no file was produced"));
      if (entry.size !== undefined && received !== entry.size) throw new Error(localize("下载字节数与已知大小不一致，未生成文件，请刷新后重试", "Downloaded bytes do not match the known size; no file was produced. Refresh and retry"));
      const anchor = document.createElement("a"); const url = URL.createObjectURL(new Blob(result.chunks));
      anchor.href = url; anchor.download = result.name; anchor.click(); window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      setDownloadProgress((v) => v ? { ...v, bytes: received, stage: localize("接收完成，已交给浏览器保存（并非内容哈希核验）", "Received and handed to the browser to save (not hash-verified)") } : v);
    } catch (value) { if (!(value instanceof Error && value.name === "AbortError")) { recordError(value); setDownloadProgress((v) => v ? { ...v, stage: localize("下载失败，可重新开始", "Download failed; you can start again") } : v); } }
    finally { if (downloadRef.current?.progressFrame) cancelAnimationFrame(downloadRef.current.progressFrame); downloadRef.current = null; finishOperation(operation); }
  }
  function cancelDownload() {
    rejectPendingFileRequests(new DOMException(localize("下载已取消", "Download cancelled"), "AbortError"));
    socketGenerationRef.current++; socketRef.current?.close(); socketRef.current = null; setSocket(null);
    downloadRef.current = null; setDownloadProgress((v) => v ? { ...v, stage: localize("已取消；重新下载会从头开始", "Cancelled; a new download starts from the beginning") } : v);
  }
  async function runSearch() {
    const query = searchDraft.trim();
    if (!query) { setSearch(null); return; }
    if (!path || operationRef.current) return;
    const operation = beginOperation(); if (!operation) return;
    setError("");
    try {
      const frame = await requestFile({ action: "search", path, target: query }, 60_000, operation);
      if (!Array.isArray(frame.payload)) throw new Error(t("core.serverResponse"));
      setSearch({ query, results: frame.payload as Entry[], base: path });
      setSelected([]);
    } catch (value) { recordError(value); }
    finally { finishOperation(operation); }
  }
  function pickClipboard(mode: "copy" | "cut") {
    const items = visibleEntries.filter((entry) => entry.path && selected.includes(entry.path));
    if (!items.length) return;
    setClipboard({ mode, items, from: path });
    toast(mode === "copy" ? localize("已复制 {n} 项，到目标目录点「粘贴」", "Copied {n} items; open the target folder and paste", { n: items.length }) : localize("已剪切 {n} 项，到目标目录点「粘贴」", "Cut {n} items; open the target folder and paste", { n: items.length }));
  }
  async function paste() {
    if (!clipboard || !path) return;
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    const directory = path.replace(/[\\/]$/, "");
    const names = new Set(entries.map((entry) => entry.name));
    setError("");
    try {
      const results = await runFileBatch(clipboard.items, async (entry) => {
        if (!entry.path || !entry.name) throw new Error(localize("文件路径缺失", "File path missing"));
        const target = `${directory}/${entry.name}`;
        if (target === entry.path) throw new Error(localize("已在当前目录", "Already in this folder"));
        if (names.has(entry.name)) throw new Error(localize("目标目录已有同名项，未覆盖", "An item with this name exists; nothing was overwritten"));
        if (clipboard.mode === "copy") {
          if (entry.directory) throw new Error(localize("目录暂不支持复制，可打包后复制", "Folders cannot be copied yet"));
          await request({ action: "copy", path: entry.path, target }, 300_000);
        } else {
          if (entry.directory && fileCapabilities.directoryMove === false) throw new Error(localize("当前连接不支持移动目录", "This connection cannot move folders"));
          await request({ action: "move", path: entry.path, target });
        }
      });
      if (operationRef.current !== operation) return;
      setResultVerb(clipboard.mode === "copy" ? "copy" : "move");
      setDeleteResults(results);
      const failed = results.filter((item) => !item.success).length;
      if (clipboard.mode === "cut" && !failed) setClipboard(null);
      void loadPath(path, false);
      if (failed) setError(localize("粘贴完成：{ok} 项成功，{failed} 项失败，请查看逐项结果", "Paste finished: {ok} succeeded, {failed} failed; see the per-item results", { ok: results.length - failed, failed }));
      else toast(clipboard.mode === "copy" ? localize("已复制到当前目录", "Copied here") : localize("已移动到当前目录", "Moved here"));
    } catch (value) {
      recordError(value);
    } finally {
      finishOperation(operation);
    }
  }
  function beginArchive() {
    const items = visibleEntries.filter((entry) => entry.path && selected.includes(entry.path));
    if (!items.length) return;
    const folder = path.replace(/[\\/]+$/, "").split(/[\\/]/).pop() || "archive";
    const base = items.length === 1 ? String(items[0].name || "archive").replace(/\.(zip|tar\.gz|tgz|tar)$/i, "") : folder;
    setArchiveError("");
    setArchiveDraft({ mode: "create", items, name: `${base}.zip`, format: "zip" });
  }
  function beginExtract(entry: Entry) {
    setArchiveError("");
    setArchiveDraft({ mode: "extract", item: entry, name: String(entry.name || "archive").replace(/\.(zip|tar\.gz|tgz|tar)$/i, "") });
  }
  async function runArchive() {
    if (!archiveDraft || !path) return;
    const name = archiveDraft.name.trim();
    const invalid = fileNameError(name);
    if (invalid) { setArchiveError(invalid); return; }
    if (archiveDraft.mode === "create" && !/\.(zip|tar\.gz|tgz)$/i.test(name)) { setArchiveError(localize("文件名需以 .zip 或 .tar.gz 结尾", "The name must end with .zip or .tar.gz")); return; }
    if (entries.some((entry) => entry.name === name)) { setArchiveError(localize("当前目录已有同名项，请换一个名称", "An item with this name exists here; choose another")); return; }
    if (archiveTask && linuxTools && host.hostId) {
      setArchiveError("");
      try {
        const format = /\.zip$/i.test(name) ? "zip" : "tar.gz";
        if (archiveDraft.mode === "create") await startArchiveTask(host.hostId, { mode: "create", dir: path, items: archiveDraft.items.map((entry) => entry.name || ""), name: name.replace(/\.(zip|tar\.gz|tgz)$/i, ""), format });
        else await startArchiveTask(host.hostId, { mode: "extract", archive: archiveDraft.item.path, target: `${path.replace(/[\\/]$/, "")}/${name}` });
        toast(localize("已在后台开始", "Started in the background"), localize("进度和结果在任务中心，可随时取消", "Follow or cancel it in the Task Center"));
        setArchiveDraft(null);
        setSelected([]);
      } catch (value) {
        setArchiveError(errorMessage(value, t));
      }
      return;
    }
    const operation = beginOperation(); if (!operation) return;
    const target = `${path.replace(/[\\/]$/, "")}/${name}`;
    setArchiveError("");
    try {
      const frame = archiveDraft.mode === "create"
        ? await requestFile({ action: "archive.create", path, paths: archiveDraft.items.map((entry) => entry.path), target }, 600_000, operation)
        : await requestFile({ action: "archive.extract", path: archiveDraft.item.path, target }, 600_000, operation);
      const result = object(frame.payload);
      const skipped = Number(result.skipped || 0);
      toast(archiveDraft.mode === "create" ? localize("压缩完成", "Archive created") : localize("解压完成", "Extracted"), localize("{files} 个文件，{dirs} 个目录，共 {size}{skipped}", "{files} files, {dirs} folders, {size}{skipped}", { files: Number(result.files || 0), dirs: Number(result.dirs || 0), size: formatBytes(Number(result.bytes || 0)), skipped: skipped ? localize("；跳过 {n} 个链接或特殊文件", "; skipped {n} links or special files", { n: skipped }) : "" }));
      setArchiveDraft(null);
      setSelected([]);
      void loadPath(path);
    } catch (value) {
      setArchiveError(archiveErrorText(value instanceof Error ? value.message : String(value)));
    } finally {
      finishOperation(operation);
    }
  }
  function goToPath(value: string) {
    const next = value.trim();
    if (!next) return;
    if (!/^(\/|[A-Za-z]:[\\/])/.test(next)) { setError(localize("请输入完整路径，例如 /var/www", "Enter a full path, e.g. /var/www")); return; }
    void loadPath(next.length > 1 ? driveRoot(next.replace(/[\\/]+$/, "")) : next);
  }
  const visibleEntries = search ? search.results : entries;
  const allSelected = visibleEntries.length > 0 && visibleEntries.every((entry) => entry.path && selected.includes(entry.path));
  const parent =
    driveRoot(path.replace(/[\\/]+$/, "").replace(/[\\/][^\\/]+$/, "")) ||
    roots[0] ||
    path;
  const classify = (entry: Entry) => {
    if (entry.directory)
      return { label: t("core.directoryType"), icon: Folder };
    const type = String(entry.type || "").toLowerCase();
    const name = String(entry.name || "").toLowerCase();
    if (type.includes("image") || /\.(png|jpe?g|gif|webp|svg|bmp)$/.test(name))
      return { label: t("core.imageType"), icon: Image };
    if (type.includes("archive") || /\.(zip|tar|gz|bz2|7z|rar)$/.test(name))
      return { label: t("core.archiveType"), icon: Archive };
    if (
      type.includes("text") ||
      /\.(txt|md|json|yaml|yml|conf|log|sh|css|js|ts|tsx|html|go)$/.test(name)
    )
      return { label: t("core.textType"), icon: File };
    return { label: t("core.otherType"), icon: File };
  };
  function createFile() { setCreation("file"); setNewName(""); setNameError(""); }
  function createDirectory() { setCreation("directory"); setNewName(""); setNameError(""); }
  async function createEntry(overwrite = false) {
    const invalid = fileNameError(newName); if (invalid) { setNameError(invalid); return; }
    const collision = entries.find((e) => e.name === newName);
    if (collision && (creation === "directory" || collision.directory)) { setNameError(localize("名称已存在，请选择其他名称", "The name exists; choose another")); return; }
    if (collision && !overwrite) { setOverwriteNames([newName]); setOverwriteAction(() => () => void createEntry(true)); return; }
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    try {
      await request(creation === "directory" ? { action: "mkdir", path: `${path.replace(/[\\/]$/, "")}/${newName}` } : { action: "write", path: `${path.replace(/[\\/]$/, "")}/${newName}`, data: base64(new ArrayBuffer(0)) });
      setCreation(null); setNewName(""); void loadPath(path); toast(localize("创建已返回确认结果", "Created and confirmed"));
    } catch (value) { setNameError(value instanceof Error ? value.message : localize("创建失败，输入已保留", "Create failed; your input is kept")); recordError(value); }
    finally { finishOperation(operation); }
  }
  const uploadItems = [...uploads, ...recoveredTransfers];
  const fileUnavailable = !socket ? localize("请先连接文件会话", "Connect a file session first") : busy ? localize("当前操作尚未完成", "The current operation has not finished") : listing ? localize("正在读取目录", "Reading directory") : undefined;
  return (
    <div
      className={cn("space-y-3", dropping && "rounded-lg outline-dashed outline-2 outline-offset-4 outline-primary")}
      data-testid="file-manager"
      onDragOver={(event) => { if (event.dataTransfer.types.includes("Files") || event.dataTransfer.types.includes(LOCAL_DRAG)) { event.preventDefault(); event.dataTransfer.dropEffect = dropEnabled ? "copy" : "none"; setDropping(true); } }}
      onDragLeave={(event) => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDropping(false); }}
      onDrop={(event) => {
        const local = event.dataTransfer.types.includes(LOCAL_DRAG) ? parseLocalDrag(event.dataTransfer.getData(LOCAL_DRAG)) : null;
        if (!local) { if (event.dataTransfer.types.includes("Files")) dropFiles(event); return; }
        event.preventDefault();
        setDropping(false);
        void uploadLocal(local.root, local.entry);
      }}
      onPaste={(event) => {
        if ((event.target as HTMLElement).closest("input,textarea,[contenteditable=true]")) return;
        const files = Array.from(event.clipboardData.files);
        if (!files.length) return;
        event.preventDefault();
        if (dropEnabled) startUpload(files);
        else setError(localize("现在不能上传：请先选择目录并等待当前操作结束", "Select a directory and wait for the current operation before uploading"));
      }}
    >
      {clipboardFiles.length > 0 && <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-primary/30 bg-primary/5 p-3 text-sm"><span>{localize("已读取 {n} 个本地文件", "{n} local files ready", { n: clipboardFiles.length })}</span><span className="flex gap-2"><Button size="sm" disabled={!dropEnabled} onClick={() => { startUpload(clipboardFiles, desktopClipboard); onClipboardFilesConsumed?.(); }}><Upload className="h-4 w-4" />{localize("上传到当前目录", "Upload here")}</Button><Button size="sm" variant="ghost" onClick={onClipboardFilesConsumed}>{localize("取消", "Cancel")}</Button></span></div>}
      {desktopClipboard && fileCapabilities.clipboardFiles === true && <div className="flex flex-wrap gap-2"><Button size="sm" variant="outline" disabled={!socket || busy || !selected.length || selected.length > 64} onClick={() => void copyToDesktopClipboard()}><Copy className="h-4 w-4" />{localize("复制到远程剪贴板", "Copy to remote clipboard")}</Button><Button size="sm" variant="outline" disabled={!socket || busy} onClick={() => void readDesktopClipboard()}><ClipboardPaste className="h-4 w-4" />{localize("读取远程剪贴板文件", "Read remote clipboard files")}</Button></div>}
      {remoteClipboardFiles.length > 0 && <div className="space-y-2 rounded-lg border p-3">{remoteClipboardFiles.map(entry => <div key={entry.path} className="flex min-w-0 items-center gap-2 text-sm"><span className="min-w-0 flex-1 truncate" title={entry.path}>{entry.name}</span><Button size="sm" variant="outline" disabled={busy || entry.directory} onClick={() => void download(entry)}><Download className="h-4 w-4" />{localize("下载", "Download")}</Button></div>)}</div>}
      {dropping && <p role="status" className="rounded-md bg-primary/10 px-3 py-1.5 text-sm text-primary">{dropEnabled ? localize("松开上传到 {path}", "Drop to upload to {path}", { path }) : localize("现在不能上传", "Cannot upload right now")}</p>}
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        {!compact && !embedded && <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("nav.files.label")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("core.filesDescription")}
          </p>
        </div>}
        <PageBarActions>
          {!preferredHostId && (
            <select
              aria-label={t("common.selectHost")}
              value={host.hostId}
              onChange={(event) => { const next = event.target.value; askLeave(() => host.setSelectedHostId(next)); }}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("common.selectHost")}</option>
              {host.hosts.data?.hosts.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name || item.address}
                </option>
              ))}
            </select>
          )}
          <Button onClick={connect} loading={connecting} loadingLabel={localize("正在连接", "Connecting")} disabled={!ready || Boolean(socket)} disabledReason={!ready ? message : socket ? localize("文件连接已建立", "File session connected") : undefined}>
            <FolderOpen className="h-4 w-4" />
            {t("core.connect")}
          </Button>
          <Button
            variant="outline"
            onClick={() => loadPath(path)}
            disabled={!socket || !path || busy || listing}
          >
            <RefreshCw className="h-4 w-4" />
            {t("core.refreshData")}
          </Button>
        </PageBarActions>
      </div>
      {!ready && (
        <HostAvailabilityNotice
          state={host.availabilityState}
          message={message || t("core.offlineHint")}
        />
      )}
      {error && (
        <ErrorNotice
          error={new Error(error)}
          onRetry={retryRef.current || undefined}
        />
      )}
      {uploadItems.length > 0 && (
        <Card>
          <CardHeader>
            <div className="flex items-center justify-between gap-3">
              <div>
                <CardTitle>{t("core.uploadProgress")}</CardTitle>
                <CardDescription>
                  {t("core.uploadAckDescription")}
                </CardDescription>
              </div>
              <Button
                size="sm"
                variant="outline"
                onClick={cancelUpload}
                disabled={!busy}
              >
                {t("core.cancelUpload")}
              </Button>
            </div>
          </CardHeader>
          <CardContent className="space-y-3">
              {uploadItems.map((item) => (
              <div key={item.id} className="space-y-1">
                <div className="flex items-center justify-between gap-3 text-sm">
                  <span className="truncate" title={item.name}>{item.name}</span>
                  <span className="text-muted-foreground">
                    {item.status === "failed"
                      ? item.error
                      : item.status === "success"
                        ? t("core.uploaded")
                        : item.status === "cancelled"
                          ? t("core.cancelled")
                          : item.status === "paused"
                            ? t("status.paused")
                            : item.status === "uploading"
                              ? item.size ? String(
                                  item.size
                                    ? Math.round(
                                        (item.uploaded / item.size) * 100,
                                      )
                                    : 0,
                                ) + "%" : localize("已传 {size}", "{size} sent", { size: formatBytes(item.uploaded) })
                              : t("status.pending")}
                  </span>
                </div>
                <div className="text-xs text-muted-foreground">
                  {formatBytes(item.uploaded)} /{" "}
                  {formatBytes(item.size)} ·{" "}
                  {item.speed ? formatRate(item.speed) : "—"}
                </div>
                  <div className="flex flex-wrap gap-2">
                    {item.taskId && <a className="text-xs text-primary underline" href={`/app/tasks?taskId=${encodeURIComponent(item.taskId)}`}>{localize("查看已接受任务", "View the accepted task")}</a>}
                    {item.source === "server" &&
                      (item.status === "pending" ||
                        item.status === "paused") && (
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => void resumeServerTransfer(item)}
                          disabled={busy}
                        >
                          {localize("按任务能力恢复", "Resume (task supports it)")}
                        </Button>
                      )}
                    {item.source === "server" &&
                      (item.status === "pending" ||
                        item.status === "uploading" ||
                        item.status === "paused") && (
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() =>
                            setPendingServerCancel(item.taskId || null)
                          }
                          disabled={busy || !item.taskId}
                        >
                          {t("common.cancel")}
                        </Button>
                      )}
                    {item.source !== "server" && item.status === "failed" && (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => void retryUpload(item)}
                        disabled={busy}
                      >
                        {localize("重新开始（从头上传）", "Restart (upload from the beginning)")}
                      </Button>
                    )}
                  </div>
                <div className="h-2 overflow-hidden rounded bg-muted">
                  <div
                    className={`h-full transition-all ${item.status === "failed" ? "bg-destructive" : item.status === "cancelled" ? "bg-amber-500" : "bg-primary"}`}
                    style={{
                      width: `${item.size > 0 ? Math.min(100, (item.uploaded / item.size) * 100) : 0}%`,
                    }}
                  />
                </div>
              </div>
            ))}
          </CardContent>
        </Card>
      )}
      <div className={localOpen ? "grid items-start gap-3 lg:grid-cols-[minmax(16rem,22rem)_minmax(0,1fr)]" : undefined}>
      {localOpen && <LocalPane onUpload={(root, entry) => void uploadLocal(root, entry)} onDownload={downloadToLocal} uploadDisabled={dropEnabled ? undefined : fileUnavailable} />}
      <Card className="min-w-0">
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <CardTitle>{t("core.filePath")}</CardTitle>
              <CardDescription>
                {path || (socket ? localize("正在读取…", "Reading…") : t("core.disconnected"))}
              </CardDescription>
            </div>
            <span className="flex items-center gap-2">
              {isDesktop() && <Button size="sm" variant={localOpen ? "secondary" : "outline"} aria-pressed={localOpen} onClick={toggleLocal} title={localize("在左侧显示本机文件夹，可拖拽互传", "Show a local folder on the left, to drag files both ways")}><HardDrive className="h-4 w-4" />{localize("本机", "Local")}</Button>}
              <Badge data-testid="files-connection-status" variant={socket ? "success" : "secondary"}>
                {socket ? t("core.connected") : t("core.disconnected")}
              </Badge>
            </span>
          </div>
        </CardHeader>
        <CardContent>
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <form className="flex min-w-0 flex-1 basis-72 items-center gap-1" onSubmit={(event) => { event.preventDefault(); goToPath(pathDraft ?? path); }}>
              <input aria-label={localize("当前路径", "Current path")} value={pathDraft ?? path} onChange={(event) => setPathDraft(event.target.value)} onBlur={() => { if (pathDraft === path) setPathDraft(null); }} disabled={!socket} placeholder="/var/www" spellCheck={false} className="h-9 min-w-0 flex-1 rounded-lg border bg-background px-3 font-mono text-sm" />
              <Button type="submit" size="sm" variant="outline" disabled={!socket || listing || pathDraft === null || pathDraft === path}>{localize("前往", "Go")}</Button>
              <Button type="button" size="sm" variant="ghost" aria-label={localize("刷新", "Refresh")} onClick={() => path && void loadPath(path)} disabled={!socket || !path || listing}><RefreshCw className={`h-4 w-4 ${listing ? "animate-spin" : ""}`} /></Button>
            </form>
            <form className="flex items-center gap-1" onSubmit={(event) => { event.preventDefault(); void runSearch(); }}>
              <input aria-label={localize("搜索文件名", "Search file names")} value={searchDraft} onChange={(event) => { setSearchDraft(event.target.value); if (!event.target.value) setSearch(null); }} disabled={!socket || !path} placeholder={localize("搜索文件名", "Search names")} className="h-9 w-40 rounded-lg border bg-background px-3 text-sm" />
              <Button type="submit" size="sm" variant="outline" disabled={!socket || !path || busy || !searchDraft.trim()}><Search className="h-4 w-4" />{localize("搜索", "Search")}</Button>
            </form>
          </div>
          {socket && host.hostId && <FavouriteFolders folders={favourites} current={path} disabled={listing || busy} onOpen={(folder) => askLeave(() => void loadPath(folder))} onToggle={() => setFavourites(toggleFavourite(host.hostId as string, path))} />}
          {roots.length > 1 && <div className="mb-3 flex flex-wrap gap-1 text-xs">{roots.map((root) => <button key={root} type="button" disabled={!socket || listing} onClick={() => void loadPath(root)} className={`rounded-md border px-2 py-1 font-mono ${path === root ? "border-primary bg-primary/10" : "text-muted-foreground hover:bg-muted"}`}>{root}</button>)}</div>}
          {search && <div className="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-lg border bg-muted/40 px-3 py-2 text-sm"><span>{localize("在 {base} 中搜索「{q}」：找到 {n} 项{more}", "Search for \"{q}\" in {base}: {n} found{more}", { base: search.base, q: search.query, n: search.results.length, more: search.results.length >= 200 ? localize("（只显示前 200 项）", " (first 200 shown)") : "" })}</span><Button size="sm" variant="ghost" onClick={() => { setSearch(null); setSearchDraft(""); setSelected([]); }}><X className="h-4 w-4" />{localize("退出搜索", "Close search")}</Button></div>}
          {clipboard && <div className="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-primary/30 bg-primary/5 px-3 py-2 text-sm"><span>{clipboard.mode === "copy" ? localize("已复制 {n} 项（来自 {from}）", "{n} items copied (from {from})", { n: clipboard.items.length, from: clipboard.from }) : localize("已剪切 {n} 项（来自 {from}）", "{n} items cut (from {from})", { n: clipboard.items.length, from: clipboard.from })}</span><span className="flex gap-1"><Button size="sm" onClick={() => void paste()} disabled={!socket || busy || listing || Boolean(search) || path === clipboard.from}><ClipboardPaste className="h-4 w-4" />{localize("粘贴到当前目录", "Paste here")}</Button><Button size="sm" variant="ghost" onClick={() => setClipboard(null)}>{localize("清空", "Clear")}</Button></span></div>}
          <div className="mb-4 flex flex-wrap gap-2">
            <Button
              size="sm"
              variant="outline"
              onClick={() => loadPath(parent)}
              disabled={!socket || !path || parent === path || busy || listing} disabledReason={fileUnavailable || (parent === path ? localize("已在允许访问的根目录", "Already at an allowed root") : undefined)}
            >
              <CornerLeftUp className="h-4 w-4" />
              {t("core.up")}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={createDirectory}
              disabled={!socket || !path || busy || listing} disabledReason={fileUnavailable}
            >
              <Plus className="h-4 w-4" />
              {t("core.newFolder")}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={createFile}
              disabled={!socket || !path || busy || listing} disabledReason={fileUnavailable}
            >
              <File className="h-4 w-4" />
              {t("core.newFile")}
            </Button>
            <Button size="sm" variant="outline" onClick={() => uploadInputRef.current?.click()} disabled={!socket || busy || listing} disabledReason={fileUnavailable}><Upload className="h-4 w-4" />{t("core.upload")}</Button>
            <input ref={uploadInputRef} type="file" aria-label={localize("上传文件", "Upload files")} multiple className="hidden" onChange={upload} disabled={!socket || busy || listing} />
            <Button
              size="sm"
              variant="outline"
              onClick={() =>
                selected.length === 1 &&
                beginRename(
                  entries.find(
                    (entry) => (entry.path || entry.name || "") === selected[0],
                  ) || null,
                )
              }
              disabled={
                !selected.length || selected.length !== 1 || !socket || busy
              }
            >
              <Pencil className="h-4 w-4" />
              {t("core.rename")}
            </Button>
            <Button size="sm" variant="outline" onClick={beginArchive} disabled={!selected.length || !socket || busy || fileCapabilities.archive !== true} disabledReason={fileCapabilities.archive !== true ? localize("当前执行器版本不支持压缩，请升级 Agent", "This executor cannot create archives; upgrade the Agent") : undefined}><FileArchive className="h-4 w-4" />{localize("压缩", "Compress")}</Button>
            <Button size="sm" variant="outline" onClick={() => pickClipboard("copy")} disabled={!selected.length || !socket || busy}><Copy className="h-4 w-4" />{localize("复制", "Copy")}</Button>
            {fileCapabilities.dirSize === true && <Button size="sm" variant="outline" onClick={() => void measureFolders(visibleEntries)} disabled={!socket || busy || listing || !visibleEntries.some((entry) => entry.directory)} title={localize("逐个统计当前列表里文件夹的大小", "Count the size of each folder in this list")}><HardDrive className="h-4 w-4" />{localize("计算文件夹大小", "Folder sizes")}</Button>}
            <Button size="sm" variant="outline" onClick={() => pickClipboard("cut")} disabled={!selected.length || !socket || busy || fileCapabilities.noReplaceMove !== true} disabledReason={fileCapabilities.noReplaceMove !== true ? localize("当前执行器未声明目标不覆盖能力", "This executor does not declare no-overwrite moves") : undefined}><Scissors className="h-4 w-4" />{localize("剪切", "Cut")}</Button>
            {linuxTools && <Button size="sm" variant="outline" onClick={() => setBulkPermissions([...selected])} disabled={!selected.length || busy}><KeyRound className="h-4 w-4" />{localize("权限/所有者", "Mode/owner")}</Button>}
            {(host.hosts.data?.hosts.length || 0) > 1 && <Button size="sm" variant="outline" onClick={() => setSendPaths(visibleEntries.filter((entry) => entry.path && !entry.directory && selected.includes(entry.path)).map((entry) => entry.path as string))} disabled={busy || !visibleEntries.some((entry) => entry.path && !entry.directory && selected.includes(entry.path))} disabledReason={localize("选择要发送的文件（不含文件夹）", "Select files to send (not folders)")}><Send className="h-4 w-4" />{localize("发送到其他主机", "Send to host")}</Button>}
            {linuxTools && <Button size="sm" variant="outline" onClick={() => setGrepOpen(true)} disabled={!socket}><TextSearch className="h-4 w-4" />{localize("搜索内容", "Search contents")}</Button>}
            {host.hostId && isLinuxHost(host.host?.os) && <Button size="sm" variant="outline" onClick={() => setTrashOpen(true)}><Recycle className="h-4 w-4" />{localize("回收站", "Recycle bin")}</Button>}
            <Button
              size="sm"
              variant="destructive"
              onClick={removeSelected}
              disabled={!selected.length || !socket || busy}
            >
              <Trash2 className="h-4 w-4" />
              {t("core.batchDelete", { count: selected.length })}
            </Button>
          </div>
          {listing ? (
            <div className="flex justify-center py-12">
              <Loader2 className="h-5 w-5 animate-spin" />
            </div>
          ) : visibleEntries.length ? (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-10"><input type="checkbox" aria-label={localize("全选", "Select all")} checked={allSelected} onChange={() => setSelected(allSelected ? [] : visibleEntries.map((entry) => entry.path || entry.name || "").filter(Boolean))} /></TableHead>
                  <TableHead className="min-w-[12rem]">{t("core.name")}</TableHead>
                  <TableHead className="whitespace-nowrap">{t("core.type")}</TableHead>
                  <TableHead className="whitespace-nowrap">{t("core.size")}</TableHead>
                  <TableHead className="whitespace-nowrap">{t("core.permissions")}</TableHead>
                  <TableHead className="whitespace-nowrap">{t("core.modifiedAt")}</TableHead>
                  <TableHead className="text-right">
                    {t("core.actions")}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {visibleEntries.map((entry) => {
                  const key = entry.path || entry.name || "";
                  const checked = selected.includes(key);
                  const kind = classify(entry);
                  const KindIcon = kind.icon;
                  return (
                    <TableRow
                      key={key}
                      draggable={isDesktop() && !entry.directory && Boolean(entry.path)}
                      onDragStart={(event) => {
                        // Every selected file goes along when a selected one is dragged.
                        const group = checked ? visibleEntries.filter((item) => !item.directory && item.path && selected.includes(item.path)) : [entry];
                        const payload: RemoteDrag[] = group.map((item) => ({ path: item.path as string, name: item.name || "download", size: item.size }));
                        event.dataTransfer.setData(REMOTE_DRAG, JSON.stringify(payload));
                        // Dropped on the desktop or in Explorer, one file downloads there.
                        if (payload.length === 1 && host.hostId && (payload[0].size ?? 0) <= 256 * 1024 * 1024) {
                          const url = `${window.location.origin}/api/v8/hosts/${encodeURIComponent(host.hostId)}/files/download?path=${encodeURIComponent(payload[0].path)}`;
                          event.dataTransfer.setData("DownloadURL", `application/octet-stream:${payload[0].name.replace(/:/g, "_")}:${url}`);
                        }
                        event.dataTransfer.effectAllowed = "copy";
                      }}
                      onContextMenu={(event) => {
                        const idle = !busy && !listing;
                        const canMove = fileCapabilities.noReplaceMove === true && !(entry.directory && fileCapabilities.directoryMove === false);
                        openContextMenu(event, [
                          entry.directory
                            ? { label: localize("打开", "Open"), icon: <FolderOpen className="h-4 w-4" />, disabled: !idle, onSelect: () => loadPath(entry.path || "") }
                            : { label: t("core.edit"), icon: <Pencil className="h-4 w-4" />, disabled: !idle, onSelect: () => void openFile(entry) },
                          !entry.directory ? { label: t("core.download"), icon: <Download className="h-4 w-4" />, disabled: !idle, onSelect: () => download(entry) } : null,
                          isDesktop() && !entry.directory && (entry.size === undefined || entry.size <= MAX_TEXT_BYTES) ? { label: localize("用本机程序打开", "Open on this computer"), icon: <MonitorUp className="h-4 w-4" />, disabled: !idle, onSelect: () => void editOnComputer(entry, false) } : null,
                          "separator",
                          { label: t("core.rename"), disabled: !idle || !canMove, onSelect: () => beginRename(entry) },
                          { label: localize("移动到…", "Move to…"), disabled: !idle || !canMove, onSelect: () => beginRename(entry, true) },
                          { label: localize("修改权限", "Permissions"), disabled: busy || fileCapabilities.chmod !== true, onSelect: () => { setPermissionEntry(entry); setPermissionMode(entry.mode || ""); setPermissionError(""); } },
                          { label: localize("删除", "Delete"), destructive: true, disabled: !idle || !entry.path, onSelect: () => setPendingDelete([entry]) },
                          "separator",
                          copyItem(localize("复制路径", "Copy path"), entry.path),
                          copyItem(localize("复制名称", "Copy name"), entry.name),
                        ], entry.name);
                      }}
                    >
                      <TableCell>
                        <input
                          type="checkbox"
                          aria-label={localize("选择 {name}", "Select {name}", { name: entry.name || entry.path || "" })}
                          checked={checked}
                          onChange={() =>
                            setSelected((values) =>
                              checked
                                ? values.filter((value) => value !== key)
                                : [...values, key],
                            )
                          }
                        />
                      </TableCell>
                      <TableCell>
                        <button
                          type="button"
                          className="flex max-w-[24rem] items-center gap-2 break-all text-left font-medium"
                          disabled={busy || listing}
                          onClick={() =>
                            entry.directory
                              ? loadPath(entry.path || "")
                              : void openFile(entry)
                          }
                        >
                          <KindIcon
                            className={`h-4 w-4 ${entry.directory ? "text-primary" : ""}`}
                          />
                          {entry.name}
                        </button>
                        {search && <p className="mt-0.5 break-all pl-6 font-mono text-xs text-muted-foreground">{entry.path}</p>}
                      </TableCell>
                      <TableCell className="whitespace-nowrap">{kind.label}</TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums">
                        {!entry.directory ? formatBytes(entry.size)
                          : entry.path && dirSizes[entry.path]?.virtual ? <span className="text-muted-foreground" title={localize("内核生成的虚拟文件系统，不占磁盘空间", "A virtual file system made by the kernel; it takes no disk space")}>{localize("虚拟", "Virtual")}</span>
                          : entry.path && dirSizes[entry.path] ? <span title={localize("{n} 个文件{more}", "{n} files{more}", { n: dirSizes[entry.path].files, more: dirSizes[entry.path].partial ? localize("（未数完）", " (count stopped early)") : "" })}>{dirSizes[entry.path].partial ? "≥ " : ""}{formatBytes(dirSizes[entry.path].size)}</span>
                          : fileCapabilities.dirSize === true ? <button type="button" className="text-primary hover:underline disabled:text-muted-foreground disabled:no-underline" disabled={busy || listing} title={localize("统计这个文件夹的总大小", "Count this folder's total size")} onClick={() => void measureFolders([entry])}>{localize("计算", "Calculate")}</button>
                          : "—"}
                      </TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums text-muted-foreground">
                        <span title={!entry.permissions && !entry.mode ? localize("当前传输未提供权限元数据；不是默认开放权限", "This transport provides no permission metadata; it does not mean the file is open") : undefined}>{stringValue(entry.permissions || entry.mode)}</span>
                      </TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums">{formatTimestamp(entry.modifiedAt)}</TableCell>
                      <TableCell>
                        <div className="file-row-actions flex justify-end gap-0.5 whitespace-nowrap">
                          <Button
                            size="sm"
                            variant="ghost"
                            disabled={busy || listing || fileCapabilities.noReplaceMove !== true || (Boolean(entry.directory) && fileCapabilities.directoryMove === false)}
                            disabledReason={fileCapabilities.noReplaceMove !== true ? localize("当前执行器未声明目标不覆盖能力", "This executor does not declare no-overwrite moves") : entry.directory && fileCapabilities.directoryMove === false ? localize("当前 SFTP 不支持安全目录移动", "This SFTP server does not support safe directory moves") : undefined}
                            onClick={() => beginRename(entry)}
                          >
                            <Pencil className="h-4 w-4" />
                            {t("core.rename")}
                          </Button>
                          <Button size="sm" variant="ghost" disabled={busy || fileCapabilities.noReplaceMove !== true || (Boolean(entry.directory) && fileCapabilities.directoryMove === false)} disabledReason={fileCapabilities.noReplaceMove !== true ? localize("当前执行器未声明目标不覆盖能力", "This executor does not declare no-overwrite moves") : entry.directory && fileCapabilities.directoryMove === false ? localize("当前 SFTP 不支持安全目录移动", "This SFTP server does not support safe directory moves") : undefined} onClick={() => beginRename(entry, true)}>{localize("移动", "Move")}</Button>
                          <Button size="sm" variant="ghost" disabled={busy || fileCapabilities.chmod !== true} disabledReason={fileCapabilities.chmod !== true ? localize("当前执行器未声明权限修改能力；请检查版本或平台支持", "This executor does not declare permission changes; check its version or platform") : undefined} onClick={() => { setPermissionEntry(entry); setPermissionMode(entry.mode || ""); setPermissionError(""); }}>{localize("权限", "Permissions")}</Button>
                          {!entry.directory && /\.(zip|tar\.gz|tgz|tar)$/i.test(entry.name || "") && fileCapabilities.archive === true && <Button size="sm" variant="ghost" disabled={busy || listing || Boolean(search)} onClick={() => beginExtract(entry)}><FolderInput className="h-4 w-4" />{localize("解压", "Extract")}</Button>}
                          {/* A folder can't be edited or downloaded whole, so it doesn't offer to. */}
                          {!entry.directory && <Button
                            size="sm"
                            variant="ghost"
                            disabled={busy || listing}
                            disabledReason={busy ? localize("当前操作尚未完成", "The current operation has not finished") : undefined}
                            onClick={() => void openFile(entry)}
                          >
                            {t("core.edit")}
                          </Button>}
                          {isDesktop() && !entry.directory && (entry.size === undefined || entry.size <= MAX_TEXT_BYTES) && <>
                            <Button size="sm" variant="ghost" disabled={busy || listing} title={localize("用本机默认程序打开，保存后自动传回", "Open with this computer's default program; saves come back automatically")} onClick={() => void editOnComputer(entry, false)}><MonitorUp className="h-4 w-4" />{localize("本机编辑", "Edit locally")}</Button>
                            <Button size="sm" variant="ghost" disabled={busy || listing} title={localize("选择程序打开…", "Choose a program…")} aria-label={localize("选择程序打开", "Choose a program")} onClick={() => void editOnComputer(entry, true)}>…</Button>
                          </>}
                          {!entry.directory && <Button
                            size="sm"
                            variant="ghost"
                            disabled={busy || listing}
                            disabledReason={busy ? localize("当前操作尚未完成", "The current operation has not finished") : undefined}
                            onClick={() => download(entry)}
                          >
                            <Download className="h-4 w-4" />
                            {t("core.download")}
                          </Button>}
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          ) : (
            <p className="py-12 text-center text-sm text-muted-foreground">
              {search ? localize("没有找到名称包含「{q}」的文件", "No names contain \"{q}\"", { q: search.query }) : path ? t("core.emptyDirectory") : t("core.connect")}
            </p>
          )}
        </CardContent>
      </Card>
      </div>
      <p className="text-xs text-muted-foreground">{localize("文本编辑支持完整 UTF-8 文件（小于 256 KiB）；", "Text editing supports complete UTF-8 files (under 256 KiB); ")}{fileCapabilities.chmod === true ? localize("支持所选对象的三位普通权限修改，不递归、不改变所有权或特殊权限位。", "three-digit permission changes are supported for the selected item, without recursion, ownership or special bits.") : fileCapabilities.chmod === false ? localize("当前连接不支持受控权限修改。", "this connection does not support permission changes.") : localize("权限修改能力尚未确认。", "permission change support is not confirmed yet.")}{localize("重命名仅改同目录名称，移动使用完整目标路径；不会覆盖现有目标。下载上限为 256 MiB。", "Rename changes the name in place; move takes a full target path. Existing targets are never overwritten. Downloads are limited to 256 MiB.")}</p>
      {busy && <p role="status" aria-live="polite" className="text-sm text-muted-foreground">{localize("正在执行并等待真实响应…", "Running and waiting for the actual response…")}</p>}
      <ClientDownloads />
      {downloadProgress && <section className="rounded-lg border p-3 text-sm" role="status"><p>{downloadProgress.name} · {downloadProgress.stage}</p>{!downloadProgress.native && <p>{formatBytes(downloadProgress.bytes)}{downloadProgress.total !== undefined ? ` / ${formatBytes(downloadProgress.total)}` : localize("（总大小未知）", " (total size unknown)")}</p>}{downloadRef.current && <Button size="sm" variant="outline" onClick={cancelDownload}>{localize("取消下载", "Cancel download")}</Button>}</section>}
      {deleteResults.length > 0 && <section className="rounded-lg border p-3" aria-label={localize("逐项操作结果", "Per-item results")}><div className="mb-1 flex items-center justify-between text-xs text-muted-foreground"><span>{localize("逐项结果", "Per-item results")}</span><button type="button" className="hover:text-foreground" onClick={() => setDeleteResults([])}>{localize("关闭", "Close")}</button></div>{deleteResults.map((result, index) => <p key={index} className={result.success ? "text-sm" : "text-sm text-destructive"}>{result.item.name}：{result.success ? (resultVerb === "copy" ? localize("已复制", "Copied") : resultVerb === "move" ? localize("已移动", "Moved") : localize("已删除", "Deleted")) : localize("失败 · {error}", "Failed · {error}", { error: String(result.error) })}</p>)}</section>}
      <Dialog open={Boolean(creation)} onOpenChange={(open) => { if (!open && !busy) setCreation(null); }}><DialogContent><DialogHeader><DialogTitle>{creation === "directory" ? localize("新建目录", "New folder") : localize("新建文件", "New file")}</DialogTitle><DialogDescription>{localize("在当前目录创建，名称不能包含路径分隔符。", "Created in the current directory; the name cannot contain path separators.")}</DialogDescription></DialogHeader><input aria-label={localize("新建名称", "New name")} autoFocus value={newName} onChange={(event) => { setNewName(event.target.value); setNameError(""); }} aria-invalid={Boolean(nameError)} aria-describedby="file-name-error" className="h-10 rounded-md border bg-background px-3" onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); void createEntry(); } }} /><p id="file-name-error" role="alert" className="text-sm text-destructive">{nameError}</p><DialogFooter><Button variant="outline" disabled={busy} onClick={() => setCreation(null)}>{localize("取消", "Cancel")}</Button><Button loading={busy} loadingLabel={localize("正在创建", "Creating")} onClick={() => void createEntry()}>{localize("创建", "Create")}</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(overwriteAction)} onOpenChange={(open) => { if (!open) setOverwriteAction(null); }}><DialogContent><DialogHeader><DialogTitle>{localize("确认覆盖已有文件", "Overwrite existing files?")}</DialogTitle><DialogDescription>{localize("以下文件内容将被替换，不能用此操作覆盖目录。", "These files will be replaced. Directories cannot be overwritten this way.")}</DialogDescription></DialogHeader><DialogBody>{overwriteNames.map((name) => <p className="break-all" key={name}>{name}</p>)}{conflictContent !== null && editor && <details><summary>{localize("比较远端内容与当前草稿", "Compare the remote content with your draft")}</summary><p>{localize("远端内容", "Remote content")}</p><pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all">{conflictContent}</pre><p>{localize("当前草稿", "Your draft")}</p><pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all">{editor.content}</pre><p>{localize("版本检查仅协调本执行器内的操作，不能阻止外部程序并发写入。确认覆盖时仍会校验刚读取的版本。", "Version checks only coordinate operations through this executor and cannot stop other programs writing at the same time. Overwriting still checks the version just read.")}</p></details>}</DialogBody><DialogFooter><Button variant="outline" onClick={() => { setOverwriteAction(null); setConflictContent(null); }}>{localize("保留原文件", "Keep the original")}</Button><Button variant="destructive" onClick={() => { const action = overwriteAction; setOverwriteAction(null); action?.(); }}>{localize("确认覆盖", "Overwrite")}</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(permissionEntry)} onOpenChange={(open) => { if (!busy && !open) setPermissionEntry(null); }}><DialogContent><DialogHeader><DialogTitle>{localize("修改所选对象权限", "Change permissions")}</DialogTitle><DialogDescription>{localize("仅此文件或目录，不递归。不修改所有者及 setuid、setgid、sticky 位；使用当前连接账号权限。", "Only this file or directory, not recursive. Owner and setuid/setgid/sticky bits are unchanged; runs as the connected account.")}</DialogDescription></DialogHeader><DialogBody><p className="break-all">{permissionEntry?.path}</p><p>{localize("当前权限：", "Current mode: ")}{permissionEntry?.mode || localize("未知", "unknown")}</p><label htmlFor="file-permission-mode">{localize("普通权限（000–777）", "Mode (000–777)")}</label><input className="w-full rounded-md border bg-background px-3 py-2 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary" id="file-permission-mode" value={permissionMode} onChange={event => setPermissionMode(event.target.value)} maxLength={3} inputMode="numeric" aria-invalid={Boolean(permissionError)} />{permissionError && <p role="alert" className="text-destructive">{permissionError}</p>}</DialogBody><DialogFooter><Button variant="outline" disabled={busy} onClick={() => setPermissionEntry(null)}>{localize("取消", "Cancel")}</Button><Button loading={busy} disabled={busy || fileCapabilities.chmod !== true} onClick={() => void changePermissions()}>{localize("修改并核验", "Change and verify")}</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(leaveAction)} onOpenChange={(open) => { if (!open) setLeaveAction(null); }}><DialogContent onCloseAutoFocus={(event) => { if (editorRef.current) { event.preventDefault(); editorInputRef.current?.focus(); } }}><DialogHeader><DialogTitle>{busy ? localize("操作尚未完成", "Operation in progress") : localize("文件有未保存修改", "Unsaved changes")}</DialogTitle><DialogDescription>{busy ? localize("请等待当前操作返回。保存或上传进行中不能无提示离开。", "Wait for the current operation to return. You cannot leave silently while saving or uploading.") : localize("草稿仅保留在当前会话内，不会写入本地存储。", "Drafts live only in this session and are never written to local storage.")}</DialogDescription></DialogHeader><DialogFooter><Button variant="outline" onClick={() => setLeaveAction(null)}>{localize("继续编辑", "Keep editing")}</Button><Button variant="destructive" disabled={busy} disabledReason={busy ? localize("请等待操作完成", "Wait for the operation to finish") : undefined} onClick={() => { const action = leaveAction; setLeaveAction(null); editorRef.current = null; setEditor(null); action?.(); }}>{localize("放弃并离开", "Discard and leave")}</Button><Button disabled={busy || !editor || !socket} loading={busy} loadingLabel={localize("等待操作完成", "Waiting for the operation")} onClick={async () => { if (await saveFile()) { const action = leaveAction; setLeaveAction(null); editorRef.current = null; setEditor(null); action?.(); } }}>{localize("保存后离开", "Save and leave")}</Button></DialogFooter></DialogContent></Dialog>
      <Dialog
        open={Boolean(editor)}
        onOpenChange={(open) => !open && closeEditor()}
      >
        <DialogContent className="flex h-[min(44rem,calc(var(--panel-viewport-height,100dvh)-2rem))] max-w-3xl flex-col overflow-hidden" data-testid="file-editor">
          <DialogHeader>
            <DialogTitle>
              {t("core.editorTitle", { name: editor?.name || "" })}
            </DialogTitle>
            <DialogDescription>{t("core.editorDescription")}</DialogDescription>
          </DialogHeader>
          <DialogBody>
          <Textarea
            ref={editorInputRef}
            disabled={busy}
            aria-label={localize("文件内容", "File content")}
            onKeyDown={(event) => { if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") { event.preventDefault(); event.stopPropagation(); void saveFile(); } }}
            value={editor?.content || ""}
            onChange={(event) =>
              setEditor((value) =>
                value ? { ...value, content: event.target.value } : value,
              )
            }
            className="h-full min-h-40 resize-none font-mono text-xs"
          />
          </DialogBody>
          {error && <p role="alert" className="shrink-0 text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <span className="mr-auto text-xs text-muted-foreground" role="status">{busy ? localize("正在保存或读取，请稍候", "Saving or reading, please wait") : dirty ? localize("有未保存修改", "Unsaved changes") : localize("内容与已保存版本一致", "Matches the saved version")}</span>
            {editor && (
              <AskAIButton
                hostId={host.hostId || undefined}
                // The editor is modal; hand the text over, then leave it (unsaved changes still ask first).
                prompt={() => { const prompt = askPrompts.file(editor.path, editor.content); window.setTimeout(closeEditor, 0); return prompt; }}
              />
            )}
            {editor && host.hostId && <Button variant="outline" onClick={() => setVersionsOpen(true)} disabled={busy}><History className="h-4 w-4" />{localize("历史版本", "History")}</Button>}
            <Button variant="outline" onClick={closeEditor}>
              {t("common.cancel")}
            </Button>
            {!socket && <Button variant="outline" onClick={connect} loading={connecting} loadingLabel={localize("正在重新连接", "Reconnecting")} disabled={!ready}>{localize("重新连接并核对文件", "Reconnect and check the file")}</Button>}
            <Button onClick={() => void saveFile()} loading={busy} loadingLabel={localize("正在核验保存", "Saving and verifying")} disabled={!dirty || !socket} disabledReason={!dirty ? localize("内容未改变", "No changes") : !socket ? localize("连接已断开，请重新连接后核对文件", "Disconnected; reconnect and check the file") : undefined}>
              {t("core.save")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(pendingRename)}
        onOpenChange={(open) => !open && !busy && setPendingRename(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{moveMode ? localize("移动到指定路径", "Move to path") : t("core.renameFile")}</DialogTitle>
            <DialogDescription>{t("core.renameDescription")}</DialogDescription>
          </DialogHeader>
          <input
            aria-label={moveMode ? localize("移动目标完整路径", "Full target path") : localize("新名称", "New name")}
            aria-invalid={Boolean(nameError)}
            value={renameName}
            onChange={(event) => setRenameName(event.target.value)}
            className="h-10 w-full rounded-md border bg-background px-3 text-sm"
            autoFocus
          />
          {nameError && <p role="alert" className="text-sm text-destructive">{nameError}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingRename(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              onClick={() => void confirmRename()}
              disabled={!renameName.trim() || busy}
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      <Dialog open={Boolean(archiveDraft)} onOpenChange={(open) => { if (!open && !busy) setArchiveDraft(null); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{archiveDraft?.mode === "extract" ? localize("解压到新文件夹", "Extract to a new folder") : localize("压缩所选项目", "Compress the selection")}</DialogTitle>
            <DialogDescription>{archiveDraft?.mode === "extract" ? localize("解压到当前目录下的新文件夹，不会覆盖已有文件；压缩包内的绝对路径、../ 路径和链接会被拒绝或跳过。", "Extracts into a new folder here and never overwrites; absolute paths, ../ entries and links in the archive are refused or skipped.") : localize("{n} 项将打包到当前目录；符号链接和特殊文件会被跳过。单次上限 4 GiB / 5 万个文件。", "{n} items are packed into this folder; links and special files are skipped. Up to 4 GiB / 50,000 files.", { n: archiveDraft?.mode === "create" ? archiveDraft.items.length : 0 })}</DialogDescription>
          </DialogHeader>
          {archiveDraft && (
            <div className="space-y-3 text-sm">
              {archiveDraft.mode === "create" && (
                <div className="flex gap-2">
                  {(["zip", "tar.gz"] as const).map((format) => <button key={format} type="button" onClick={() => setArchiveDraft({ ...archiveDraft, format, name: archiveDraft.name.replace(/\.(zip|tar\.gz|tgz)$/i, "") + "." + format })} className={`rounded-lg border px-3 py-1.5 ${archiveDraft.format === format ? "border-primary bg-primary/10 font-medium" : "text-muted-foreground"}`}>{format === "zip" ? localize("ZIP（Windows 通用）", "ZIP (works everywhere)") : localize("tar.gz（Linux 常用，保留权限）", "tar.gz (Linux, keeps modes)")}</button>)}
                </div>
              )}
              <label className="block space-y-1.5">
                <span className="text-muted-foreground">{archiveDraft.mode === "extract" ? localize("文件夹名称", "Folder name") : localize("压缩包名称", "Archive name")}</span>
                <input autoFocus value={archiveDraft.name} onChange={(event) => { setArchiveDraft({ ...archiveDraft, name: event.target.value }); setArchiveError(""); }} onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); void runArchive(); } }} className="h-10 w-full rounded-md border bg-background px-3 font-mono" />
              </label>
              <p className="break-all text-xs text-muted-foreground">{localize("位置：", "Location: ")}{path.replace(/[\\/]$/, "")}/{archiveDraft.name.trim()}</p>
              {linuxTools && <label className="flex items-center gap-2"><input type="checkbox" checked={archiveTask} onChange={(event) => setArchiveTask(event.target.checked)} />{localize("在后台任务中运行（大文件推荐，可在任务中心取消）", "Run as a background task (best for large files; cancel from the Task Center)")}</label>}
              {archiveError && <p role="alert" className="text-sm text-destructive">{archiveError}</p>}
              {busy && <p className="text-xs text-muted-foreground">{localize("正在处理，大目录可能需要几分钟…", "Working; large folders can take a few minutes…")}</p>}
            </div>
          )}
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setArchiveDraft(null)}>{localize("取消", "Cancel")}</Button>
            <Button loading={busy} loadingLabel={localize("正在处理", "Working")} onClick={() => void runArchive()}>{archiveDraft?.mode === "extract" ? localize("解压", "Extract") : localize("压缩", "Compress")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => !open && setPendingDelete(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>
              {t("core.deleteFilesDescription", {
                count: pendingDelete?.length || 0,
              })}
              {!(linuxTools && useTrash) && pendingDelete?.some((entry) => entry.directory) && (fileCapabilities.deleteTree === true ? localize(" 所选目录会连同其中的全部内容一起删除，无法恢复。", " Selected folders are deleted with everything inside; this cannot be undone.") : localize(" 当前执行器只能删除空目录。", " This executor can only delete empty folders."))}
            </DialogDescription>
          </DialogHeader>
          {linuxTools && <div className="space-y-1 text-sm"><label className="flex items-center gap-2"><input type="checkbox" checked={useTrash} onChange={(event) => setUseTrash(event.target.checked)} />{localize("移到回收站（7 天内可还原）", "Move to the recycle bin (restorable for 7 days)")}</label>{!useTrash && <p className="text-xs text-destructive">{localize("将直接删除，无法恢复。", "Items are deleted at once and cannot be restored.")}</p>}</div>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingDelete(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              onClick={() => void confirmRemove()}
              disabled={busy}
            >
              {linuxTools && useTrash ? localize("移到回收站", "Move to recycle bin") : t("core.remove")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(pendingServerCancel)}
        onOpenChange={(open) => !open && setPendingServerCancel(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>
              {t("core.cancelTransferDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button
              variant="outline"
              onClick={() => setPendingServerCancel(null)}
            >
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              onClick={() => void confirmServerCancel()}
              disabled={busy}
            >
              {t("common.cancel")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      {host.hostId && <TrashDialog hostId={host.hostId} open={trashOpen} onOpenChange={setTrashOpen} onRestored={() => { if (path && socket) void loadPath(path, false); }} />}
      {host.hostId && <ContentSearchDialog hostId={host.hostId} dir={path} open={grepOpen} onOpenChange={setGrepOpen} onOpenFile={(file) => { setGrepOpen(false); void openFile({ path: file, name: file.split("/").pop() }); }} />}
      {host.hostId && <BulkPermissionsDialog hostId={host.hostId} paths={bulkPermissions || []} open={Boolean(bulkPermissions)} onOpenChange={(open) => { if (!open) setBulkPermissions(null); }} onDone={() => { if (path) void loadPath(path, false); }} />}
      {host.hostId && editor && <VersionsDialog hostId={host.hostId} path={editor.path} current={editor.content} open={versionsOpen} onOpenChange={setVersionsOpen} onRestore={(content) => setEditor((value) => value ? { ...value, content } : value)} />}
      {host.hostId && <SendToHostDialog hostId={host.hostId} hosts={host.hosts.data?.hosts || []} paths={sendPaths || []} open={Boolean(sendPaths)} onOpenChange={(open) => { if (!open) setSendPaths(null); }} />}
    </div>
  );
}

function archiveErrorText(message: string) {
  const value = message.toLowerCase();
  if (value.includes("unsafe path")) return localize("压缩包里有指向目录外的路径（如 ../ 或绝对路径），已拒绝解压。", "The archive has paths that leave the folder (../ or absolute); nothing was extracted.");
  if (value.includes("limit")) return localize("超过单次上限（4 GiB 或 5 万个文件），请分批处理。", "Over the limit (4 GiB or 50,000 files); split the work.");
  if (value.includes("already exists")) return localize("目标已存在，未覆盖。", "The target exists; nothing was overwritten.");
  if (value.includes("unsupported archive format")) return localize("只支持 .zip、.tar.gz、.tgz 和 .tar。", "Only .zip, .tar.gz, .tgz and .tar are supported.");
  if (value.includes("not a valid")) return localize("文件不是有效的压缩包或已损坏。", "The file is not a valid archive or is damaged.");
  return message;
}

export function FileManagerHostSummary({ host }: { host?: V8Host }) {
  return <span>{host?.name || host?.address || "—"}</span>;
}
