// Progress, results and the file manager's dialogs.
import { Suspense, lazy, useState } from "react";
import { AskAIButton } from "@/components/ask-ai-button";
import { askPrompts } from "@/lib/ask-prompts";
import { History, Maximize2, Minimize2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogBody, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { localize } from "@/i18n";
import "@/i18n/pages/blackbox-ui";
import { formatBytes } from "@/lib/formatters";
import { ClientDownloads } from "@/lib/client-downloads";
import { BulkPermissionsDialog, ContentSearchDialog, SendToHostDialog, TrashDialog, VersionsDialog } from "@/pages/file-tools";
import type { FileManagerController } from "@/pages/file-manager-page";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { EditorNotice } from "@/pages/file-manager/editor-notice";
import { AIProposalNotice } from "@/pages/file-manager/ai-proposal-notice";

const LazyCodeEditor = lazy(() =>
  import("@/components/ai-workspace/code-editor").then((m) => ({ default: m.CodeEditor })),
);
const LazyDiffView = lazy(() =>
  import("@/components/ai-workspace/code-editor").then((m) => ({ default: m.DiffView })),
);

export function FileManagerFooter({ fm }: { fm: FileManagerController }) {
  const [editorFullscreen, setEditorFullscreen] = useState(false);
  const { download, archiveDraft, archiveError, archiveTask, bulkPermissions, busy, cancelDownload, changePermissions, closeEditor, confirmRemove, confirmRename, confirmServerCancel, conflictContent, connect, connecting, createEntry, creation, deleteResults, dirty, downloadProgress, downloadRef, editor, editorInputRef, editorRef, error, fileCapabilities, grepOpen, host, leaveAction, linuxTools, loadPath, moveMode, nameError, newName, openFile, overwriteAction, overwriteNames, path, pendingDelete, pendingRename, pendingServerCancel, permissionEntry, permissionError, permissionMode, ready, renameName, resultVerb, runArchive, saveFile, sendPaths, setArchiveDraft, setArchiveError, setArchiveTask, setBulkPermissions, setConflictContent, setCreation, setDeleteResults, setEditor, setGrepOpen, setLeaveAction, setNameError, setNewName, setOverwriteAction, setPendingDelete, setPendingRename, setPendingServerCancel, setPermissionEntry, setPermissionMode, setRenameName, setSendPaths, setTrashOpen, setUseTrash, setVersionsOpen, socket, t, trashOpen, useTrash, versionsOpen } = fm;
  return (
    <>
      <p className="text-xs text-muted-foreground">{localize("文本编辑支持完整 UTF-8 文件（小于 256 KiB）；", "Text editing supports complete UTF-8 files (under 256 KiB); ")}{fileCapabilities.chmod === true ? localize("支持所选对象的三位普通权限修改，不递归、不改变所有权或特殊权限位。", "three-digit permission changes are supported for the selected item, without recursion, ownership or special bits.") : fileCapabilities.chmod === false ? localize("当前连接不支持受控权限修改。", "this connection does not support permission changes.") : localize("权限修改能力尚未确认。", "permission change support is not confirmed yet.")}{localize("重命名仅改同目录名称，移动使用完整目标路径；不会覆盖现有目标。下载上限为 256 MiB。", "Rename changes the name in place; move takes a full target path. Existing targets are never overwritten. Downloads are limited to 256 MiB.")}</p>
      {busy && <p role="status" aria-live="polite" className="text-sm text-muted-foreground">{localize("正在执行并等待真实响应…", "Running and waiting for the actual response…")}</p>}
      <ClientDownloads />
      {downloadProgress && <section className="rounded-lg border p-3 text-sm" role="status"><p>{downloadProgress.name} · {downloadProgress.stage}</p>{!downloadProgress.native && <p>{formatBytes(downloadProgress.bytes)}{downloadProgress.total !== undefined ? ` / ${formatBytes(downloadProgress.total)}` : localize("（总大小未知）", " (total size unknown)")}</p>}{downloadRef.current && <Button size="sm" variant="outline" onClick={cancelDownload}>{localize("取消下载", "Cancel download")}</Button>}</section>}
      {deleteResults.length > 0 && <section className="rounded-lg border p-3" aria-label={localize("逐项操作结果", "Per-item results")}><div className="mb-1 flex items-center justify-between text-xs text-muted-foreground"><span>{localize("逐项结果", "Per-item results")}</span><Button variant="link" size="inline" className="text-xs text-muted-foreground hover:text-foreground" onClick={() => setDeleteResults([])}>{localize("关闭", "Close")}</Button></div>{deleteResults.map((result, index) => <p key={index} className={result.success ? "text-sm" : "text-sm text-destructive"}>{result.item.name}：{result.success ? (resultVerb === "copy" ? localize("已复制", "Copied") : resultVerb === "move" ? localize("已移动", "Moved") : localize("已删除", "Deleted")) : localize("失败 · {error}", "Failed · {error}", { error: String(result.error) })}</p>)}</section>}
      <Dialog open={Boolean(creation)} onOpenChange={(open) => { if (!open && !busy) setCreation(null); }}><DialogContent><DialogHeader><DialogTitle>{creation === "directory" ? localize("新建目录", "New folder") : localize("新建文件", "New file")}</DialogTitle><DialogDescription>{localize("在当前目录创建，名称不能包含路径分隔符。", "Created in the current directory; the name cannot contain path separators.")}</DialogDescription></DialogHeader><Input aria-label={localize("新建名称", "New name")} autoFocus value={newName} onChange={(event) => { setNewName(event.target.value); setNameError(""); }} aria-invalid={Boolean(nameError)} aria-describedby="file-name-error" className="h-10" onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); void createEntry(); } }} /><p id="file-name-error" role="alert" className="text-sm text-destructive">{nameError}</p><DialogFooter><Button variant="outline" disabled={busy} onClick={() => setCreation(null)}>{localize("取消", "Cancel")}</Button><Button loading={busy} loadingLabel={localize("正在创建", "Creating")} onClick={() => void createEntry()}>{localize("创建", "Create")}</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(overwriteAction)} onOpenChange={(open) => { if (!open) setOverwriteAction(null); }}><DialogContent className={conflictContent !== null ? "max-w-[min(72rem,94vw)]" : undefined}><DialogHeader><DialogTitle>{localize("确认覆盖已有文件", "Overwrite existing files?")}</DialogTitle><DialogDescription>{localize("以下文件内容将被替换，不能用此操作覆盖目录。", "These files will be replaced. Directories cannot be overwritten this way.")}</DialogDescription></DialogHeader><DialogBody>{overwriteNames.map((name) => <p className="break-all" key={name}>{name}</p>)}{conflictContent !== null && editor && <details open><summary className="mb-2 cursor-pointer text-xs font-medium">{localize("比较远端内容与当前草稿", "Compare the remote content with your draft")}</summary><div className="h-72 overflow-hidden rounded-md border"><Suspense fallback={<div className="space-y-2 p-2"><p>{localize("远端内容", "Remote content")}</p><pre className="max-h-32 overflow-auto whitespace-pre-wrap break-all">{conflictContent}</pre><p>{localize("当前草稿", "Your draft")}</p><pre className="max-h-32 overflow-auto whitespace-pre-wrap break-all">{editor.content}</pre></div>}><LazyDiffView path={editor.path || editor.name} before={conflictContent} after={editor.content} unified={false} /></Suspense></div><p className="mt-2 text-xs text-muted-foreground">{localize("版本检查仅协调本执行器内的操作，不能阻止外部程序并发写入。确认覆盖时仍会校验刚读取的版本。", "Version checks only coordinate operations through this executor and cannot stop other programs writing at the same time. Overwriting still checks the version just read.")}</p></details>}</DialogBody><DialogFooter><Button variant="outline" onClick={() => { setOverwriteAction(null); setConflictContent(null); }}>{localize("保留原文件", "Keep the original")}</Button><Button variant="destructive" onClick={() => { const action = overwriteAction; setOverwriteAction(null); action?.(); }}>{localize("确认覆盖", "Overwrite")}</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(permissionEntry)} onOpenChange={(open) => { if (!busy && !open) setPermissionEntry(null); }}><DialogContent><DialogHeader><DialogTitle>{localize("修改所选对象权限", "Change permissions")}</DialogTitle><DialogDescription>{localize("仅此文件或目录，不递归。不修改所有者及 setuid、setgid、sticky 位；使用当前连接账号权限。", "Only this file or directory, not recursive. Owner and setuid/setgid/sticky bits are unchanged; runs as the connected account.")}</DialogDescription></DialogHeader><DialogBody><p className="break-all">{permissionEntry?.path}</p><p>{localize("当前权限：", "Current mode: ")}{permissionEntry?.mode || localize("未知", "unknown")}</p><label htmlFor="file-permission-mode">{localize("普通权限（000–777）", "Mode (000–777)")}</label><Input className="h-10 font-mono" id="file-permission-mode" value={permissionMode} onChange={event => setPermissionMode(event.target.value)} maxLength={3} inputMode="numeric" aria-invalid={Boolean(permissionError)} />{permissionError && <p role="alert" className="text-destructive">{permissionError}</p>}</DialogBody><DialogFooter><Button variant="outline" disabled={busy} onClick={() => setPermissionEntry(null)}>{localize("取消", "Cancel")}</Button><Button loading={busy} disabled={busy || fileCapabilities.chmod !== true} onClick={() => void changePermissions()}>{localize("修改并核验", "Change and verify")}</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(leaveAction)} onOpenChange={(open) => { if (!open) setLeaveAction(null); }}><DialogContent onCloseAutoFocus={(event) => { if (editorRef.current) { event.preventDefault(); editorInputRef.current?.focus(); } }}><DialogHeader><DialogTitle>{busy ? localize("操作尚未完成", "Operation in progress") : localize("文件有未保存修改", "Unsaved changes")}</DialogTitle><DialogDescription>{busy ? localize("请等待当前操作返回。保存或上传进行中不能无提示离开。", "Wait for the current operation to return. You cannot leave silently while saving or uploading.") : localize("草稿仅保留在当前会话内，不会写入本地存储。", "Drafts live only in this session and are never written to local storage.")}</DialogDescription></DialogHeader><DialogFooter><Button variant="outline" onClick={() => setLeaveAction(null)}>{localize("继续编辑", "Keep editing")}</Button><Button variant="destructive" disabled={busy} disabledReason={busy ? localize("请等待操作完成", "Wait for the operation to finish") : undefined} onClick={() => { const action = leaveAction; setLeaveAction(null); editorRef.current = null; setEditor(null); action?.(); }}>{localize("放弃并离开", "Discard and leave")}</Button><Button disabled={busy || !editor || !socket} loading={busy} loadingLabel={localize("等待操作完成", "Waiting for the operation")} onClick={async () => { if (await saveFile()) { const action = leaveAction; setLeaveAction(null); editorRef.current = null; setEditor(null); action?.(); } }}>{localize("保存后离开", "Save and leave")}</Button></DialogFooter></DialogContent></Dialog>
      <Dialog
        open={Boolean(editor)}
        onOpenChange={(open) => !open && closeEditor()}
      >
        <DialogContent
          className={
            editorFullscreen
              ? "flex h-[calc(var(--panel-viewport-height,100dvh)-1rem)] max-w-[98vw] flex-col overflow-hidden"
              : "flex h-[calc(var(--panel-viewport-height,100dvh)-3rem)] max-w-[min(96rem,95vw)] flex-col overflow-hidden"
          }
          data-testid="file-editor"
        >
          <DialogHeader>
            <div className="flex items-center justify-between gap-2 pr-6">
              <DialogTitle>
                {t("core.editorTitle", { name: editor?.name || "" })}
              </DialogTitle>
              <div className="flex items-center gap-2">
                <span className="hidden text-xs text-muted-foreground sm:inline">{t("blackboxUI.editorSearchHint")}</span>
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  onClick={() => setEditorFullscreen((v) => !v)}
                  title={editorFullscreen ? t("blackboxUI.editorExitFullscreen") : t("blackboxUI.editorFullscreen")}
                  aria-label={editorFullscreen ? t("blackboxUI.editorExitFullscreen") : t("blackboxUI.editorFullscreen")}
                >
                  {editorFullscreen ? <Minimize2 className="h-4 w-4" /> : <Maximize2 className="h-4 w-4" />}
                </Button>
              </div>
            </div>
            <DialogDescription>{t("core.editorDescription")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="flex min-h-0 flex-1 flex-col">
          {editor && <AIProposalNotice hostId={host.hostId} folder="" file={editor.path} className="mb-2" />}
          {editor && <EditorNotice editor={editor} busy={busy} onPart={(part) => { const current = editor; editorRef.current = null; setEditor(null); void openFile({ path: current.path, name: current.name, size: current.preview?.size }, part); }} onDownload={() => download({ path: editor.path, name: editor.name, size: editor.preview?.size })} onConvert={() => setEditor((value) => value ? { ...value, readOnly: undefined, converted: true } : value)} />}
          {editor && (
            <div className="min-h-40 flex-1 overflow-hidden rounded-md border">
              <Suspense
                fallback={
                  <Textarea
                    ref={editorInputRef}
                    disabled={busy}
                    readOnly={Boolean(editor.readOnly)}
                    aria-label={localize("文件内容", "File content")}
                    onKeyDown={(event) => { if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") { event.preventDefault(); event.stopPropagation(); void saveFile(); } }}
                    value={editor.content || ""}
                    onChange={(event) => setEditor((value) => (value ? { ...value, content: event.target.value } : value))}
                    className="h-full min-h-40 resize-none font-mono text-xs"
                  />
                }
              >
                <LazyCodeEditor
                  path={editor.path || editor.name}
                  value={editor.content || ""}
                  readOnly={busy || Boolean(editor.readOnly)}
                  onChange={(next) => setEditor((value) => (value ? { ...value, content: next } : value))}
                  onSave={() => void saveFile()}
                />
              </Suspense>
            </div>
          )}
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
            <Button onClick={() => void saveFile()} loading={busy} loadingLabel={localize("正在核验保存", "Saving and verifying")} disabled={!dirty || !socket || Boolean(editor?.readOnly)} disabledReason={editor?.readOnly ? t("fileEditor.readOnly") : !dirty ? localize("内容未改变", "No changes") : !socket ? localize("连接已断开，请重新连接后核对文件", "Disconnected; reconnect and check the file") : undefined}>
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
          <Input
            aria-label={moveMode ? localize("移动目标完整路径", "Full target path") : localize("新名称", "New name")}
            aria-invalid={Boolean(nameError)}
            value={renameName}
            onChange={(event) => setRenameName(event.target.value)}
            className="h-10"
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
                  <Segmented label={localize("压缩格式", "Archive format")} size="md" value={archiveDraft.format} onValueChange={(format) => setArchiveDraft({ ...archiveDraft, format, name: archiveDraft.name.replace(/\.(zip|tar\.gz|tgz)$/i, "") + "." + format })} options={[{ value: "zip", label: localize("ZIP（Windows 通用）", "ZIP (works everywhere)") }, { value: "tar.gz", label: localize("tar.gz（Linux 常用，保留权限）", "tar.gz (Linux, keeps modes)") }]} />
                </div>
              )}
              <label className="block space-y-1.5">
                <span className="text-muted-foreground">{archiveDraft.mode === "extract" ? localize("文件夹名称", "Folder name") : localize("压缩包名称", "Archive name")}</span>
                <Input autoFocus value={archiveDraft.name} onChange={(event) => { setArchiveDraft({ ...archiveDraft, name: event.target.value }); setArchiveError(""); }} onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); void runArchive(); } }} className="h-10 font-mono" />
              </label>
              <p className="break-all text-xs text-muted-foreground">{localize("位置：", "Location: ")}{path.replace(/[\\/]$/, "")}/{archiveDraft.name.trim()}</p>
              {linuxTools && <label className="flex items-center gap-2"><Checkbox checked={archiveTask} onChange={(event) => setArchiveTask(event.target.checked)} />{localize("在后台任务中运行（大文件推荐，可在任务中心取消）", "Run as a background task (best for large files; cancel from the Task Center)")}</label>}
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
          {linuxTools && <div className="space-y-1 text-sm"><label className="flex items-center gap-2"><Checkbox checked={useTrash} onChange={(event) => setUseTrash(event.target.checked)} />{localize("移到回收站（7 天内可还原）", "Move to the recycle bin (restorable for 7 days)")}</label>{!useTrash && <p className="text-xs text-destructive">{localize("将直接删除，无法恢复。", "Items are deleted at once and cannot be restored.")}</p>}</div>}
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
    
    </>
  );
}
