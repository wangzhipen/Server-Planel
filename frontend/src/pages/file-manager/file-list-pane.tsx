import { LoadingState } from "@/components/ui/states";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { virtualWindow } from "@/lib/data-table";
// The listing of a folder, beside the local pane when it is open.
import { MAX_TEXT_BYTES } from "@/lib/file-experience";
import { ClipboardPaste, Copy, FileArchive, FolderInput, CornerLeftUp, Download, File, FolderOpen, Pencil, Plus, RefreshCw, Scissors, Search, Trash2, Upload, X, MonitorUp, HardDrive, KeyRound, Send, TextSearch, Recycle, MoreHorizontal, Link2, Share2 } from "lucide-react";
import { DropdownMenu } from "@/components/ui/dropdown-menu";
import { openContextMenu } from "@/lib/context-menu";
import { handFilesToAgent } from "@/pages/file-manager/hand-off";
import { copyItem } from "@/lib/entity-menus";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import "@/i18n/pages/file-session";
import { localize } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { isDesktop } from "@/lib/desktop";
import { isLinuxHost, toggleFavourite } from "@/lib/file-tools";
import { REMOTE_DRAG, markDragOrigin, type RemoteDrag } from "@/lib/local-files";
import { LocalPane } from "@/pages/local-pane";
import { FavouriteFolders } from "@/pages/file-tools";
import { emptyListState, stringValue } from "@/pages/file-manager/shared";
import type { FileManagerController } from "@/pages/file-manager-page";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { FetchDialog, ShareDialog, SharesDialog } from "@/pages/file-manager/share-fetch";
import { FileDistDialog } from "@/pages/file-manager/file-dist";
import "@/i18n/pages/file-dist";
import { useSession } from "@/pages/k8s/k8s-data";
import "@/i18n/pages/file-share";

/** Folders longer than this draw only the rows in view. */
export const FILE_WINDOW_THRESHOLD = 300;

