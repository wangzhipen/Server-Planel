import { useWorkspaceRoute, type LeaveDetail } from "@/lib/workspace-leave";
import { useWorkbenchVisible, useWorkbenchEmbedded } from "@/layouts/workbench-context";
import { fileNameError, textReadError, MAX_TEXT_BYTES, runFileBatch } from "@/lib/file-experience";
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type ChangeEvent,
} from "react";
import {
  Archive,
  Download,
  File,
  Folder,
  FolderOpen,
  Image,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
  Upload,
  X,
} from "lucide-react";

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
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { ErrorNotice } from "@/components/error-notice";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { formatBytes, formatRate, formatTimestamp } from "@/lib/formatters";
import {
  hostAvailabilityMessage,
  resolveHostAvailability,
  readHostStatus,
} from "@/lib/host-availability";
import { v8WebSocketURL } from "@/lib/network";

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

export function FileManagerPage({
  hostId: preferredHostId,
  hostReady: requestedReady,
  hostReadyMessage: requestedMessage,
  compact = false,
}: { hostId?: string; hostReady?: boolean; hostReadyMessage?: string; compact?: boolean } = {}) {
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
  const [downloadProgress, setDownloadProgress] = useState<{ bytes: number; total?: number; stage: string; name: string; native?: boolean } | null>(null);
  const [roots, setRoots] = useState<string[]>([]);
  const [path, setPath] = useState("");
  const [entries, setEntries] = useState<Entry[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [editor, setEditor] = useState<FileEditor | null>(null);
  const [conflictContent, setConflictContent] = useState<string | null>(null);
  const [permissionEntry, setPermissionEntry] = useState<Entry | null>(null);
  const [permissionMode, setPermissionMode] = useState("");
  const [permissionError, setPermissionError] = useState("");
  const [fileCapabilities, setFileCapabilities] = useState<Record<string, unknown>>({});
  const [pendingDelete, setPendingDelete] = useState<Entry[] | null>(null);
  const [pendingRename, setPendingRename] = useState<Entry | null>(null);
  const [pendingServerCancel, setPendingServerCancel] = useState<string | null>(
    null,
  );
  const [renameName, setRenameName] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [uploads, setUploads] = useState<UploadItem[]>([]);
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
          return (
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
    const aborted = new DOMException("主机已切换", "AbortError");
    rejectPendingFileRequests(aborted);
    socketRef.current?.close(); socketRef.current = null;
    queueRef.current = Promise.resolve(); operationRef.current = null;
    setSocket(null); setConnecting(false); setBusy(false); setListing(false);
    setPath(""); setRoots([]); setEntries([]); setSelected([]);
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
      if (owner && operationRef.current !== owner || generation !== socketGenerationRef.current) { reject(new DOMException("连接已变更", "AbortError")); return; }
      const pending: PendingFileRequest = { resolve, reject, timer: 0 };
      pendingRef.current.push(pending);
      pending.timer = window.setTimeout(() => {
        // No correlation IDs in this protocol: do not associate a late reply with another operation.
        rejectPendingFileRequests(new Error("请求超时，结果尚未核验；请重新连接并查询后再决定是否重试"));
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
          stringValue(
            frame.error,
            stringValue(object(frame.payload).error, t("core.operationFailed")),
          ),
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
      setPath(nextPath); setEntries(frame.payload as Entry[]); if (clearError) setError("");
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
        if (values[0]) void loadPath(path || values[0]);
        const draft = editorRef.current;
        if (draft) void requestFile({ action: "read", path: draft.path, offset: 0, length: MAX_TEXT_BYTES }).then((read) => {
          if (generation !== socketGenerationRef.current) return;
          const value = object(read.payload);
          if (textReadError(value.content, undefined, value.eof) || value.content !== draft.baseline) throw new Error("重连后远端文件已变化或无法完整读取；草稿已保留，请复制草稿并重新核对，未执行覆盖");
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
            setError(stringValue(frame.error, t("core.operationFailed")));
          return;
        }
        if (frame.type !== "data") return;
        const streamed = object(frame.payload);
        if (streamed.action === "download.chunk") {
          if (typeof streamed.data === "string" && downloadRef.current) {
            const chunk = fromBase64(streamed.data);
            if (downloadRef.current.bytes + chunk.byteLength > 8 * 1024 * 1024) throw new Error("文件超过页面内存下载上限，请刷新大小后使用浏览器原生下载");
            const transfer = downloadRef.current;
            if (Number(streamed.sequence || 0) !== transfer.sequence || Number(streamed.offset || 0) !== transfer.bytes) throw new Error("下载块顺序不一致，未确认结果");
            transfer.sequence++; transfer.bytes += chunk.byteLength;
            transfer.chunks.push(new Blob([chunk]));
            if (!transfer.progressFrame) transfer.progressFrame = requestAnimationFrame(() => {
              transfer.progressFrame = undefined;
              if (downloadRef.current === transfer) setDownloadProgress((v) => v ? { ...v, bytes: transfer.bytes, stage: "正在接收" } : v);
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
  async function openFile(entry: Entry) {
    if (!entry.path || entry.directory || operationRef.current) return;
    if (entry.size !== undefined && entry.size > MAX_TEXT_BYTES) { setError("文件超过 256 KiB，请下载查看；不会打开截断编辑器"); return; }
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
    const values = entries.filter(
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
    const invalid = moveMode ? (!/^(\/|[A-Za-z]:[\\/])/.test(renameName) ? "移动目标必须是允许根内的完整路径" : "") : fileNameError(renameName);
    if (invalid) { setNameError(invalid); return; }
    const target = moveMode ? renameName : `${path.replace(/[\\/]$/, "")}/${renameName}`;
    if (target === pendingRename.path) { setNameError("名称或路径未改变"); return; }
    if (entries.some((e) => e.path === target)) { setNameError("目标已存在；重命名或移动不会覆盖现有文件"); return; }
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    try {
      // The move destination may be outside the displayed directory. Check its
      // parent through the same authorized channel rather than guessing.
      const separator = Math.max(target.lastIndexOf("/"), target.lastIndexOf("\\"));
      const parentPath = target.slice(0, separator) || "/";
      const destination = await request({ action: "list", path: parentPath });
      if (!Array.isArray(destination.payload)) throw new Error("无法核对目标目录，未执行移动");
      if ((destination.payload as Entry[]).some((e) => e.path === target || e.name === target.slice(separator + 1))) throw new Error("目标已存在，未覆盖现有文件");
      await request({ action: moveMode ? "move" : "rename", path: pendingRename.path, target });
      setPendingRename(null);
      setRenameName("");
      loadPath(path);
      toast(t("core.operationSuccess"));
    } catch (value) {
      setNameError(value instanceof Error ? value.message : "操作失败，输入已保留"); recordError(value);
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
      const results = await runFileBatch(pendingDelete, async (entry) => {
        if (!entry.path) throw new Error("文件路径缺失");
        await request({ action: entry.directory ? "rmdir" : "delete", path: entry.path });
      });
      if (operationRef.current !== operation) return;
      setDeleteResults(results); setPendingDelete(null); setSelected([]);
      void loadPath(path, false);
      const failed = results.filter((item) => !item.success).length;
      if (failed) setError(`删除完成：${results.length - failed} 项成功，${failed} 项失败，请查看逐项结果`);
      else toast("所选项目已删除并返回确认结果");
    } catch (value) {
      recordError(value);
    } finally {
      finishOperation(operation);
    }
  }
  async function changePermissions() {
    if (!permissionEntry?.path || operationRef.current) return;
    if (!/^[0-7]{3}$/.test(permissionMode)) { setPermissionError("请输入三位八进制权限，例如 640；不支持特殊权限位"); return; }
    const operation = beginOperation(); if (!operation) return;
    const target = permissionEntry.path;
    setPermissionError("");
    try {
      await requestFile({ action: "chmod", path: target, mode: permissionMode }, undefined, operation);
      const readback = object((await requestFile({ action: "stat", path: target }, undefined, operation)).payload);
      if (readback.mode !== permissionMode) throw new Error("权限读回不一致，不能确认修改成功");
      setPermissionEntry(null);
      toast("权限已修改并读回核验");
      void loadPath(path);
    } catch (value) { setPermissionError(value instanceof Error ? value.message : "权限修改失败"); }
    finally { finishOperation(operation); }
  }
  async function saveFile(overwrite = false) {
    if (!editor || operationRef.current) return false;
    const current = editor;
    if (current.generation !== socketGenerationRef.current) { setError("连接已变化，需先重连并核对远端版本；草稿已保留"); return false; }
    const bytes = new TextEncoder().encode(current.content);
    if (bytes.length >= MAX_TEXT_BYTES) { setError("文本达到 256 KiB 边界，无法保证完整读回；草稿已保留"); return false; }
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    retryRef.current = null;
    try {
      const beforeWrite = object((await request({ action: "read", path: current.path, offset: 0, length: MAX_TEXT_BYTES })).payload);
      const invalid = textReadError(beforeWrite.content, undefined, beforeWrite.eof);
      if (invalid) throw new Error(invalid + "；草稿已保留");
      if (!overwrite && beforeWrite.content !== current.baseline) {
        setConflictContent(beforeWrite.content as string);
        setOverwriteNames([current.name + "（远端内容已改变）"]);
        setOverwriteAction(() => () => void saveFile(true));
        return false;
      }
      if (typeof beforeWrite.revision !== "string" || (!overwrite && !current.revision)) throw new Error("当前执行器未提供版本保护，请更新 Agent 后保存；草稿已保留");
      await request({
        action: "write",
        expectedRevision: overwrite ? beforeWrite.revision : current.revision,
        path: current.path,
        data: base64(bytes.buffer),
      });
      const verification = await request({ action: "read", path: current.path, offset: 0, length: MAX_TEXT_BYTES });
      const readback = object(verification.payload);
      if (readback.content !== current.content) throw new Error("写入已返回，但内容核验不一致；草稿已保留，请重新读取确认");
      if (current.generation !== socketGenerationRef.current) return false;
      setEditor((value) => value && value.path === current.path ? { ...value, baseline: current.content, revision: typeof readback.revision === "string" ? readback.revision : undefined } : value);
      toast("文件已保存，读回内容核验一致");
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
        setOverwriteNames([current.name + "（保存时远端版本发生变化，草稿已保留）"]);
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
    if (!files.length || operationRef.current) return;
    const conflicts = files.filter((f) => entries.some((e) => e.name === f.name));
    if (files.some((f) => fileNameError(f.name)) || conflicts.some((f) => entries.some((e) => e.name === f.name && e.directory))) { setError("上传名称不合法或与目录冲突，请更名后重试"); return; }
    if (conflicts.length) { setOverwriteNames(conflicts.map((f) => f.name)); setOverwriteAction(() => () => void uploadFiles(files)); }
    else void uploadFiles(files);
  }
  async function uploadFiles(files: File[]) {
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
    try {
      for (const item of items) {
        if (uploadCancelRef.current) {
          updateUpload(item.id, { status: "cancelled" });
          continue;
        }
        const file = uploadFilesRef.current.get(item.id);
        if (file)
          succeeded = (await transferUpload(item, file, path, operation)) || succeeded;
      }
      if (succeeded) {
        toast("上传完成；请查看每个文件的确认结果，失败项不会计为成功");
        void loadPath(path);
      }
    } catch (value) {
      recordError(value);
    } finally {
      finishOperation(operation);

    }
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
    if ((entry.size ?? 0) > 256 * 1024 * 1024) {
      setError("当前受控下载最多支持 256 MiB；此文件超过上限，请使用产品支持的其他传输方式。");
      return;
    }
    if ((entry.size ?? 0) > 8 * 1024 * 1024) {
      const anchor = document.createElement("a");
      anchor.href = `/api/v8/hosts/${encodeURIComponent(host.hostId)}/files/download?path=${encodeURIComponent(entry.path)}`;
      anchor.download = entry.name || "download";
      anchor.click();
      setDownloadProgress({ name: entry.name || "download", bytes: 0, total: entry.size, native: true, stage: "已请求浏览器下载；服务端先准备并校验文件，保存进度与取消请使用浏览器下载管理。失败时不会生成完整文件，不自动重试。" });
      return;
    }
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    downloadRef.current = { chunks: [], name: entry.name || "download", bytes: 0, sequence: 0 };
    setDownloadProgress({ name: entry.name || "download", bytes: 0, total: entry.size, stage: "准备下载" });
    try {
      const final = await request({ action: "download", path: entry.path, offset: 0, length: 64 * 1024, sequence: 0 }, 120_000);
      if (object(final.payload).action !== "download.finalize") throw new Error("未收到下载完成事件，不能确认结果");
      const result = downloadRef.current;
      if (!result) throw new Error("下载连接已失效");
      const received = result.bytes;
      if (Number(object(final.payload).sequence || 0) !== result.sequence) throw new Error("下载完成序号不一致，未生成文件");
      if (entry.size !== undefined && received !== entry.size) throw new Error("下载字节数与已知大小不一致，未生成文件，请刷新后重试");
      const anchor = document.createElement("a"); const url = URL.createObjectURL(new Blob(result.chunks));
      anchor.href = url; anchor.download = result.name; anchor.click(); window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      setDownloadProgress((v) => v ? { ...v, bytes: received, stage: "接收完成，已交给浏览器保存（并非内容哈希核验）" } : v);
    } catch (value) { if (!(value instanceof Error && value.name === "AbortError")) { recordError(value); setDownloadProgress((v) => v ? { ...v, stage: "下载失败，可重新开始" } : v); } }
    finally { if (downloadRef.current?.progressFrame) cancelAnimationFrame(downloadRef.current.progressFrame); downloadRef.current = null; finishOperation(operation); }
  }
  function cancelDownload() {
    rejectPendingFileRequests(new DOMException("下载已取消", "AbortError"));
    socketGenerationRef.current++; socketRef.current?.close(); socketRef.current = null; setSocket(null);
    downloadRef.current = null; setDownloadProgress((v) => v ? { ...v, stage: "已取消；重新下载会从头开始" } : v);
  }
  const parent =
    path.replace(/[\\/]+$/, "").replace(/[\\/][^\\/]+$/, "") ||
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
    if (collision && (creation === "directory" || collision.directory)) { setNameError("名称已存在，请选择其他名称"); return; }
    if (collision && !overwrite) { setOverwriteNames([newName]); setOverwriteAction(() => () => void createEntry(true)); return; }
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    try {
      await request(creation === "directory" ? { action: "mkdir", path: `${path.replace(/[\\/]$/, "")}/${newName}` } : { action: "write", path: `${path.replace(/[\\/]$/, "")}/${newName}`, data: base64(new ArrayBuffer(0)) });
      setCreation(null); setNewName(""); void loadPath(path); toast("创建已返回确认结果");
    } catch (value) { setNameError(value instanceof Error ? value.message : "创建失败，输入已保留"); recordError(value); }
    finally { finishOperation(operation); }
  }
  const uploadItems = [...uploads, ...recoveredTransfers];
  const fileUnavailable = !socket ? "请先连接文件会话" : busy ? "当前操作尚未完成" : listing ? "正在读取目录" : undefined;
  return (
    <div className="space-y-3" data-testid="file-manager">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        {!compact && !embedded && <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("nav.files.label")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("core.filesDescription")}
          </p>
        </div>}
        <div className="flex flex-wrap gap-2">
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
          <Button onClick={connect} loading={connecting} loadingLabel="正在连接" disabled={!ready || Boolean(socket)} disabledReason={!ready ? message : socket ? "文件连接已建立" : undefined}>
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
        </div>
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
                                ) + "%" : `已传 ${formatBytes(item.uploaded)}`
                              : t("status.pending")}
                  </span>
                </div>
                <div className="text-xs text-muted-foreground">
                  {formatBytes(item.uploaded)} /{" "}
                  {formatBytes(item.size)} ·{" "}
                  {item.speed ? formatRate(item.speed) : "—"}
                </div>
                  <div className="flex flex-wrap gap-2">
                    {item.taskId && <a className="text-xs text-primary underline" href={`/app/tasks?taskId=${encodeURIComponent(item.taskId)}`}>查看已接受任务</a>}
                    {item.source === "server" &&
                      (item.status === "pending" ||
                        item.status === "paused") && (
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => void resumeServerTransfer(item)}
                          disabled={busy}
                        >
                          按任务能力恢复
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
                        重新开始（从头上传）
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
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <CardTitle>{t("core.filePath")}</CardTitle>
              <CardDescription>
                {path || t("core.disconnected")}
              </CardDescription>
            </div>
            <Badge data-testid="files-connection-status" variant={socket ? "success" : "secondary"}>
              {socket ? t("core.connected") : t("core.disconnected")}
            </Badge>
          </div>
        </CardHeader>
        <CardContent>
          <div className="mb-4 flex flex-wrap gap-2">
            <Button
              size="sm"
              variant="outline"
              onClick={() => loadPath(parent)}
              disabled={!socket || !path || parent === path || busy || listing} disabledReason={fileUnavailable || (parent === path ? "已在允许访问的根目录" : undefined)}
            >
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
            <input ref={uploadInputRef} type="file" aria-label="上传文件" multiple className="hidden" onChange={upload} disabled={!socket || busy || listing} />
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
          ) : entries.length ? (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-10">{t("core.selection")}</TableHead>
                  <TableHead>{t("core.name")}</TableHead>
                  <TableHead>{t("core.type")}</TableHead>
                  <TableHead>{t("core.size")}</TableHead>
                  <TableHead>{t("core.permissions")}</TableHead>
                  <TableHead>{t("core.modifiedAt")}</TableHead>
                  <TableHead className="text-right">
                    {t("core.actions")}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {entries.map((entry) => {
                  const key = entry.path || entry.name || "";
                  const checked = selected.includes(key);
                  const kind = classify(entry);
                  const KindIcon = kind.icon;
                  return (
                    <TableRow key={key}>
                      <TableCell>
                        <input
                          type="checkbox"
                          aria-label={`选择 ${entry.name || entry.path}`}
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
                      </TableCell>
                      <TableCell>{kind.label}</TableCell>
                      <TableCell>
                        {entry.directory ? "—" : formatBytes(entry.size)}
                      </TableCell>
                      <TableCell className="font-mono text-xs text-muted-foreground">
                        <span title={!entry.permissions && !entry.mode ? "当前传输未提供权限元数据；不是默认开放权限" : undefined}>{stringValue(entry.permissions || entry.mode)}</span>
                      </TableCell>
                      <TableCell>{formatTimestamp(entry.modifiedAt)}</TableCell>
                      <TableCell>
                        <div className="flex justify-end gap-1">
                          <Button
                            size="sm"
                            variant="ghost"
                            disabled={busy || listing || fileCapabilities.noReplaceMove !== true || (Boolean(entry.directory) && fileCapabilities.directoryMove === false)}
                            disabledReason={fileCapabilities.noReplaceMove !== true ? "当前执行器未声明目标不覆盖能力" : entry.directory && fileCapabilities.directoryMove === false ? "当前 SFTP 不支持安全目录移动" : undefined}
                            onClick={() => beginRename(entry)}
                          >
                            <Pencil className="h-4 w-4" />
                            {t("core.rename")}
                          </Button>
                          <Button size="sm" variant="ghost" disabled={busy || fileCapabilities.noReplaceMove !== true || (Boolean(entry.directory) && fileCapabilities.directoryMove === false)} disabledReason={fileCapabilities.noReplaceMove !== true ? "当前执行器未声明目标不覆盖能力" : entry.directory && fileCapabilities.directoryMove === false ? "当前 SFTP 不支持安全目录移动" : undefined} onClick={() => beginRename(entry, true)}>移动</Button>
                          <Button size="sm" variant="ghost" disabled={busy || fileCapabilities.chmod !== true} disabledReason={fileCapabilities.chmod !== true ? "当前执行器未声明权限修改能力；请检查版本或平台支持" : undefined} onClick={() => { setPermissionEntry(entry); setPermissionMode(entry.mode || ""); setPermissionError(""); }}>权限</Button>
                          <Button
                            size="sm"
                            variant="ghost"
                            disabled={Boolean(entry.directory) || busy || listing}
                            disabledReason={entry.directory ? "目录不支持文本编辑或直接下载" : busy ? "当前操作尚未完成" : undefined}
                            onClick={() => void openFile(entry)}
                          >
                            {t("core.edit")}
                          </Button>
                          <Button
                            size="sm"
                            variant="ghost"
                            disabled={Boolean(entry.directory) || busy || listing}
                            disabledReason={entry.directory ? "目录不支持文本编辑或直接下载" : busy ? "当前操作尚未完成" : undefined}
                            onClick={() => download(entry)}
                          >
                            <Download className="h-4 w-4" />
                            {t("core.download")}
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          ) : (
            <p className="py-12 text-center text-sm text-muted-foreground">
              {path ? t("core.emptyDirectory") : t("core.connect")}
            </p>
          )}
        </CardContent>
      </Card>
      <p className="text-xs text-muted-foreground">文本编辑支持完整 UTF-8 文件（小于 256 KiB）；{fileCapabilities.chmod === true ? "支持所选对象的三位普通权限修改，不递归、不改变所有权或特殊权限位。" : fileCapabilities.chmod === false ? "当前连接不支持受控权限修改。" : "权限修改能力尚未确认。"}重命名仅改同目录名称，移动使用完整目标路径；不会覆盖现有目标。下载上限为 256 MiB，超过 8 MiB 交由浏览器下载管理。</p>
      {busy && <p role="status" aria-live="polite" className="text-sm text-muted-foreground">正在执行并等待真实响应…</p>}
      {downloadProgress && <section className="rounded-lg border p-3 text-sm" role="status"><p>{downloadProgress.name} · {downloadProgress.stage}</p>{!downloadProgress.native && <p>{formatBytes(downloadProgress.bytes)}{downloadProgress.total !== undefined ? ` / ${formatBytes(downloadProgress.total)}` : "（总大小未知）"}</p>}{downloadRef.current && <Button size="sm" variant="outline" onClick={cancelDownload}>取消下载</Button>}</section>}
      {deleteResults.length > 0 && <section className="rounded-lg border p-3" aria-label="逐项删除结果">{deleteResults.map((result, index) => <p key={index} className={result.success ? "text-sm" : "text-sm text-destructive"}>{result.item.name}：{result.success ? "已删除" : `失败 · ${result.error}`}</p>)}</section>}
      <Dialog open={Boolean(creation)} onOpenChange={(open) => { if (!open && !busy) setCreation(null); }}><DialogContent><DialogHeader><DialogTitle>{creation === "directory" ? "新建目录" : "新建文件"}</DialogTitle><DialogDescription>在当前目录创建，名称不能包含路径分隔符。</DialogDescription></DialogHeader><input aria-label="新建名称" autoFocus value={newName} onChange={(event) => { setNewName(event.target.value); setNameError(""); }} aria-invalid={Boolean(nameError)} aria-describedby="file-name-error" className="h-10 rounded-md border bg-background px-3" onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); void createEntry(); } }} /><p id="file-name-error" role="alert" className="text-sm text-destructive">{nameError}</p><DialogFooter><Button variant="outline" disabled={busy} onClick={() => setCreation(null)}>取消</Button><Button loading={busy} loadingLabel="正在创建" onClick={() => void createEntry()}>创建</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(overwriteAction)} onOpenChange={(open) => { if (!open) setOverwriteAction(null); }}><DialogContent><DialogHeader><DialogTitle>确认覆盖已有文件</DialogTitle><DialogDescription>以下文件内容将被替换，不能用此操作覆盖目录。</DialogDescription></DialogHeader><DialogBody>{overwriteNames.map((name) => <p className="break-all" key={name}>{name}</p>)}{conflictContent !== null && editor && <details><summary>比较远端内容与当前草稿</summary><p>远端内容</p><pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all">{conflictContent}</pre><p>当前草稿</p><pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all">{editor.content}</pre><p>版本检查仅协调本执行器内的操作，不能阻止外部程序并发写入。确认覆盖时仍会校验刚读取的版本。</p></details>}</DialogBody><DialogFooter><Button variant="outline" onClick={() => { setOverwriteAction(null); setConflictContent(null); }}>保留原文件</Button><Button variant="destructive" onClick={() => { const action = overwriteAction; setOverwriteAction(null); action?.(); }}>确认覆盖</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(permissionEntry)} onOpenChange={(open) => { if (!busy && !open) setPermissionEntry(null); }}><DialogContent><DialogHeader><DialogTitle>修改所选对象权限</DialogTitle><DialogDescription>仅此文件或目录，不递归。不修改所有者及 setuid、setgid、sticky 位；使用当前连接账号权限。</DialogDescription></DialogHeader><DialogBody><p className="break-all">{permissionEntry?.path}</p><p>当前权限：{permissionEntry?.mode || "未知"}</p><label htmlFor="file-permission-mode">普通权限（000–777）</label><input className="w-full rounded-md border bg-background px-3 py-2 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary" id="file-permission-mode" value={permissionMode} onChange={event => setPermissionMode(event.target.value)} maxLength={3} inputMode="numeric" aria-invalid={Boolean(permissionError)} />{permissionError && <p role="alert" className="text-destructive">{permissionError}</p>}</DialogBody><DialogFooter><Button variant="outline" disabled={busy} onClick={() => setPermissionEntry(null)}>取消</Button><Button loading={busy} disabled={busy || fileCapabilities.chmod !== true} onClick={() => void changePermissions()}>修改并核验</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(leaveAction)} onOpenChange={(open) => { if (!open) setLeaveAction(null); }}><DialogContent onCloseAutoFocus={(event) => { if (editorRef.current) { event.preventDefault(); editorInputRef.current?.focus(); } }}><DialogHeader><DialogTitle>{busy ? "操作尚未完成" : "文件有未保存修改"}</DialogTitle><DialogDescription>{busy ? "请等待当前操作返回。保存或上传进行中不能无提示离开。" : "草稿仅保留在当前会话内，不会写入本地存储。"}</DialogDescription></DialogHeader><DialogFooter><Button variant="outline" onClick={() => setLeaveAction(null)}>继续编辑</Button><Button variant="destructive" disabled={busy} disabledReason={busy ? "请等待操作完成" : undefined} onClick={() => { const action = leaveAction; setLeaveAction(null); editorRef.current = null; setEditor(null); action?.(); }}>放弃并离开</Button><Button disabled={busy || !editor || !socket} loading={busy} loadingLabel="等待操作完成" onClick={async () => { if (await saveFile()) { const action = leaveAction; setLeaveAction(null); editorRef.current = null; setEditor(null); action?.(); } }}>保存后离开</Button></DialogFooter></DialogContent></Dialog>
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
            aria-label="文件内容"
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
            <span className="mr-auto text-xs text-muted-foreground" role="status">{busy ? "正在保存或读取，请稍候" : dirty ? "有未保存修改" : "内容与已保存版本一致"}</span>
            <Button variant="outline" onClick={closeEditor}>
              {t("common.cancel")}
            </Button>
            {!socket && <Button variant="outline" onClick={connect} loading={connecting} loadingLabel="正在重新连接" disabled={!ready}>重新连接并核对文件</Button>}
            <Button onClick={() => void saveFile()} loading={busy} loadingLabel="正在核验保存" disabled={!dirty || !socket} disabledReason={!dirty ? "内容未改变" : !socket ? "连接已断开，请重新连接后核对文件" : undefined}>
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
            <DialogTitle>{moveMode ? "移动到指定路径" : t("core.renameFile")}</DialogTitle>
            <DialogDescription>{t("core.renameDescription")}</DialogDescription>
          </DialogHeader>
          <input
            aria-label={moveMode ? "移动目标完整路径" : "新名称"}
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
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingDelete(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              onClick={() => void confirmRemove()}
              disabled={busy}
            >
              {t("core.remove")}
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
    </div>
  );
}

export function FileManagerHostSummary({ host }: { host?: V8Host }) {
  return <span>{host?.name || host?.address || "—"}</span>;
}
