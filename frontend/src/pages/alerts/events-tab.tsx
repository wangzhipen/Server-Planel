import "@/i18n/pages/alert-vmlab";
// Alert events: the list, the timeline and log clusters.
import { openContextMenu, type ContextMenuItem } from "@/lib/context-menu";
import { copyItem, hostMenuItems } from "@/lib/entity-menus";
import { useEffect, useMemo, useState } from "react";
import { useRemembered } from "@/lib/remembered";
import { BellOff, Check, CheckCheck, Layers } from "lucide-react";
import { Checkbox } from "@/components/ui/checkbox";
import { v8Api } from "@/api/v8";
import type { V8AlertCenterEvent, V8AlertCenterEvents, V8AlertCenterSilences } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { Pager } from "@/components/ui/pager";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { usePanelModules } from "@/lib/panel-modules";
import { auditActionName } from "@/pages/audit-describe";
import { formatTimestamp } from "@/lib/formatters";
import { askAI } from "@/lib/ask-ai";
import { askPrompts } from "@/lib/ask-prompts";
import { MaintenanceBar, remediationBadge, type AlertEvent } from "@/pages/alert-remedy";
import { AlertLoop } from "@/pages/alerts/alert-loop";
import { HostImpact } from "@/pages/host-story";
import { inboxChanged } from "@/lib/inbox";
import { bilingualText } from "@/pages/task-format";
import { alertRowTitle } from "@/lib/alert-title";
import { HostLink, HostName } from "@/components/host-link";
import { ErrorNotice } from "@/components/error-notice";
import { PostmortemDialog } from "@/pages/alert-postmortem";
import { releaseBefore, type DeployRun } from "@/pages/git-deploy";
import { Input } from "@/components/ui/input";
import { DetailDrawer } from "@/components/detail-drawer";
import { EmptyState, LoadingState } from "@/components/ui/states";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { type HostOption, inputClass, levelBadge, pageSize, sourceLabel, sources, stateBadge, type Tx } from "@/pages/alerts/shared";
import { impactHosts } from "@/pages/alerts/silences-tab";

function eventMenu(event: V8AlertCenterEvent, t: (key: string) => string, busy: boolean, hostName: (id?: string) => string, actions: { open: () => void; act: (action: "ack" | "close") => void; silence: (hours: number) => void; manageSilences: () => void }): Array<ContextMenuItem | null> {
  const firing = event.state !== "resolved";
  return [
    { label: t("alertVmLab.k246"), onSelect: actions.open },
    event.state === "firing" && !event.ackAt ? { label: t("alertVmLab.k247"), icon: <Check className="h-4 w-4" />, disabled: busy, onSelect: () => actions.act("ack") } : null,
    firing ? { label: t("alertVmLab.k248"), icon: <BellOff className="h-4 w-4" />, disabled: busy, onSelect: () => actions.silence(2) } : null,
    firing ? { label: t("alertVmLab.k249"), icon: <BellOff className="h-4 w-4" />, disabled: busy, onSelect: () => actions.silence(24) } : null,
    firing ? { label: t("alertVmLab.k250"), icon: <CheckCheck className="h-4 w-4" />, disabled: busy, onSelect: () => actions.act("close") } : null,
    { label: t("alertVmLab.k251"), onSelect: actions.manageSilences },
    "separator",
    ...(event.hostId ? hostMenuItems(event.hostId, hostName(event.hostId)).slice(0, 4) : []),
    "separator",
    copyItem(t("alertVmLab.k252"), bilingualText(event.title)),
    copyItem(t("alertVmLab.k253"), event.text),
  ];
}

