// Uploads and transfers of the current host, above the file list. It folds
// away when nothing is running and finished items can be cleared, so it does
// not push the file list off the first screen (U-01/U-02, 2026-11 inspection).
import { useEffect, useState } from "react";
import { ChevronDown, ChevronUp } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { localize } from "@/i18n";
import { formatBytes, formatRate } from "@/lib/formatters";
import type { FileManagerController } from "@/pages/file-manager-page";
import type { UploadItem } from "@/pages/file-manager/shared";
import "@/i18n/pages/transfer-panel";
import { translate } from "@/i18n";

const FINISHED: UploadItem["status"][] = ["success", "cancelled", "failed", "interrupted"];

export function TransferPanel({ fm }: { fm: FileManagerController }) {
  const { busy, cancelUpload, fileCapabilities, resumeServerTransfer, retryUpload, setPendingServerCancel, setUploads, t, uploadItems } = fm;
  const [hidden, setHidden] = useState<string[]>([]);
  const items = uploadItems.filter((item) => !hidden.includes(item.id));
  const active = items.some((item) => item.status === "uploading" || item.status === "pending");
  const [open, setOpen] = useState(active);
  useEffect(() => {
    if (active) setOpen(true);
  }, [active]);
  if (!items.length) return null;
  const browserRunning = busy && items.some((item) => item.source !== "server" && item.status === "uploading");
  const finished = items.filter((item) => FINISHED.includes(item.status));
  const stopped = items.filter((item) => item.status === "failed" || item.status === "interrupted").length;
  function clearFinished() {
    setUploads((current) => current.filter((item) => !FINISHED.includes(item.status)));
    setHidden((current) => [...current, ...finished.map((item) => item.id)]);
  }
  function status(item: UploadItem) {
    switch (item.status) {
      case "failed":
        return item.error ? t("inspectionFixes.transferFailedReason", { reason: item.error }) : t("inspectionFixes.transferFailed");
      case "interrupted":
        return item.error ? t("inspectionFixes.transferInterruptedReason", { reason: item.error }) : t("inspectionFixes.transferInterrupted");
      case "success":
        return t("core.uploaded");
      case "cancelled":
        return t("core.cancelled");
      case "paused":
        return t("status.paused");
      case "uploading":
        return item.size ? `${Math.round((item.uploaded / item.size) * 100)}%` : t("inspectionFixes.transferSent", { size: formatBytes(item.uploaded) });
      default:
        return t("status.pending");
    }
  }
  return (
    <Card>
      <CardHeader className="py-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <CardTitle className="text-base">{t("core.uploadProgress")}</CardTitle>
            <p className="text-xs text-muted-foreground">
              {t("inspectionFixes.transferSummary", { n: items.length, active: items.filter((item) => item.status === "uploading" || item.status === "pending").length, stopped })}
            </p>
          </div>
          <span className="flex flex-wrap items-center gap-1">
            {browserRunning && <Button size="sm" variant="outline" onClick={cancelUpload}>{t("core.cancelUpload")}</Button>}
            {finished.length > 0 && <Button size="sm" variant="ghost" onClick={clearFinished}>{t("inspectionFixes.transferClear")}</Button>}
            <Button size="sm" variant="ghost" aria-expanded={open} onClick={() => setOpen((value) => !value)}>
              {open ? <ChevronUp className="h-4 w-4" /> : <ChevronDown className="h-4 w-4" />}
              {open ? t("inspectionFixes.transferCollapse") : t("inspectionFixes.transferExpand")}
            </Button>
          </span>
        </div>
      </CardHeader>
      {open && (
        <CardContent className="space-y-3 pt-0">
          {items.map((item) => (
            <div key={item.id} className="space-y-1">
              <div className="flex items-start justify-between gap-3 text-sm">
                <span className="min-w-0 truncate" title={item.name}>{item.name}</span>
                <span className={`min-w-0 text-right ${item.status === "failed" || item.status === "interrupted" ? "text-destructive" : "text-muted-foreground"}`}>{status(item)}</span>
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
                <span>
                  {item.size > 0 ? `${formatBytes(item.uploaded)} / ${formatBytes(item.size)}` : t("inspectionFixes.transferSent", { size: formatBytes(item.uploaded) })}
                  {item.speed ? ` · ${formatRate(item.speed)}` : ""}
                </span>
                <span className="flex flex-wrap gap-2">
                  {item.taskId && <a className="text-primary underline" href={`/app/tasks?taskId=${encodeURIComponent(item.taskId)}`}>{translate("transferPanel.viewTheAcceptedTask")}</a>}
                  {item.source === "server" && (item.status === "pending" || item.status === "paused" || item.status === "interrupted") && (
                    <Button size="sm" variant="outline" onClick={() => void resumeServerTransfer(item)} disabled={busy}>{t("inspectionFixes.transferContinue")}</Button>
                  )}
                  {item.source === "server" && (item.status === "pending" || item.status === "uploading" || item.status === "paused" || item.status === "interrupted") && (
                    <Button size="sm" variant="ghost" onClick={() => setPendingServerCancel(item.taskId || null)} disabled={busy || !item.taskId}>{t("common.cancel")}</Button>
                  )}
                  {item.source !== "server" && item.status === "failed" && (
                    <Button size="sm" variant="ghost" onClick={() => void retryUpload(item)} disabled={busy}>
                      {fileCapabilities.stagedUpload === true ? t("inspectionFixes.uploadContinue") : t("inspectionFixes.uploadRestart")}
                    </Button>
                  )}
                </span>
              </div>
              <div className="h-1.5 overflow-hidden rounded bg-muted">
                <div
                  className={`h-full transition-all ${item.status === "failed" || item.status === "interrupted" ? "bg-destructive" : item.status === "cancelled" ? "bg-amber-500" : "bg-primary"}`}
                  style={{ width: `${item.size > 0 ? Math.min(100, (item.uploaded / item.size) * 100) : 0}%` }}
                />
              </div>
            </div>
          ))}
        </CardContent>
      )}
    </Card>
  );
}
