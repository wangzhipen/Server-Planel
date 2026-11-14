// Diagnostics uploaded from the Windows client, for administrators (plan C10).
import { Download, LifeBuoy, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import "@/i18n/pages/client-diagnostics";
import { formatBytes, formatTimestamp } from "@/lib/formatters";

type Upload = { id: string; username: string; note?: string; version?: string; size: number; files: string[]; createdAt: string; expiresAt: string };
type UploadList = { diagnostics?: Upload[]; retentionDays?: number; maxMB?: number };

export function ClientDiagnosticsCard() {
  const { t } = useI18n();
  const [confirm, dialog] = useConfirm();
  const list = useV8Query("client-diagnostics", (signal) => v8Api.call<UploadList>("GET", "/api/v8/desktop-diagnostics", undefined, { signal }), [], { retry: 0 });
  const uploads = list.data?.diagnostics || [];
  const remove = async (upload: Upload) => {
    if (!(await confirm(t("clientDiagnostics.confirmDelete", { user: upload.username, time: formatTimestamp(upload.createdAt) })))) return;
    await v8Api.call("DELETE", `/api/v8/desktop-diagnostics/${encodeURIComponent(upload.id)}`).catch(() => undefined);
    list.reload();
  };
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><LifeBuoy className="h-4 w-4" />{t("clientDiagnostics.title")}</CardTitle>
        <CardDescription>{t("clientDiagnostics.description", { days: list.data?.retentionDays ?? 14, mb: list.data?.maxMB ?? 20 })}</CardDescription>
      </CardHeader>
      <CardContent>
        {list.error ? <p className="text-sm text-destructive">{t("clientDiagnostics.loadFailed", { error: list.error.message })}</p>
          : !uploads.length ? <p className="text-sm text-muted-foreground">{list.loading ? "…" : t("clientDiagnostics.empty")}</p>
          : (
            <ul className="divide-y rounded-lg border">
              {uploads.map((upload) => (
                <li key={upload.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-3 py-2 text-sm">
                  <div className="min-w-0 flex-1">
                    <p className="font-medium">{t("clientDiagnostics.who", { user: upload.username, time: formatTimestamp(upload.createdAt) })}</p>
                    <p className="text-xs text-muted-foreground">
                      {[t("clientDiagnostics.files", { count: upload.files.length, size: formatBytes(upload.size) }), upload.version ? t("clientDiagnostics.version", { version: upload.version }) : "", t("clientDiagnostics.expires", { time: formatTimestamp(upload.expiresAt) })].filter(Boolean).join(" · ")}
                    </p>
                    {upload.note && <p className="mt-0.5 truncate text-xs" title={upload.note}>{upload.note}</p>}
                  </div>
                  <Button size="sm" variant="outline" onClick={() => window.location.assign(`/api/v8/desktop-diagnostics/${encodeURIComponent(upload.id)}/file`)}><Download className="h-3.5 w-3.5" />{t("clientDiagnostics.download")}</Button>
                  <Button size="sm" variant="ghost" aria-label={t("clientDiagnostics.delete")} onClick={() => void remove(upload)}><Trash2 className="h-3.5 w-3.5" /></Button>
                </li>
              ))}
            </ul>
          )}
        {dialog}
      </CardContent>
    </Card>
  );
}
