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
import { auditActionName } from "@/pages/audit-describe";
import { formatTimestamp } from "@/lib/formatters";
import { askAI, askPrompts } from "@/lib/ask-ai";
import { MaintenanceBar, remediationBadge, type AlertEvent } from "@/pages/alert-remedy";
import { AlertLoop } from "@/pages/alerts/alert-loop";
import { HostImpact } from "@/pages/host-story";
import { inboxChanged } from "@/lib/inbox";
import { bilingualText } from "@/pages/task-format";
import { HostLink } from "@/components/host-link";
import { ErrorNotice } from "@/components/error-notice";
import { PostmortemDialog } from "@/pages/alert-postmortem";
import { releaseBefore, type DeployRun } from "@/pages/git-deploy";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { type HostOption, inputClass, levelBadge, pageSize, sourceLabel, sources, stateBadge, type Tx } from "@/pages/alerts/shared";
import { impactHosts } from "@/pages/alerts/silences-tab";

function eventMenu(event: V8AlertCenterEvent, tx: Tx, busy: boolean, hostName: (id?: string) => string, actions: { open: () => void; act: (action: "ack" | "close") => void; silence: (hours: number) => void; manageSilences: () => void }): Array<ContextMenuItem | null> {
  const firing = event.state !== "resolved";
  return [
    { label: tx("展开详情", "Details"), onSelect: actions.open },
    event.state === "firing" && !event.ackAt ? { label: tx("确认", "Acknowledge"), icon: <Check className="h-4 w-4" />, disabled: busy, onSelect: () => actions.act("ack") } : null,
    firing ? { label: tx("静默 2 小时", "Silence 2h"), icon: <BellOff className="h-4 w-4" />, disabled: busy, onSelect: () => actions.silence(2) } : null,
    firing ? { label: tx("静默 24 小时", "Silence 24h"), icon: <BellOff className="h-4 w-4" />, disabled: busy, onSelect: () => actions.silence(24) } : null,
    firing ? { label: tx("关闭", "Close"), icon: <CheckCheck className="h-4 w-4" />, disabled: busy, onSelect: () => actions.act("close") } : null,
    { label: tx("管理静默", "Manage silences"), onSelect: actions.manageSilences },
    "separator",
    ...(event.hostId ? hostMenuItems(event.hostId, hostName(event.hostId)).slice(0, 4) : []),
    "separator",
    copyItem(tx("复制标题", "Copy title"), bilingualText(event.title)),
    copyItem(tx("复制内容", "Copy text"), event.text),
  ];
}

