// The file session: one socket per host, requests matched to their replies,
// listing a folder, connecting and reconnecting.
import type { LeaveDetail } from "@/lib/workspace-leave";
import { textReadError, MAX_TEXT_BYTES } from "@/lib/file-experience";
import { useEffect, useRef } from "react";
import { v8FileURL } from "@/api/v8";
import { localize } from "@/i18n";
import { errorMessage } from "@/errors";
import { type Entry, type Frame, type PendingFileRequest, type UploadItem, autoConnectGate, fileFrameError, fromBase64, object, stringValue, successfulFileResponse, wsURL } from "@/pages/file-manager/shared";
import type { useFileManagerState } from "@/pages/file-manager/use-file-manager-state";

export function useFileSession(ctx: ReturnType<typeof useFileManagerState>) {
  const { busy, connecting, dirty, downloadRef, editor, editorRef, host, listGeneration, message, operationRef, path, pendingRef, queueRef, ready, retryRef, routeScope, setBusy, setConnecting, setCreation, setDeleteResults, setDirSizes, setDownloadProgress, setEditor, setEntries, setError, setFileCapabilities, setLeaveAction, setListing, setOverwriteAction, setPath, setPathDraft, setPendingDelete, setPendingRename, setRoots, setSearch, setSearchDraft, setSelected, setSocket, setUploads, socketGenerationRef, socketRef, t, uploadFilesRef } = ctx;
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
      setPath(nextPath); setEntries(frame.payload as Entry[]); setSearch(null); setSearchDraft(""); setPathDraft(null); if (clearError) setError("");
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
  const autoConnect = useRef(autoConnectGate()).current;
  useEffect(() => {
    if (autoConnect.shouldConnect(ready, host.hostId)) connect();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready, host.hostId]);
  // An unmount closes the session, so a remount connects again.
  useEffect(() => () => autoConnect.reset(), [autoConnect]);
  return { recordError, beginOperation, finishOperation, askLeave, closeEditor, send, requestFile, settleFileRequest, rejectPendingFileRequests, updateUpload, loadPath, connect };
}
