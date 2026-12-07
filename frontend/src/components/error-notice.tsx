import { useState } from "react";
import { AlertCircle, Copy, RefreshCw, ScrollText, Stethoscope } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { LazyErrorAskAI } from "@/components/ai-entry/lazy";
import { errorDetails } from "@/errors";
import { useI18n } from "@/i18n";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { copyText } from "@/lib/clipboard";
import { openAppPath } from "@/lib/app-navigate";
import { openPanelLog } from "@/lib/panel-log-link";
import { cn } from "@/lib/utils";
import "@/i18n/pages/error-notice";

/** Whether diagnostics can help: the panel or a host failed, not the request itself. */
export function worthDiagnosing(code: string, status?: number) {
  if (["UNAUTHORIZED", "PERMISSION_DENIED", "NOT_FOUND", "RATE_LIMITED"].includes(code)) return false;
  return status === undefined || status >= 500 || status === 0;
}

/** The one error look: what failed, why, retry, and where to look further. */
export function ErrorNotice({ error, onRetry, compact = false, className }: { error: unknown; onRetry?: () => void; compact?: boolean; className?: string }) {
  const { t } = useI18n();
  const details = errorDetails(error, t);
  const [copied, setCopied] = useState(false);
  const diagnose = worthDiagnosing(details.code, details.status);
  // Administrators can follow a failed request through the panel log.
  const session = useV8Query(() => v8Api.getCurrentSession(), [], { dedupKey: "current-session" });
  const traceable = Boolean(details.requestId) && (details.status === undefined || details.status >= 500) && session.data?.user?.role === "admin";
  // The assistant can explain any failure except a sign-in that ran out.
  const askable = details.code !== "UNAUTHORIZED";
  const summary = [details.reason, details.suggestion, details.code && "code: " + details.code, details.status ? "HTTP " + details.status : "", details.requestId ? "request: " + details.requestId : ""].filter(Boolean).join("\n");
  const actions = (onRetry || diagnose || details.requestId || askable) ? (
    <div className="flex flex-wrap items-center gap-2">
      {onRetry && <Button size="sm" variant="outline" onClick={onRetry}><RefreshCw className="h-4 w-4" />{t("actions.reload")}</Button>}
      {diagnose && <Button size="sm" variant="ghost" onClick={() => openAppPath("/diagnostic")}><Stethoscope className="h-4 w-4" />{t("errorNotice.openDiagnostics")}</Button>}
      {askable && <LazyErrorAskAI summary={summary} />}
      {details.requestId && <Button size="sm" variant="ghost" title={details.requestId} onClick={() => void copyText(details.requestId || "").then(() => setCopied(true), () => undefined)}><Copy className="h-4 w-4" />{copied ? t("errorNotice.requestIdCopied") : t("errorNotice.copyRequestId")}</Button>}
      {traceable && <Button size="sm" variant="ghost" onClick={() => openPanelLog(details.requestId || "")}><ScrollText className="h-4 w-4" />{t("errorNotice.findInPanelLog")}</Button>}
    </div>
  ) : null;
  if (compact) {
    return (
      <div role="alert" className={cn("space-y-1.5 rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm", className)}>
        <p className="flex items-start gap-2 text-destructive"><AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />{details.reason}</p>
        {actions}
      </div>
    );
  }
  return (
    <Card role="alert" className={cn("border-destructive/40 bg-destructive/5", className)}>
      <CardContent className="space-y-2 pt-5 text-sm">
        <p className="flex items-center gap-2 font-medium text-destructive"><AlertCircle className="h-4 w-4" />{t("errors.api")}</p>
        <p>{details.reason}</p>
        <p className="text-xs text-muted-foreground">{details.suggestion}{details.requestId ? " · " + t("errors.requestId") + ": " + details.requestId : ""}</p>
        {actions}
      </CardContent>
    </Card>
  );
}