export function EventsTab({ tx, refresh, reload, hosts, hostName, onNavigate, onSilences }: { tx: Tx; refresh: number; reload: () => void; hosts: HostOption[]; hostName: (id?: string) => string; onNavigate: (path: string) => void; onSilences: () => void }) {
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
  const items = (events.data?.events || []) as AlertEvent[];
  // Git deploys of the last week, to mark alerts that followed a release.
  const deploys = useV8Query<DeployRun[]>((signal) => v8Api.call<{ runs: DeployRun[] }>("GET", `/api/v8/git-deploy/recent?since=${Math.floor(Date.now() / 1000) - 7 * 86400}`, undefined, { signal }).then((response) => response.runs ?? []), [refresh], { enabled: isAdmin, passSignal: true, dedupKey: "git-deploy-recent" });

  async function endMaintenance(hostId: string) {
    try {
      await v8Api.call("DELETE", `/api/v8/alert-center/maintenance/${encodeURIComponent(hostId)}`);
      toast(tx("已结束维护", "Maintenance ended"), tx("仍在告警的问题会在 1 分钟内补发通知", "Alerts still firing are sent within a minute"));
      reload();
    } catch (error) {
      toast(tx("无法结束维护", "Could not end maintenance"), errorMessage(error, t));
    }
  }

  async function act(event: V8AlertCenterEvent, action: "ack" | "close") {
    setBusy(event.id);
    try {
      await v8Api.call("POST", `/api/v8/alert-center/events/${encodeURIComponent(event.id)}/${action}`);
      toast(action === "ack" ? tx("已确认，不再提醒", "Acknowledged; no more reminders") : tx("已关闭", "Closed"), event.title);
      inboxChanged();
      reload();
    } catch (error) {
      toast(tx("操作失败", "Action failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function silenceLike(event: V8AlertCenterEvent, hours: number) {
    setBusy(event.id);
    try {
      const ends = new Date(Date.now() + hours * 3600_000).toISOString();
      await v8Api.call("POST", "/api/v8/alert-center/silences", { name: tx("静默 {h} 小时：{title}", "Silence {h}h: {title}", { h: hours, title: event.title.slice(0, 50) }), sources: [event.source], hostIds: event.hostId ? [event.hostId] : [], match: event.key.length <= 200 ? event.key : "", endsAt: ends, enabled: true });
      toast(tx("已静默", "Silenced"), tx("{h} 小时内同类告警不再通知", "Similar alerts stay quiet for {h} hours", { h: hours }));
      reload();
    } catch (error) {
      toast(tx("静默失败", "Silence failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function ackAll() {
    setBusy("bulk");
    try {
      const res = await v8Api.call<{ acknowledged?: number }>("POST", "/api/v8/alert-center/events/ack-all");
      toast(tx("已全部确认", "All acknowledged"), tx("共确认 {n} 条未确认告警", "Acknowledged {n} alerts", { n: res.acknowledged ?? 0 }));
      setSelected([]);
      inboxChanged();
      reload();
    } catch (error) {
      toast(tx("操作失败", "Action failed"), errorMessage(error, t));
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
            await v8Api.call("POST", "/api/v8/alert-center/silences", { name: tx("静默 2 小时：{title}", "Silence 2h: {title}", { title: item.title.slice(0, 50) }), sources: [item.source], hostIds: item.hostId ? [item.hostId] : [], match: item.key.length <= 200 ? item.key : "", endsAt: ends, enabled: true });
          } else {
            await v8Api.call("POST", `/api/v8/alert-center/events/${encodeURIComponent(item.id)}/${action}`);
          }
          ok += 1;
        } catch { /* continue remaining */ }
      }
      toast(tx("批量操作完成", "Bulk action done"), tx("已处理 {n} 条告警", "Processed {n} alert(s)", { n: ok }));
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
      const k = groupBy === "host" ? (item.hostId ? hostName(item.hostId) : tx("全局/无主机", "Global / no host"))
        : groupBy === "source" ? sourceLabel(item.source, tx)
        : (item.level === "critical" ? tx("严重", "Critical") : item.level === "warning" ? tx("警告", "Warning") : tx("通知", "Notice"));
      const arr = map.get(k) || [];
      arr.push(item);
      map.set(k, arr);
    }
    return [...map.entries()].map(([label, list]) => ({ label, list }));
  }, [groupBy, items, hostName, tx]);

  const tiles = [
    { label: tx("告警中", "Firing"), value: summary?.firing ?? 0, tone: summary?.firing ? "text-destructive" : "" },
    { label: tx("严重", "Critical"), value: summary?.critical ?? 0, tone: summary?.critical ? "text-destructive" : "" },
    { label: tx("未确认", "Unacknowledged"), value: summary?.unacknowledged ?? 0, tone: "" },
    { label: tx("生效的静默", "Active silences"), value: summary?.activeSilences ?? 0, tone: "" },
  ];
  return <>
    <MaintenanceBar silences={silences.data?.silences || []} hostName={hostName} isAdmin={isAdmin} onEnd={(hostId) => void endMaintenance(hostId)} />
    <section className="grid grid-cols-2 gap-3 xl:grid-cols-4">{tiles.map((tile) => <Card key={tile.label}><CardContent className="px-4 py-3"><p className="text-xs text-muted-foreground">{tile.label}</p><p className={`num mt-1 text-xl font-semibold ${tile.tone}`}>{tile.value}</p></CardContent></Card>)}</section>
    <Card>
      <CardHeader className="space-y-3">
        <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-6">
          <Select className={`w-auto ${inputClass}`} value={state} onChange={(event) => { setState(event.target.value); setOffset(0); setSelected([]); }} aria-label={tx("状态", "State")}><option value="firing">{tx("告警中", "Firing")}</option><option value="resolved">{tx("已恢复", "Resolved")}</option><option value="info">{tx("通知", "Notices")}</option><option value="">{tx("全部", "All")}</option></Select>
          <Select className={`w-auto ${inputClass}`} value={source} onChange={(event) => { setSource(event.target.value); setOffset(0); setSelected([]); }} aria-label={tx("来源", "Source")}><option value="">{tx("所有来源", "All sources")}</option>{sources.map((item) => <option key={item} value={item}>{sourceLabel(item, tx)}</option>)}</Select>
          <Select className={`w-auto ${inputClass}`} value={level} onChange={(event) => { setLevel(event.target.value); setOffset(0); setSelected([]); }} aria-label={tx("级别", "Level")}><option value="">{tx("所有级别", "All levels")}</option><option value="critical">{tx("严重", "Critical")}</option><option value="warning">{tx("警告", "Warning")}</option><option value="info">{tx("通知", "Notice")}</option></Select>
          <Select className={`w-auto ${inputClass}`} value={hostFilter} onChange={(event) => { setHostFilter(event.target.value); setOffset(0); setSelected([]); }} aria-label={tx("主机", "Host")}><option value="">{tx("所有主机", "All hosts")}</option>{hosts.map((h) => <option key={h.id} value={h.id}>{h.name || h.address}</option>)}</Select>
          <Select className={`w-auto ${inputClass}`} value={groupBy} onChange={(event) => setGroupBy(event.target.value)} aria-label={tx("分组方式", "Group by")}><option value="flat">{tx("按时间平铺", "Flat list")}</option><option value="host">{tx("按主机分组", "Group by host")}</option><option value="source">{tx("按来源分组", "Group by source")}</option><option value="level">{tx("按级别分组", "Group by level")}</option></Select>
          <Input className={`w-auto ${inputClass}`} value={query} onChange={(event) => { setQuery(event.target.value); setOffset(0); }} placeholder={tx("搜索标题或内容", "Search title or text")} />
        </div>
        <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            {items.length > 0 && <label className="flex items-center gap-1.5 text-muted-foreground"><Checkbox checked={selected.length > 0 && selected.length === items.length} onChange={(e) => setSelected(e.target.checked ? items.map((i) => i.id) : [])} />{tx("全选本页", "Select page")}</label>}
            {selected.length > 0 && <>
              <span className="text-muted-foreground">{tx("已选 {n} 条", "{n} selected", { n: selected.length })}</span>
              <Button size="sm" variant="outline" disabled={busy === "bulk"} onClick={() => void bulkAct("ack")}><Check className="h-3.5 w-3.5" />{tx("批量确认", "Bulk ack")}</Button>
              <Button size="sm" variant="outline" disabled={busy === "bulk"} onClick={() => void bulkAct("silence2h")}><BellOff className="h-3.5 w-3.5" />{tx("批量静默 2h", "Bulk silence 2h")}</Button>
              <Button size="sm" variant="outline" disabled={busy === "bulk"} onClick={() => void bulkAct("close")}><CheckCheck className="h-3.5 w-3.5" />{tx("批量关闭", "Bulk close")}</Button>
            </>}
          </div>
          {(summary?.unacknowledged ?? 0) > 0 && <Button size="sm" variant="secondary" disabled={busy === "bulk"} onClick={() => void ackAll()}><CheckCheck className="h-3.5 w-3.5" />{tx("全部确认 ({n})", "Ack all ({n})", { n: summary?.unacknowledged ?? 0 })}</Button>}
        </div>
      </CardHeader>
      <CardContent>
        {events.error && <div className="mb-3"><ErrorNotice error={events.error} onRetry={events.reload} compact /></div>}
        {items.length ? <div className="space-y-3">{grouped.map((grp) => <div key={grp.label || "flat"}>
          {grp.label && <p className="mb-1.5 text-xs font-medium text-muted-foreground">{grp.label} ({grp.list.length})</p>}
          <ul className="divide-y rounded-xl border">{grp.list.map((event) => <li key={event.id} className="px-3 py-2.5" onContextMenu={(menuEvent) => openContextMenu(menuEvent, eventMenu(event, tx, busy === event.id, hostName, { open: () => setOpen(event.id), act: (action) => void act(event, action), silence: (hours) => void silenceLike(event, hours), manageSilences: onSilences }), bilingualText(event.title))}>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <Checkbox checked={selected.includes(event.id)} onChange={(e) => toggleSelect(event.id, e.target.checked)} aria-label={tx("选择告警", "Select alert")} />
            <PlainButton type="button" className="min-w-0 flex-1 basis-72 text-left" onClick={() => setOpen(open === event.id ? "" : event.id)} aria-expanded={open === event.id}>
              <div className="flex flex-wrap items-center gap-2">{levelBadge(event.level, tx)}{stateBadge(event, tx)}{event.source === "incident" && <Layers className="h-4 w-4 shrink-0 text-primary" aria-hidden />}<span className="truncate font-medium">{bilingualText(event.title)}</span>{event.count > 1 && event.source !== "incident" && <Badge variant="secondary">×{event.count}</Badge>}{remediationBadge(event.remediation, tx, t)}{event.escalatedAt && <Badge variant="danger" title={formatTimestamp(event.escalatedAt)}>{tx("已升级", "Escalated")}</Badge>}{(() => { const release = releaseBefore(event, deploys.data || []); return release ? <Badge variant="outline" className="border-amber-500/40 text-amber-600 dark:text-amber-400" title={`${release.appName || ""} ${release.commit || ""} ${release.message || ""} · ${formatTimestamp(new Date((release.finished || 0) * 1000).toISOString())}`}>{tx("可能由发布引起", "May follow a release")}</Badge> : null; })()}</div>
              <p className="mt-0.5 truncate text-xs text-muted-foreground">{event.source === "incident" ? tx("关联事件 · {n} 条告警合并通知", "Incident · {n} alerts notified as one", { n: event.members?.length || event.count }) : sourceLabel(event.source, tx)}{event.hostId ? ` · ${hostName(event.hostId)}` : ""} · {tx("首次", "first")} {formatTimestamp(event.firstAt)} · {tx("最近", "last")} {formatTimestamp(event.lastAt)}{event.silenced ? ` · ${tx("静默", "silence")}: ${event.silenced}` : ""}</p>
            </PlainButton>
            <div className="flex flex-wrap gap-1">
              {event.state === "firing" && !event.ackAt && <Button size="sm" variant="ghost" onClick={() => void act(event, "ack")} disabled={busy === event.id}><Check className="h-3.5 w-3.5" />{tx("确认", "Acknowledge")}</Button>}
              {event.state !== "resolved" && <Button size="sm" variant="ghost" onClick={() => void silenceLike(event, 2)} disabled={busy === event.id} title={tx("同来源、同主机、同类告警 2 小时内不再通知", "Quiet similar alerts from this source and host for 2 hours")}><BellOff className="h-3.5 w-3.5" />{tx("静默 2 小时", "Silence 2h")}</Button>}
              {event.state !== "resolved" && <Button size="sm" variant="ghost" onClick={() => void act(event, "close")} disabled={busy === event.id}><CheckCheck className="h-3.5 w-3.5" />{tx("关闭", "Close")}</Button>}
            </div>
          </div>
          {open === event.id && <div className="mt-2 space-y-2 rounded-lg bg-muted/40 p-3 text-sm">
            <pre className="whitespace-pre-wrap break-words font-sans text-sm">{event.text || "—"}</pre>
            {event.members && event.members.length > 0 && <ul className="space-y-1 rounded-md border bg-background p-2 text-xs" aria-label={tx("事件中的告警", "Alerts in this incident")}>
              {event.members.map((member) => <li key={member.id} className="flex flex-wrap items-center gap-2">{stateBadge(member, tx)}<span className="min-w-0 flex-1 truncate">{bilingualText(member.title)}</span>{member.hostId && <HostLink hostId={member.hostId} name={hostName(member.hostId)} className="text-primary" />}</li>)}
            </ul>}
            {event.state === "firing" && impactHosts(event).map((hostId) => <div key={hostId} className="space-y-0.5">{impactHosts(event).length > 1 && <p className="text-xs font-medium">{hostName(hostId)}</p>}<HostImpact hostId={hostId} onNavigate={onNavigate} compact /></div>)}
            <AlertLoop event={event} isAdmin={isAdmin} hosts={hosts} hostName={hostName} onNavigate={onNavigate} onChanged={reload} />
            <EventTimeline event={event} tx={tx} hostName={hostName} />
            <p className="text-xs text-muted-foreground">{event.notifiedAt ? tx("已通知于 {time}", "Notified at {time}", { time: formatTimestamp(event.notifiedAt) }) : tx("没有发出通知（静默、抑制或合并）", "No notification was sent (silenced, held back or merged)")}{event.ackBy ? ` · ${tx("确认人", "acknowledged by")} ${event.ackBy}` : ""}{event.resolvedAt ? ` · ${tx("恢复于", "resolved")} ${formatTimestamp(event.resolvedAt)}` : ""}</p>
            <div className="flex flex-wrap gap-2">
              {event.hostId && <Button size="sm" variant="outline" onClick={() => onNavigate(`/hosts/${encodeURIComponent(event.hostId || "")}`)}>{tx("打开主机", "Open host")}</Button>}
              {event.hostId && <Button size="sm" variant="outline" onClick={() => onNavigate("/monitor")}>{tx("查看监控", "Metrics")}</Button>}
              {event.source === "probe" && <Button size="sm" variant="outline" onClick={() => onNavigate("/probe")}>{tx("打开拨测", "Open probes")}</Button>}
              {event.source === "k8s" && <Button size="sm" variant="outline" onClick={() => onNavigate("/k8s")}>{tx("打开 Kubernetes", "Open Kubernetes")}</Button>}
              {event.source === "security" && <Button size="sm" variant="outline" onClick={() => onNavigate("/security")}>{tx("打开安全中心", "Security")}</Button>}
              {event.source === "site" && <Button size="sm" variant="outline" onClick={() => onNavigate("/websites")}>{tx("打开网站与证书", "Sites & certs")}</Button>}
              {event.source === "cron" && event.hostId && <Button size="sm" variant="outline" onClick={() => onNavigate(`/hosts/${encodeURIComponent(event.hostId || "")}/cron`)}>{tx("查看执行日志", "Open run log")}</Button>}
              {event.source === "backup" && <Button size="sm" variant="outline" onClick={() => onNavigate("/backups/storage")}>{tx("打开备份存储", "Open backup storage")}</Button>}
              {event.state !== "resolved" && <>
                <Button size="sm" variant="outline" disabled={busy === event.id} onClick={() => void silenceLike(event, 1)}>{tx("静默 1h", "Silence 1h")}</Button>
                <Button size="sm" variant="outline" disabled={busy === event.id} onClick={() => void silenceLike(event, 4)}>{tx("静默 4h", "Silence 4h")}</Button>
                <Button size="sm" variant="outline" disabled={busy === event.id} onClick={() => void silenceLike(event, 24)}>{tx("静默 24h", "Silence 24h")}</Button>
              </>}
              <Button size="sm" variant="ghost" onClick={onSilences}>{tx("管理静默", "Manage silences")}</Button>
            </div>
          </div>}
        </li>)}</ul></div>)}</div> : !events.loading && <p className="py-10 text-center text-sm text-muted-foreground">{state === "firing" ? tx("没有正在告警的问题", "Nothing is firing") : tx("没有匹配的告警", "No matching alerts")}</p>}
        <Pager offset={offset} limit={pageSize} total={events.data?.total ?? 0} onChange={setOffset} />
      </CardContent>
    </Card>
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
  const kindLabel = (kind: TimelineItem["kind"]) => ({ alert: tx("本告警", "This alert"), related: tx("相关告警", "Related alert"), resolved: tx("恢复", "Resolved"), change: tx("变更", "Change") })[kind];
  const [report, setReport] = useState(false);
  function postmortem() {
    const text = timeline.map((item) => `${formatTimestamp(item.at)} [${kindLabel(item.kind)}] ${item.title}${item.detail ? ` — ${item.detail.replace(/\s+/g, " ").slice(0, 300)}` : ""}`).join("\n");
    askAI({ prompt: askPrompts.postmortem(event.title, text), hostId: event.hostId || undefined });
  }
  if (result.error) return <p className="text-xs text-destructive">{errorMessage(result.error, t)}</p>;
  if (!result.data) return <p className="text-xs text-muted-foreground">{tx("正在读取时间线…", "Loading the timeline…")}</p>;
  return (
    <div className="space-y-1.5 rounded-md border bg-background p-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-xs font-medium">{tx("时间线：前后 30 分钟的相关告警 {r} 条，之前 30 分钟的变更 {c} 条", "Timeline: {r} related alerts within 30 minutes, {c} changes in the 30 minutes before", { r: result.data.related, c: result.data.changes })}</p>
        <div className="flex gap-1.5">
          <Button size="sm" variant="outline" onClick={() => setReport(true)}>{tx("复盘报告", "Postmortem report")}</Button>
          <Button size="sm" variant="outline" onClick={postmortem}>{tx("AI 复盘", "AI postmortem")}</Button>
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
        <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={hours} onChange={(event) => setHours(Number(event.target.value))} aria-label={tx("时间范围", "Time range")}>
          <option value={6}>{tx("最近 6 小时", "Last 6 hours")}</option><option value={24}>{tx("最近 24 小时", "Last 24 hours")}</option><option value={72}>{tx("最近 3 天", "Last 3 days")}</option><option value={168}>{tx("最近 7 天", "Last 7 days")}</option>
        </Select>
        <p className="min-w-0 flex-1 text-xs text-muted-foreground">{result.loading ? tx("正在读取错误日志…", "Reading error logs…") : tx("{n} 行错误日志，归为 {c} 类", "{n} error lines in {c} groups", { n: result.data?.lines ?? 0, c: clusters.length })}</p>
        {clusters.length > 0 && <Button size="sm" variant="outline" onClick={analyse}>{tx("交给 AI 分析", "Analyse with AI")}</Button>}
      </div>
      {result.error && <p className="text-xs text-destructive">{errorMessage(result.error, t)}</p>}
      {result.data?.limited && <p className="text-xs text-amber-600 dark:text-amber-400">{tx("这台主机的 Agent 还没有读取系统日志的权限，只能看到它自己的日志。在「主机」页的「Agent 版本」里升级一次 Agent 即可获得权限。", "This host's Agent cannot read the system journal yet and sees only its own logs. Upgrade the Agent once under Agent versions on the Hosts page to grant it.")}</p>}
      {!result.loading && !result.error && !result.data?.limited && clusters.length === 0 && <p className="text-xs text-muted-foreground">{tx("这段时间没有错误日志。", "No error logs in this period.")}</p>}
      <ul className="max-h-80 space-y-1 overflow-y-auto text-xs">
        {clusters.map((cluster) => (
          <li key={cluster.pattern} className="rounded bg-background p-1.5">
            <p><span className="num font-semibold">×{cluster.count}</span>{cluster.last ? <span className="text-muted-foreground"> · {tx("最近", "last")} {cluster.last}</span> : null}</p>
            <p className="break-all font-mono text-micro text-muted-foreground">{cluster.sample}</p>
          </li>
        ))}
      </ul>
    </div>
  );
}
