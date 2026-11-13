// The top of the file manager: the session, the path and the transfers.
import { PageBarActions } from "@/components/page-bar-actions";
import { ClipboardPaste, Copy, Download, FolderOpen, RefreshCw, Upload } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { AIProposalNotice } from "@/pages/file-manager/ai-proposal-notice";
import { localize } from "@/i18n";
import { ErrorNotice } from "@/components/error-notice";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { formatBytes, formatRate } from "@/lib/formatters";
import type { FileManagerController } from "@/pages/file-manager-page";
import { Select } from "@/components/ui/select";

export function FileManagerHeader({ fm }: { fm: FileManagerController }) {
  const { askLeave, busy, cancelUpload, clipboardFiles, compact, connect, connecting, copyToDesktopClipboard, desktopClipboard, download, dropEnabled, dropping, embedded, error, fileCapabilities, host, listing, loadPath, message, onClipboardFilesConsumed, path, preferredHostId, readDesktopClipboard, ready, remoteClipboardFiles, resumeServerTransfer, retryRef, retryUpload, selected, setPendingServerCancel, socket, startUpload, t, uploadItems } = fm;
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
      {uploadItems.length > 0 && (
        <Card>
          <CardHeader>
            <div className="flex items-center justify-between gap-3">
              <div>
                <CardTitle>{t("core.uploadProgress")}</CardTitle>
                <CardDescription>
                  {t("core.uploadAckDescription")}
                </CardDescription>
              </div>
              <Button
                size="sm"
                variant="outline"
                onClick={cancelUpload}
                disabled={!busy}
              >
                {t("core.cancelUpload")}
              </Button>
            </div>
          </CardHeader>
          <CardContent className="space-y-3">
              {uploadItems.map((item) => (
              <div key={item.id} className="space-y-1">
                <div className="flex items-center justify-between gap-3 text-sm">
                  <span className="truncate" title={item.name}>{item.name}</span>
                  <span className="text-muted-foreground">
                    {item.status === "failed"
                      ? item.error
                      : item.status === "success"
                        ? t("core.uploaded")
                        : item.status === "cancelled"
                          ? t("core.cancelled")
                          : item.status === "paused"
                            ? t("status.paused")
                            : item.status === "uploading"
                              ? item.size ? String(
                                  item.size
                                    ? Math.round(
                                        (item.uploaded / item.size) * 100,
                                      )
                                    : 0,
                                ) + "%" : localize("已传 {size}", "{size} sent", { size: formatBytes(item.uploaded) })
                              : t("status.pending")}
                  </span>
                </div>
                <div className="text-xs text-muted-foreground">
                  {formatBytes(item.uploaded)} /{" "}
                  {formatBytes(item.size)} ·{" "}
                  {item.speed ? formatRate(item.speed) : "—"}
                </div>
                  <div className="flex flex-wrap gap-2">
                    {item.taskId && <a className="text-xs text-primary underline" href={`/app/tasks?taskId=${encodeURIComponent(item.taskId)}`}>{localize("查看已接受任务", "View the accepted task")}</a>}
                    {item.source === "server" &&
                      (item.status === "pending" ||
                        item.status === "paused") && (
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => void resumeServerTransfer(item)}
                          disabled={busy}
                        >
                          {localize("按任务能力恢复", "Resume (task supports it)")}
                        </Button>
                      )}
                    {item.source === "server" &&
                      (item.status === "pending" ||
                        item.status === "uploading" ||
                        item.status === "paused") && (
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() =>
                            setPendingServerCancel(item.taskId || null)
                          }
                          disabled={busy || !item.taskId}
                        >
                          {t("common.cancel")}
                        </Button>
                      )}
                    {item.source !== "server" && item.status === "failed" && (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => void retryUpload(item)}
                        disabled={busy}
                      >
                        {localize("重新开始（从头上传）", "Restart (upload from the beginning)")}
                      </Button>
                    )}
                  </div>
                <div className="h-2 overflow-hidden rounded bg-muted">
                  <div
                    className={`h-full transition-all ${item.status === "failed" ? "bg-destructive" : item.status === "cancelled" ? "bg-amber-500" : "bg-primary"}`}
                    style={{
                      width: `${item.size > 0 ? Math.min(100, (item.uploaded / item.size) * 100) : 0}%`,
                    }}
                  />
                </div>
              </div>
            ))}
          </CardContent>
        </Card>
      )}
    </>
  );
}
