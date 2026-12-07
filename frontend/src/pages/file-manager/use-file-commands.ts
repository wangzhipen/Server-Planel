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
import "@/i18n/pages/use-file-commands";
import { translate } from "@/i18n";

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
    toast(mode === "copy" ? translate("useFileCommands.copiedItemsOpenThe", { n: items.length }) : translate("useFileCommands.cutItemsOpenThe", { n: items.length }));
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
        if (!entry.path || !entry.name) throw new Error(translate("useFileCommands.filePathMissing"));
        const target = `${directory}/${entry.name}`;
        if (target === entry.path) throw new Error(translate("useFileCommands.alreadyInThisFolder"));
        if (names.has(entry.name)) throw new Error(translate("useFileCommands.anItemWithThis"));
        if (clipboard.mode === "copy") {
          if (entry.directory) await copyFolder(request, entry.path, target);
          else await request({ action: "copy", path: entry.path, target }, 300_000);
        } else {
          if (entry.directory && fileCapabilities.directoryMove === false) throw new Error(translate("useFileCommands.thisConnectionCannotMove"));
          await request({ action: "move", path: entry.path, target });
        }
      });
      if (operationRef.current !== operation) return;
      setResultVerb(clipboard.mode === "copy" ? "copy" : "move");
      setDeleteResults(results);
      const failed = results.filter((item) => !item.success).length;
      if (clipboard.mode === "cut" && !failed) setClipboard(null);
      void loadPath(path, false);
      if (failed) setError(translate("useFileCommands.pasteFinishedSucceededFailed", { ok: results.length - failed, failed }));
      else toast(clipboard.mode === "copy" ? translate("useFileCommands.copiedHere") : translate("useFileCommands.movedHere"));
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
    if (archiveDraft.mode === "create" && !/\.(zip|tar\.gz|tgz)$/i.test(name)) { setArchiveError(translate("useFileCommands.theNameMustEnd")); return; }
    if (entries.some((entry) => entry.name === name)) { setArchiveError(translate("useFileCommands.anItemWithThis2")); return; }
    if (archiveTask && linuxTools && host.hostId) {
      setArchiveError("");
      try {
        const format = /\.zip$/i.test(name) ? "zip" : "tar.gz";
        if (archiveDraft.mode === "create") await startArchiveTask(host.hostId, { mode: "create", dir: path, items: archiveDraft.items.map((entry) => entry.name || ""), name: name.replace(/\.(zip|tar\.gz|tgz)$/i, ""), format });
        else await startArchiveTask(host.hostId, { mode: "extract", archive: archiveDraft.item.path, target: `${path.replace(/[\\/]$/, "")}/${name}` });
        toast(translate("useFileCommands.startedInTheBackground"), translate("useFileCommands.followOrCancelIt"));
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
      toast(archiveDraft.mode === "create" ? translate("useFileCommands.archiveCreated") : translate("useFileCommands.extracted"), translate("useFileCommands.filesFolders", { files: Number(result.files || 0), dirs: Number(result.dirs || 0), size: formatBytes(Number(result.bytes || 0)), skipped: skipped ? translate("useFileCommands.skippedLinksOrSpecial", { n: skipped }) : "" }));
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
    if (!/^(\/|[A-Za-z]:[\\/])/.test(next)) { setError(translate("useFileCommands.enterAFullPath")); return; }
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
    if (collision && (creation === "directory" || collision.directory)) { setNameError(translate("useFileCommands.theNameExistsChoose")); return; }
    if (collision && !overwrite) { setOverwriteNames([newName]); setOverwriteAction(() => () => void createEntry(true)); return; }
    const operation = beginOperation(); if (!operation) return;
    const request = (value: Frame, timeout?: number) => requestFile(value, timeout, operation);
    try {
      await request(creation === "directory" ? { action: "mkdir", path: `${path.replace(/[\\/]$/, "")}/${newName}` } : { action: "write", path: `${path.replace(/[\\/]$/, "")}/${newName}`, data: base64(new ArrayBuffer(0)) });
      setCreation(null); setNewName(""); void loadPath(path); toast(t(creation === "directory" ? "fileToasts.createdFolder" : "fileToasts.createdFile", { name: newName }));
    } catch (value) { setNameError(value instanceof Error ? value.message : translate("useFileCommands.createFailedYourInput")); recordError(value); }
    finally { finishOperation(operation); }
  }
  const uploadItems = [...uploads, ...recoveredTransfers];
  const fileUnavailable = !socket ? translate("useFileCommands.connectAFileSession") : busy ? translate("useFileCommands.theCurrentOperationHas") : listing ? translate("useFileCommands.readingDirectory") : undefined;
  return { runSearch, pickClipboard, paste, beginArchive, beginExtract, runArchive, goToPath, classify, createFile, createDirectory, createEntry, uploadItems, fileUnavailable };
}
