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
import { coreApi, type CoreHost } from "@/api/core";
import { v8Api } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { useAsync } from "@/hooks/use-async";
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
import { formatBytes, formatRate } from "@/lib/formatters";
import {
  hostAvailabilityMessage,
  resolveHostAvailability,
  readHostStatus,
} from "@/lib/host-availability";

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
function wsURL(path: string) {
  return `${window.location.protocol === "https:" ? "wss:" : "ws:"}//${window.location.host}${path}`;
}
function base64(bytes: ArrayBuffer) {
  const data = new Uint8Array(bytes);
  let binary = "";
  for (const byte of data) binary += String.fromCharCode(byte);
  return btoa(binary);
}
function fromBase64(value: string): ArrayBuffer {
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
  const hosts = useAsync(
    (signal) =>
      coreApi
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "files-hosts" },
  );
  const hostId = preferredHostId || selectedHostId;
  useEffect(() => {
    if (preferredHostId && preferredHostId !== selectedHostId)
      setSelectedHostId(preferredHostId, { syncUrl: false });
    else if (!hostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hostId, hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  const host = hosts.data?.hosts.find((item) => item.id === hostId);
  const capabilities = useAsync(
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
      dedupKey: hostId ? "files-capabilities-" + hostId : undefined,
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
}: { hostId?: string; hostReady?: boolean; hostReadyMessage?: string } = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const host = useFileHost(preferredHostId);
  const ready = requestedReady ?? host.ready;
  const message = requestedMessage || host.message;
  const [socket, setSocket] = useState<WebSocket | null>(null);
  const socketRef = useRef<WebSocket | null>(null);
  const socketGenerationRef = useRef(0);
  const pendingRef = useRef<PendingFileRequest[]>([]);
  const editorRef = useRef<{
    path: string;
    content: string;
    name: string;
  } | null>(null);
  const [roots, setRoots] = useState<string[]>([]);
  const [path, setPath] = useState("");
  const [entries, setEntries] = useState<Entry[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [editor, setEditor] = useState<{
    path: string;
    content: string;
    name: string;
  } | null>(null);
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
  const downloadRef = useRef<{ chunks: ArrayBuffer[]; name: string } | null>(
    null,
  );
  const serverTransfers = useAsync(
    (signal) =>
      host.hostId
        ? coreApi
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
  function send(request: Frame) {
    if (socketRef.current?.readyState !== WebSocket.OPEN) return false;
    socketRef.current.send(JSON.stringify({ type: "file", request }));
    return true;
  }
  function requestFile(request: Frame, timeout = 30_000) {
    return new Promise<Frame>((resolve, reject) => {
      const pending: PendingFileRequest = { resolve, reject, timer: 0 };
      pendingRef.current.push(pending);
      pending.timer = window.setTimeout(() => {
        const index = pendingRef.current.indexOf(pending);
        if (index >= 0) pendingRef.current.splice(index, 1);
        reject(new Error(t("core.requestTimeout")));
      }, timeout);
      if (!send(request)) {
        const index = pendingRef.current.indexOf(pending);
        if (index >= 0) pendingRef.current.splice(index, 1);
        window.clearTimeout(pending.timer);
        reject(new Error(t("core.disconnected")));
      }
    });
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
  function loadPath(nextPath: string) {
    setPath(nextPath);
    setEntries([]);
    setSelected([]);
    send({ action: "list", path: nextPath });
  }
  function connect() {
    if (!host.hostId || !ready) return;
    socketGenerationRef.current += 1;
    rejectPendingFileRequests(new Error(t("core.disconnected")));
    socketRef.current?.close();
    setError("");
    const next = new WebSocket(wsURL(coreApi.fileURL(host.hostId, host.mode)));
    const generation = ++socketGenerationRef.current;
    socketRef.current = next;
    next.onopen = () => {
      if (generation !== socketGenerationRef.current || socketRef.current !== next) return;
      setSocket(next);
      send({ action: "drives" });
    };
    next.onclose = () => {
      if (generation !== socketGenerationRef.current || socketRef.current !== next) return;
      rejectPendingFileRequests(new Error(t("core.sessionFailed")));
      setSocket(null);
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
        if (settleFileRequest(frame)) return;
        const payload = frame.payload;
        if (
          Array.isArray(payload) &&
          payload.every((item) => typeof item === "string")
        ) {
          const values = payload as string[];
          setRoots(values);
          if (values[0]) {
            setPath(values[0]);
            send({ action: "list", path: values[0] });
          }
          return;
        }
        if (Array.isArray(payload)) {
          setEntries(payload as Entry[]);
          return;
        }
        const item = object(payload);
        if (item.action === "download.chunk") {
          const data = item.data;
          if (typeof data === "string")
            downloadRef.current?.chunks.push(fromBase64(data));
          return;
        }
        if (item.action === "download.finalize") {
          const download = downloadRef.current;
          if (download) {
            const anchor = document.createElement("a");
            anchor.href = URL.createObjectURL(new Blob(download.chunks));
            anchor.download = download.name;
            anchor.click();
            URL.revokeObjectURL(anchor.href);
          }
          downloadRef.current = null;
          return;
        }
        if (typeof item.content === "string" && editorRef.current) {
          const nextEditor = { ...editorRef.current, content: item.content };
          editorRef.current = nextEditor;
          setEditor(nextEditor);
        }
      } catch {
        setError(t("core.serverResponse"));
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
    if (!entry.path || entry.directory || busy) return;
    setBusy(true);
    setError("");
    const nextEditor = {
      path: entry.path,
      content: "",
      name: entry.name || entry.path,
    };
    editorRef.current = nextEditor;
    setEditor(nextEditor);
    try {
      const frame = await requestFile({
        action: "read",
        path: entry.path,
        offset: 0,
        length: 256 * 1024,
      });
      const item = object(frame.payload);
      if (typeof item.content !== "string")
        throw new Error(t("core.serverResponse"));
      const loaded = { ...nextEditor, content: item.content };
      editorRef.current = loaded;
      setEditor(loaded);
    } catch (value) {
      setEditor(null);
      editorRef.current = null;
      setError(errorMessage(value, t));
    } finally {
      setBusy(false);
    }
  }
  function removeSelected() {
    const values = entries.filter(
      (entry) => entry.path && selected.includes(entry.path),
    );
    if (values.length) setPendingDelete(values);
  }
  function beginRename(entry: Entry | null) {
    if (!entry?.path) return;
    setPendingRename(entry);
    setRenameName(entry.name || "");
  }
  async function confirmRename() {
    if (!pendingRename?.path || !renameName.trim() || !path) return;
    const target = `${path.replace(/[\\/]$/, "")}/${renameName.trim()}`;
    setBusy(true);
    setError("");
    try {
      await requestFile({ action: "rename", path: pendingRename.path, target });
      setPendingRename(null);
      setRenameName("");
      loadPath(path);
      toast(t("core.operationSuccess"));
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setBusy(false);
    }
  }
  async function confirmRemove() {
    if (!pendingDelete) return;
    setBusy(true);
    setError("");
    try {
      for (const entry of pendingDelete)
        if (entry.path)
          await requestFile({
            action: entry.directory ? "rmdir" : "delete",
            path: entry.path,
          });
      setPendingDelete(null);
      setSelected([]);
      loadPath(path);
      toast(t("core.operationSuccess"));
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setBusy(false);
    }
  }
  async function saveFile() {
    if (!editor || busy) return;
    const current = editor;
    const bytes = new TextEncoder().encode(current.content);
    setBusy(true);
    setError("");
    retryRef.current = null;
    try {
      await requestFile({
        action: "write",
        path: current.path,
        data: base64(bytes.buffer),
      });
      toast(t("core.saveSuccess"));
      retryRef.current = null;
      editorRef.current = null;
      setEditor(null);
      loadPath(path);
    } catch (value) {
      retryRef.current = () => void saveFile();
      setError(errorMessage(value, t));
    } finally {
      setBusy(false);
    }
  }
  async function transferUpload(
    item: UploadItem,
    file: File,
    directory: string,
  ) {
    const target = `${directory.replace(/[\\/]$/, "")}/${file.name}`;
    updateUpload(item.id, {
      status: "uploading",
      uploaded: 0,
      error: undefined,
    });
    let sequence = 0;
    const startedAt = Date.now();
    try {
      await requestFile({
        action: "upload.begin",
        path: target,
        size: file.size,
        offset: 0,
      });
      const bytes = await file.arrayBuffer();
      const chunkSize = 64 * 1024;
      for (let offset = 0; offset < bytes.byteLength; offset += chunkSize) {
        if (uploadCancelRef.current) {
          await requestFile({ action: "upload.cancel", path: target });
          updateUpload(item.id, { status: "cancelled" });
          return false;
        }
        const chunk = bytes.slice(
          offset,
          Math.min(offset + chunkSize, bytes.byteLength),
        );
        await requestFile({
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
        await requestFile({ action: "upload.cancel", path: target });
        updateUpload(item.id, { status: "cancelled" });
        return false;
      }
      await requestFile({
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
  async function upload(event: ChangeEvent<HTMLInputElement>) {
    const files = Array.from(event.target.files || []);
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
    setBusy(true);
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
          succeeded = (await transferUpload(item, file, path)) || succeeded;
      }
      if (succeeded) {
        toast(t("core.operationSuccess"));
        loadPath(path);
      }
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setBusy(false);
      event.target.value = "";
    }
  }
  function cancelUpload() {
    uploadCancelRef.current = true;
  }
  async function resumeServerTransfer(item: UploadItem) {
    if (!item.taskId || busy) return;
    setBusy(true);
    setError("");
    try {
      const response =
        item.status === "pending"
          ? await coreApi.startTransfer(item.taskId)
          : await coreApi.resumeTransfer(item.taskId);
      requireSuccess(response, t("core.operationFailed"));
      serverTransfers.reload();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setBusy(false);
    }
  }
  async function confirmServerCancel() {
    if (!pendingServerCancel || busy) return;
    setBusy(true);
    setError("");
    try {
      requireSuccess(
        await coreApi.cancelTransfer(pendingServerCancel),
        t("core.operationFailed"),
      );
      setPendingServerCancel(null);
      serverTransfers.reload();
      toast(t("core.cancelled"));
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setBusy(false);
    }
  }
  async function retryUpload(item: UploadItem) {
    const file = uploadFilesRef.current.get(item.id);
    if (!file || busy) return;
    uploadCancelRef.current = false;
    setBusy(true);
    setError("");
    try {
      if (await transferUpload(item, file, path)) loadPath(path);
    } finally {
      setBusy(false);
    }
  }
  function download(entry: Entry) {
    if (!entry.path) return;
    downloadRef.current = { chunks: [], name: entry.name || "download" };
    send({
      action: "download",
      path: entry.path,
      offset: 0,
      length: 64 * 1024,
      sequence: 0,
    });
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
  function createFile() {
    if (!socket || !path) return;
    const name = `new-${Date.now()}.txt`;
    setBusy(true);
    setError("");
    void requestFile({
      action: "write",
      path: `${path.replace(/[\\/]$/, "")}/${name}`,
      data: base64(new ArrayBuffer(0)),
    })
      .then(() => {
        loadPath(path);
        toast(t("core.operationSuccess"));
      })
      .catch((value) => setError(errorMessage(value, t)))
      .finally(() => setBusy(false));
  }
  function createDirectory() {
    if (!socket || !path) return;
    const name = `new-folder-${Date.now()}`;
    setBusy(true);
    setError("");
    void requestFile({
      action: "mkdir",
      path: `${path.replace(/[\\/]$/, "")}/${name}`,
    })
      .then(() => {
        loadPath(path);
        toast(t("core.operationSuccess"));
      })
      .catch((value) => setError(errorMessage(value, t)))
      .finally(() => setBusy(false));
  }
  const uploadItems = [...uploads, ...recoveredTransfers];
  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("nav.files.label")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("core.filesDescription")}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          {!preferredHostId && (
            <select
              aria-label={t("common.selectHost")}
              value={host.hostId}
              onChange={(event) => host.setSelectedHostId(event.target.value)}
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
          <Button onClick={connect} disabled={!ready || Boolean(socket)}>
            <FolderOpen className="h-4 w-4" />
            {t("core.connect")}
          </Button>
          <Button
            variant="outline"
            onClick={() => loadPath(path)}
            disabled={!socket || !path}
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
                  <span className="truncate">{item.name}</span>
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
                              ? String(
                                  item.size
                                    ? Math.round(
                                        (item.uploaded / item.size) * 100,
                                      )
                                    : 100,
                                ) + "%"
                              : t("status.pending")}
                  </span>
                </div>
                <div className="text-xs text-muted-foreground">
                  {formatBytes(item.uploaded)} /{" "}
                  {formatBytes(item.size)} ·{" "}
                  {item.speed ? formatRate(item.speed) : "—"}
                </div>
                  <div className="flex flex-wrap gap-2">
                    {item.source === "server" &&
                      (item.status === "pending" ||
                        item.status === "paused") && (
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => void resumeServerTransfer(item)}
                          disabled={busy}
                        >
                          {t("core.resume")}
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
                        {t("core.retry")}
                      </Button>
                    )}
                  </div>
                <div className="h-2 overflow-hidden rounded bg-muted">
                  <div
                    className={`h-full transition-all ${item.status === "failed" ? "bg-destructive" : item.status === "cancelled" ? "bg-amber-500" : "bg-primary"}`}
                    style={{
                      width: `${item.size ? Math.min(100, (item.uploaded / item.size) * 100) : item.status === "success" ? 100 : 0}%`,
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
            <Badge variant={socket ? "success" : "secondary"}>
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
              disabled={!socket || !path || parent === path || busy}
            >
              {t("core.up")}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={createDirectory}
              disabled={!socket || !path || busy}
            >
              <Plus className="h-4 w-4" />
              {t("core.newFolder")}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={createFile}
              disabled={!socket || !path || busy}
            >
              <File className="h-4 w-4" />
              {t("core.newFile")}
            </Button>
            <label className="inline-flex h-9 cursor-pointer items-center gap-2 rounded-md border bg-background px-3 text-sm">
              <Upload className="h-4 w-4" />
              {t("core.upload")}
              <input
                type="file"
                multiple
                className="hidden"
                onChange={upload}
                disabled={!socket || busy}
              />
            </label>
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
          {busy ? (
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
                          className="flex items-center gap-2 font-medium"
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
                        {entry.directory ? "—" : `${entry.size || 0} B`}
                      </TableCell>
                      <TableCell className="font-mono text-xs text-muted-foreground">
                        {stringValue(entry.permissions || entry.mode)}
                      </TableCell>
                      <TableCell>{stringValue(entry.modifiedAt)}</TableCell>
                      <TableCell>
                        <div className="flex justify-end gap-1">
                          <Button
                            size="sm"
                            variant="ghost"
                            onClick={() => beginRename(entry)}
                          >
                            <Pencil className="h-4 w-4" />
                            {t("core.rename")}
                          </Button>
                          <Button
                            size="sm"
                            variant="ghost"
                            disabled={Boolean(entry.directory)}
                            onClick={() => void openFile(entry)}
                          >
                            {t("core.edit")}
                          </Button>
                          <Button
                            size="sm"
                            variant="ghost"
                            disabled={Boolean(entry.directory)}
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
      <Dialog
        open={Boolean(editor)}
        onOpenChange={(open) => !open && setEditor(null)}
      >
        <DialogContent className="max-w-3xl">
          <DialogHeader>
            <DialogTitle>
              {t("core.editorTitle", { name: editor?.name || "" })}
            </DialogTitle>
            <DialogDescription>{t("core.editorDescription")}</DialogDescription>
          </DialogHeader>
          <Textarea
            value={editor?.content || ""}
            onChange={(event) =>
              setEditor((value) =>
                value ? { ...value, content: event.target.value } : value,
              )
            }
            className="min-h-[24rem] font-mono text-xs"
          />
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setEditor(null)}>
              {t("common.cancel")}
            </Button>
            <Button onClick={() => void saveFile()} disabled={busy}>
              {busy ? t("core.saving") : t("core.save")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(pendingRename)}
        onOpenChange={(open) => !open && setPendingRename(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.renameFile")}</DialogTitle>
            <DialogDescription>{t("core.renameDescription")}</DialogDescription>
          </DialogHeader>
          <input
            value={renameName}
            onChange={(event) => setRenameName(event.target.value)}
            className="h-10 w-full rounded-md border bg-background px-3 text-sm"
            autoFocus
          />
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

export function FileManagerHostSummary({ host }: { host?: CoreHost }) {
  return <span>{host?.name || host?.address || "—"}</span>;
}
