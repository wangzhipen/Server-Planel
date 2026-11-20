// The top of the file manager: the session, the path and the transfers.
import { PageBarActions } from "@/components/page-bar-actions";
import { ClipboardPaste, Copy, Download, FolderOpen, RefreshCw, Upload } from "lucide-react";
import { Button } from "@/components/ui/button";
import { AIProposalNotice } from "@/pages/file-manager/ai-proposal-notice";
import { localize } from "@/i18n";
import { ErrorNotice } from "@/components/error-notice";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import type { FileManagerController } from "@/pages/file-manager-page";
import { Select } from "@/components/ui/select";
import { TransferPanel } from "@/pages/file-manager/transfer-panel";

export function FileManagerHeader({ fm }: { fm: FileManagerController }) {
  const { askLeave, busy, clipboardFiles, compact, connect, connecting, copyToDesktopClipboard, desktopClipboard, download, dropEnabled, dropping, embedded, error, fileCapabilities, host, listing, loadPath, message, onClipboardFilesConsumed, path, preferredHostId, readDesktopClipboard, ready, remoteClipboardFiles, retryRef, selected, socket, startUpload, t } = fm;
  return (
    <>
      {clipboardFiles.length > 0 && <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-primary/30 bg-primary/5 p-3 text-sm"><span>{localize("已读取 {n} 个本地文件", "{n} local files ready", { n: clipboardFiles.length })}</span><span className="flex gap-2"><Button size="sm" disabled={!dropEnabled} onClick={() => { startUpload(clipboardFiles, desktopClipboard); onClipboardFilesConsumed?.(); }}><Upload className="h-4 w-4" />{localize("上传到当前目录", "Upload here")}</Button><Button size="sm" variant="ghost" onClick={onClipboardFilesConsumed}>{localize("取消", "Cancel")}</Button></span></div>}
      {desktopClipboard && fileCapabilities.clipboardFiles === true && <div className="flex flex-wrap gap-2"><Button size="sm" variant="outline" disabled={!socket || busy || !selected.length || selected.length > 64} onClick={() => void copyToDesktopClipboard()}><Copy className="h-4 w-4" />{localize("复制到远程剪贴板", "Copy to remote clipboard")}</Button><Button size="sm" variant="outline" disabled={!socket || busy} onClick={() => void readDesktopClipboard()}><ClipboardPaste className="h-4 w-4" />{localize("读取远程剪贴板文件", "Read remote clipboard files")}</Button></div>}
      {remoteClipboardFiles.length > 0 && <div className="space-y-2 rounded-lg border p-3">{remoteClipboardFiles.map(entry => <div key={entry.path} className="flex min-w-0 items-center gap-2 text-sm"><span className="min-w-0 flex-1 truncate" title={entry.path}>{entry.name}</span><Button size="sm" variant="outline" disabled={busy || entry.directory} onClick={() => void download(entry)}><Download className="h-4 w-4" />{localize("下载", "Download")}</Button></div>)}</div>}
      <AIProposalNotice hostId={host.hostId} folder={path} />
      {dropping && <p role="status" className="rounded-md bg-primary/10 px-3 py-1.5 text-sm text-primary">{dropEnabled ? localize("松开上传到 {path}", "Drop to upload to {path}", { path }) : localize("现在不能上传", "Cannot upload right now")}</p>}
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        {!compact && !embedded && <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("nav.files.label")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("core.filesDescription")}
          </p>
        </div>}
        <PageBarActions>
          {!preferredHostId && (
            <Select
              aria-label={t("common.selectHost")}
              value={host.hostId}
              onChange={(event) => { const next = event.target.value; askLeave(() => host.setSelectedHostId(next)); }}
              className="h-10 w-auto px-3"
            >
              <option value="">{t("common.selectHost")}</option>
              {host.hosts.data?.hosts.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name || item.address}
                </option>
              ))}
            </Select>
          )}
          <Button onClick={connect} loading={connecting} loadingLabel={localize("正在连接", "Connecting")} disabled={!ready || Boolean(socket)} disabledReason={!ready ? message : socket ? localize("文件连接已建立", "File session connected") : undefined}>
            <FolderOpen className="h-4 w-4" />
            {t("core.connect")}
          </Button>
          <Button
            variant="outline"
            onClick={() => loadPath(path)}
            disabled={!socket || !path || busy || listing}
          >
            <RefreshCw className="h-4 w-4" />
            {t("core.refreshData")}
          </Button>
        </PageBarActions>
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
      <TransferPanel fm={fm} />
    </>
  );
}
