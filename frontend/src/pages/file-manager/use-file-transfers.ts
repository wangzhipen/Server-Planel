// Uploads and downloads: chunked over the session, resumable on the server,
// from drops, the local pane and the desktop clipboard.
import "@/i18n/pages/file-folders";
import { fileNameError } from "@/lib/file-experience";
import { collectDropped, DropTooLargeError, hasFolder, takeDropEntries } from "@/lib/drop-folders";
import { formatBytes } from "@/lib/formatters";

// What an Agent without staged uploads accepts in one upload.
const LEGACY_UPLOAD_LIMIT = 256 * 1024 * 1024;
import { useEffect, useRef, useState, type ChangeEvent, type DragEvent } from "react";
import { File } from "lucide-react";
import { v8Api } from "@/api/v8";
import { localize } from "@/i18n";
import { errorMessage } from "@/errors";
import { isDesktop } from "@/lib/desktop";
import { saveWithClient } from "@/lib/client-downloads";
import { parentPath, peekFiles, PENDING_FILES_EVENT, takeFiles } from "@/lib/pending-files";
import { readLocalFile, type LocalEntry, type RemoteDrag } from "@/lib/local-files";
import { type Entry, type Frame, type UploadItem, base64, object, requireSuccess } from "@/pages/file-manager/shared";
import type { useFileManagerState } from "@/pages/file-manager/use-file-manager-state";
import type { useFileSession } from "@/pages/file-manager/use-file-session";
import type { useFileActions } from "@/pages/file-manager/use-file-actions";

