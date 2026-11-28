// Search, copy and paste, archives, creating files and the derived state the
// views need.
import { fileNameError, runFileBatch } from "@/lib/file-experience";
import { Archive, File, FileSymlink, Folder, FolderSymlink, Image } from "lucide-react";
import "@/i18n/pages/file-link";
import "@/i18n/pages/file-toasts";
import "@/i18n/pages/file-folders";
import { freeName } from "@/pages/file-manager/free-name";
import { localize } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatBytes } from "@/lib/formatters";
import { startArchiveTask } from "@/pages/file-tools";
import { type Entry, type Frame, archiveErrorText, base64, driveRoot, entryKind, object } from "@/pages/file-manager/shared";
import type { useFileManagerState } from "@/pages/file-manager/use-file-manager-state";
import type { useFileSession } from "@/pages/file-manager/use-file-session";
import type { useFileActions } from "@/pages/file-manager/use-file-actions";
import type { useFileTransfers } from "@/pages/file-manager/use-file-transfers";

// The most files one folder copy goes through.
const FOLDER_COPY_LIMIT = 5000;

export function useFileCommands(ctx: ReturnType<typeof useFileManagerState> & ReturnType<typeof useFileSession> & ReturnType<typeof useFileActions> & ReturnType<typeof useFileTransfers>) {
  const { archiveDraft, archiveTask, beginOperation, busy, clipboard, creation, entries, fileCapabilities, finishOperation, host, linuxTools, listing, loadPath, newName, operationRef, path, recordError, recoveredTransfers, requestFile, searchDraft, selected, setArchiveDraft, setArchiveError, setClipboard, setCreation, setDeleteResults, setError, setNameError, setNewName, setOverwriteAction, setOverwriteNames, setResultVerb, setSearch, setSelected, socket, t, toast, uploads, visibleEntries } = ctx;
  // A folder is copied as its tree: each folder is made, each file copied by
  // the host. Links to folders are left out, so a link loop cannot run on.
  // Stops past FOLDER_COPY_LIMIT files; what was copied stays.
  async function copyFolder(request: (value: Frame, timeout?: number) => Promise<Frame>, from: string, to: string) {
    if (to.startsWith(`${from.replace(/[\\/]$/, "")}/`)) throw new Error(t("fileFolders.copyIntoItself"));
    let copied = 0;
    const walk = async (source: string, target: string) => {
      await request({ action: "mkdir", path: target });
      const listing = await request({ action: "list", path: source });
      if (!Array.isArray(listing.payload)) throw new Error(t("fileFolders.copyNotList", { name: source }));
      for (const child of listing.payload as Entry[]) {
        if (!child.name || child.name === "." || child.name === "..") continue;
        const childSource = child.path || `${source.replace(/[\\/]$/, "")}/${child.name}`;
        const childTarget = `${target.replace(/[\\/]$/, "")}/${child.name}`;
        if (child.directory) {
          if (!child.symlink) await walk(childSource, childTarget);
          continue;
        }
        if (++copied > FOLDER_COPY_LIMIT) throw new Error(t("fileFolders.copyTooMany", { limit: FOLDER_COPY_LIMIT }));
        await request({ action: "copy", path: childSource, target: childTarget }, 300_000);
      }
    };
    await walk(from, to);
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
          if (entry.directory) await copyFolder(request, entry.path, target);
          else await request({ action: "copy", path: entry.path, target }, 300_000);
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
    setArchiveDraft({ mode: "extract", item: entry, name: freeName(String(entry.name || "archive").replace(/\.(zip|tar\.gz|tgz|tar)$/i, ""), entries.map((item) => String(item.name || ""))) });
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
  const classify = (entry: Entry): { label: string; icon: typeof File; title?: string } => {
    switch (entryKind(entry)) {
      case "link": return { label: t("fileLink.type"), icon: entry.directory ? FolderSymlink : FileSymlink, title: entry.target ? t("fileLink.pointsTo", { target: entry.target }) : undefined };
      case "directory": return { label: t("core.directoryType"), icon: Folder };
      case "image": return { label: t("core.imageType"), icon: Image };
      case "archive": return { label: t("core.archiveType"), icon: Archive };
      case "text": return { label: t("core.textType"), icon: File };
      default: return { label: t("core.otherType"), icon: File };
    }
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
      setCreation(null); setNewName(""); void loadPath(path); toast(t(creation === "directory" ? "fileToasts.createdFolder" : "fileToasts.createdFile", { name: newName }));
    } catch (value) { setNameError(value instanceof Error ? value.message : localize("创建失败，输入已保留", "Create failed; your input is kept")); recordError(value); }
    finally { finishOperation(operation); }
  }
  const uploadItems = [...uploads, ...recoveredTransfers];
  const fileUnavailable = !socket ? localize("请先连接文件会话", "Connect a file session first") : busy ? localize("当前操作尚未完成", "The current operation has not finished") : listing ? localize("正在读取目录", "Reading directory") : undefined;
  return { runSearch, pickClipboard, paste, beginArchive, beginExtract, runArchive, goToPath, classify, createFile, createDirectory, createEntry, uploadItems, fileUnavailable };
}
