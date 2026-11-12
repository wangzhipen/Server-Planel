import { openContextMenu, type ContextMenuItem } from "@/lib/context-menu";
import { NotifyHealthBanner } from "./notify-health";
import { copyItem, hostMenuItems } from "@/lib/entity-menus";
import { PageActions } from "@/components/page-shell";
import { Segmented } from "@/components/ui/segmented";
import { useMemo, useState } from "react";
import { useRemembered } from "@/lib/remembered";
import { BellOff, Check, CheckCheck, Layers, Pencil, Plus, RefreshCw, Sparkles, Trash2 } from "lucide-react";

import { v8Api } from "@/api/v8";
import type { V8AlertCenterEvent, V8AlertCenterEvents, V8AlertCenterRule, V8AlertCenterRuleInput, V8AlertCenterRules, V8AlertCenterSilence, V8AlertCenterSilences } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Pager } from "@/components/ui/pager";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { auditActionLabel } from "@/pages/audit-format";
import { formatTimestamp } from "@/lib/formatters";
import { askAI, askPrompts } from "@/lib/ask-ai";
import { RootCausePanel } from "@/pages/alert-root-cause";
import { MaintenanceBar, NoiseCard, RemedyPanel, remediationBadge, type AlertEvent } from "@/pages/alert-remedy";
import { AutopilotSettings } from "@/pages/aiops-autopilot";
import { HostImpact } from "@/pages/host-story";
import { inboxChanged } from "@/lib/inbox";
import { CapacityReport } from "@/pages/capacity-report";
import { bilingualText } from "@/pages/task-format";
import { useHostMeta } from "@/components/host-groups";
import { HostLink } from "@/components/host-link";
import { ErrorNotice } from "@/components/error-notice";
import { AlertStats } from "@/pages/alert-stats";
import { PostmortemDialog } from "@/pages/alert-postmortem";
import { releaseBefore, type DeployRun } from "@/pages/git-deploy";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;
type HostOption = { id: string; name?: string; address?: string };

const inputClass = "h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring";
const pageSize = 50;
const sources = ["monitor", "insight", "probe", "security", "k8s", "cron", "backup", "site", "expiry", "panel"] as const;

export function sourceLabel(source: string, tx: Tx) {
  return ({
    monitor: tx("主机监控", "Host monitoring"),
    insight: tx("趋势与异常", "Trends & anomalies"),
    probe: tx("拨测", "Probes"),
    security: tx("安全", "Security"),
    k8s: "Kubernetes",
    cron: tx("定时任务", "Cron"),
    backup: tx("备份", "Backups"),
    site: tx("网站证书", "Certificates"),
    expiry: tx("到期提醒", "Expiry"),
    panel: tx("面板自身", "The panel"),
    incident: tx("关联事件", "Incident"),
  } as Record<string, string>)[source] || source;
}

function levelBadge(level: string, tx: Tx) {
  if (level === "critical") return <Badge variant="danger">{tx("严重", "Critical")}</Badge>;
  if (level === "warning") return <Badge variant="warning">{tx("警告", "Warning")}</Badge>;
  return <Badge variant="secondary">{tx("通知", "Notice")}</Badge>;
}

function stateBadge(event: V8AlertCenterEvent, tx: Tx) {
  if (event.state === "resolved") return <Badge variant="success">{tx("已恢复", "Resolved")}</Badge>;
  if (event.silenced) return <Badge variant="secondary">{tx("已静默", "Silenced")}</Badge>;
  if (event.suppressed === "host_offline") return <Badge variant="secondary">{tx("主机离线，已抑制", "Held: host offline")}</Badge>;
  if (event.suppressed === "undelivered") return <Badge variant="danger">{tx("告警中，通知未送达", "Firing, notification not delivered")}</Badge>;
  if (event.ackAt) return <Badge variant="secondary">{tx("已确认", "Acknowledged")}</Badge>;
  if (event.state === "info") return <Badge variant="secondary">{tx("通知", "Notice")}</Badge>;
  return <Badge variant="danger">{tx("告警中", "Firing")}</Badge>;
}

type MetricLabel = { zh: string; en: string; unit: string; meaning: [string, string]; advice: [string, string] };
// What each metric means and what threshold suits most hosts (delivery plan
// 2.3), shown next to the rule so nobody has to guess a number.
export const metricLabels: Record<string, MetricLabel> = {
  cpu_percent: { unit: "%", zh: "CPU 使用率", en: "CPU usage", meaning: ["所有核心的平均繁忙程度。短时冲高很常见，持续打满才会拖慢网站和任务。", "How busy all cores are on average. Short spikes are normal; staying pegged is what slows sites and jobs."], advice: [">= 90%，持续 10 分钟；业务忽高忽低的主机用「偏离常态 3σ」。", ">= 90% for 10 minutes; on hosts whose load follows the business, use unusual by 3σ."] },
  memory_percent: { unit: "%", zh: "内存使用率", en: "Memory usage", meaning: ["已用内存（不含可回收的缓存）。长期接近 100% 会触发 OOM，进程被系统杀掉。", "Memory in use, not counting reclaimable cache. Near 100% the kernel starts killing processes (OOM)."], advice: [">= 95%，持续 10 分钟。", ">= 95% for 10 minutes."] },
  disk_percent: { unit: "%", zh: "磁盘使用率", en: "Disk usage", meaning: ["最满的那个分区的使用率。写满后数据库、日志和备份都会失败。", "Usage of the fullest partition. Once full, databases, logs and backups fail."], advice: [">= 85% 警告（持续 5 分钟），>= 95% 严重（持续 2 分钟）。", ">= 85% warning for 5 minutes, >= 95% critical for 2 minutes."] },
  load_1: { unit: "", zh: "1 分钟负载", en: "1-minute load", meaning: ["等待 CPU 和磁盘的任务数。合适的数值和核心数有关，没有统一的固定线。", "Tasks waiting for CPU or disk. A sensible value depends on the core count, so no fixed line suits every host."], advice: ["「偏离常态 3σ」，持续 15 分钟；要固定线就用核心数 × 2。", "Unusual by 3σ for 15 minutes; for a fixed line use cores × 2."] },
  failed_services: { unit: "", zh: "失败的服务数", en: "Failed services", meaning: ["systemd 中处于 failed 状态的服务个数。", "Services systemd reports as failed."], advice: [">= 1，持续 10 分钟（避开重启中的短暂失败）。", ">= 1 for 10 minutes (rides out a restart)."] },
  collection_failed: { unit: "", zh: "指标采集失败", en: "Metrics collection failed", meaning: ["Agent 在线但读不到指标，常见于权限或磁盘问题。", "The Agent is online but cannot read metrics, usually permissions or a disk problem."], advice: ["持续 5 分钟。", "For 5 minutes."] },
  agent_offline: { unit: "", zh: "Agent 离线", en: "Agent offline", meaning: ["面板收不到主机心跳：主机宕机、断网或 Agent 停止。离线期间该主机的其他告警会被抑制。", "The panel gets no heartbeat: the host is down, cut off or the Agent stopped. Its other alerts are held while it is offline."], advice: ["持续 3 分钟，级别「严重」。", "For 3 minutes, critical."] },
  tunnel_disconnected: { unit: "", zh: "隧道断开", en: "Tunnel disconnected", meaning: ["反向隧道断开，面板暂时无法操作这台主机。", "The reverse tunnel dropped; the panel cannot operate the host for now."], advice: ["持续 5 分钟。", "For 5 minutes."] },
};
const binaryMetrics = new Set(["collection_failed", "agent_offline", "tunnel_disconnected"]);
// Metrics a rule can watch against the host's own usual range.
const usualMetrics = new Set(["cpu_percent", "memory_percent", "load_1", "disk_percent"]);
const UNUSUAL = "unusual";