export function useFileTransfers(ctx: ReturnType<typeof useFileManagerState> & ReturnType<typeof useFileSession> & ReturnType<typeof useFileActions>) {
  const { beginOperation, busy, desktopClipboard, downloadRef, entries, fileCapabilities, finishOperation, host, listing, loadPath, operationRef, path, pendingServerCancel, recordError, rejectPendingFileRequests, requestFile, selected, serverTransfers, setDownloadProgress, setDropping, setError, setOverwriteAction, setOverwriteNames, setPendingServerCancel, setRemoteClipboardFiles, setSelected, setSocket, setUploads, socket, socketGenerationRef, socketRef, t, toast, updateUpload, uploadCancelRef, uploadFilesRef, visibleEntries } = ctx;
  async function transferUpload(
    item: UploadItem,
    file: File,
    directory: string,
    owner: symbol,
    overwrite = false,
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
    // A current Agent writes a hidden file and moves it into place at the
    // end: a retry continues where the last attempt stopped, and an existing
    // file is replaced only when the user confirmed it (B4-01/B4-02).
    const staged = fileCapabilities.stagedUpload === true;
    const chunkSize = staged ? Math.min(Math.max(Number(fileCapabilities.uploadChunk) || 0, 64 * 1024), 512 * 1024) : 64 * 1024;
    try {
      const begun = await request({
        action: "upload.begin",
        path: target,
        size: file.size,
        offset: 0,
        ...(staged ? { staged: true, resume: true, overwrite } : {}),
      });
      const resumeAt = staged ? Math.min(Math.max(Number(object(begun.payload).offset) || 0, 0), file.size) : 0;
      const startedFrom = resumeAt;
      if (resumeAt > 0) updateUpload(item.id, { uploaded: resumeAt });
      for (let offset = resumeAt; offset < file.size; offset += chunkSize) {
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
          speed: (uploaded - startedFrom) / Math.max((Date.now() - startedAt) / 1000, 0.001),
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
    const dropped = takeDropEntries(items);
    if (hasFolder(dropped)) { void startFolderUpload(dropped); return; }
    startUpload(Array.from(event.dataTransfer.files));
  }
  // A dropped folder is uploaded with its folders: they are created first,
  // then each file goes into its own. An existing folder of the same name is
  // not merged into.
  async function startFolderUpload(dropped: FileSystemEntry[]) {
    if (operationRef.current) return;
    const clash = dropped.find((entry) => entries.some((existing) => existing.name === entry.name));
    if (clash) { setError(t("fileFolders.folderExists", { name: clash.name })); return; }
    let collected: Awaited<ReturnType<typeof collectDropped>>;
    try {
      collected = await collectDropped(dropped);
    } catch (value) {
      setError(value instanceof DropTooLargeError ? t("fileFolders.tooMany", { limit: value.limit }) : t("fileFolders.readFailed", { error: errorMessage(value, t) }));
      return;
    }
    const { files, dirs } = collected;
    if ([...files.map((item) => item.file.name), ...dirs.map((dir) => dir.split("/").pop() || "")].some((name) => fileNameError(name))) { setError(localize("上传名称不合法或与目录冲突，请更名后重试", "An upload name is invalid or clashes with a directory; rename and retry")); return; }
    const limit = Number(fileCapabilities.maxTransfer) > 0 ? Number(fileCapabilities.maxTransfer) : LEGACY_UPLOAD_LIMIT;
    const tooLarge = files.find((item) => item.file.size > limit);
    if (tooLarge) { setError(t(limit === LEGACY_UPLOAD_LIMIT ? "inspectionFixes.uploadTooLargeOldAgent" : "inspectionFixes.uploadTooLarge", { name: tooLarge.file.name, limit: formatBytes(limit) })); return; }
    await uploadFiles(files.map((item) => item.file), false, [], files.map((item) => item.dir), dirs);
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
      if (waiting.entries?.length) void startFolderUpload(waiting.entries);
      else if (waiting.files?.length) startUpload(waiting.files);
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
    // Say the limit before sending anything (B4-03).
    const limit = Number(fileCapabilities.maxTransfer) > 0 ? Number(fileCapabilities.maxTransfer) : LEGACY_UPLOAD_LIMIT;
    const tooLarge = files.find((f) => f.size > limit);
    if (tooLarge) { setError(t(limit === LEGACY_UPLOAD_LIMIT ? "inspectionFixes.uploadTooLargeOldAgent" : "inspectionFixes.uploadTooLarge", { name: tooLarge.name, limit: formatBytes(limit) })); return; }
    if (conflicts.length && fileCapabilities.stagedUpload !== true) { setError(t("inspectionFixes.overwriteNeedsAgent")); return; }
    if (conflicts.length) { setOverwriteNames(conflicts.map((f) => f.name)); setOverwriteAction(() => () => void uploadFiles(files, copyAfter, conflicts.map((f) => f.name))); }
    else void uploadFiles(files, copyAfter);
  }
  // dirOf, for a dropped folder, is each file's folder below the current one;
  // makeDirs are the folders to create first (empty ones included).
  async function uploadFiles(files: File[], copyAfter = false, replace: string[] = [], dirOf: string[] = [], makeDirs: string[] = []) {
    if (!files.length && !makeDirs.length) return;
    if (!path || busy) return;
    const base = path.replace(/[\\/]$/, "");
    const items = files.map((file, index) => ({
      id: `${Date.now()}-${index}-${file.name}`,
      name: dirOf[index] ? `${dirOf[index]}/${file.name}` : file.name,
      size: file.size,
      uploaded: 0,
      status: "pending" as const,
      overwrite: replace.includes(file.name),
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
      for (const dir of makeDirs) {
        try {
          await request({ action: "mkdir", path: `${base}/${dir}` });
        } catch (value) {
          setError(t("fileFolders.mkdirFailed", { name: dir, error: errorMessage(value, t) }));
          for (const item of items) updateUpload(item.id, { status: "cancelled" });
          void loadPath(path, false);
          return;
        }
      }
      for (const item of items) {
        if (uploadCancelRef.current) {
          updateUpload(item.id, { status: "cancelled" });
          continue;
        }
        const file = uploadFilesRef.current.get(item.id);
        if (file) {
          const dir = dirOf[items.indexOf(item)];
          const directory = dir ? `${base}/${dir}` : path;
          const complete = await transferUpload(item, file, directory, operation, !dir && replace.includes(file.name));
          if (complete) uploadedPaths.push(`${directory.replace(/[\\/]$/, "")}/${file.name}`);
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
      if (await transferUpload(item, file, path, operation, item.overwrite === true)) loadPath(path);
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
  return { transferUpload, upload, dropEnabled, dropFiles, pendingTick, setPendingTick, pendingTriedRef, uploadLocal, downloadToLocal, startUpload, uploadFiles, copyToDesktopClipboard, readDesktopClipboard, cancelUpload, resumeServerTransfer, confirmServerCancel, retryUpload, download, cancelDownload };
}
