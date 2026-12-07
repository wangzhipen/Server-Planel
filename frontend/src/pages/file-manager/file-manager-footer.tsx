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
import "@/i18n/pages/file-manager-footer";
import { translate } from "@/i18n";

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
      <p className="text-xs text-muted-foreground">{translate("fileManagerFooter.textEditingSupportsComplete")}{fileCapabilities.chmod === true ? translate("fileManagerFooter.threeDigitPermissionChanges") : fileCapabilities.chmod === false ? translate("fileManagerFooter.thisConnectionDoesNot") : translate("fileManagerFooter.permissionChangeSupportIs")}{translate("fileManagerFooter.renameChangesTheName")}</p>
      {busy && <p role="status" aria-live="polite" className="text-sm text-muted-foreground">{translate("fileManagerFooter.runningAndWaitingFor")}</p>}
      <ClientDownloads />
      {downloadProgress && <section className="rounded-lg border p-3 text-sm" role="status"><p>{downloadProgress.name} · {downloadProgress.stage}</p>{!downloadProgress.native && <p>{formatBytes(downloadProgress.bytes)}{downloadProgress.total !== undefined ? ` / ${formatBytes(downloadProgress.total)}` : translate("fileManagerFooter.totalSizeUnknown")}</p>}{downloadRef.current && <Button size="sm" variant="outline" onClick={cancelDownload}>{translate("fileManagerFooter.cancelDownload")}</Button>}</section>}
      {deleteResults.length > 0 && <section className="rounded-lg border p-3" aria-label={translate("fileManagerFooter.perItemResults")}><div className="mb-1 flex items-center justify-between text-xs text-muted-foreground"><span>{translate("fileManagerFooter.perItemResults2")}</span><Button variant="link" size="inline" className="text-xs text-muted-foreground hover:text-foreground" onClick={() => setDeleteResults([])}>{translate("fileManagerFooter.close")}</Button></div>{deleteResults.map((result, index) => <p key={index} className={result.success ? "text-sm" : "text-sm text-destructive"}>{result.item.name}：{result.success ? (resultVerb === "copy" ? translate("fileManagerFooter.copied") : resultVerb === "move" ? translate("fileManagerFooter.moved") : translate("fileManagerFooter.deleted")) : translate("fileManagerFooter.failed", { error: String(result.error) })}</p>)}</section>}
      <Dialog open={Boolean(creation)} onOpenChange={(open) => { if (!open && !busy) setCreation(null); }}><DialogContent><DialogHeader><DialogTitle>{creation === "directory" ? translate("fileManagerFooter.newFolder") : translate("fileManagerFooter.newFile")}</DialogTitle><DialogDescription>{translate("fileManagerFooter.createdInTheCurrent")}</DialogDescription></DialogHeader><Input aria-label={translate("fileManagerFooter.newName")} autoFocus value={newName} onChange={(event) => { setNewName(event.target.value); setNameError(""); }} aria-invalid={Boolean(nameError)} aria-describedby="file-name-error" className="h-10" onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); void createEntry(); } }} /><p id="file-name-error" role="alert" className="text-sm text-destructive">{nameError}</p><DialogFooter><Button variant="outline" disabled={busy} onClick={() => setCreation(null)}>{translate("fileManagerFooter.cancel")}</Button><Button loading={busy} loadingLabel={translate("fileManagerFooter.creating")} onClick={() => void createEntry()}>{translate("fileManagerFooter.create")}</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(overwriteAction)} onOpenChange={(open) => { if (!open) setOverwriteAction(null); }}><DialogContent className={conflictContent !== null ? "max-w-[min(72rem,94vw)]" : undefined}><DialogHeader><DialogTitle>{translate("fileManagerFooter.overwriteExistingFiles")}</DialogTitle><DialogDescription>{translate("fileManagerFooter.theseFilesWillBe")}</DialogDescription></DialogHeader><DialogBody>{overwriteNames.map((name) => <p className="break-all" key={name}>{name}</p>)}{conflictContent !== null && editor && <details open><summary className="mb-2 cursor-pointer text-xs font-medium">{translate("fileManagerFooter.compareTheRemoteContent")}</summary><div className="h-72 overflow-hidden rounded-md border"><Suspense fallback={<div className="space-y-2 p-2"><p>{translate("fileManagerFooter.remoteContent")}</p><pre className="max-h-32 overflow-auto whitespace-pre-wrap break-all">{conflictContent}</pre><p>{translate("fileManagerFooter.yourDraft")}</p><pre className="max-h-32 overflow-auto whitespace-pre-wrap break-all">{editor.content}</pre></div>}><LazyDiffView path={editor.path || editor.name} before={conflictContent} after={editor.content} unified={false} /></Suspense></div><p className="mt-2 text-xs text-muted-foreground">{translate("fileManagerFooter.versionChecksOnlyCoordinate")}</p></details>}</DialogBody><DialogFooter><Button variant="outline" onClick={() => { setOverwriteAction(null); setConflictContent(null); }}>{translate("fileManagerFooter.keepTheOriginal")}</Button><Button variant="destructive" onClick={() => { const action = overwriteAction; setOverwriteAction(null); action?.(); }}>{translate("fileManagerFooter.overwrite")}</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(permissionEntry)} onOpenChange={(open) => { if (!busy && !open) setPermissionEntry(null); }}><DialogContent><DialogHeader><DialogTitle>{translate("fileManagerFooter.changePermissions")}</DialogTitle><DialogDescription>{translate("fileManagerFooter.onlyThisFileOr")}</DialogDescription></DialogHeader><DialogBody><p className="break-all">{permissionEntry?.path}</p><p>{translate("fileManagerFooter.currentMode")}{permissionEntry?.mode || translate("fileManagerFooter.unknown")}</p><label htmlFor="file-permission-mode">{translate("fileManagerFooter.mode000777")}</label><Input className="h-10 font-mono" id="file-permission-mode" value={permissionMode} onChange={event => setPermissionMode(event.target.value)} maxLength={3} inputMode="numeric" aria-invalid={Boolean(permissionError)} />{permissionError && <p role="alert" className="text-destructive">{permissionError}</p>}</DialogBody><DialogFooter><Button variant="outline" disabled={busy} onClick={() => setPermissionEntry(null)}>{translate("fileManagerFooter.cancel")}</Button><Button loading={busy} disabled={busy || fileCapabilities.chmod !== true} onClick={() => void changePermissions()}>{translate("fileManagerFooter.changeAndVerify")}</Button></DialogFooter></DialogContent></Dialog>
      <Dialog open={Boolean(leaveAction)} onOpenChange={(open) => { if (!open) setLeaveAction(null); }}><DialogContent onCloseAutoFocus={(event) => { if (editorRef.current) { event.preventDefault(); editorInputRef.current?.focus(); } }}><DialogHeader><DialogTitle>{busy ? translate("fileManagerFooter.operationInProgress") : translate("fileManagerFooter.unsavedChanges")}</DialogTitle><DialogDescription>{busy ? translate("fileManagerFooter.waitForTheCurrent") : translate("fileManagerFooter.draftsLiveOnlyIn")}</DialogDescription></DialogHeader><DialogFooter><Button variant="outline" onClick={() => setLeaveAction(null)}>{translate("fileManagerFooter.keepEditing")}</Button><Button variant="destructive" disabled={busy} disabledReason={busy ? translate("fileManagerFooter.waitForTheOperation") : undefined} onClick={() => { const action = leaveAction; setLeaveAction(null); editorRef.current = null; setEditor(null); action?.(); }}>{translate("fileManagerFooter.discardAndLeave")}</Button><Button disabled={busy || !editor || !socket} loading={busy} loadingLabel={translate("fileManagerFooter.waitingForTheOperation")} onClick={async () => { if (await saveFile()) { const action = leaveAction; setLeaveAction(null); editorRef.current = null; setEditor(null); action?.(); } }}>{translate("fileManagerFooter.saveAndLeave")}</Button></DialogFooter></DialogContent></Dialog>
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
                    aria-label={translate("fileManagerFooter.fileContent")}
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
            <span className="mr-auto text-xs text-muted-foreground" role="status">{busy ? translate("fileManagerFooter.savingOrReadingPlease") : dirty ? translate("fileManagerFooter.unsavedChanges2") : translate("fileManagerFooter.matchesTheSavedVersion")}</span>
            {editor && (
              <AskAIButton
                hostId={host.hostId || undefined}
                // The editor is modal; hand the text over, then leave it (unsaved changes still ask first).
                prompt={() => { const prompt = askPrompts.file(editor.path, editor.content); window.setTimeout(closeEditor, 0); return prompt; }}
              />
            )}
            {editor && host.hostId && <Button variant="outline" onClick={() => setVersionsOpen(true)} disabled={busy}><History className="h-4 w-4" />{translate("fileManagerFooter.history")}</Button>}
            <Button variant="outline" onClick={closeEditor}>
              {t("common.cancel")}
            </Button>
            {!socket && <Button variant="outline" onClick={connect} loading={connecting} loadingLabel={translate("fileManagerFooter.reconnecting")} disabled={!ready}>{translate("fileManagerFooter.reconnectAndCheckThe")}</Button>}
            <Button onClick={() => void saveFile()} loading={busy} loadingLabel={translate("fileManagerFooter.savingAndVerifying")} disabled={!dirty || !socket || Boolean(editor?.readOnly)} disabledReason={editor?.readOnly ? t("fileEditor.readOnly") : !dirty ? translate("fileManagerFooter.noChanges") : !socket ? translate("fileManagerFooter.disconnectedReconnectAndCheck") : undefined}>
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
            <DialogTitle>{moveMode ? translate("fileManagerFooter.moveToPath") : t("core.renameFile")}</DialogTitle>
            <DialogDescription>{t("core.renameDescription")}</DialogDescription>
          </DialogHeader>
          <Input
            aria-label={moveMode ? translate("fileManagerFooter.fullTargetPath") : translate("fileManagerFooter.newName2")}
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
            <DialogTitle>{archiveDraft?.mode === "extract" ? translate("fileManagerFooter.extractToANew") : translate("fileManagerFooter.compressTheSelection")}</DialogTitle>
            <DialogDescription>{archiveDraft?.mode === "extract" ? translate("fileManagerFooter.extractsIntoANew") : translate("fileManagerFooter.itemsArePackedInto", { n: archiveDraft?.mode === "create" ? archiveDraft.items.length : 0 })}</DialogDescription>
          </DialogHeader>
          {archiveDraft && (
            <div className="space-y-3 text-sm">
              {archiveDraft.mode === "create" && (
                <div className="flex gap-2">
                  <Segmented label={translate("fileManagerFooter.archiveFormat")} size="md" value={archiveDraft.format} onValueChange={(format) => setArchiveDraft({ ...archiveDraft, format, name: archiveDraft.name.replace(/\.(zip|tar\.gz|tgz)$/i, "") + "." + format })} options={[{ value: "zip", label: translate("fileManagerFooter.zipWorksEverywhere") }, { value: "tar.gz", label: translate("fileManagerFooter.tarGzLinuxKeeps") }]} />
                </div>
              )}
              <label className="block space-y-1.5">
                <span className="text-muted-foreground">{archiveDraft.mode === "extract" ? translate("fileManagerFooter.folderName") : translate("fileManagerFooter.archiveName")}</span>
                <Input autoFocus value={archiveDraft.name} onChange={(event) => { setArchiveDraft({ ...archiveDraft, name: event.target.value }); setArchiveError(""); }} onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); void runArchive(); } }} className="h-10 font-mono" />
              </label>
              <p className="break-all text-xs text-muted-foreground">{translate("fileManagerFooter.location")}{path.replace(/[\\/]$/, "")}/{archiveDraft.name.trim()}</p>
              {linuxTools && <label className="flex items-center gap-2"><Checkbox checked={archiveTask} onChange={(event) => setArchiveTask(event.target.checked)} />{translate("fileManagerFooter.runAsABackground")}</label>}
              {archiveError && <p role="alert" className="text-sm text-destructive">{archiveError}</p>}
              {busy && <p className="text-xs text-muted-foreground">{translate("fileManagerFooter.workingLargeFoldersCan")}</p>}
            </div>
          )}
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setArchiveDraft(null)}>{translate("fileManagerFooter.cancel")}</Button>
            <Button loading={busy} loadingLabel={translate("fileManagerFooter.working")} onClick={() => void runArchive()}>{archiveDraft?.mode === "extract" ? translate("fileManagerFooter.extract") : translate("fileManagerFooter.compress")}</Button>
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
              {!(linuxTools && useTrash) && pendingDelete?.some((entry) => entry.directory) && (fileCapabilities.deleteTree === true ? translate("fileManagerFooter.selectedFoldersAreDeleted") : translate("fileManagerFooter.thisExecutorCanOnly"))}
            </DialogDescription>
          </DialogHeader>
          {linuxTools && <div className="space-y-1 text-sm"><label className="flex items-center gap-2"><Checkbox checked={useTrash} onChange={(event) => setUseTrash(event.target.checked)} />{translate("fileManagerFooter.moveToTheRecycle")}</label>{!useTrash && <p className="text-xs text-destructive">{translate("fileManagerFooter.itemsAreDeletedAt")}</p>}</div>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingDelete(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              onClick={() => void confirmRemove()}
              disabled={busy}
            >
              {linuxTools && useTrash ? translate("fileManagerFooter.moveToRecycleBin") : t("core.remove")}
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
