// Opening, editing, renaming, deleting and changing permissions of files.
import { fileNameError, textReadError, MAX_TEXT_BYTES, runFileBatch } from "@/lib/file-experience";
import { localize } from "@/i18n";
import { editLocally } from "@/desktop/local-edits";
import { parentPath } from "@/lib/pending-files";
import { keepVersion, moveToTrash } from "@/pages/file-tools";
import { type Entry, type FileEditor, type Frame, base64, object } from "@/pages/file-manager/shared";
import { base64Bytes, decodeText, dropPartialFirstLine, type Decoded } from "@/lib/file-encoding";
import "@/i18n/pages/file-editor";
import "@/i18n/pages/file-toasts";
import "@/i18n/pages/desktop-grants";
import type { useFileManagerState } from "@/pages/file-manager/use-file-manager-state";
import type { useFileSession } from "@/pages/file-manager/use-file-session";

export function useFileActions(ctx: ReturnType<typeof useFileManagerState> & ReturnType<typeof useFileSession>) {
  const { beginOperation, editor, editorRef, entries, fileCapabilities, finishOperation, host, linuxTools, loadPath, moveMode, operationRef, path, pendingDelete, pendingRename, permissionEntry, permissionMode, recordError, renameName, requestFile, retryRef, search, selected, setConflictContent, setDeleteResults, setDirSizes, setEditor, setError, setMoveMode, setNameError, setOverwriteAction, setOverwriteNames, setPendingDelete, setPendingRename, setPermissionEntry, setPermissionError, setRenameName, setResultVerb, setSelected, socketGenerationRef, t, toast, useTrash } = ctx;
  // In the client: the file opens in a program on this computer and each save comes back here.
  async function editOnComputer(entry: Entry, choose: boolean) {
    if (!entry.path || entry.directory || !host.hostId) return;
    if (entry.size !== undefined && entry.size > MAX_TEXT_BYTES) { setError(localize("文件超过 256 KiB，不能用本机程序编辑", "The file is larger than 256 KiB and can't be edited on this computer")); return; }
    setError("");
    const problem = await editLocally(host.hostId, entry.path, entry.name || entry.path, choose);
    if (!problem) toast(localize("已在本机打开 {name}", "Opened {name} on this computer").replace("{name}", entry.name || entry.path), localize("保存后会自动传回服务器并核验", "Each save goes back to the server and is verified"));
    else setError(problem === "refused" ? t("desktopGrants.refused") : problem === "too large" ? localize("文件超过可编辑范围或不是完整文本", "The file is too large or isn't complete text") : localize("没能在本机打开：{p}", "Couldn't open it on this computer: {p}").replace("{p}", problem));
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
  // The text of a read: UTF-8 as sent, another encoding from the raw bytes
  // newer executors send along (older ones keep the old refusal).
  function decodeRead(item: Record<string, unknown>): Decoded {
    const content = item.content;
    if (typeof content !== "string") throw new Error(textReadError(content, undefined, true));
    if (!content.includes("�") && !content.includes("\0")) return { text: content, encoding: "utf-8" };
    if (typeof item.raw === "string") {
      const decoded = decodeText(base64Bytes(item.raw), item.eof !== false);
      if (!decoded) throw new Error(t("fileEditor.binary"));
      return decoded;
    }
    throw new Error(textReadError(content, undefined, true) || t("fileEditor.binary"));
  }
  /** Opens a file to edit; one over 256 KiB opens as a read-only preview of
   * its start or end. */
  async function openFile(entry: Entry, part: "head" | "tail" = "head") {
    if (!entry.path || entry.directory || operationRef.current) return;
    const size = entry.size;
    const large = size !== undefined && size > MAX_TEXT_BYTES;
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    const nextEditor: FileEditor = {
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
        offset: large && part === "tail" ? size - MAX_TEXT_BYTES : 0,
        length: MAX_TEXT_BYTES,
      });
      const item = object(frame.payload);
      // A small file must arrive whole to be editable.
      if (!large && item.eof === false) throw new Error(textReadError("", MAX_TEXT_BYTES + 1, false));
      const decoded = decodeRead(item);
      if (nextEditor.generation !== socketGenerationRef.current) return;
      const text = large && part === "tail" ? dropPartialFirstLine(decoded.text) : decoded.text;
      const loaded: FileEditor = { ...nextEditor, content: text, baseline: text, revision: typeof item.revision === "string" ? item.revision : undefined, encoding: decoded.encoding, readOnly: large ? "large" : decoded.encoding !== "utf-8" ? "encoding" : undefined, preview: large ? { part, size } : undefined };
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
      toast(moveMode ? t("fileToasts.moved", { path: target }) : t("fileToasts.renamed", { name: renameName }));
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
    // A preview or text in another encoding is not written back as is.
    if (current.readOnly) return false;
    if (current.generation !== socketGenerationRef.current) { setError(localize("连接已变化，需先重连并核对远端版本；草稿已保留", "The connection changed; reconnect and check the remote version first. Your draft is kept")); return false; }
    const bytes = new TextEncoder().encode(current.content);
    if (bytes.length >= MAX_TEXT_BYTES) { setError(localize("文本达到 256 KiB 边界，无法保证完整读回；草稿已保留", "The text reaches the 256 KiB limit and cannot be fully read back; your draft is kept")); return false; }
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    setError("");
    retryRef.current = null;
    try {
      const beforeWrite = object((await request({ action: "read", path: current.path, offset: 0, length: MAX_TEXT_BYTES })).payload);
      // A file converted from another encoding reads back garbled as UTF-8, so
      // its version decides whether it changed.
      const invalid = current.converted ? (typeof beforeWrite.content !== "string" || beforeWrite.eof === false ? textReadError(beforeWrite.content, MAX_TEXT_BYTES + 1, false) : "") : textReadError(beforeWrite.content, undefined, beforeWrite.eof);
      if (invalid) throw new Error(invalid + localize("；草稿已保留", "; your draft is kept"));
      if (!overwrite && (current.converted ? beforeWrite.revision !== current.revision : beforeWrite.content !== current.baseline)) {
        if (current.converted) {
          setConflictContent(null);
          setOverwriteNames([t("fileEditor.changedSinceOpen", { name: current.name })]);
          setOverwriteAction(() => () => void saveFile(true));
          return false;
        }
        setConflictContent(beforeWrite.content as string);
        setOverwriteNames([current.name + localize("（远端内容已改变）", " (remote content changed)")]);
        setOverwriteAction(() => () => void saveFile(true));
        return false;
      }
      if (typeof beforeWrite.revision !== "string" || (!overwrite && !current.revision)) throw new Error(localize("当前执行器未提供版本保护，请更新 Agent 后保存；草稿已保留", "This executor has no version protection; update the Agent before saving. Your draft is kept"));
      if (host.hostId && !current.converted && typeof beforeWrite.content === "string" && beforeWrite.content !== current.content) await keepVersion(host.hostId, current.path, beforeWrite.content);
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
      setEditor((value) => value && value.path === current.path ? { ...value, baseline: current.content, converted: false, encoding: "utf-8", revision: typeof readback.revision === "string" ? readback.revision : undefined } : value);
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
  return { editOnComputer, measureFolders, openFile, removeSelected, beginRename, confirmRename, confirmRemove, changePermissions, saveFile };
}
