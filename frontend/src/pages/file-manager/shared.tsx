// Types and helpers of the file manager.
import { useWorkbenchVisible } from "@/layouts/workbench-context";
import { useEffect } from "react";
import { v8Api, type V8Host } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { useI18n, localize, translate } from "@/i18n";
import "@/i18n/pages/inspection-fixes";
import { errorMessage } from "@/errors";
import { hostAvailabilityMessage, resolveHostAvailability, readHostStatus } from "@/lib/host-availability";
import { useDefaultHost } from "@/lib/use-default-host";
import { v8WebSocketURL } from "@/lib/network";

export type Entry = {
  name?: string;
  path?: string;
  directory?: boolean;
  size?: number;
  modifiedAt?: string;
  permissions?: string;
  mode?: string;
  type?: string;
  /** A symbolic link (a link to a directory is also a directory) and its target. */
  symlink?: boolean;
  target?: string;
};

/** What a list entry is, for its type column and icon. A link is a link
 * first, whatever it points to; a file with no known kind is a plain file. */
export function entryKind(entry: Entry): "link" | "directory" | "image" | "archive" | "text" | "file" {
  if (entry.symlink) return "link";
  if (entry.directory) return "directory";
  const type = String(entry.type || "").toLowerCase();
  const name = String(entry.name || "").toLowerCase();
  if (type.includes("image") || /\.(png|jpe?g|gif|webp|svg|bmp)$/.test(name)) return "image";
  if (type.includes("archive") || /\.(zip|tar|gz|bz2|7z|rar)$/.test(name)) return "archive";
  if (type.includes("text") || /\.(txt|md|json|yaml|yml|conf|log|sh|css|js|ts|tsx|html|go)$/.test(name)) return "text";
  return "file";
}

/** readOnly: "large" previews a part of a big file, "encoding" shows text in
 * another encoding until it is converted to UTF-8 (converted). */
export type FileEditor = { path: string; content: string; name: string; baseline: string; revision?: string; generation: number; encoding?: string; readOnly?: "large" | "encoding"; converted?: boolean; preview?: { part: "head" | "tail"; size: number } };

export type Frame = Record<string, unknown>;

export type PendingFileRequest = {
  resolve: (frame: Frame) => void;
  reject: (error: Error) => void;
  timer: number;
};

export type UploadItem = {
  id: string;
  name: string;
  size: number;
  uploaded: number;
  status:
    | "pending"
    | "uploading"
    | "paused"
    | "interrupted"
    | "success"
    | "failed"
    | "cancelled";
  source?: "browser" | "server";
  taskId?: string;
  /** The user confirmed replacing an existing file with this upload. */
  overwrite?: boolean;
  speed?: number;
  error?: string;
};

export function object(value: unknown): Frame {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Frame)
    : {};
}

export function stringValue(value: unknown, fallback = "—") {
  return value === undefined || value === null || value === ""
    ? fallback
    : String(value);
}

// A bare Windows drive ("C:") means that drive's current directory; the root
// keeps its backslash.
export function driveRoot(value: string) {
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

export const wsURL = v8WebSocketURL;

export function base64(bytes: ArrayBuffer) {
  const data = new Uint8Array(bytes);
  let binary = "";
  for (const byte of data) binary += String.fromCharCode(byte);
  return btoa(binary);
}

export function fromBase64(value: string): ArrayBuffer {
  const native = (Uint8Array as typeof Uint8Array & { fromBase64?: (value: string) => Uint8Array<ArrayBuffer> }).fromBase64;
  if (native) return native(value).buffer;
  const binary = atob(value);
  const data = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1)
    data[index] = binary.charCodeAt(index);
  return data.buffer;
}

export function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function useFileHost(preferredHostId?: string) {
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
  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  useEffect(() => {
    if (!visible) return;
    if (preferredHostId && preferredHostId !== selectedHostId)
      setSelectedHostId(preferredHostId, { syncUrl: false });
    else if (!hostId && fallbackHost)
      setSelectedHostId(fallbackHost.id, { syncUrl: false });
  }, [fallbackHost, hostId, hosts.data, preferredHostId, selectedHostId, setSelectedHostId, visible]);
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
export function fileFrameError(message: string): string {
  // A transfer reason names the side that failed (B4-04).
  const side = /^(source|destination) Agent: (.+)$/.exec(message);
  if (side) return translate(side[1] === "source" ? "inspectionFixes.errSource" : "inspectionFixes.errDestination", { reason: fileFrameError(side[2]) });
  const helper = /^restricted file helper is unavailable(?:: (.+))?$/.exec(message);
  if (helper) return translate("inspectionFixes.errHelper", { cause: helper[1] || "-" });
  const agentErrors: Record<string, string> = { "upload size is invalid": "errUploadSize", "upload chunk exceeds protocol limit": "errChunk", "download exceeds maximum size": "errDownloadSize", "upload cannot keep the file's owner": "errOwner", "upload replace failed": "errReplace" };
  const known = Object.keys(agentErrors).find((key) => message === key || message.startsWith(key + ":"));
  if (known) return translate(`inspectionFixes.${agentErrors[known]}`);
  if (message === "this is a system directory and cannot be deleted or moved here") return localize("这是系统目录，不能在这里删除或移动", "This is a system directory and cannot be deleted or moved here");
  if (message === "file path is denied") return localize("该路径不在主机允许访问的范围内", "This path is outside the host's allowed roots");
  if (message.endsWith("target already exists")) return localize("目标已存在，未做任何更改", "The target already exists; nothing was changed");
  if (message.endsWith("the directory does not exist")) return localize("目录不存在", "The directory does not exist");
  if (message === "directory removal failed") return localize("目录不为空或无法删除", "The directory is not empty or cannot be removed");
  if (message.startsWith("FILE_CONFLICT")) return localize("文件已被其他人修改，请重新读取后再保存", "The file changed on the host; reload before saving");
  // "file read failed: not found" and the like, the reason added in F-02.
  const failed = /^file (read|write) failed(?:: (.+))?$/.exec(message);
  if (failed) {
    const what = translate(failed[1] === "read" ? "inspectionFixes.fileRead" : "inspectionFixes.fileWrite");
    const reasons: Record<string, string> = { "not found": "fileNotFound", "permission denied": "fileDenied", "is a directory": "fileIsDir", "read-only file system": "fileReadOnly", "no space left": "fileNoSpace" };
    const key = failed[2] && reasons[failed[2]];
    return key ? translate(`inspectionFixes.${key}`, { what }) : failed[2] ? `${what}: ${failed[2]}` : what;
  }
  return message;
}

export function archiveErrorText(message: string) {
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

/** Opens a host's file session once when it becomes ready; reset() on
 * unmount, because the unmount closed that session. */
export function autoConnectGate() {
  let connected = "";
  return {
    shouldConnect(ready: boolean, hostId?: string) {
      if (!ready || !hostId || connected === hostId) return false;
      connected = hostId;
      return true;
    },
    reset() { connected = ""; },
  };
}

/** What the empty file list says, by how far the session got. */
export function emptyListState(state: { search: boolean; path: string; socket: boolean; connecting: boolean }): "noMatch" | "emptyDirectory" | "loading" | "connecting" | "notConnected" {
  if (state.search) return "noMatch";
  if (state.path) return "emptyDirectory";
  if (state.socket) return "loading";
  return state.connecting ? "connecting" : "notConnected";
}