export function EventsTab({ tx, refresh, reload, hosts, hostName, onNavigate, onSilences }: { tx: Tx; refresh: number; reload: () => void; hosts: HostOption[]; hostName: (id?: string) => string; onNavigate: (path: string) => void; onSilences: () => void }) {
  const showK8s = usePanelModules().modules.k8s;
  const { t } = useI18n();
  const { toast } = useToast();
  // A message's Open link (?event=…) shows that alert, opened.
  const focus = useMemo(() => new URLSearchParams(window.location.search).get("event") || "", []);
  const [state, setState] = useRemembered(focus ? "" : "alerts.state", focus ? "" : "firing");
  const [source, setSource] = useRemembered("alerts.source", "");
  const [level, setLevel] = useRemembered("alerts.level", "");
  const [hostFilter, setHostFilter] = useRemembered("alerts.host", "");
  const [groupBy, setGroupBy] = useRemembered("alerts.groupBy", "flat");
  const [query, setQuery] = useRemembered("alerts.query", "");
  const [offset, setOffset] = useState(0);
  const [open, setOpen] = useState(focus);
  const [busy, setBusy] = useState("");
  const [selected, setSelected] = useState<string[]>([]);
  const [autoTick, setAutoTick] = useState(0);
  useEffect(() => {
    const timer = window.setInterval(() => setAutoTick((v) => v + 1), 60_000);
    return () => window.clearInterval(timer);
  }, []);
  const params = new URLSearchParams();
  if (state) params.set("state", state);
  if (source) params.set("source", source);
  if (level) params.set("level", level);
  if (hostFilter) params.set("hostId", hostFilter);
  if (query.trim()) params.set("q", query.trim());
  // An incident stands for its alerts; they are listed under it.
  params.set("topLevel", "1");
  params.set("limit", String(pageSize));
  params.set("offset", String(offset));
  const qs = params.toString();
  const events = useV8Query<V8AlertCenterEvents>((signal) => v8Api.call("GET", `/api/v8/alert-center/events?${qs}`, undefined, { signal }), [refresh, autoTick, qs], { passSignal: true, dedupKey: `alert-center-${qs}` });
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
  const silences = useV8Query<V8AlertCenterSilences>((signal) => v8Api.call("GET", "/api/v8/alert-center/silences", undefined, { signal }), [refresh], { passSignal: true, dedupKey: "alert-silences" });
  const summary = events.data?.summary;
  const items = useMemo(() => (events.data?.events || []) as AlertEvent[], [events.data]);
  // The open alert stays while the list reloads or its filter drops it.
  const [opened, setOpened] = useState<AlertEvent>();
  useEffect(() => {
    const found = items.find((item) => item.id === open);
    if (found) setOpened(found);
  }, [items, open]);
  const shown = open && opened?.id === open ? opened : undefined;
  // Git deploys of the last week, to mark alerts that followed a release.
  const deploys = useV8Query<DeployRun[]>((signal) => v8Api.call<{ runs: DeployRun[] }>("GET", `/api/v8/git-deploy/recent?since=${Math.floor(Date.now() / 1000) - 7 * 86400}`, undefined, { signal }).then((response) => response.runs ?? []), [refresh], { enabled: isAdmin, passSignal: true, dedupKey: "git-deploy-recent" });

  async function endMaintenance(hostId: string) {
    try {
      await v8Api.call("DELETE", `/api/v8/alert-center/maintenance/${encodeURIComponent(hostId)}`);
      toast(t("alertVmLab.k254"), t("alertVmLab.k255"));
      reload();
    } catch (error) {
      toast(t("alertVmLab.k256"), errorMessage(error, t));
    }
  }

  async function act(event: V8AlertCenterEvent, action: "ack" | "close") {
    setBusy(event.id);
    try {
      await v8Api.call("POST", `/api/v8/alert-center/events/${encodeURIComponent(event.id)}/${action}`);
      toast(action === "ack" ? t("alertVmLab.k257") : t("alertVmLab.k258"), event.title);
      inboxChanged();
      reload();
    } catch (error) {
      toast(t("alertVmLab.k142"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function silenceLike(event: V8AlertCenterEvent, hours: number) {
    setBusy(event.id);
    try {
      const ends = new Date(Date.now() + hours * 3600_000).toISOString();
      await v8Api.call("POST", "/api/v8/alert-center/silences", { name: t("alertVmLab.k259", { h: hours, title: event.title.slice(0, 50) }), sources: [event.source], hostIds: event.hostId ? [event.hostId] : [], match: event.key.length <= 200 ? event.key : "", endsAt: ends, enabled: true });
      toast(t("alertVmLab.k260"), t("alertVmLab.k261", { h: hours }));
      reload();
    } catch (error) {
      toast(t("alertVmLab.k262"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function ackAll() {
    setBusy("bulk");
    try {
      const res = await v8Api.call<{ acknowledged?: number }>("POST", "/api/v8/alert-center/events/ack-all");
      toast(t("alertVmLab.k263"), t("alertVmLab.k264", { n: res.acknowledged ?? 0 }));
      setSelected([]);
      inboxChanged();
      reload();
    } catch (error) {
      toast(t("alertVmLab.k142"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function bulkAct(action: "ack" | "close" | "silence2h") {
    const targets = items.filter((item) => selected.includes(item.id) && item.state !== "resolved");
    if (!targets.length) return;
    setBusy("bulk");
    try {
      let ok = 0;
      for (const item of targets) {
        try {
          if (action === "silence2h") {
            const ends = new Date(Date.now() + 2 * 3600_000).toISOString();
            await v8Api.call("POST", "/api/v8/alert-center/silences", { name: t("alertVmLab.k265", { title: item.title.slice(0, 50) }), sources: [item.source], hostIds: item.hostId ? [item.hostId] : [], match: item.key.length <= 200 ? item.key : "", endsAt: ends, enabled: true });
          } else {
            await v8Api.call("POST", `/api/v8/alert-center/events/${encodeURIComponent(item.id)}/${action}`);
          }
          ok += 1;
        } catch { /* continue remaining */ }
      }
      toast(t("alertVmLab.k189"), t("alertVmLab.k266", { n: ok }));
      setSelected([]);
      inboxChanged();
      reload();
    } finally {
      setBusy("");
    }
  }

  const toggleSelect = (id: string, checked: boolean) => setSelected((prev) => checked ? (prev.includes(id) ? prev : [...prev, id]) : prev.filter((item) => item !== id));
  const grouped = useMemo(() => {
    if (groupBy === "flat") return [{ label: "", list: items }];
    const map = new Map<string, AlertEvent[]>();
    for (const item of items) {
      const k = groupBy === "host" ? (item.hostId ? hostName(item.hostId) : t("alertVmLab.k267"))
        : groupBy === "source" ? sourceLabel(item.source, tx)
        : (item.level === "critical" ? t("alertVmLab.k207") : item.level === "warning" ? t("alertVmLab.k208") : t("alertVmLab.k268"));
      const arr = map.get(k) || [];
      arr.push(item);
      map.set(k, arr);
    }
    return [...map.entries()].map(([label, list]) => ({ label, list }));
  }, [groupBy, items, hostName, tx]);

  const tiles = [
    { label: t("alertVmLab.k269"), value: summary?.firing ?? 0, tone: summary?.firing ? "text-destructive" : "" },
    { label: t("alertVmLab.k207"), value: summary?.critical ?? 0, tone: summary?.critical ? "text-destructive" : "" },
    { label: t("alertVmLab.k270"), value: summary?.unacknowledged ?? 0, tone: "" },
    { label: t("alertVmLab.k271"), value: summary?.activeSilences ?? 0, tone: "" },
  ];
  return <>
    <MaintenanceBar silences={silences.data?.silences || []} hostName={hostName} isAdmin={isAdmin} onEnd={(hostId) => void endMaintenance(hostId)} />
    <section className="grid grid-cols-2 gap-3 xl:grid-cols-4">{tiles.map((tile) => <Card key={tile.label}><CardContent className="px-4 py-3"><p className="text-xs text-muted-foreground">{tile.label}</p><p className={`num mt-1 text-xl font-semibold ${tile.tone}`}>{tile.value}</p></CardContent></Card>)}</section>
    <Card>
      <CardHeader className="space-y-3">
        <div className="grid grid-cols-2 gap-2 lg:grid-cols-6 [&>*]:min-w-0">
          <Select className={`w-auto ${inputClass}`} value={state} onChange={(event) => { setState(event.target.value); setOffset(0); setSelected([]); }} aria-label={t("alertVmLab.k272")}><option value="firing">{t("alertVmLab.k269")}</option><option value="resolved">{t("alertVmLab.k273")}</option><option value="info">{t("alertVmLab.k274")}</option><option value="">{t("alertVmLab.k275")}</option></Select>
          <Select className={`w-auto ${inputClass}`} value={source} onChange={(event) => { setSource(event.target.value); setOffset(0); setSelected([]); }} aria-label={t("alertVmLab.k19")}><option value="">{t("alertVmLab.k20")}</option>{sources.map((item) => <option key={item} value={item}>{sourceLabel(item, tx)}</option>)}</Select>
          <Select className={`w-auto ${inputClass}`} value={level} onChange={(event) => { setLevel(event.target.value); setOffset(0); setSelected([]); }} aria-label={t("alertVmLab.k15")}><option value="">{t("alertVmLab.k16")}</option><option value="critical">{t("alertVmLab.k207")}</option><option value="warning">{t("alertVmLab.k208")}</option><option value="info">{t("alertVmLab.k268")}</option></Select>
          <Select className={`w-auto ${inputClass}`} value={hostFilter} onChange={(event) => { setHostFilter(event.target.value); setOffset(0); setSelected([]); }} aria-label={t("alertVmLab.k203")}><option value="">{t("alertVmLab.k204")}</option>{hosts.map((h) => <option key={h.id} value={h.id}>{h.name || h.address}</option>)}</Select>
          <Select className={`col-span-2 w-auto lg:col-span-1 ${inputClass}`} value={groupBy} onChange={(event) => setGroupBy(event.target.value)} aria-label={t("alertVmLab.k276")}><option value="flat">{t("alertVmLab.k277")}</option><option value="host">{t("alertVmLab.k278")}</option><option value="source">{t("alertVmLab.k279")}</option><option value="level">{t("alertVmLab.k280")}</option></Select>
          <Input className={`col-span-2 w-auto max-lg:order-first lg:col-span-1 ${inputClass}`} value={query} onChange={(event) => { setQuery(event.target.value); setOffset(0); }} placeholder={t("alertVmLab.k281")} />
        </div>
        <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            {items.length > 0 && <label className="flex items-center gap-1.5 text-muted-foreground"><Checkbox checked={selected.length > 0 && selected.length === items.length} onChange={(e) => setSelected(e.target.checked ? items.map((i) => i.id) : [])} />{t("alertVmLab.k282")}</label>}
            {selected.length > 0 && <>
              <span className="text-muted-foreground">{t("alertVmLab.k283", { n: selected.length })}</span>
              <Button size="sm" variant="outline" disabled={busy === "bulk"} onClick={() => void bulkAct("ack")}><Check className="h-3.5 w-3.5" />{t("alertVmLab.k284")}</Button>
              <Button size="sm" variant="outline" disabled={busy === "bulk"} onClick={() => void bulkAct("silence2h")}><BellOff className="h-3.5 w-3.5" />{t("alertVmLab.k285")}</Button>
              <Button size="sm" variant="outline" disabled={busy === "bulk"} onClick={() => void bulkAct("close")}><CheckCheck className="h-3.5 w-3.5" />{t("alertVmLab.k286")}</Button>
            </>}
          </div>
          {(summary?.unacknowledged ?? 0) > 0 && <Button size="sm" variant="secondary" disabled={busy === "bulk"} onClick={() => void ackAll()}><CheckCheck className="h-3.5 w-3.5" />{t("alertVmLab.k287", { n: summary?.unacknowledged ?? 0 })}</Button>}
        </div>
      </CardHeader>
      <CardContent>
        {events.error && <div className="mb-3"><ErrorNotice error={events.error} onRetry={events.reload} compact /></div>}
        {items.length ? <div className="space-y-3">{grouped.map((grp) => <div key={grp.label || "flat"}>
          {grp.label && <p className="mb-1.5 text-xs font-medium text-muted-foreground">{grp.label} ({grp.list.length})</p>}
          <ul className="divide-y rounded-xl border">{grp.list.map((event) => <li key={event.id} className={cn("px-3 py-2.5", open === event.id && "bg-primary/5")} onContextMenu={(menuEvent) => openContextMenu(menuEvent, eventMenu(event, t, busy === event.id, hostName, { open: () => setOpen(event.id), act: (action) => void act(event, action), silence: (hours) => void silenceLike(event, hours), manageSilences: onSilences }), bilingualText(event.title))}>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <Checkbox checked={selected.includes(event.id)} onChange={(e) => toggleSelect(event.id, e.target.checked)} aria-label={t("alertVmLab.k288")} />
            <PlainButton type="button" className="min-w-0 flex-1 basis-72 text-left" onClick={() => setOpen(event.id)} aria-haspopup="dialog">
              <div className="flex flex-wrap items-center gap-2">{levelBadge(event.level, tx)}{stateBadge(event, tx)}{event.source === "incident" && <Layers className="h-4 w-4 shrink-0 text-primary" aria-hidden />}<span className="truncate font-medium" title={bilingualText(event.title)}>{bilingualText(alertRowTitle(event.title, event.hostId ? hostName(event.hostId) : undefined))}</span>{event.count > 1 && event.source !== "incident" && <Badge variant="secondary">×{event.count}</Badge>}{remediationBadge(event.remediation, tx, t)}{event.escalatedAt && <Badge variant="danger" title={formatTimestamp(event.escalatedAt)}>{t("alertVmLab.k289")}</Badge>}{(() => { const release = releaseBefore(event, deploys.data || []); return release ? <Badge variant="outline" className="border-amber-500/40 text-amber-600 dark:text-amber-400" title={`${release.appName || ""} ${release.commit || ""} ${release.message || ""} · ${formatTimestamp(new Date((release.finished || 0) * 1000).toISOString())}`}>{t("alertVmLab.k290")}</Badge> : null; })()}</div>
              <p className="mt-0.5 truncate text-xs text-muted-foreground">{event.source === "incident" ? t("alertVmLab.k291", { n: event.members?.length || event.count }) : sourceLabel(event.source, tx)}{event.hostId ? <> · <HostName hostId={event.hostId} name={hostName(event.hostId)} /></> : ""} · {t("alertVmLab.k292")} {formatTimestamp(event.firstAt)} · {t("alertVmLab.k293")} {formatTimestamp(event.lastAt)}{event.silenced ? ` · ${t("alertVmLab.k294")}: ${event.silenced}` : ""}</p>
            </PlainButton>
            <div className="flex flex-wrap gap-1">
              {event.state === "firing" && !event.ackAt && <Button size="sm" variant="ghost" onClick={() => void act(event, "ack")} disabled={busy === event.id}><Check className="h-3.5 w-3.5" />{t("alertVmLab.k247")}</Button>}
              {event.state !== "resolved" && <Button size="sm" variant="ghost" onClick={() => void silenceLike(event, 2)} disabled={busy === event.id} title={t("alertVmLab.k295")}><BellOff className="h-3.5 w-3.5" />{t("alertVmLab.k248")}</Button>}
              {event.state !== "resolved" && <Button size="sm" variant="ghost" onClick={() => void act(event, "close")} disabled={busy === event.id}><CheckCheck className="h-3.5 w-3.5" />{t("alertVmLab.k250")}</Button>}
            </div>
          </div>
        </li>)}</ul></div>)}</div> : events.loading ? <LoadingState /> : !events.error && <EmptyState title={state === "firing" ? t("alertVmLab.k312") : t("alertVmLab.k313")} />}
        <Pager offset={offset} limit={pageSize} total={events.data?.total ?? 0} onChange={setOffset} />
      </CardContent>
    </Card>
    <DetailDrawer
      open={Boolean(shown)}
      onClose={() => setOpen("")}
      title={shown ? bilingualText(shown.title) : ""}
      context={shown ? { type: "alert", id: shown.id, name: bilingualText(shown.title) } : undefined}
      status={shown && <>{levelBadge(shown.level, tx)}{stateBadge(shown, tx)}</>}
      subtitle={shown && `${sourceLabel(shown.source, tx)}${shown.hostId ? ` · ${hostName(shown.hostId)}` : ""}`}
      actions={shown && <>
        {shown.state === "firing" && !shown.ackAt && <Button size="sm" onClick={() => void act(shown, "ack")} disabled={busy === shown.id}><Check className="h-3.5 w-3.5" />{t("alertVmLab.k247")}</Button>}
        {shown.state !== "resolved" && <Button size="sm" variant="outline" onClick={() => void act(shown, "close")} disabled={busy === shown.id}><CheckCheck className="h-3.5 w-3.5" />{t("alertVmLab.k250")}</Button>}
      </>}
    >
      {shown && (({ event }) => <div className="space-y-3 text-sm">
            <pre className="whitespace-pre-wrap break-words font-sans text-sm">{event.text || "—"}</pre>
            {event.members && event.members.length > 0 && <ul className="space-y-1 rounded-md border bg-background p-2 text-xs" aria-label={t("alertVmLab.k296")}>
              {event.members.map((member) => <li key={member.id} className="flex flex-wrap items-center gap-2">{stateBadge(member, tx)}<span className="min-w-0 flex-1 truncate">{bilingualText(member.title)}</span>{member.hostId && <HostLink hostId={member.hostId} name={hostName(member.hostId)} className="text-primary" />}</li>)}
            </ul>}
            {event.state === "firing" && impactHosts(event).map((hostId) => <div key={hostId} className="space-y-0.5">{impactHosts(event).length > 1 && <p className="text-xs font-medium">{hostName(hostId)}</p>}<HostImpact hostId={hostId} onNavigate={onNavigate} compact /></div>)}
            <AlertLoop event={event} isAdmin={isAdmin} hosts={hosts} hostName={hostName} onNavigate={onNavigate} onChanged={reload} />
            <EventTimeline event={event} tx={tx} hostName={hostName} />
            <p className="text-xs text-muted-foreground">{event.notifiedAt ? t("alertVmLab.k297", { time: formatTimestamp(event.notifiedAt) }) : t("alertVmLab.k298")}{event.ackBy ? ` · ${t("alertVmLab.k299")} ${event.ackBy}` : ""}{event.resolvedAt ? ` · ${t("alertVmLab.k300")} ${formatTimestamp(event.resolvedAt)}` : ""}</p>
            <div className="flex flex-wrap gap-2">
              {event.hostId && <Button size="sm" variant="outline" onClick={() => onNavigate(`/hosts/${encodeURIComponent(event.hostId || "")}`)}>{t("alertVmLab.k301")}</Button>}
              {event.hostId && <Button size="sm" variant="outline" onClick={() => onNavigate("/monitor")}>{t("alertVmLab.k302")}</Button>}
              {event.source === "probe" && <Button size="sm" variant="outline" onClick={() => onNavigate("/probe")}>{t("alertVmLab.k303")}</Button>}
              {event.source === "k8s" && showK8s && <Button size="sm" variant="outline" onClick={() => onNavigate("/k8s")}>{t("alertVmLab.k304")}</Button>}
              {event.source === "security" && <Button size="sm" variant="outline" onClick={() => onNavigate("/security")}>{t("alertVmLab.k305")}</Button>}
              {event.source === "site" && <Button size="sm" variant="outline" onClick={() => onNavigate("/websites")}>{t("alertVmLab.k306")}</Button>}
              {event.source === "cron" && event.hostId && <Button size="sm" variant="outline" onClick={() => onNavigate(`/hosts/${encodeURIComponent(event.hostId || "")}/cron`)}>{t("alertVmLab.k307")}</Button>}
              {event.source === "backup" && <Button size="sm" variant="outline" onClick={() => onNavigate("/backups/storage")}>{t("alertVmLab.k308")}</Button>}
              {event.state !== "resolved" && <>
                <Button size="sm" variant="outline" disabled={busy === event.id} onClick={() => void silenceLike(event, 1)}>{t("alertVmLab.k309")}</Button>
                <Button size="sm" variant="outline" disabled={busy === event.id} onClick={() => void silenceLike(event, 4)}>{t("alertVmLab.k310")}</Button>
                <Button size="sm" variant="outline" disabled={busy === event.id} onClick={() => void silenceLike(event, 24)}>{t("alertVmLab.k311")}</Button>
              </>}
              <Button size="sm" variant="ghost" onClick={onSilences}>{t("alertVmLab.k251")}</Button>
            </div>
      </div>)({ event: shown })}
    </DetailDrawer>
  </>;
}

type TimelineItem = { at: string; kind: "alert" | "related" | "resolved" | "change"; title: string; detail?: string; level?: string; id?: string; hostId?: string };

// EventTimeline: other alerts on the host around this one and the changes
// made in the 30 minutes before it, and a postmortem by the AI from them.
function EventTimeline({ event, tx, hostName }: { event: V8AlertCenterEvent; tx: Tx; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const result = useV8Query<{ timeline: TimelineItem[]; related: number; changes: number }>((signal) => v8Api.call("GET", `/api/v8/alert-center/events/${encodeURIComponent(event.id)}/context`, undefined, { signal }), [event.id], { passSignal: true, dedupKey: `alert-context-${event.id}` });
  // Changes come as audit codes (runbook.exec); show their names.
  const timeline = (result.data?.timeline || []).map((item) => (item.kind === "change" && /^[a-z0-9_]+(\.[a-z0-9_-]+)+$/.test(item.title) ? { ...item, title: auditActionName(item.title) } : item));
  const kindLabel = (kind: TimelineItem["kind"]) => ({ alert: t("alertVmLab.k314"), related: t("alertVmLab.k315"), resolved: t("alertVmLab.k316"), change: t("alertVmLab.k317") })[kind];
  const [report, setReport] = useState(false);
  function postmortem() {
    const text = timeline.map((item) => `${formatTimestamp(item.at)} [${kindLabel(item.kind)}] ${item.title}${item.detail ? ` — ${item.detail.replace(/\s+/g, " ").slice(0, 300)}` : ""}`).join("\n");
    askAI({ prompt: askPrompts.postmortem(event.title, text), hostId: event.hostId || undefined });
  }
  if (result.error) return <ErrorNotice error={result.error} onRetry={result.reload} compact />;
  if (!result.data) return <p className="text-xs text-muted-foreground">{t("alertVmLab.k318")}</p>;
  return (
    <div className="space-y-1.5 rounded-md border bg-background p-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-xs font-medium">{t("alertVmLab.k319", { r: result.data.related, c: result.data.changes })}</p>
        <div className="flex gap-1.5">
          <Button size="sm" variant="outline" onClick={() => setReport(true)}>{t("alertVmLab.k320")}</Button>
          <Button size="sm" variant="outline" onClick={postmortem}>{t("alertVmLab.k321")}</Button>
        </div>
      </div>
      <PostmortemDialog event={event} host={event.hostId ? hostName(event.hostId) : ""} open={report} onOpenChange={setReport}
        lines={timeline.map((item) => ({ at: item.at, label: kindLabel(item.kind), title: item.hostId && item.hostId !== event.hostId ? `${item.title} · ${hostName(item.hostId)}` : item.title, detail: item.kind === "alert" ? undefined : item.detail }))} />
      <ol className="space-y-1 text-xs">
        {timeline.map((item, index) => (
          <li key={index} className="flex gap-2">
            <span className="num shrink-0 text-muted-foreground">{formatTimestamp(item.at)}</span>
            <Badge variant={item.kind === "change" ? "warning" : item.kind === "resolved" ? "success" : item.kind === "alert" ? "danger" : "secondary"} className="h-5 shrink-0">{kindLabel(item.kind)}</Badge>
            <span className="min-w-0 break-words">{item.title}{item.hostId && item.hostId !== event.hostId ? ` · ${hostName(item.hostId)}` : ""}{item.detail && item.kind !== "alert" ? <span className="text-muted-foreground"> — {item.detail}</span> : null}</span>
          </li>
        ))}
      </ol>
    </div>
  );
}

type LogCluster = { pattern: string; count: number; sample: string; first?: string; last?: string };

// LogClusters: a host's error log lines of the last day, grouped by message.
export function LogClusters({ hostId, tx, hostName }: { hostId: string; tx: Tx; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const [hours, setHours] = useState(24);
  const result = useV8Query<{ clusters: LogCluster[]; lines: number; limited?: boolean }>((signal) => v8Api.call("GET", `/api/v8/alert-center/log-clusters?hostId=${encodeURIComponent(hostId)}&hours=${hours}`, undefined, { signal }), [hostId, hours], { passSignal: true, dedupKey: `log-clusters-${hostId}-${hours}` });
  const clusters = result.data?.clusters || [];
  function analyse() {
    const text = clusters.map((cluster) => `×${cluster.count} ${cluster.first || ""}${cluster.last && cluster.last !== cluster.first ? ` ~ ${cluster.last}` : ""}\n  ${cluster.sample}`).join("\n");
    askAI({ prompt: askPrompts.logClusters(hostName(hostId), text), hostId });
  }
  return (
    <div className="mt-2 space-y-2 rounded-md border bg-muted/20 p-2.5">
      <div className="flex flex-wrap items-center gap-2">
        <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={hours} onChange={(event) => setHours(Number(event.target.value))} aria-label={t("alertVmLab.k322")}>
          <option value={6}>{t("alertVmLab.k323")}</option><option value={24}>{t("alertVmLab.k324")}</option><option value={72}>{t("alertVmLab.k325")}</option><option value={168}>{t("alertVmLab.k326")}</option>
        </Select>
        <p className="min-w-0 flex-1 text-xs text-muted-foreground">{result.loading ? t("alertVmLab.k327") : t("alertVmLab.k328", { n: result.data?.lines ?? 0, c: clusters.length })}</p>
        {clusters.length > 0 && <Button size="sm" variant="outline" onClick={analyse}>{t("alertVmLab.k329")}</Button>}
      </div>
      {result.error && <ErrorNotice error={result.error} onRetry={result.reload} compact />}
      {result.data?.limited && <p className="text-xs text-amber-600 dark:text-amber-400">{t("alertVmLab.k330")}</p>}
      {!result.loading && !result.error && !result.data?.limited && clusters.length === 0 && <p className="text-xs text-muted-foreground">{t("alertVmLab.k331")}</p>}
      <ul className="max-h-80 space-y-1 overflow-y-auto text-xs">
        {clusters.map((cluster) => (
          <li key={cluster.pattern} className="rounded bg-background p-1.5">
            <p><span className="num font-semibold">×{cluster.count}</span>{cluster.last ? <span className="text-muted-foreground"> · {t("alertVmLab.k293")} {cluster.last}</span> : null}</p>
            <p className="break-all font-mono text-micro text-muted-foreground">{cluster.sample}</p>
          </li>
        ))}
      </ul>
    </div>
  );
}