export function AlertCenterPage({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { tx } = useI18n();
  const [tab, setTab] = useState<"events" | "insights" | "stats" | "rules" | "silences" | "autopilot">(() => (linkedTab(new URLSearchParams(window.location.search).get("tab"))));
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
  const [refresh, setRefresh] = useState(0);
  const reload = () => setRefresh((value) => value + 1);
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const hostOptions = useMemo(() => ((hosts.data?.hosts || []) as HostOption[]), [hosts.data]);
  const hostName = (id?: string) => { if (!id) return ""; const host = hostOptions.find((item) => item.id === id); return host ? host.name || host.address || id : id; };
  return (
    <div className="space-y-6">
      {isAdmin && <NotifyHealthBanner onNavigate={onNavigate} />}
      <div className="flex flex-col justify-between gap-4 lg:flex-row lg:items-end">
        <div className="max-w-3xl">
          <p className="text-sm text-muted-foreground">{tx("主机监控、拨测、安全、Kubernetes、定时任务、备份和证书的告警都在这里；重复的告警会合并，离线主机上的其他告警会被抑制，维护窗口内不打扰。", "Alerts from host monitoring, probes, security, Kubernetes, cron, backups and certificates in one place. Repeats are merged, alerts from offline hosts are held back and maintenance windows stay quiet.")}</p>
        </div>
        <Segmented
          label={tx("视图", "View")}
          size="md"
          className="flex-wrap"
          value={tab}
          onValueChange={setTab}
          options={[
            { value: "events", label: tx("告警", "Alerts") },
            { value: "insights", label: tx("趋势与异常", "Trends") },
            { value: "stats", label: tx("统计", "Statistics") },
            { value: "rules", label: tx("主机规则", "Host rules") },
            { value: "silences", label: tx("静默与维护窗口", "Silences & windows") },
            ...(isAdmin ? [{ value: "autopilot" as const, label: tx("简报与自动处置", "Brief & autopilot") }] : []),
          ]}
        />
        <PageActions><Button variant="outline" size="sm" onClick={reload}><RefreshCw className="h-4 w-4" />{tx("刷新", "Refresh")}</Button></PageActions>
      </div>
      {tab === "events" && <EventsTab tx={tx} refresh={refresh} reload={reload} hosts={hostOptions} hostName={hostName} onNavigate={onNavigate} onSilences={() => setTab("silences")} />}
      {tab === "insights" && <div className="space-y-4"><NoiseCard refresh={refresh} hostName={hostName} onRules={() => setTab("rules")} onChanged={reload} /><InsightsTab tx={tx} refresh={refresh} hostName={hostName} /><CapacityReport refresh={refresh} onNavigate={onNavigate} /></div>}
      {tab === "stats" && <AlertStats refresh={refresh} hostName={hostName} />}
      {tab === "rules" && <RulesTab tx={tx} refresh={refresh} reload={reload} hosts={hostOptions} hostName={hostName} />}
      {tab === "silences" && <SilencesTab tx={tx} refresh={refresh} reload={reload} hosts={hostOptions} hostName={hostName} />}
      {tab === "autopilot" && isAdmin && <AutopilotSettings hosts={hostOptions} hostName={hostName} />}
    </div>
  );
}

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

function EventsTab({ tx, refresh, reload, hosts, hostName, onNavigate, onSilences }: { tx: Tx; refresh: number; reload: () => void; hosts: HostOption[]; hostName: (id?: string) => string; onNavigate: (path: string) => void; onSilences: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  // A message's Open link (?event=…) shows that alert, opened.
  const focus = useMemo(() => new URLSearchParams(window.location.search).get("event") || "", []);
  const [state, setState] = useRemembered(focus ? "" : "alerts.state", focus ? "" : "firing");
  const [source, setSource] = useRemembered("alerts.source", "");
  const [level, setLevel] = useRemembered("alerts.level", "");
  const [query, setQuery] = useRemembered("alerts.query", "");
  const [offset, setOffset] = useState(0);
  const [open, setOpen] = useState(focus);
  const [busy, setBusy] = useState("");
  const params = new URLSearchParams();
  if (state) params.set("state", state);
  if (source) params.set("source", source);
  if (level) params.set("level", level);
  if (query.trim()) params.set("q", query.trim());
  // An incident stands for its alerts; they are listed under it.
  params.set("topLevel", "1");
  params.set("limit", String(pageSize));
  params.set("offset", String(offset));
  const qs = params.toString();
  const events = useV8Query<V8AlertCenterEvents>((signal) => v8Api.call("GET", `/api/v8/alert-center/events?${qs}`, undefined, { signal }), [refresh, qs], { passSignal: true, dedupKey: `alert-center-${qs}` });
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
        <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
          <Select className={`w-auto ${inputClass}`} value={state} onChange={(event) => { setState(event.target.value); setOffset(0); }} aria-label={tx("状态", "State")}><option value="firing">{tx("告警中", "Firing")}</option><option value="resolved">{tx("已恢复", "Resolved")}</option><option value="info">{tx("通知", "Notices")}</option><option value="">{tx("全部", "All")}</option></Select>
          <Select className={`w-auto ${inputClass}`} value={source} onChange={(event) => { setSource(event.target.value); setOffset(0); }} aria-label={tx("来源", "Source")}><option value="">{tx("所有来源", "All sources")}</option>{sources.map((item) => <option key={item} value={item}>{sourceLabel(item, tx)}</option>)}</Select>
          <Select className={`w-auto ${inputClass}`} value={level} onChange={(event) => { setLevel(event.target.value); setOffset(0); }} aria-label={tx("级别", "Level")}><option value="">{tx("所有级别", "All levels")}</option><option value="critical">{tx("严重", "Critical")}</option><option value="warning">{tx("警告", "Warning")}</option><option value="info">{tx("通知", "Notice")}</option></Select>
          <Input className={`w-auto ${inputClass}`} value={query} onChange={(event) => { setQuery(event.target.value); setOffset(0); }} placeholder={tx("搜索标题或内容", "Search title or text")} />
        </div>
      </CardHeader>
      <CardContent>
        {events.error && <div className="mb-3"><ErrorNotice error={events.error} onRetry={events.reload} compact /></div>}
        {items.length ? <ul className="divide-y rounded-xl border">{items.map((event) => <li key={event.id} className="px-3 py-2.5" onContextMenu={(menuEvent) => openContextMenu(menuEvent, eventMenu(event, tx, busy === event.id, hostName, { open: () => setOpen(event.id), act: (action) => void act(event, action), silence: (hours) => void silenceLike(event, hours), manageSilences: onSilences }), bilingualText(event.title))}>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <PlainButton type="button" className="min-w-0 flex-1 basis-72 text-left" onClick={() => setOpen(open === event.id ? "" : event.id)} aria-expanded={open === event.id}>
              <div className="flex flex-wrap items-center gap-2">{levelBadge(event.level, tx)}{stateBadge(event, tx)}{event.source === "incident" && <Layers className="h-4 w-4 shrink-0 text-primary" aria-hidden />}<span className="truncate font-medium">{bilingualText(event.title)}</span>{event.count > 1 && event.source !== "incident" && <Badge variant="secondary">×{event.count}</Badge>}{remediationBadge(event.remediation, tx)}{event.escalatedAt && <Badge variant="danger" title={formatTimestamp(event.escalatedAt)}>{tx("已升级", "Escalated")}</Badge>}{(() => { const release = releaseBefore(event, deploys.data || []); return release ? <Badge variant="outline" className="border-amber-500/40 text-amber-600 dark:text-amber-400" title={`${release.appName || ""} ${release.commit || ""} ${release.message || ""} · ${formatTimestamp(new Date((release.finished || 0) * 1000).toISOString())}`}>{tx("可能由发布引起", "May follow a release")}</Badge> : null; })()}</div>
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
            {(event.state === "firing" || event.remediation) && <RemedyPanel event={event} isAdmin={isAdmin} hosts={hosts} hostName={hostName} onNavigate={onNavigate} onChanged={reload} />}
            <RootCausePanel event={event} host={event.hostId ? hostName(event.hostId) : ""} />
            <EventTimeline event={event} tx={tx} hostName={hostName} />
            <p className="text-xs text-muted-foreground">{event.notifiedAt ? tx("已通知于 {time}", "Notified at {time}", { time: formatTimestamp(event.notifiedAt) }) : tx("没有发出通知（静默、抑制或合并）", "No notification was sent (silenced, held back or merged)")}{event.ackBy ? ` · ${tx("确认人", "acknowledged by")} ${event.ackBy}` : ""}{event.resolvedAt ? ` · ${tx("恢复于", "resolved")} ${formatTimestamp(event.resolvedAt)}` : ""}</p>
            <div className="flex flex-wrap gap-2">
              {event.hostId && <Button size="sm" variant="outline" onClick={() => onNavigate(`/hosts/${encodeURIComponent(event.hostId || "")}`)}>{tx("打开主机", "Open host")}</Button>}
              {event.source === "probe" && <Button size="sm" variant="outline" onClick={() => onNavigate("/probe")}>{tx("打开拨测", "Open probes")}</Button>}
              {event.source === "k8s" && <Button size="sm" variant="outline" onClick={() => onNavigate("/k8s")}>{tx("打开 Kubernetes", "Open Kubernetes")}</Button>}
              {event.source === "cron" && event.hostId && <Button size="sm" variant="outline" onClick={() => onNavigate(`/hosts/${encodeURIComponent(event.hostId || "")}/cron`)}>{tx("查看执行日志", "Open run log")}</Button>}
              {event.source === "backup" && <Button size="sm" variant="outline" onClick={() => onNavigate("/backups/storage")}>{tx("打开备份存储", "Open backup storage")}</Button>}
              <Button size="sm" variant="outline" onClick={() => void silenceLike(event, 24)}>{tx("静默 24 小时", "Silence 24h")}</Button>
              <Button size="sm" variant="ghost" onClick={onSilences}>{tx("管理静默", "Manage silences")}</Button>
            </div>
          </div>}
        </li>)}</ul> : !events.loading && <p className="py-10 text-center text-sm text-muted-foreground">{state === "firing" ? tx("没有正在告警的问题", "Nothing is firing") : tx("没有匹配的告警", "No matching alerts")}</p>}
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
  const timeline = (result.data?.timeline || []).map((item) => (item.kind === "change" && /^[a-z0-9_]+(\.[a-z0-9_-]+)+$/.test(item.title) ? { ...item, title: auditActionLabel(item.title) } : item));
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
function LogClusters({ hostId, tx, hostName }: { hostId: string; tx: Tx; hostName: (id?: string) => string }) {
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

const emptyRule: V8AlertCenterRuleInput = { name: "", hostId: "", metric: "cpu_percent", operator: ">=", threshold: 90, severity: "warning", durationSeconds: 300, recoveryDurationSeconds: 300, cooldownSeconds: 3600, enabled: true };

type HostInsight = {
  hostId: string;
  disk?: { usage: number; perDay: number; daysLeft: number; basedOnDays: number };
  anomalies: Array<{ metric: string; value: number; baseline: number; spread: number; hourBaseline?: number }>;
  checkedAt: string;
};

// InsightsTab: the last disk forecast (a line fitted to three days of usage)
// and the metrics far above each host's own normal over the past week.
function InsightsTab({ tx, refresh, hostName }: { tx: Tx; refresh: number; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const result = useV8Query<{ items: HostInsight[] }>((signal) => v8Api.call("GET", "/api/v8/alert-center/insights", undefined, { signal }), [refresh], { passSignal: true, dedupKey: "alert-center-insights" });
  const items = [...(result.data?.items || [])].sort((a, b) => outlook(a) - outlook(b));
  const [logsFor, setLogsFor] = useState("");
  const metricName = (metric: string) => metric === "cpu" ? "CPU" : metric === "memory" ? tx("内存", "Memory") : tx("负载", "Load");
  return (
    <Card>
      <CardHeader>
        <CardTitle>{tx("趋势与异常", "Trends & anomalies")}</CardTitle>
        <CardDescription>{tx("每 30 分钟按监控历史分析一次：磁盘按最近 3 天的增长速度预测写满时间（7 天内告警，2 天内严重）；CPU、内存、负载与该主机过去 7 天的平常水平比较，也和每天同一时段比较（夜间备份这类定时高峰不算异常），明显偏高时告警。数据不足一天的主机暂不预测。", "Analysed from the monitoring history every 30 minutes: the disk is projected from the last 3 days of growth (warning within 7 days, critical within 2); CPU, memory and load are compared with the host's own normal over the past 7 days and at the same hour of the day (so a nightly backup's peak is not an anomaly). Hosts with less than a day of history are not projected yet.")}</CardDescription>
      </CardHeader>
      <CardContent>
        {result.error && <div className="mb-3"><ErrorNotice error={result.error} onRetry={result.reload} compact /></div>}
        {!result.loading && !result.error && items.length === 0 && <p className="py-6 text-center text-sm text-muted-foreground">{tx("还没有分析结果：面板启动约 2 分钟后第一次分析，需要已开启监控历史。", "No results yet: the first analysis runs about 2 minutes after the panel starts and needs monitoring history.")}</p>}
        <div className="divide-y">
          {items.map((item) => (
            <div key={item.hostId} className="flex flex-col gap-1.5 py-3 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
              <div className="min-w-0">
                <p className="truncate font-medium"><HostLink hostId={item.hostId} name={hostName(item.hostId)} /></p>
                <p className="text-xs text-muted-foreground">
                  {item.disk
                    ? tx("磁盘 {u}%，每天 {d} 个百分点（{n} 天数据）", "Disk {u}%, {d} points a day ({n} days of data)", { u: item.disk.usage.toFixed(1), d: (item.disk.perDay >= 0 ? "+" : "") + item.disk.perDay.toFixed(2), n: item.disk.basedOnDays.toFixed(1) })
                    : tx("磁盘历史不足，暂不预测", "Not enough disk history yet")}
                  {" · "}{tx("分析于", "checked")} {formatTimestamp(item.checkedAt)}
                </p>
                {item.anomalies.map((anomaly) => (
                  <p key={anomaly.metric} className="text-xs text-amber-600 dark:text-amber-400">{tx("{m} 最近一小时 {v}，平常约 {b}（±{s}）", "{m} last hour {v}, normally about {b} (±{s})", { m: metricName(anomaly.metric), v: anomaly.value.toFixed(1), b: anomaly.baseline.toFixed(1), s: anomaly.spread.toFixed(1) })}{anomaly.hourBaseline !== undefined ? tx("，每天这个时段平常约 {h}", "; about {h} at this hour of the day", { h: anomaly.hourBaseline.toFixed(1) }) : ""}</p>
                ))}
              </div>
              <div className="flex shrink-0 flex-wrap gap-1.5">
                {item.disk && item.disk.daysLeft > 0
                  ? <Badge variant={item.disk.daysLeft <= 2 ? "danger" : item.disk.daysLeft <= 7 ? "warning" : "secondary"}>{tx("约 {d} 天写满", "Full in ~{d} days", { d: item.disk.daysLeft >= 100 ? Math.round(item.disk.daysLeft) : item.disk.daysLeft.toFixed(1) })}</Badge>
                  : item.disk && <Badge variant="success">{tx("磁盘未增长", "Disk not growing")}</Badge>}
                {item.anomalies.length > 0 ? <Badge variant="warning">{tx("{n} 项异常", "{n} anomalies", { n: item.anomalies.length })}</Badge> : <Badge variant="secondary">{tx("指标正常", "Metrics normal")}</Badge>}
                {(item.anomalies.length > 0 || (item.disk && item.disk.daysLeft > 0 && item.disk.daysLeft <= 30)) && <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={() => askAI({ hostId: item.hostId, prompt: tx("请解释主机 {h} 的这些趋势和异常：是什么造成的、有没有风险、要不要处理、怎么处理。先用只读工具查证据。", "Explain these trends and anomalies on {h}: what causes them, whether they are a risk, and whether and how to deal with them. Gather evidence with read-only tools first.", { h: hostName(item.hostId) }) + "\n```\n" + [item.disk ? `disk ${item.disk.usage.toFixed(1)}% ${item.disk.perDay.toFixed(2)}/day, full in ${item.disk.daysLeft.toFixed(1)} days` : "", ...item.anomalies.map((anomaly) => `${anomaly.metric} last hour ${anomaly.value.toFixed(1)}, normally ${anomaly.baseline.toFixed(1)} ±${anomaly.spread.toFixed(1)}`)].filter(Boolean).join("\n") + "\n```" })}><Sparkles className="h-3 w-3" />{tx("解释", "Explain")}</Button>}
                <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={() => setLogsFor(logsFor === item.hostId ? "" : item.hostId)}>{tx("错误日志聚类", "Error log groups")}</Button>
              </div>
              {logsFor === item.hostId && <div className="sm:basis-full"><LogClusters hostId={item.hostId} tx={tx} hostName={hostName} /></div>}
            </div>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}

// outlook orders the hosts most urgent first.
function outlook(item: HostInsight) {
  const days = item.disk && item.disk.daysLeft > 0 ? item.disk.daysLeft : 10000;
  return days - item.anomalies.length * 5000;
}

function RulesTab({ tx, refresh, reload, hosts, hostName }: { tx: Tx; refresh: number; reload: () => void; hosts: HostOption[]; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [hostFilter, setHostFilter] = useState("");
  const [draft, setDraft] = useState<V8AlertCenterRuleInput | undefined>();
  const [saving, setSaving] = useState(false);
  // A new rule can go to one host, every host of a group or tag, or all hosts.
  const [target, setTarget] = useState("host");
  const meta = useHostMeta();
  const targetHosts = (value: string, hostId: string) => {
    if (value === "all") return hosts.map((host) => host.id);
    if (value.startsWith("group:")) return hosts.filter((host) => meta.byHost.get(host.id)?.group?.id === value.slice(6)).map((host) => host.id);
    if (value.startsWith("tag:")) return hosts.filter((host) => meta.byHost.get(host.id)?.tags.some((tag) => tag.id === value.slice(4))).map((host) => host.id);
    return hostId ? [hostId] : [];
  };
  const rules = useV8Query<V8AlertCenterRules>((signal) => v8Api.call("GET", `/api/v8/alert-center/rules${hostFilter ? `?hostId=${encodeURIComponent(hostFilter)}` : ""}`, undefined, { signal }), [refresh, hostFilter], { passSignal: true, dedupKey: `alert-rules-${hostFilter}` });
  const items = rules.data?.rules || [];
  const metricName = (metric: string) => { const label = metricLabels[metric]; return label ? tx(label.zh, label.en) : metric; };
  const set = (patch: Partial<V8AlertCenterRuleInput>) => setDraft((value) => ({ ...(value || emptyRule), ...patch }));

  async function save() {
    if (!draft) return;
    setSaving(true);
    try {
      const body = binaryMetrics.has(draft.metric) ? { ...draft, operator: "==", threshold: draft.metric === "agent_offline" ? 0 : 1 } : draft;
      const ids = draft.id ? [draft.hostId] : targetHosts(target, draft.hostId);
      let saved = 0;
      const failed: string[] = [];
      for (const hostId of ids) {
        try {
          await v8Api.call("POST", "/api/v8/alert-center/rules", { ...body, hostId });
          saved += 1;
        } catch {
          failed.push(hostName(hostId));
        }
      }
      if (failed.length) toast(tx("部分主机保存失败", "Some hosts failed"), tx("已保存 {ok} 台，失败：{list}", "Saved on {ok}; failed on {list}", { ok: saved, list: failed.join("、") }));
      else toast(tx("规则已保存", "Rule saved"), ids.length > 1 ? tx("{name}（{n} 台主机）", "{name} ({n} hosts)", { name: draft.name, n: ids.length }) : draft.name);
      if (saved > 0) {
        setDraft(undefined);
        reload();
      }
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function toggle(rule: V8AlertCenterRule) {
    try {
      await v8Api.call("POST", "/api/v8/alert-center/rules", { ...rule, enabled: !rule.enabled });
      reload();
    } catch (error) {
      toast(tx("操作失败", "Action failed"), errorMessage(error, t));
    }
  }

  async function remove(rule: V8AlertCenterRule) {
    if (!await confirm(tx("删除规则「{name}」？", "Delete rule \"{name}\"?", { name: rule.name }), { destructive: true, confirmLabel: tx("删除", "Delete") })) return;
    try {
      await v8Api.call("DELETE", `/api/v8/alert-center/rules/${encodeURIComponent(rule.id)}`);
      reload();
    } catch (error) {
      toast(tx("删除失败", "Delete failed"), errorMessage(error, t));
    }
  }

  return <Card>
    {confirmDialog}
    <CardHeader className="flex flex-col gap-3 space-y-0 md:flex-row md:items-start md:justify-between">
      <div className="min-w-0 flex-1"><CardTitle>{tx("主机告警规则", "Host alert rules")}</CardTitle><CardDescription>{tx("新加入的主机会自动获得磁盘、内存、服务失败、负载异常和 Agent 离线的基础规则；这里可以调整阈值、持续时间和冷却时间，或新增规则。编辑规则时会显示每个指标的含义和建议阈值。", "New hosts get baseline rules for disk, memory, failed services, unusual load and Agent offline; adjust thresholds, durations and cooldowns here, or add rules. Editing a rule shows what its metric means and a suggested threshold.")}</CardDescription></div>
      <div className="flex shrink-0 gap-2"><Select className={`${inputClass} w-40 shrink-0`} value={hostFilter} onChange={(event) => setHostFilter(event.target.value)} aria-label={tx("主机", "Host")}><option value="">{tx("所有主机", "All hosts")}</option>{hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</Select><Button onClick={() => { setTarget("host"); setDraft({ ...emptyRule, hostId: hostFilter || hosts[0]?.id || "" }); }}><Plus className="h-4 w-4" />{tx("新增", "Add")}</Button></div>
    </CardHeader>
    <CardContent>
      {rules.error && <p role="alert" className="mb-3 text-sm text-destructive">{errorMessage(rules.error, t)}</p>}
      {items.length ? <ul className="divide-y rounded-xl border">{items.map((rule) => <li key={rule.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5">
        <div className="min-w-0 flex-1 basis-72">
          <div className="flex flex-wrap items-center gap-2">{levelBadge(rule.severity, tx)}<span className="truncate font-medium">{rule.name}</span>{!rule.enabled && <Badge variant="secondary">{tx("已停用", "Disabled")}</Badge>}</div>
          <p className="mt-0.5 truncate text-xs text-muted-foreground" title={metricLabels[rule.metric] ? tx(metricLabels[rule.metric].meaning[0], metricLabels[rule.metric].meaning[1]) : undefined}>{hostName(rule.hostId)} · {metricName(rule.metric)}{binaryMetrics.has(rule.metric) ? "" : rule.operator === UNUSUAL ? ` ${tx("偏离常态 {n}σ", "unusual by {n}σ", { n: rule.threshold })}` : ` ${rule.operator} ${rule.threshold}${metricLabels[rule.metric]?.unit || ""}`} · {tx("持续 {n} 秒", "for {n}s", { n: rule.durationSeconds })} · {tx("冷却 {n} 分钟", "cooldown {n} min", { n: Math.round(rule.cooldownSeconds / 60) })}</p>
        </div>
        <div className="flex gap-1">
          <Button size="sm" variant="ghost" onClick={() => void toggle(rule)}>{rule.enabled ? tx("停用", "Disable") : tx("启用", "Enable")}</Button>
          <Button size="sm" variant="ghost" onClick={() => setDraft({ ...rule })}><Pencil className="h-3.5 w-3.5" />{tx("编辑", "Edit")}</Button>
          <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={tx("删除", "Delete")} onClick={() => void remove(rule)}><Trash2 className="h-3.5 w-3.5" /></Button>
        </div>
      </li>)}</ul> : !rules.loading && <p className="py-10 text-center text-sm text-muted-foreground">{tx("没有规则", "No rules")}</p>}
    </CardContent>
    <Dialog open={Boolean(draft)} onOpenChange={(value) => { if (!value && !saving) setDraft(undefined); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader><DialogTitle>{draft?.id ? tx("编辑规则", "Edit rule") : tx("新增规则", "New rule")}</DialogTitle><DialogDescription>{tx("指标持续超过阈值达到「持续时间」才告警；恢复同理。冷却时间内同一规则不重复告警。", "An alert fires once the metric stays past the threshold for the duration, and recovers the same way. The cooldown stops repeats of one rule.")}</DialogDescription></DialogHeader>
        {draft && <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{tx("名称", "Name")}</span><Input className={`w-auto ${inputClass}`} value={draft.name} onChange={(event) => set({ name: event.target.value })} /></label>
          {!draft.id && <label className="space-y-1"><span className="text-muted-foreground">{tx("应用到", "Apply to")}</span><Select className={`w-auto ${inputClass}`} value={target} onChange={(event) => setTarget(event.target.value)}>
            <option value="host">{tx("一台主机", "One host")}</option>
            {meta.groups.map((group) => <option key={group.id} value={`group:${group.id}`}>{tx("分组：{name}（{n} 台）", "Group: {name} ({n})", { name: group.name, n: targetHosts(`group:${group.id}`, "").length })}</option>)}
            {meta.tags.map((tag) => <option key={tag.id} value={`tag:${tag.id}`}>{tx("标签：{name}（{n} 台）", "Tag: {name} ({n})", { name: tag.name, n: targetHosts(`tag:${tag.id}`, "").length })}</option>)}
            <option value="all">{tx("全部主机（{n} 台）", "All hosts ({n})", { n: hosts.length })}</option>
          </Select></label>}
          {(draft.id || target === "host") && <label className="space-y-1"><span className="text-muted-foreground">{tx("主机", "Host")}</span><Select className={`w-auto ${inputClass}`} value={draft.hostId} onChange={(event) => set({ hostId: event.target.value })}>{hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</Select></label>}
          <label className="space-y-1"><span className="text-muted-foreground">{tx("指标", "Metric")}</span><Select className={`w-auto ${inputClass}`} value={draft.metric} onChange={(event) => set({ metric: event.target.value, ...(draft.operator === UNUSUAL && !usualMetrics.has(event.target.value) ? { operator: ">=" } : {}) })}>{Object.keys(metricLabels).map((metric) => <option key={metric} value={metric}>{metricName(metric)}</option>)}</Select></label>
          {metricLabels[draft.metric] && <div className="space-y-1 rounded-lg bg-muted/50 px-3 py-2 text-xs text-muted-foreground sm:col-span-2">
            <p>{tx(metricLabels[draft.metric].meaning[0], metricLabels[draft.metric].meaning[1])}</p>
            <p><span className="font-medium text-foreground">{tx("建议：", "Suggested: ")}</span>{tx(metricLabels[draft.metric].advice[0], metricLabels[draft.metric].advice[1])}</p>
          </div>}
          {!binaryMetrics.has(draft.metric) && <>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("比较", "Comparison")}</span><Select className={`w-auto ${inputClass}`} value={draft.operator} onChange={(event) => set({ operator: event.target.value, ...(event.target.value === UNUSUAL ? { threshold: 3 } : draft.operator === UNUSUAL ? { threshold: 90 } : {}) })}>{[">=", ">", "<=", "<", "=="].map((op) => <option key={op} value={op}>{op}</option>)}{usualMetrics.has(draft.metric) && <option value={UNUSUAL}>{tx("偏离常态（动态阈值）", "Unusual (dynamic threshold)")}</option>}</Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{draft.operator === UNUSUAL ? tx("标准差倍数（1–10）", "Standard deviations (1–10)") : tx("阈值", "Threshold")}</span><Input className={`w-auto ${inputClass}`} type="number" min={draft.operator === UNUSUAL ? 1 : 0} max={draft.operator === UNUSUAL ? 10 : undefined} step="any" value={draft.threshold} onChange={(event) => set({ threshold: Number(event.target.value) })} /></label>
            {draft.operator === UNUSUAL && <p className="text-xs text-muted-foreground sm:col-span-2">{tx("阈值跟着主机自己走：过去 7 天的平均值加上这么多倍标准差，每小时更新一次。适合负载随业务变化、难定固定阈值的主机。", "The line follows the host: the past 7 days' mean plus this many standard deviations, updated hourly. Useful where load follows the business and a fixed line is hard to pick.")}</p>}
          </>}
          <label className="space-y-1"><span className="text-muted-foreground">{tx("级别", "Severity")}</span><Select className={`w-auto ${inputClass}`} value={draft.severity} onChange={(event) => set({ severity: event.target.value })}><option value="warning">{tx("警告", "Warning")}</option><option value="critical">{tx("严重", "Critical")}</option></Select></label>
          <label className="space-y-1"><span className="text-muted-foreground">{tx("持续时间（秒）", "Duration (s)")}</span><Input className={`w-auto ${inputClass}`} type="number" min={0} max={86400} value={draft.durationSeconds} onChange={(event) => set({ durationSeconds: Number(event.target.value) })} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{tx("恢复确认（秒）", "Recovery (s)")}</span><Input className={`w-auto ${inputClass}`} type="number" min={0} max={86400} value={draft.recoveryDurationSeconds} onChange={(event) => set({ recoveryDurationSeconds: Number(event.target.value) })} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{tx("冷却（秒）", "Cooldown (s)")}</span><Input className={`w-auto ${inputClass}`} type="number" min={0} max={86400} value={draft.cooldownSeconds} onChange={(event) => set({ cooldownSeconds: Number(event.target.value) })} /></label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={draft.enabled} onChange={(event) => set({ enabled: event.target.checked })} />{tx("启用", "Enabled")}</label>
        </DialogBody>}
        <DialogFooter><Button variant="outline" onClick={() => setDraft(undefined)} disabled={saving}>{tx("取消", "Cancel")}</Button><Button onClick={() => void save()} disabled={saving || !draft?.name || (draft?.id || target === "host" ? !draft?.hostId : !targetHosts(target, "").length)}>{tx("保存", "Save")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </Card>;
}

const weekdays: Array<[number, [string, string]]> = [[1, ["一", "Mon"]], [2, ["二", "Tue"]], [3, ["三", "Wed"]], [4, ["四", "Thu"]], [5, ["五", "Fri"]], [6, ["六", "Sat"]], [0, ["日", "Sun"]]];

function toLocalInput(value?: string) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function SilencesTab({ tx, refresh, reload, hosts, hostName }: { tx: Tx; refresh: number; reload: () => void; hosts: HostOption[]; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [draft, setDraft] = useState<V8AlertCenterSilence & { mode: "once" | "window" } | undefined>();
  const [saving, setSaving] = useState(false);
  const silences = useV8Query<V8AlertCenterSilences>((signal) => v8Api.call("GET", "/api/v8/alert-center/silences", undefined, { signal }), [refresh], { passSignal: true, dedupKey: "alert-silences" });
  const items = silences.data?.silences || [];
  const set = (patch: Partial<V8AlertCenterSilence & { mode: "once" | "window" }>) => setDraft((value) => (value ? { ...value, ...patch } : value));

  async function save() {
    if (!draft) return;
    setSaving(true);
    try {
      const { mode, ...silence } = draft;
      const body = mode === "once" ? { ...silence, windows: [], startsAt: silence.startsAt ? new Date(silence.startsAt).toISOString() : undefined, endsAt: silence.endsAt ? new Date(silence.endsAt).toISOString() : undefined } : { ...silence, startsAt: undefined, endsAt: undefined };
      await v8Api.call("POST", "/api/v8/alert-center/silences", body);
      toast(tx("已保存", "Saved"), draft.name);
      setDraft(undefined);
      reload();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function remove(silence: V8AlertCenterSilence) {
    if (!await confirm(tx("删除「{name}」？之后匹配的告警会正常通知。", "Delete \"{name}\"? Matching alerts will notify again.", { name: silence.name }), { destructive: true, confirmLabel: tx("删除", "Delete") })) return;
    try {
      await v8Api.call("DELETE", `/api/v8/alert-center/silences/${encodeURIComponent(silence.id || "")}`);
      reload();
    } catch (error) {
      toast(tx("删除失败", "Delete failed"), errorMessage(error, t));
    }
  }

  const describe = (silence: V8AlertCenterSilence) => {
    const parts: string[] = [];
    parts.push(silence.sources?.length ? silence.sources.map((item) => sourceLabel(item, tx)).join("、") : tx("所有来源", "all sources"));
    parts.push(silence.hostIds?.length ? silence.hostIds.map((id) => hostName(id)).join("、") : tx("所有主机", "all hosts"));
    if (silence.match) parts.push(tx("包含「{m}」", "containing \"{m}\"", { m: silence.match }));
    if (silence.windows?.length) parts.push(silence.windows.map((w) => `${w.days?.length ? w.days.map((d) => { const day = weekdays.find((item) => item[0] === d); return day ? tx(day[1][0], day[1][1]) : String(d); }).join(tx("", " ")) : tx("每天", "daily")} ${w.start}-${w.end}`).join("; "));
    else parts.push(`${silence.startsAt ? formatTimestamp(silence.startsAt) : tx("现在", "now")} → ${formatTimestamp(silence.endsAt)}`);
    return parts.join(" · ");
  };
  const window0 = draft?.windows?.[0] || { start: "02:00", end: "04:00", days: [] };

  return <Card>
    {confirmDialog}
    <CardHeader className="flex flex-col gap-3 space-y-0 md:flex-row md:items-start md:justify-between">
      <div className="min-w-0 flex-1"><CardTitle>{tx("静默与维护窗口", "Silences & maintenance windows")}</CardTitle><CardDescription>{tx("静默期间告警照常记录，只是不发通知、不触发 AI 分析。维护窗口每周按时生效，适合固定的备份或升级时段。", "Alerts are still recorded while silenced, just not sent or analysed. Maintenance windows repeat weekly, for regular backup or upgrade slots.")}</CardDescription></div>
      <div className="flex shrink-0 gap-2">
        <Button variant="outline" onClick={() => setDraft({ name: "", enabled: true, mode: "window", windows: [{ start: "02:00", end: "04:00", days: [] }] })}><Plus className="h-4 w-4" />{tx("维护窗口", "Window")}</Button>
        <Button onClick={() => setDraft({ name: "", enabled: true, mode: "once", endsAt: toLocalInput(new Date(Date.now() + 2 * 3600_000).toISOString()) })}><Plus className="h-4 w-4" />{tx("临时静默", "Silence")}</Button>
      </div>
    </CardHeader>
    <CardContent>
      {silences.error && <p role="alert" className="mb-3 text-sm text-destructive">{errorMessage(silences.error, t)}</p>}
      {items.length ? <ul className="divide-y rounded-xl border">{items.map((silence) => <li key={silence.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5">
        <div className="min-w-0 flex-1 basis-72"><div className="flex flex-wrap items-center gap-2"><span className="font-medium">{silence.name}</span>{silence.kind === "maintenance" && <Badge variant="secondary">{tx("主机维护", "Maintenance")}</Badge>}{silence.kind === "change" && <Badge variant="secondary">{tx("变更自动静默", "Change window")}</Badge>}{silence.active ? <Badge variant="warning">{tx("生效中", "Active")}</Badge> : <Badge variant="secondary">{silence.enabled ? tx("未在生效时段", "Not active now") : tx("已停用", "Disabled")}</Badge>}<Badge variant="secondary">{silence.windows?.length ? tx("维护窗口", "Window") : tx("临时", "One-off")}</Badge></div><p className="mt-0.5 text-xs text-muted-foreground">{describe(silence)}</p></div>
        <div className="flex gap-1">
          <Button size="sm" variant="ghost" onClick={() => setDraft({ ...silence, mode: silence.windows?.length ? "window" : "once", startsAt: toLocalInput(silence.startsAt), endsAt: toLocalInput(silence.endsAt) })}><Pencil className="h-3.5 w-3.5" />{tx("编辑", "Edit")}</Button>
          <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={tx("删除", "Delete")} onClick={() => void remove(silence)}><Trash2 className="h-3.5 w-3.5" /></Button>
        </div>
      </li>)}</ul> : !silences.loading && <p className="py-10 text-center text-sm text-muted-foreground">{tx("没有静默或维护窗口", "No silences or windows")}</p>}
    </CardContent>
    <Dialog open={Boolean(draft)} onOpenChange={(value) => { if (!value && !saving) setDraft(undefined); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader><DialogTitle>{draft?.mode === "window" ? tx("维护窗口", "Maintenance window") : tx("临时静默", "Silence")}</DialogTitle><DialogDescription>{tx("不选来源或主机表示全部；「包含文字」匹配告警标题或标识。", "No source or host means all; the text matches an alert's title or key.")}</DialogDescription></DialogHeader>
        {draft && <DialogBody className="space-y-3 text-sm">
          <label className="block space-y-1"><span className="text-muted-foreground">{tx("名称", "Name")}</span><Input className={`w-auto ${inputClass}`} value={draft.name} onChange={(event) => set({ name: event.target.value })} placeholder={draft.mode === "window" ? tx("例如 每晚备份", "e.g. Nightly backup") : tx("例如 升级 web01", "e.g. Upgrading web01")} /></label>
          {draft.mode === "once" ? <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{tx("开始（留空为现在）", "Start (empty = now)")}</span><Input className={`w-auto ${inputClass}`} type="datetime-local" value={draft.startsAt || ""} onChange={(event) => set({ startsAt: event.target.value })} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("结束", "End")}</span><Input className={`w-auto ${inputClass}`} type="datetime-local" value={draft.endsAt || ""} onChange={(event) => set({ endsAt: event.target.value })} /></label>
          </div> : <div className="space-y-2">
            <div className="flex flex-wrap gap-2">{weekdays.map(([day, [zh, en]]) => { const on = (window0.days || []).includes(day); return <PlainButton key={day} type="button" className={`h-8 w-10 rounded-md border text-xs ${on ? "border-primary bg-primary/10 text-primary" : ""}`} onClick={() => set({ windows: [{ ...window0, days: on ? (window0.days || []).filter((d) => d !== day) : [...(window0.days || []), day] }] })}>{tx(zh, en)}</PlainButton>; })}</div>
            <p className="text-xs text-muted-foreground">{tx("不选星期表示每天。", "No day selected means every day.")}</p>
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1"><span className="text-muted-foreground">{tx("开始时间", "From")}</span><Input className={`w-auto ${inputClass}`} type="time" value={window0.start} onChange={(event) => set({ windows: [{ ...window0, start: event.target.value }] })} /></label>
              <label className="space-y-1"><span className="text-muted-foreground">{tx("结束时间（早于开始表示次日）", "To (earlier = next day)")}</span><Input className={`w-auto ${inputClass}`} type="time" value={window0.end} onChange={(event) => set({ windows: [{ ...window0, end: event.target.value }] })} /></label>
            </div>
          </div>}
          <div className="space-y-1"><span className="text-muted-foreground">{tx("来源", "Sources")}</span><div className="flex flex-wrap gap-3">{sources.map((item) => <label key={item} className="flex items-center gap-1.5"><Checkbox checked={(draft.sources || []).includes(item)} onChange={(event) => set({ sources: event.target.checked ? [...(draft.sources || []), item] : (draft.sources || []).filter((value) => value !== item) })} />{sourceLabel(item, tx)}</label>)}</div></div>
          <label className="block space-y-1"><span className="text-muted-foreground">{tx("主机", "Hosts")}</span><Select multiple className="min-h-24 w-full rounded-md border bg-background px-2 py-1 text-sm" value={draft.hostIds || []} onChange={(event) => set({ hostIds: Array.from(event.target.selectedOptions).map((option) => option.value) })}>{hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</Select></label>
          <label className="block space-y-1"><span className="text-muted-foreground">{tx("包含文字（可选）", "Containing text (optional)")}</span><Input className={`w-auto ${inputClass}`} value={draft.match || ""} onChange={(event) => set({ match: event.target.value })} /></label>
          <label className="flex items-center gap-2"><Checkbox checked={draft.enabled} onChange={(event) => set({ enabled: event.target.checked })} />{tx("启用", "Enabled")}</label>
        </DialogBody>}
        <DialogFooter><Button variant="outline" onClick={() => setDraft(undefined)} disabled={saving}>{tx("取消", "Cancel")}</Button><Button onClick={() => void save()} disabled={saving || !draft?.name}>{tx("保存", "Save")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </Card>;
}

/** The hosts whose dependents a firing alert puts at risk: its own, or (for an incident) up to three of its members'. */
function impactHosts(event: AlertEvent) {
  const ids = event.hostId ? [event.hostId] : (event.members || []).map((member) => member.hostId || "").filter(Boolean);
  return [...new Set(ids)].slice(0, 3);
}

/** The tab a link (?tab=…) opens: the brief links to insights and the autopilot settings. */
function linkedTab(value: string | null): "events" | "insights" | "autopilot" {
  return value === "autopilot" || value === "insights" ? value : "events";
}
