// The unified audit timeline (log audit LA2): panel operations and host
// events on one list, each host event saying who it was by; any entry opens
// its detail and the whole chain of the request behind it.
import "@/i18n/pages/audit-timeline";
import "@/i18n/pages/host-audit";
import { lazy, Suspense, useEffect, useMemo, useState } from "react";
import { Copy, HardDrive, Link2, Loader2, MonitorPlay, Terminal, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { ErrorNotice } from "@/components/error-notice";
import { HostLink } from "@/components/host-link";
import { FilterBar } from "@/components/page-shell";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { PlainButton } from "@/components/ui/plain-button";
import { Segmented } from "@/components/ui/segmented";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { copyText } from "@/lib/clipboard";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { auditTitle, type AuditEvent } from "@/pages/audit-describe";
import { auditLabel, auditLine, panelMessage, type AuditEvent as HostEvent } from "@/pages/host-workspace/host-audit";
import { AddToCaseButton } from "@/pages/audit-add-to-case";
import { DeletionCardButton, isDeletionEvent } from "@/components/deletion-card";

const RecordingPlayer = lazy(() => import("@/pages/terminal-extras").then((module) => ({ default: module.RecordingPlayer })));

type Attribution = { eventId: string; kind: string; userId?: string; traceId?: string; commandId?: string; recordingId?: string; offsetMs?: number };
type TimelineItem = { id: string; layer: "panel" | "host"; at: string; panel?: AuditEvent; host?: HostEvent & { hostId: string; fields?: Record<string, string>; traceId?: string }; attribution?: Attribution };
type TimelineResponse = { items: TimelineItem[]; hasMore: boolean; next?: string };
type Dispatch = { commandId: string; hostId: string; userId?: string; traceId?: string; purpose: string; summary: string; sentAt: string; receivedAt?: string; finishedAt?: string; outcome?: string; state: string };
type Change = { id: string; hostId: string; category: string; key: string; kind: string; changedAt: string; source?: string; hint?: string };
type Recording = { id: string; hostId: string; userId: string; username: string; startedAt: string; endedAt?: string };
type EventDetail = { event: TimelineItem["host"]; attribution?: Attribution; dispatch?: Dispatch; changes: Change[]; recording?: Recording };
type TraceResponse = { traceId: string; dispatches: Dispatch[]; hostEvents: NonNullable<TimelineItem["host"]>[]; attributions: Record<string, Attribution>; changes: Change[]; panelEvents: AuditEvent[] };

const rangeKeys = ["24h", "7d", "30d", "90d"] as const;
const pageSize = 50;

type Names = { hostNames: Map<string, string>; userNames: Map<string, string> };

function dayKey(value: string) {
  return new Date(value).toLocaleDateString(undefined, { year: "numeric", month: "long", day: "numeric", weekday: "short" });
}

function clock(value: string) {
  return new Date(value).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

/** offsetLabel turns milliseconds into m:ss. */
function offsetLabel(ms: number) {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}

/** The short "who" badge text of a host event. */
export function attributionText(t: (key: string, values?: Record<string, string | number>) => string, attribution: Attribution | undefined, origin: string | undefined, userName: (id?: string) => string) {
  switch (attribution?.kind) {
    case "panel":
      return t("auditTimeline.attrPanel", { user: userName(attribution.userId) });
    case "session":
      return t("auditTimeline.attrSession", { user: userName(attribution.userId) });
    case "system":
      return t("auditTimeline.attrSystem");
    case "outside":
      return origin ? t("auditTimeline.attrOutsideFrom", { origin }) : t("auditTimeline.attrOutside");
  }
  return "";
}

const attributionTone: Record<string, string> = {
  panel: "bg-primary/10 text-primary",
  session: "bg-violet-500/12 text-violet-600 dark:text-violet-400",
  system: "bg-muted text-muted-foreground",
  outside: "bg-warning/15 text-warning",
};

function severityTone(severity?: string) {
  if (severity === "critical") return "text-destructive";
  if (severity === "warning") return "text-warning";
  return "";
}

export function AuditTimeline({ hostNames, userNames, isAdmin, onOpenPanel }: Names & { isAdmin: boolean; onOpenPanel: (event: AuditEvent) => void }) {
  const { t } = useI18n();
  const [range, setRange] = useState<string>("7d");
  const [layer, setLayer] = useState("");
  const [hostId, setHostId] = useState("");
  const [userId, setUserId] = useState("");
  const [older, setOlder] = useState<TimelineItem[]>([]);
  const [next, setNext] = useState<string | undefined>();
  const [loadingMore, setLoadingMore] = useState(false);
  const [openEvent, setOpenEvent] = useState<string | null>(null);
  const params = new URLSearchParams({ limit: String(pageSize), since: range });
  if (layer) params.set("layer", layer);
  if (hostId) params.set("hostId", hostId);
  if (userId) params.set("userId", userId);
  const query = params.toString();
  const first = useV8Query((signal) => v8Api.call<TimelineResponse>("GET", `/api/v8/audit/timeline?${query}`, undefined, { signal }), [query], { passSignal: true });
  useEffect(() => {
    setOlder([]);
    setNext(undefined);
  }, [query]);
  const items = useMemo(() => {
    const seen = new Set<string>();
    return [...(first.data?.items || []), ...older].filter((item) => (seen.has(item.id) ? false : (seen.add(item.id), true)));
  }, [first.data, older]);
  const cursor = next ?? first.data?.next;
  const hasMore = older.length ? Boolean(next) : Boolean(first.data?.hasMore);
  const loadMore = async () => {
    if (!cursor) return;
    setLoadingMore(true);
    try {
      const page = new URLSearchParams(params);
      page.set("before", cursor);
      const response = await v8Api.call<TimelineResponse>("GET", `/api/v8/audit/timeline?${page.toString()}`);
      setOlder((current) => [...current, ...(response.items || [])]);
      setNext(response.hasMore ? response.next || "" : "");
    } finally {
      setLoadingMore(false);
    }
  };
  const userName = (id?: string) => (id ? userNames.get(id) || id : "—");
  const groups = useMemo(() => {
    const out: Array<{ day: string; items: TimelineItem[] }> = [];
    for (const item of items) {
      const day = dayKey(item.at);
      if (out[out.length - 1]?.day !== day) out.push({ day, items: [] });
      out[out.length - 1].items.push(item);
    }
    return out;
  }, [items]);
  const field = "h-9 w-auto max-w-[12rem]";
  return (
    <div className="space-y-4">
      <p className="text-sm text-muted-foreground">{t("auditTimeline.intro")}</p>
      <FilterBar label={t("auditTimeline.layer")} className="bg-card">
        <Segmented label={t("auditTimeline.range")} value={range} onValueChange={setRange} options={rangeKeys.map((key) => ({ value: key, label: t(`auditTimeline.range_${key}`) }))} />
        <Select className={field} value={layer} onChange={(event) => setLayer(event.target.value)} aria-label={t("auditTimeline.layer")}>
          <option value="">{t("auditTimeline.layerAll")}</option>
          <option value="panel">{t("auditTimeline.layerPanel")}</option>
          <option value="host">{t("auditTimeline.layerHost")}</option>
        </Select>
        <Select className={field} value={hostId} onChange={(event) => setHostId(event.target.value)} aria-label={t("auditTimeline.host")}>
          <option value="">{t("auditTimeline.allHosts")}</option>
          {[...hostNames].map(([id, name]) => <option key={id} value={id}>{name}</option>)}
        </Select>
        {isAdmin && userNames.size > 0 && (
          <Select className={field} value={userId} onChange={(event) => setUserId(event.target.value)} aria-label={t("auditTimeline.user")}>
            <option value="">{t("auditTimeline.anyone")}</option>
            {[...userNames].sort((a, b) => a[1].localeCompare(b[1])).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
          </Select>
        )}
      </FilterBar>
      {first.error ? <ErrorNotice error={first.error} onRetry={first.reload} compact />
        : first.loading && !items.length ? <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin text-muted-foreground" />
        : !items.length ? <p className="py-12 text-center text-sm text-muted-foreground">{t("auditTimeline.empty")}</p>
        : (
          <div className="space-y-5">
            {groups.map((group) => (
              <section key={group.day}>
                <p className="sticky top-0 z-10 mb-1.5 bg-card/95 py-1 text-xs font-medium text-muted-foreground backdrop-blur">{group.day}</p>
                <ol className="divide-y divide-border/60 rounded-xl border border-border/70">
                  {group.items.map((item) => (
                    <li key={item.id}>
                      <TimelineRow item={item} hostNames={hostNames} userName={userName} onOpen={() => (item.panel ? onOpenPanel(item.panel) : item.host && setOpenEvent(item.host.id))} />
                    </li>
                  ))}
                </ol>
              </section>
            ))}
            {hasMore && <div className="flex justify-center"><Button variant="outline" size="sm" loading={loadingMore} onClick={() => void loadMore()}>{t("auditTimeline.loadMore")}</Button></div>}
          </div>
        )}
      {openEvent && <HostEventDrawer eventId={openEvent} hostNames={hostNames} userNames={userNames} isAdmin={isAdmin} onClose={() => setOpenEvent(null)} />}
    </div>
  );
}

function TimelineRow({ item, hostNames, userName, onOpen }: { item: TimelineItem; hostNames: Map<string, string>; userName: (id?: string) => string; onOpen: () => void }) {
  const { t } = useI18n();
  const hostId = item.panel?.hostId || item.host?.hostId || "";
  const host = hostId ? hostNames.get(hostId) || hostId.slice(0, 13) : "";
  let title: string;
  let detail: string;
  let tone = "";
  let who = "";
  if (item.panel) {
    title = auditTitle(item.panel);
    detail = item.panel.username || userName(item.panel.userId);
    tone = item.panel.outcome && item.panel.outcome !== "success" ? "text-destructive" : "";
  } else {
    const event = item.host!;
    title = event.kind === "ledger_check" && event.fields?.reason ? t("auditTimeline.ledgerSummary", { reason: t(`auditTimeline.ledgerReason_${event.fields.reason}`) }) : auditLabel(t, "kind", event.kind);
    detail = auditLine(event);
    tone = severityTone(event.severity);
    who = attributionText(t, item.attribution, event.origin, userName);
  }
  return (
    <PlainButton type="button" onClick={onOpen} className="flex w-full items-start gap-3 px-3.5 py-2.5 text-left transition-colors hover:bg-muted/50">
      <span className={cn("mt-0.5 grid h-7 w-7 shrink-0 place-items-center rounded-lg", item.layer === "panel" ? "bg-primary/10 text-primary" : "bg-muted text-muted-foreground")}>
        {item.layer === "panel" ? <MonitorPlay className="h-3.5 w-3.5" /> : <HardDrive className="h-3.5 w-3.5" />}
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
          <span className={cn("truncate text-sm font-medium", tone)}>{title}</span>
          <span className="rounded-full border px-2 py-0.5 text-micro text-muted-foreground">{item.layer === "panel" ? t("auditTimeline.panelBadge") : t("auditTimeline.hostBadge")}</span>
          {who && <span className={cn("rounded-full px-2 py-0.5 text-micro", attributionTone[item.attribution?.kind || "outside"])}>{who}</span>}
        </span>
        <span className="mt-0.5 flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
          {detail && <span className="max-w-[28rem] truncate font-mono">{detail}</span>}
          {host && <>{detail && <span aria-hidden>·</span>}<span className="inline-flex items-center gap-1"><HardDrive className="h-3 w-3" />{host}</span></>}
        </span>
      </span>
      <span className="shrink-0 pt-0.5 text-xs tabular-nums text-muted-foreground">{clock(item.at)}</span>
    </PlainButton>
  );
}

function CommandBox({ dispatch, userName }: { dispatch: Dispatch; userName: (id?: string) => string }) {
  const { t } = useI18n();
  const stateTone = dispatch.state === "matched" ? "success" : dispatch.state === "missing" ? "danger" : "secondary";
  return (
    <div className="space-y-1.5 rounded-lg border p-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <Terminal className="h-3.5 w-3.5 text-muted-foreground" />
        <code className="min-w-0 flex-1 break-all font-mono text-xs">{dispatch.summary}</code>
      </div>
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <span>{userName(dispatch.userId)}</span>
        <span aria-hidden>·</span>
        <span>{formatTimestamp(dispatch.sentAt)}</span>
        <Badge variant={stateTone}>{t(`auditTimeline.commandState_${dispatch.state}`)}</Badge>
        {dispatch.outcome && <span>{t("auditTimeline.commandOutcome", { outcome: dispatch.outcome === "success" ? t("hostAudit.outcomeSuccess") : t("hostAudit.outcomeFailure") })}</span>}
      </div>
    </div>
  );
}

function ChangeList({ changes, hostNames }: { changes: Change[]; hostNames: Map<string, string> }) {
  const { t } = useI18n();
  return (
    <ul className="divide-y rounded-lg border text-sm">
      {changes.map((change) => (
        <li key={change.id} className="flex flex-wrap items-center gap-2 px-3 py-2">
          <Badge variant="outline">{t(`auditTimeline.change_${change.kind}`)}</Badge>
          <code className="min-w-0 flex-1 break-all font-mono text-xs">{change.category} · {change.key}</code>
          <span className="text-xs text-muted-foreground">{hostNames.get(change.hostId) || ""} {formatTimestamp(change.changedAt)}</span>
        </li>
      ))}
    </ul>
  );
}

function HostEventDrawer({ eventId, hostNames, userNames, isAdmin, onClose }: Names & { eventId: string; isAdmin: boolean; onClose: () => void }) {
  const { t, language } = useI18n();
  const [trace, setTrace] = useState<string | null>(null);
  const [playing, setPlaying] = useState(false);
  const detail = useV8Query((signal) => v8Api.call<EventDetail>("GET", `/api/v8/log-audit/events/${encodeURIComponent(eventId)}`, undefined, { signal }), [eventId], { passSignal: true });
  const userName = (id?: string) => (id ? userNames.get(id) || id : "—");
  const data = detail.data;
  const event = data?.event;
  const attribution = data?.attribution;
  const traceId = attribution?.traceId || event?.traceId || event?.fields?.traceId;
  const panelFinding = event?.source === "panel";
  const whoText = panelFinding ? t("auditTimeline.thePanel")
    : !attribution ? t("auditTimeline.attrUnknown")
    : attribution.kind === "panel" ? t("auditTimeline.whoPanel", { user: userName(attribution.userId) })
    : attribution.kind === "session" ? t("auditTimeline.whoSession", { user: userName(attribution.userId) })
    : attribution.kind === "system" ? t("auditTimeline.whoSystem")
    : t("auditTimeline.whoOutside");
  const rows: Array<[string, React.ReactNode]> = event ? [
    [t("auditTimeline.detailWho"), <span key="who" className={cn("rounded-full px-2 py-0.5 text-xs", attributionTone[panelFinding ? "system" : attribution?.kind || "outside"])}>{whoText}</span>],
    [t("auditTimeline.detailWhen"), formatTimestamp(event.at)],
    [t("auditTimeline.detailHost"), <HostLink key="host" hostId={event.hostId} name={hostNames.get(event.hostId) || event.hostId} />],
    ...(event.actor ? [[t("auditTimeline.detailActor"), <code key="actor" className="font-mono text-xs">{event.actor}</code>] as [string, React.ReactNode]] : []),
    ...(event.origin ? [[t("auditTimeline.detailOrigin"), <code key="origin" className="font-mono text-xs">{event.origin}</code>] as [string, React.ReactNode]] : []),
    ...(event.target ? [[t("auditTimeline.detailTarget"), <code key="target" className="break-all font-mono text-xs">{event.target}</code>] as [string, React.ReactNode]] : []),
    [t("auditTimeline.detailSource"), auditLabel(t, "source", event.source)],
  ] : [];
  return (
    <Drawer open onOpenChange={(open) => !open && onClose()}>
      <DrawerContent className="w-full max-w-lg overflow-y-auto">
        <div className="flex items-start gap-3">
          <div className="min-w-0 flex-1">
            <p className={cn("text-base font-semibold leading-snug", severityTone(event?.severity))}>{event ? (event.kind === "ledger_check" && event.fields?.reason ? t(`auditTimeline.ledgerReason_${event.fields.reason}`) : auditLabel(t, "kind", event.kind)) : t("auditTimeline.detailTitle")}</p>
            {event && <p className="mt-0.5 text-xs text-muted-foreground">{auditLine(event)}</p>}
          </div>
          <PlainButton type="button" onClick={onClose} className="rounded p-1 text-muted-foreground hover:bg-muted" aria-label={t("auditTimeline.close")}><X className="h-4 w-4" /></PlainButton>
        </div>
        {detail.error ? <div className="mt-4"><ErrorNotice error={detail.error} onRetry={detail.reload} compact /></div>
          : !data ? <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin text-muted-foreground" />
          : (
            <div className="mt-5 space-y-4">
              <dl className="divide-y divide-border/60 rounded-xl border border-border/70 text-sm">
                {rows.map(([label, value]) => (
                  <div key={label} className="grid grid-cols-[6.5rem_1fr] gap-3 px-3.5 py-2.5">
                    <dt className="text-xs text-muted-foreground">{label}</dt>
                    <dd className="min-w-0 break-words">{value}</dd>
                  </div>
                ))}
              </dl>
              {data.dispatch && (
                <section className="space-y-1.5">
                  <h3 className="text-xs font-medium text-muted-foreground">{t("auditTimeline.command")}</h3>
                  <CommandBox dispatch={data.dispatch} userName={userName} />
                </section>
              )}
              {data.recording && attribution?.kind === "session" && (
                <section className="space-y-1.5">
                  <h3 className="text-xs font-medium text-muted-foreground">{t("auditTimeline.recording")}</h3>
                  <Button size="sm" variant="outline" onClick={() => setPlaying(true)}><MonitorPlay className="h-3.5 w-3.5" />{t("auditTimeline.playFrom", { time: offsetLabel(attribution.offsetMs || 0) })}</Button>
                </section>
              )}
              {data.changes.length > 0 && (
                <section className="space-y-1.5">
                  <h3 className="text-xs font-medium text-muted-foreground">{t("auditTimeline.changes")}</h3>
                  <ChangeList changes={data.changes} hostNames={hostNames} />
                </section>
              )}
              {event?.message && (
                <section className="space-y-1.5">
                  <h3 className="text-xs font-medium text-muted-foreground">{t(panelFinding ? "auditTimeline.detailExplain" : "auditTimeline.detailMessage")}</h3>
                  <p className="whitespace-pre-wrap break-words rounded-lg border border-border/70 p-3 font-mono text-xs">{panelMessage(event, language)}</p>
                </section>
              )}
              <div className="flex flex-wrap gap-2">
                {traceId && <Button size="sm" variant="outline" onClick={() => setTrace(traceId)}><Link2 className="h-3.5 w-3.5" />{t("auditTimeline.openTrace")}</Button>}
                {event && isDeletionEvent(event.kind, event.fields) && <DeletionCardButton request={{ eventId: event.id }} />}
                {isAdmin && event && <AddToCaseButton item={{ layer: "host", refId: event.id, hostId: event.hostId, at: event.at, summary: [auditLabel(t, "kind", event.kind), auditLine(event)].filter(Boolean).join(" · ") }} />}
              </div>
            </div>
          )}
        {trace && <TraceDialog traceId={trace} hostNames={hostNames} userNames={userNames} onClose={() => setTrace(null)} />}
        {playing && data?.recording && (
          <Dialog open onOpenChange={(open) => !open && setPlaying(false)}>
            <DialogContent className="max-w-4xl">
              <DialogHeader>
                <DialogTitle>{t("auditTimeline.recording")}</DialogTitle>
                <DialogDescription>{data.recording.username} · {formatTimestamp(data.recording.startedAt)}</DialogDescription>
              </DialogHeader>
              <Suspense fallback={<Loader2 className="mx-auto my-10 h-5 w-5 animate-spin text-muted-foreground" />}>
                <RecordingPlayer recordingId={data.recording.id} startAt={Math.max(0, (attribution?.offsetMs || 0) / 1000)} />
              </Suspense>
            </DialogContent>
          </Dialog>
        )}
      </DrawerContent>
    </Drawer>
  );
}

function TraceDialog({ traceId, hostNames, userNames, onClose }: Names & { traceId: string; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const trace = useV8Query((signal) => v8Api.call<TraceResponse>("GET", `/api/v8/audit/trace/${encodeURIComponent(traceId)}`, undefined, { signal }), [traceId], { passSignal: true });
  const userName = (id?: string) => (id ? userNames.get(id) || id : "—");
  const data = trace.data;
  const step = (title: string, count: number, body: React.ReactNode) => (
    <li className="relative space-y-1.5 border-l pl-4">
      <span className="absolute -left-[5px] top-1.5 h-2.5 w-2.5 rounded-full bg-primary" aria-hidden />
      <h3 className="text-sm font-medium">{title} <span className="text-xs font-normal text-muted-foreground">{count}</span></h3>
      {count ? body : <p className="text-xs text-muted-foreground">{t("auditTimeline.traceNone")}</p>}
    </li>
  );
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-2xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t("auditTimeline.traceTitle")}</DialogTitle>
          <DialogDescription>{t("auditTimeline.traceIntro")}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span>{t("auditTimeline.traceRequest")}</span>
          <code className="break-all font-mono">{traceId}</code>
          <PlainButton type="button" className="rounded p-1 hover:bg-muted" aria-label={t("auditTimeline.copyRequest")} onClick={() => void copyText(traceId).then(() => toast(t("auditTimeline.copied")))}><Copy className="h-3.5 w-3.5" /></PlainButton>
        </div>
        {trace.error ? <ErrorNotice error={trace.error} onRetry={trace.reload} compact />
          : !data ? <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin text-muted-foreground" />
          : (
            <ol className="space-y-4">
              {step(t("auditTimeline.traceStepPanel"), data.panelEvents.length, (
                <ul className="space-y-1 text-sm">
                  {data.panelEvents.map((event) => (
                    <li key={event.id} className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">{auditTitle(event)}</span>
                      <span className="text-xs text-muted-foreground">{event.username || userName(event.userId)} · {formatTimestamp(event.createdAt)}</span>
                    </li>
                  ))}
                </ul>
              ))}
              {step(t("auditTimeline.traceStepCommands"), data.dispatches.length, (
                <div className="space-y-2">{data.dispatches.map((dispatch) => <CommandBox key={dispatch.commandId} dispatch={dispatch} userName={userName} />)}</div>
              ))}
              {step(t("auditTimeline.traceStepHost"), data.hostEvents.length, (
                <ul className="divide-y rounded-lg border text-sm">
                  {data.hostEvents.map((event) => (
                    <li key={event.id} className="flex flex-wrap items-center gap-2 px-3 py-2">
                      <Badge variant={event.severity === "critical" ? "danger" : event.severity === "warning" ? "warning" : "secondary"}>{auditLabel(t, "kind", event.kind)}</Badge>
                      <span className="min-w-[6rem] flex-1 truncate font-mono text-xs">{auditLine(event)}</span>
                      <span className="text-xs text-muted-foreground">{hostNames.get(event.hostId) || ""} {formatTimestamp(event.at)}</span>
                    </li>
                  ))}
                </ul>
              ))}
              {step(t("auditTimeline.traceStepChanges"), data.changes.length, <ChangeList changes={data.changes} hostNames={hostNames} />)}
            </ol>
          )}
        <div className="flex justify-end"><Button variant="outline" size="sm" onClick={onClose}>{t("auditTimeline.close")}</Button></div>
      </DialogContent>
    </Dialog>
  );
}
