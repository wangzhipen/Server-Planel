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
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const query = useV8Query((signal) => v8Api.call<unknown>("GET", "/api/v8/security/exceptions", undefined, { signal }).then(readExceptions), [], { passSignal: true, refresh: refreshKey, dedupKey: "security-exceptions" });
  const items = query.data || [];
  const end = async (item: SecurityException) => {
    if (!await confirm(tx("提前结束对「{t}」的例外？下次检测时如果问题仍在，会重新上报。", "End the exception for “{t}” now? If the finding is still there, the next check reports it again.", { t: item.title }), { title: tx("结束例外", "End exception"), confirmLabel: tx("结束", "End") })) return;
    setBusy(item.eventId);
    try {
      await v8Api.call("DELETE", `/api/v8/security/exceptions/${encodeURIComponent(item.eventId)}`);
      toast(tx("已结束", "Ended"), item.title);
      onChanged();
      query.reload();
    } catch (error) {
      toast(tx("操作失败", "Failed"), errorMessage(error, t));
    } finally { setBusy(""); }
  };
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2 text-base"><CalendarClock className="h-4 w-4" />{tx("限期例外", "Time-limited exceptions")}</CardTitle>
        <CardDescription>{tx("暂时接受的安全问题（例如等待厂商补丁）。期限内不再上报，到期后自动重新检测。在事件详情里选择「N 天内不再上报」即可添加。", "Findings accepted for now (for example while waiting for a vendor patch). They are not reported until the date, then checked again. Add one from an event with “Quiet for N days”.")}</CardDescription>
      </CardHeader>
      <CardContent>
        {query.error && !query.data ? <ErrorNotice error={query.error} onRetry={query.reload} compact />
          : query.loading && !query.data ? <SkeletonRows rows={2} />
          : !items.length ? <p className="text-sm text-muted-foreground">{tx("没有生效中的例外。", "No exceptions in effect.")}</p>
          : (
            <div className="divide-y rounded-lg border">
              {items.map((item) => {
                const left = daysLeft(item.until);
                return (
                  <div key={item.eventId} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-sm">
                    <span className="min-w-0 flex-1">
                      <span className="block truncate font-medium">{item.title}</span>
                      <span className="block text-xs text-muted-foreground">
                        {item.hostId ? `${hostLabel(item.hostId)} · ` : ""}{item.rule} · {tx("{by} 于 {t} 接受", "accepted by {by} on {t}", { by: item.by, t: formatTimestamp(item.createdAt) })}{item.suppressed ? ` · ${tx("期间又发现 {n} 次", "seen {n} more times", { n: item.suppressed })}` : ""}
                      </span>
                      {item.note ? <span className="block text-xs">{item.note}</span> : null}
                    </span>
                    <Badge variant={left <= 7 ? "warning" : "secondary"} title={formatTimestamp(item.until)}>{tx("剩 {d} 天", "{d} days left", { d: left })}</Badge>
                    <Button size="sm" variant="outline" disabled={busy === item.eventId} onClick={() => void end(item)}>{busy === item.eventId ? <Loader2 className="h-4 w-4 animate-spin" /> : null}{tx("提前结束", "End now")}</Button>
                  </div>
                );
              })}
            </div>
          )}
      </CardContent>
    </Card>
  );
}
