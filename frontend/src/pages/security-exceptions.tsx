import { useState } from "react";
import { SkeletonRows } from "@/components/ui/states";
import { ErrorNotice } from "@/components/error-notice";
import { CalendarClock, Loader2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import "@/i18n/pages/security-exceptions";

/* Findings accepted for a limited time (ignored with a period). When the
   period ends the next check reports them again if they are still there. */

export type SecurityException = { eventId: string; fingerprint: string; rule: string; hostId?: string; title: string; severity: string; until: string; by: string; note?: string; createdAt: string; suppressed: number };

export function readExceptions(value: unknown): SecurityException[] {
  const list = value && typeof value === "object" ? (value as Record<string, unknown>).exceptions : null;
  return Array.isArray(list) ? list as SecurityException[] : [];
}

/** Whole days left until an exception ends, at least 0. */
export function daysLeft(until: string, now = Date.now()) {
  const end = Date.parse(until);
  if (!Number.isFinite(end)) return 0;
  return Math.max(0, Math.ceil((end - now) / 86_400_000));
}

export function ExceptionsCard({ hostLabel, refreshKey, onChanged }: { hostLabel: (id: string) => string; refreshKey: number; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const query = useV8Query((signal) => v8Api.call<unknown>("GET", "/api/v8/security/exceptions", undefined, { signal }).then(readExceptions), [], { passSignal: true, refresh: refreshKey, dedupKey: "security-exceptions" });
  const items = query.data || [];
  const end = async (item: SecurityException) => {
    if (!await confirm(t("securityExceptions.endTheExceptionFor", { t: item.title }), { title: t("securityExceptions.endException"), confirmLabel: t("securityExceptions.end") })) return;
    setBusy(item.eventId);
    try {
      await v8Api.call("DELETE", `/api/v8/security/exceptions/${encodeURIComponent(item.eventId)}`);
      toast(t("securityExceptions.ended"), item.title);
      onChanged();
      query.reload();
    } catch (error) {
      toast(t("securityExceptions.failed"), errorMessage(error, t));
    } finally { setBusy(""); }
  };
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2 text-base"><CalendarClock className="h-4 w-4" />{t("securityExceptions.timeLimitedExceptions")}</CardTitle>
        <CardDescription>{t("securityExceptions.findingsAcceptedForNow")}</CardDescription>
      </CardHeader>
      <CardContent>
        {query.error && !query.data ? <ErrorNotice error={query.error} onRetry={query.reload} compact />
          : query.loading && !query.data ? <SkeletonRows rows={2} />
          : !items.length ? <p className="text-sm text-muted-foreground">{t("securityExceptions.noExceptionsInEffect")}</p>
          : (
            <div className="divide-y rounded-lg border">
              {items.map((item) => {
                const left = daysLeft(item.until);
                return (
                  <div key={item.eventId} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-sm">
                    <span className="min-w-0 flex-1">
                      <span className="block truncate font-medium">{item.title}</span>
                      <span className="block text-xs text-muted-foreground">
                        {item.hostId ? `${hostLabel(item.hostId)} · ` : ""}{item.rule} · {t("securityExceptions.acceptedByOn", { by: item.by, t: formatTimestamp(item.createdAt) })}{item.suppressed ? ` · ${t("securityExceptions.seenMoreTimes", { n: item.suppressed })}` : ""}
                      </span>
                      {item.note ? <span className="block text-xs">{item.note}</span> : null}
                    </span>
                    <Badge variant={left <= 7 ? "warning" : "secondary"} title={formatTimestamp(item.until)}>{t("securityExceptions.daysLeft", { d: left })}</Badge>
                    <Button size="sm" variant="outline" disabled={busy === item.eventId} onClick={() => void end(item)}>{busy === item.eventId ? <Loader2 className="h-4 w-4 animate-spin" /> : null}{t("securityExceptions.endNow")}</Button>
                  </div>
                );
              })}
            </div>
          )}
      </CardContent>
    </Card>
  );
}
