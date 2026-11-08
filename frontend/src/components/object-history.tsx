import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { EmptyState, SkeletonRows } from "@/components/ui/states";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { auditTitle, failed, type AuditEvent } from "@/pages/audit-describe";
import { isSensitiveAction } from "@/pages/audit-format";

/* Who changed an object (a site, a compose project), when and how, from the
   audit log: its entries on the host whose target or message names it. */

/** Entries that really concern the object under any of its names: a search also matches longer names that contain one. */
export function concerning(events: AuditEvent[], names: string[]) {
  const needles = names.map((name) => name.trim().toLowerCase()).filter(Boolean);
  if (!needles.length) return [];
  const alternatives = needles.map((needle) => needle.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|");
  const pattern = new RegExp(`(^|[^a-z0-9_.-])(${alternatives})($|[^a-z0-9_.-])`);
  return events.filter((event) => pattern.test(`${event.target || ""} ${event.message || ""}`.toLowerCase()));
}

export function ObjectHistory({ hostId, names, days = 90 }: { hostId: string; names: string[]; days?: number }) {
  const { tx } = useI18n();
  const key = names.join("\n");
  // One name narrows the search on the server; several are matched here among the host's latest entries.
  const search = new URLSearchParams({ hostId, since: `${days}d`, limit: names.length === 1 ? "100" : "500" });
  if (names.length === 1) search.set("q", names[0]);
  const query = useV8Query((signal) => v8Api.listAudit({ signal, query: `?${search.toString()}` }), [hostId, key, days], { passSignal: true, dedupKey: `object-history:${hostId}:${key}:${days}` });
  const events = concerning((query.data?.events || []) as unknown as AuditEvent[], names).slice(0, 30);
  if (query.loading && !query.data) return <SkeletonRows rows={3} />;
  if (query.error && !query.data) return <ErrorNotice error={query.error} onRetry={query.reload} compact />;
  if (!events.length) return <EmptyState title={tx("近 {d} 天没有变更记录", "No changes in the last {d} days", { d: days })} hint={tx("在面板里修改这个对象后，谁在什么时候做了什么会记在这里。", "Changes made to it in the panel show here: who, when and what.")} className="py-6" />;
  return (
    <ol className="relative ml-1.5 space-y-3 border-l border-border/70 pl-4">
      {events.map((event) => (
        <li key={event.id} className="relative text-sm">
          <span className={cn("absolute -left-[21px] top-1.5 h-2.5 w-2.5 rounded-full border-2 border-background", failed(event) ? "bg-destructive" : isSensitiveAction(event.action) ? "bg-warning" : "bg-primary")} />
          <p className="font-medium">{auditTitle(event)}{failed(event) ? <span className="ml-1.5 text-xs text-destructive">{tx("失败", "failed")}</span> : null}</p>
          <p className="break-all text-xs text-muted-foreground">{formatTimestamp(event.createdAt)} · {event.username || tx("系统", "System")}{event.message ? ` · ${event.message}` : ""}</p>
        </li>
      ))}
    </ol>
  );
}