export function FileListPane({ fm }: { fm: FileManagerController }) {
  const { allSelected, askLeave, beginArchive, beginExtract, beginRename, busy, classify, clipboard, createDirectory, createFile, dirSizes, download, downloadToLocal, dropEnabled, editOnComputer, entries, favourites, fileCapabilities, fileUnavailable, goToPath, host, linuxTools, listing, loadPath, localOpen, measureFolders, openFile, parent, paste, path, pathDraft, pickClipboard, removeSelected, roots, runSearch, search, searchDraft, selected, setBulkPermissions, setClipboard, setFavourites, setGrepOpen, setPathDraft, setPendingDelete, setPermissionEntry, setPermissionError, setPermissionMode, setSearch, setSearchDraft, setSelected, setSendPaths, setTrashOpen, socket, t, toggleLocal, upload, uploadInputRef, uploadLocal, visibleEntries } = fm;
  // A folder with thousands of entries draws only the rows in view.
  const scroller = useRef<HTMLDivElement>(null);
  const session = useSession();
  const isAdmin = (session.data as { user?: { role?: string } } | undefined)?.user?.role === "admin";
  const [shareEntry, setShareEntry] = useState<{ path: string; name: string } | null>(null);
  const [sharesOpen, setSharesOpen] = useState(false);
  const [fetchOpen, setFetchOpen] = useState(false);
  const [distSource, setDistSource] = useState("");
  const [scroll, setScroll] = useState({ top: 0, height: 600 });
  const [rowHeight, setRowHeight] = useState(44);
  const windowed = visibleEntries.length > FILE_WINDOW_THRESHOLD;
  const slice = windowed ? virtualWindow(scroll.top, scroll.height, rowHeight, visibleEntries.length) : null;
  const rows = slice ? visibleEntries.slice(slice.start, slice.end) : visibleEntries;
  useLayoutEffect(() => {
    if (!windowed) return;
    const row = scroller.current?.querySelector<HTMLElement>("tbody tr[data-row]");
    const height = row?.getBoundingClientRect().height;
    if (height && Math.abs(height - rowHeight) > 0.5) setRowHeight(height);
  });
  // A new folder or search starts at the top.
  useEffect(() => {
    if (scroller.current) scroller.current.scrollTop = 0;
    setScroll((value) => ({ ...value, top: 0 }));
  }, [path, search]);
  return (
    <>
      <div className={localOpen ? "grid min-h-0 flex-1 items-stretch gap-3 lg:grid-cols-[minmax(16rem,24rem)_minmax(0,1fr)]" : "flex min-h-0 flex-1 flex-col"}>
      {localOpen && (
        <LocalPane
          onUpload={(root, entry) => void uploadLocal(root, entry)}
          onDownload={downloadToLocal}
          uploadDisabled={dropEnabled ? undefined : fileUnavailable}
          onClose={toggleLocal}
          remotePath={path}
          remoteFiles={entries
            .filter((item) => !item.directory && item.name && item.path)
            .map((item) => ({
              rel: item.name || "",
              name: item.name || "",
              path: item.path || "",
              size: Number(item.size) || 0,
              modified: item.modifiedAt ? Math.floor(Date.parse(item.modifiedAt) / 1000) || 0 : 0,
            }))}
        />
      )}
      <Card className="flex min-h-0 min-w-0 flex-1 flex-col">
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="min-w-0 flex-1">
              <CardTitle>{t("core.filePath")}</CardTitle>
              <CardDescription className="truncate" title={path || undefined}>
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
        <CardContent className="flex min-h-0 flex-1 flex-col">
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <form className="flex min-w-0 flex-1 basis-72 items-center gap-1" onSubmit={(event) => { event.preventDefault(); goToPath(pathDraft ?? path); }}>
              <Input aria-label={localize("当前路径", "Current path")} value={pathDraft ?? path} onChange={(event) => setPathDraft(event.target.value)} onBlur={() => { if (pathDraft === path) setPathDraft(null); }} disabled={!socket} placeholder="/var/www" spellCheck={false} className="min-w-0 flex-1 font-mono" />
              <Button type="submit" size="sm" variant="outline" disabled={!socket || listing || pathDraft === null || pathDraft === path}>{localize("前往", "Go")}</Button>
              <Button type="button" size="sm" variant="ghost" aria-label={localize("刷新", "Refresh")} onClick={() => path && void loadPath(path)} disabled={!socket || !path || listing}><RefreshCw className={`h-4 w-4 ${listing ? "animate-spin" : ""}`} /></Button>
            </form>
            <form className="flex items-center gap-1" onSubmit={(event) => { event.preventDefault(); void runSearch(); }}>
              <Input aria-label={localize("搜索文件名", "Search file names")} value={searchDraft} onChange={(event) => { setSearchDraft(event.target.value); if (!event.target.value) setSearch(null); }} disabled={!socket || !path} placeholder={localize("搜索文件名", "Search names")} className="w-40" />
              <Button type="submit" size="sm" variant="outline" disabled={!socket || !path || busy || !searchDraft.trim()}><Search className="h-4 w-4" />{localize("搜索", "Search")}</Button>
            </form>
          </div>
          {socket && host.hostId && <FavouriteFolders folders={favourites} current={path} disabled={listing || busy} onOpen={(folder) => askLeave(() => void loadPath(folder))} onToggle={() => setFavourites(toggleFavourite(host.hostId as string, path))} />}
          {roots.length > 1 && <div className="mb-3 flex flex-wrap gap-1 text-xs">{roots.map((root) => <Button key={root} variant="ghost" size="inline" aria-pressed={path === root} disabled={!socket || listing} onClick={() => void loadPath(root)} className={`rounded-md border px-2 py-1 font-mono text-xs font-normal ${path === root ? "border-primary bg-primary/10 text-foreground" : ""}`}>{root}</Button>)}</div>}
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
              <span className="sr-only sm:not-sr-only">{t("core.up")}</span>
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={createDirectory}
              disabled={!socket || !path || busy || listing} disabledReason={fileUnavailable}
            >
              <Plus className="h-4 w-4" />
              <span className="sr-only sm:not-sr-only">{t("core.newFolder")}</span>
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={createFile}
              disabled={!socket || !path || busy || listing} disabledReason={fileUnavailable}
            >
              <File className="h-4 w-4" />
              <span className="sr-only sm:not-sr-only">{t("core.newFile")}</span>
            </Button>
            <Button size="sm" variant="outline" onClick={() => uploadInputRef.current?.click()} disabled={!socket || busy || listing} disabledReason={fileUnavailable}><Upload className="h-4 w-4" /><span className="sr-only sm:not-sr-only">{t("core.upload")}</span></Button>
            <Input ref={uploadInputRef} type="file" aria-label={localize("上传文件", "Upload files")} multiple className="hidden" onChange={upload} disabled={!socket || busy || listing} />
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
              <span className="sr-only sm:not-sr-only">{t("core.rename")}</span>
            </Button>
            <Button size="sm" variant="outline" onClick={() => pickClipboard("copy")} disabled={!selected.length || !socket || busy}><Copy className="h-4 w-4" /><span className="sr-only sm:not-sr-only">{localize("复制", "Copy")}</span></Button>
            <Button size="sm" variant="outline" onClick={() => pickClipboard("cut")} disabled={!selected.length || !socket || busy || fileCapabilities.noReplaceMove !== true} disabledReason={fileCapabilities.noReplaceMove !== true ? localize("当前执行器未声明目标不覆盖能力", "This executor does not declare no-overwrite moves") : undefined}><Scissors className="h-4 w-4" /><span className="sr-only sm:not-sr-only">{localize("剪切", "Cut")}</span></Button>
            <DropdownMenu
              label={t("inspectionFixes.moreActions")}
              trigger={<span className="inline-flex h-9 items-center gap-1.5 rounded-md border px-3 text-sm"><MoreHorizontal className="h-4 w-4" /><span className="sr-only sm:not-sr-only">{t("inspectionFixes.moreActions")}</span></span>}
              items={[
                { label: localize("压缩", "Compress"), icon: <FileArchive className="h-4 w-4" />, onSelect: beginArchive, disabled: !selected.length || !socket || busy || fileCapabilities.archive !== true, hint: fileCapabilities.archive !== true ? localize("当前执行器版本不支持压缩，请升级 Agent", "This executor cannot create archives; upgrade the Agent") : undefined },
                ...(fileCapabilities.dirSize === true ? [{ label: localize("计算文件夹大小", "Folder sizes"), icon: <HardDrive className="h-4 w-4" />, onSelect: () => void measureFolders(visibleEntries), disabled: !socket || busy || listing || !visibleEntries.some((entry) => entry.directory) }] : []),
                ...(linuxTools ? [{ label: localize("权限/所有者", "Mode/owner"), icon: <KeyRound className="h-4 w-4" />, onSelect: () => setBulkPermissions([...selected]), disabled: !selected.length || busy }] : []),
                ...((host.hosts.data?.hosts.length || 0) > 1 ? [{ label: localize("发送到其他主机", "Send to host"), icon: <Send className="h-4 w-4" />, onSelect: () => setSendPaths(visibleEntries.filter((entry) => entry.path && !entry.directory && selected.includes(entry.path)).map((entry) => entry.path as string)), disabled: busy || !visibleEntries.some((entry) => entry.path && !entry.directory && selected.includes(entry.path)), hint: busy || visibleEntries.some((entry) => entry.path && !entry.directory && selected.includes(entry.path)) ? undefined : t("inspectionFixes.selectFilesFirst") }] : []),
                ...(linuxTools && isAdmin ? [{ label: t("fileShare.fetchMenu"), icon: <Download className="h-4 w-4" />, onSelect: () => setFetchOpen(true), disabled: !path }, { label: t("fileShare.manage"), icon: <Link2 className="h-4 w-4" />, onSelect: () => setSharesOpen(true) }, ...((host.hosts.data?.hosts.length || 0) > 1 ? [{ label: t("fileDist.menu"), icon: <Share2 className="h-4 w-4" />, onSelect: () => setDistSource(selected.length === 1 ? selected[0] : path), disabled: !path }] : [])] : []),
                ...(linuxTools ? [{ label: localize("搜索内容", "Search contents"), icon: <TextSearch className="h-4 w-4" />, onSelect: () => setGrepOpen(true), disabled: !socket }] : []),
                ...(host.hostId && isLinuxHost(host.host?.os) ? [{ label: localize("回收站", "Recycle bin"), icon: <Recycle className="h-4 w-4" />, onSelect: () => setTrashOpen(true) }] : []),
              ]}
            />
            {/* Shown once something is selected: a red button with nothing to
                delete only draws the eye. */}
            {selected.length > 0 && (
              <Button
                size="sm"
                variant="destructive"
                onClick={removeSelected}
                disabled={!socket || busy}
              >
                <Trash2 className="h-4 w-4" />
                {t("core.batchDelete", { count: selected.length })}
              </Button>
            )}
          </div>
          {listing ? (
            <LoadingState />
          ) : visibleEntries.length ? (
            <Table wrapper={{ ref: scroller, className: "min-h-0 flex-1 overflow-auto", onScroll: windowed ? (event) => { const box = event.currentTarget; setScroll({ top: box.scrollTop, height: box.clientHeight }); } : undefined }}>
              <TableHeader className="sticky top-0 z-[1] bg-card">
                <TableRow>
                  <TableHead className="w-10"><Checkbox aria-label={localize("全选", "Select all")} checked={allSelected} onChange={() => setSelected(allSelected ? [] : visibleEntries.map((entry) => entry.path || entry.name || "").filter(Boolean))} /></TableHead>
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
                {slice && slice.before > 0 && <tr aria-hidden style={{ height: slice.before }} />}
                {rows.map((entry) => {
                  const key = entry.path || entry.name || "";
                  const checked = selected.includes(key);
                  const kind = classify(entry);
                  const KindIcon = kind.icon;
                  return (
                    <TableRow
                      key={key}
                      data-row
                      style={windowed ? { height: rowHeight } : undefined}
                      draggable={isDesktop() && !entry.directory && Boolean(entry.path)}
                      onDragStart={(event) => {
                        // Every selected file goes along when a selected one is dragged.
                        const group = checked ? visibleEntries.filter((item) => !item.directory && item.path && selected.includes(item.path)) : [entry];
                        const payload: RemoteDrag[] = group.map((item) => ({ path: item.path as string, name: item.name || "download", size: item.size }));
                        event.dataTransfer.setData(REMOTE_DRAG, JSON.stringify(payload));
                        markDragOrigin(event.dataTransfer);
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
                          !entry.directory && linuxTools && isAdmin && entry.path ? { label: t("fileShare.menu"), icon: <Link2 className="h-4 w-4" />, onSelect: () => setShareEntry({ path: entry.path || "", name: entry.name || "" }) } : null,
                          linuxTools && isAdmin && entry.path && (host.hosts.data?.hosts.length || 0) > 1 ? { label: t("fileDist.menu"), icon: <Share2 className="h-4 w-4" />, onSelect: () => setDistSource(entry.path || "") } : null,
                          isDesktop() && !entry.directory && (entry.size === undefined || entry.size <= MAX_TEXT_BYTES) ? { label: localize("用本机程序打开", "Open on this computer"), icon: <MonitorUp className="h-4 w-4" />, disabled: !idle, onSelect: () => void editOnComputer(entry, false) } : null,
                          "separator",
                          { label: t("core.rename"), disabled: !idle || !canMove, onSelect: () => beginRename(entry) },
                          { label: localize("移动到…", "Move to…"), disabled: !idle || !canMove, onSelect: () => beginRename(entry, true) },
                          { label: localize("修改权限", "Permissions"), disabled: busy || fileCapabilities.chmod !== true, onSelect: () => { setPermissionEntry(entry); setPermissionMode(entry.mode || ""); setPermissionError(""); } },
                          { label: localize("删除", "Delete"), destructive: true, disabled: !idle || !entry.path, onSelect: () => setPendingDelete([entry]) },
                          "separator",
                          handFilesToAgent(checked ? visibleEntries.filter((item) => item.path && selected.includes(item.path)) : [entry], host.host?.name || host.hostId || "", t),
                          copyItem(localize("复制路径", "Copy path"), entry.path),
                          copyItem(localize("复制名称", "Copy name"), entry.name),
                        ], entry.name);
                      }}
                    >
                      <TableCell>
                        <Checkbox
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
                      <TableCell className="min-w-[12rem]">
                        <Button
                          variant="link"
                          size="inline"
                          className={windowed ? "flex max-w-[24rem] items-center justify-start gap-2 truncate text-left font-medium text-foreground" : "flex max-w-[24rem] items-center justify-start gap-2 whitespace-normal text-left font-medium text-foreground"}
                          title={entry.name}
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
                          {/* Long names stay within two lines; the full name is the title (U-03). */}
                          <span className={windowed ? "min-w-0 truncate" : "line-clamp-2 min-w-0 break-all"}>{entry.name}</span>
                        </Button>
                        {search && <p className={windowed ? "mt-0.5 truncate pl-6 font-mono text-xs text-muted-foreground" : "mt-0.5 break-all pl-6 font-mono text-xs text-muted-foreground"} title={entry.path}>{entry.path}</p>}
                      </TableCell>
                      <TableCell className="whitespace-nowrap" title={kind.title}>{kind.label}</TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums">
                        {!entry.directory ? formatBytes(entry.size)
                          : entry.path && dirSizes[entry.path]?.virtual ? <span className="text-muted-foreground" title={localize("内核生成的虚拟文件系统，不占磁盘空间", "A virtual file system made by the kernel; it takes no disk space")}>{localize("虚拟", "Virtual")}</span>
                          : entry.path && dirSizes[entry.path] ? <span title={localize("{n} 个文件{more}", "{n} files{more}", { n: dirSizes[entry.path].files, more: dirSizes[entry.path].partial ? localize("（未数完）", " (count stopped early)") : "" })}>{dirSizes[entry.path].partial ? "≥ " : ""}{formatBytes(dirSizes[entry.path].size)}</span>
                          : fileCapabilities.dirSize === true ? <Button variant="link" size="inline" disabled={busy || listing} title={localize("统计这个文件夹的总大小", "Count this folder's total size")} onClick={() => void measureFolders([entry])}>{localize("计算", "Calculate")}</Button>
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
                {slice && slice.after > 0 && <tr aria-hidden style={{ height: slice.after }} />}
              </TableBody>
            </Table>
          ) : (
            <p className="py-12 text-center text-sm text-muted-foreground">
              {(() => {
                const state = emptyListState({ search: Boolean(search), path, socket: Boolean(socket), connecting: fm.connecting });
                if (state === "noMatch") return localize("没有找到名称包含「{q}」的文件", "No names contain \"{q}\"", { q: search?.query ?? "" });
                return t(state === "emptyDirectory" ? "core.emptyDirectory" : state === "loading" ? "core.loading" : `fileSession.${state}`);
              })()}
            </p>
          )}
        </CardContent>
      </Card>
      </div>
      {shareEntry && host.hostId && <ShareDialog hostId={host.hostId} path={shareEntry.path} name={shareEntry.name} onClose={() => setShareEntry(null)} />}
      {sharesOpen && <SharesDialog hostName={(id) => host.hosts.data?.hosts.find((item) => item.id === id)?.name || id} onClose={() => setSharesOpen(false)} />}
      {distSource && host.hostId && <FileDistDialog hostId={host.hostId} path={distSource} onClose={() => setDistSource("")} />}
      {fetchOpen && host.hostId && path && <FetchDialog hostId={host.hostId} directory={path} onClose={() => setFetchOpen(false)} onDone={() => void loadPath(path)} />}
    </>
  );
}
