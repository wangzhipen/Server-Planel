// Beside a playing terminal recording: the host's audit events in the same
// time (log audit LA2), so what was typed and what the host logged line up.
import "@/i18n/pages/audit-timeline";
import "@/i18n/pages/host-audit";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { Badge } from "@/components/ui/badge";
import { formatTimestamp } from "@/lib/formatters";
import { auditLabel, auditLine, type AuditEvent } from "@/pages/host-workspace/host-audit";

export function RecordingAuditEvents({ hostId, from, to }: { hostId: string; from: string; to?: string }) {
  const { t } = useI18n();
  const until = to && !to.startsWith("0001") ? to : new Date().toISOString();
  const params = new URLSearchParams({ hostId, from, to: until, limit: "50" });
  const query = useV8Query(
    (signal) => v8Api.call<{ events: AuditEvent[] }>("GET", `/api/v8/log-audit/events?${params.toString()}`, undefined, { signal }),
    [hostId, from, until],
    { passSignal: true, enabled: Boolean(hostId && from) },
  );
  const events = (query.data?.events || []).filter((event) => event.kind !== "agent_command");
  return (
    <section className="space-y-1.5">
      <h3 className="text-xs font-medium text-muted-foreground">{t("auditTimeline.eventsDuring")}</h3>
      {query.loading && !query.data ? <p className="text-xs text-muted-foreground">{t("auditTimeline.loading")}</p>
        : !events.length ? <p className="text-xs text-muted-foreground">{t("auditTimeline.eventsDuringNone")}</p>
        : (
          <ul className="max-h-48 divide-y overflow-y-auto rounded-lg border text-sm">
            {events.map((event) => (
              <li key={event.id} className="flex flex-wrap items-center gap-2 px-3 py-1.5">
                <span className="w-36 shrink-0 text-xs tabular-nums text-muted-foreground">{formatTimestamp(event.at)}</span>
                <Badge variant={event.severity === "critical" ? "danger" : event.severity === "warning" ? "warning" : "secondary"}>{auditLabel(t, "kind", event.kind)}</Badge>
                <span className="min-w-0 flex-1 truncate font-mono text-xs">{auditLine(event)}</span>
              </li>
            ))}
          </ul>
        )}
    </section>
  );
}
