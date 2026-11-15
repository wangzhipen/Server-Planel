import { useEffect, useMemo, useRef, useState } from "react";
import { DashboardAttention, type AttentionSummary } from "./dashboard-attention";
import { BriefCard, BriefStatus } from "./aiops-autopilot";
import { TrendPanels } from "./monitoring-board";
import { carrierLabel, HostStatusCard, isPanelHost, type HostItem, type HostLine, type LinesState } from "./dashboard-host-card";
import { HostPlanDialog } from "./dashboard-host-plan";
import { SetupReminder } from "./setup-reminder";
import { GettingStarted } from "@/components/guide/getting-started";
import { NotifyHealthBanner } from "./notify-health";
import { DashboardMetrics } from "./dashboard-metrics";
import { auditTitle, failed as auditFailed, type AuditEvent } from "@/pages/audit-describe";
import { isSensitiveAction } from "@/pages/audit-format";
import { useToast } from "@/components/ui/toast";
import { CheckCircle2, ChevronDown, Plus, RefreshCw, Server, ShieldAlert } from "lucide-react";
import { accountApi } from "@/api/account";
import { taskTitle } from "@/pages/task-format";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import { useI18n, localize } from "@/i18n";
import "@/i18n/pages/greeting";
import { greetingPart } from "@/lib/ai-chat";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { useAlertCenterFiring } from "@/components/alert-center-count";
import "@/i18n/pages/dashboard-header";
import { RecoveryCodesLowNote } from "@/pages/recovery-codes";

type JsonRecord = Record<string, unknown>;

// Live rates age quickly but the overview runs per-host queries, and probes
// run once a minute at most: read the lines at half the pace.
const LIVE_REFRESH_MS = 30_000;

const RANGES = [
  { value: "1h", seconds: 3600, label: "1 小时", en: "1 hour" },
  { value: "24h", seconds: 86400, label: "24 小时", en: "24 hours" },
  { value: "7d", seconds: 604800, label: "7 天", en: "7 days" },
] as const;

function record(value: unknown): JsonRecord {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as JsonRecord) : {};
}

function num(value: unknown): number | undefined {
  const parsed = typeof value === "number" ? value : Number(value);
  return Number.isFinite(parsed) ? parsed : undefined;
}

/** Short local clock: "09:31" today, "10-11 09:31" otherwise. */
function clock(value: unknown) {
  const date = new Date(String(value || ""));
  if (Number.isNaN(date.getTime()) || date.getFullYear() < 2000) return "—";
  const hm = date.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false });
  const today = new Date();
  return date.toDateString() === today.toDateString() ? hm : `${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")} ${hm}`;
}


type Activity = { key: string; tone: "danger" | "warning" | "info" | "success" | "muted"; title: string; detail: string; time?: string; at?: string };

const DOT: Record<Activity["tone"], string> = {
  danger: "bg-destructive",
  warning: "bg-warning",
  info: "bg-info",
  success: "bg-success",
  muted: "bg-muted-foreground/50",
};

/** A personal overview: servers first (with one-click terminal and files),
 * then the trends, then what needs attention, the brief and recent tasks. */
const mfaDismissKey = "server-panel-mfa-reminder-dismissed";

/** Reminds an administrator without two-step verification to turn it on. */
function MFAReminder({ onNavigate }: { onNavigate: (path: string) => void }) {
  const [dismissed, setDismissed] = useState(() => { try { return window.localStorage.getItem(mfaDismissKey) === "1"; } catch { return false; } });
  const profile = useV8Query((signal) => accountApi.profile({ signal }), [], { passSignal: true, dedupKey: "account-profile" });
  const data = profile.data?.profile;
  if (data?.mfaEnabled && data.recoveryCodesLeft !== undefined) return <RecoveryCodesLowNote left={data.recoveryCodesLeft} onNavigate={onNavigate} />;
  if (dismissed || !data || data.mfaEnabled || data.role !== "admin") return null;
  return (
    <div role="note" className="flex flex-wrap items-center gap-3 rounded-xl border border-warning/40 bg-warning/10 px-4 py-3 text-sm">
      <ShieldAlert className="h-4 w-4 shrink-0 text-warning" />
      <span className="min-w-0 flex-1">{localize("管理员账号还没有开启两步验证。密码一旦泄露，别人就能直接登录面板并控制所有服务器。", "Your admin account has no two-step verification. A leaked password would give full control of every server.")}</span>
      <Button size="sm" onClick={() => onNavigate("/settings/account")}>{localize("去开启", "Turn it on")}</Button>
      <Button size="sm" variant="ghost" onClick={() => { setDismissed(true); try { window.localStorage.setItem(mfaDismissKey, "1"); } catch { /* preference only */ } }}>{localize("暂不", "Not now")}</Button>
    </div>
  );
}

export function DashboardPage({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t, tx } = useI18n();
  const [range, setRange] = useState<(typeof RANGES)[number]["value"]>("24h");
  const [trendHost, setTrendHost] = useState("");
  const [attention, setAttention] = useState<AttentionSummary | null>(null);
  const details = useRef<HTMLElement>(null);
  const [pulse, setPulse] = useState(0);
  const { toast } = useToast();
  const [planHostId, setPlanHostId] = useState("");
  const [measuring, setMeasuring] = useState<string[]>([]);
  useEffect(() => {
    const timer = window.setInterval(() => { if (document.visibilityState === "visible") setPulse((value) => value + 1); }, LIVE_REFRESH_MS);
    return () => window.clearInterval(timer);
  }, []);
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const operations = useV8Query((signal) => v8Api.getDashboardOperations({ signal }).then((response) => {
    if (response.success !== true) throw new Error(t("dashboard.dataUnavailable"));
    return response;
  }), [], { passSignal: true, dedupKey: "dashboard-operations" });
  const overview = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, refresh: pulse, dedupKey: "dashboard-monitoring-overview" });
  // Probes are for administrators; everyone else simply has no line rows.
  const canReadProbes = record(session.data?.user).role === "admin";
  const hostLines = useV8Query((signal) => v8Api.getProbeHostLines({ signal }).then((response) => (response.lines || {}) as unknown as Record<string, HostLine[]>), [], { passSignal: true, enabled: canReadProbes, refresh: Math.floor(pulse / 2), dedupKey: "dashboard-host-lines" });
  const tasks = useV8Query((signal) => v8Api.listTasks({ signal, query: "?limit=30" }), [], { passSignal: true, dedupKey: "dashboard-recent-tasks" });
  // What people and the AI changed today (non-admins see their own).
  const changes = useV8Query((signal) => v8Api.listAudit({ signal, query: "?since=24h&limit=20" }), [], { passSignal: true, refresh: Math.floor(pulse / 4), dedupKey: "dashboard-recent-changes" });

  const dashboard = record(operations.data?.dashboard);
  const hostCounts = record(dashboard.hosts);
  const risks = useMemo(() => operations.data?.risks || [], [operations.data]);
  const firing = useAlertCenterFiring();
  const hostItems = (record(record(overview.data).overview).hosts as { items?: HostItem[] } | undefined)?.items || [];
  const sortedHosts = [...hostItems].sort((a, b) => (a.status === "online" ? 0 : 1) - (b.status === "online" ? 0 : 1) || Number(isPanelHost(b)) - Number(isPanelHost(a)));
  const onlineHosts = hostItems.filter((item) => item.status === "online");
  const selectedTrendHost = trendHost || onlineHosts[0]?.hostId || "";
  const total = num(hostCounts.total) ?? hostItems.length;
  const online = num(hostCounts.online) ?? onlineHosts.length;
  const offline = Math.max(0, total - online);
  const username = String(record(session.data?.user).username || localize("管理员", "Admin"));
  const refresh = () => { operations.reload(); overview.reload(); tasks.reload(); changes.reload(); if (canReadProbes) hostLines.reload(); };
  // The panel's own server probes as the "panel" node, or as a host if chosen so.
  const linesOf = (host: HostItem): LinesState => {
    if (!canReadProbes) return { state: "hidden", items: [] };
    if (!hostLines.data) return { state: hostLines.error ? "error" : "loading", items: [] };
    return { state: "ready", items: [...(hostLines.data[host.hostId] || []), ...(isPanelHost(host) ? hostLines.data.panel || [] : [])] };
  };
  const setupLines = async (host: HostItem) => {
    setMeasuring((current) => [...current, host.hostId]);
    try {
      const response = await v8Api.setupProbeHostLines(isPanelHost(host) ? "panel" : host.hostId);
      const choices = (response.choices || []) as unknown as Array<{ carrier: string; reachable: boolean }>;
      const blocked = choices.filter((choice) => !choice.reachable).map((choice) => carrierLabel(choice.carrier));
      toast(localize("{name} 的三网监测已开启", "Carrier lines are on for {name}", { name: host.name || host.address }), blocked.length ? localize("{carriers} 这次全部测不通，已先保留一个节点继续观察，可稍后重新选点", "{carriers} could not be reached this time; one target stays on watch and you can pick again later", { carriers: blocked.join(localize("、", ", ")) }) : localize("首次结果几分钟内显示", "First results appear within a few minutes"));
      return true;
    } catch (error) {
      toast(localize("{name} 没能开启三网监测", "Could not turn on carrier lines for {name}", { name: host.name || host.address }), errorMessage(error, t));
      return false;
    } finally {
      setMeasuring((current) => current.filter((id) => id !== host.hostId));
      hostLines.reload();
    }
  };
  const withoutLines = onlineHosts.filter((host) => linesOf(host).state === "ready" && !linesOf(host).items.some((line) => line.carrier));
  const setupAllLines = async () => { for (const host of withoutLines) await setupLines(host); };
  const planHost = hostItems.find((host) => host.hostId === planHostId);

  const activity = useMemo<Activity[]>(() => {
    const riskItems: Activity[] = risks.map((risk, index) => {
      const severity = String(risk.severity).toLowerCase();
      return {
        key: `risk-${risk.code}-${index}`,
        tone: ["critical", "high"].includes(severity) ? "danger" : severity === "medium" || severity === "warning" ? "warning" : "info",
        title: String(risk.message || risk.code),
        detail: statusLabel(severity, t),
      };
    });
    const taskItems: Activity[] = ([...(tasks.data?.tasks || [])] as JsonRecord[])
      .sort((a, b) => String(b.createdAt || "").localeCompare(String(a.createdAt || "")))
      .map((task, index) => {
        const status = String(task.status || "").toLowerCase();
        return {
          key: `task-${String(task.id || index)}`,
          tone: status === "failed" ? "danger" : status === "running" || status === "queued" ? "warning" : status === "cancelled" ? "muted" : "success",
          title: taskTitle(String(task.name || task.id)),
          detail: `${statusLabel(status, t)}${task.message ? ` · ${String(task.message)}` : ""}`,
          time: clock(task.createdAt),
          at: String(task.createdAt || ""),
        };
      });
    const changeItems: Activity[] = ((changes.data?.events || []) as unknown as AuditEvent[])
      .filter((event) => !event.action.startsWith("auth.") && !event.action.includes(".session."))
      .map((event) => ({
        key: `change-${event.id}`,
        tone: auditFailed(event) ? "danger" : isSensitiveAction(event.action) ? "warning" : "info",
        title: auditTitle(event),
        detail: [event.username || localize("系统", "System"), event.target].filter(Boolean).join(" · "),
        time: clock(event.createdAt),
        at: event.createdAt,
      }));
    const recent = [...taskItems, ...changeItems].sort((a, b) => (b.at || "").localeCompare(a.at || ""));
    return [...riskItems, ...recent].slice(0, 6);
  }, [risks, tasks.data, changes.data, t]);

  const showDetails = () => details.current?.scrollIntoView({ behavior: "smooth", block: "start" });

  return (
    <div className="mx-auto max-w-[1400px] space-y-4">
      <header className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <div className="flex min-w-0 flex-wrap items-baseline gap-x-3">
          <h1 className="!text-lg font-semibold tracking-tight">{t(`greeting.${greetingPart()}`)}{localize("，", ", ")}{username}</h1>
          <p className="text-body-sm text-muted-foreground">
            {/* No numbers before the first answer: "0 online, all clear" would be a false report. */}
            {!overview.data ? (overview.error ? <span className="text-warning">{localize("暂时没有拿到服务器状态", "Server status is not in yet")}</span> : <span className="inline-block h-4 w-40 animate-pulse rounded bg-muted align-middle" />) : <>
            {localize("{online} 台在线", "{online} online", { online })}
            {offline > 0 && <> · <span className="text-destructive">{localize("{count} 台离线", "{count} offline", { count: offline })}</span></>}
            {" · "}
            {firing ? <span className="text-warning">{t("dashboardHeader.alerts", { count: firing })}</span> : risks.length ? <span className="text-warning">{t("dashboardHeader.risks", { count: risks.length })}</span> : attention?.count ? <span className="text-warning">{t("dashboardHeader.attention", { count: attention.count })}</span> : t("dashboardHeader.allClear")}
            </>}
          </p>
        </div>
        <Button variant="outline" size="icon" className="ml-auto h-8 w-8" aria-label={localize("刷新", "Refresh")} title={localize("刷新", "Refresh")} onClick={refresh}><RefreshCw className={cn("h-4 w-4", (operations.loading || overview.loading) && "animate-spin")} /></Button>
      </header>

      {planHost && <HostPlanDialog key={planHost.hostId} host={planHost} onClose={() => setPlanHostId("")} onSaved={overview.reload} />}
      {canReadProbes && <SetupReminder onNavigate={onNavigate} />}
      {canReadProbes && <NotifyHealthBanner onNavigate={onNavigate} />}
      <GettingStarted onNavigate={onNavigate} />
      <MFAReminder onNavigate={onNavigate} />
      <DashboardMetrics isAdmin={canReadProbes} onNavigate={onNavigate} />
      {/* One line, so the servers are on the first screen; the details wait below them. */}
      <div className="flex min-h-10 flex-wrap items-center gap-x-4 gap-y-1 rounded-xl border bg-card px-3 py-1.5 text-body-sm shadow-elev1">
        <BriefStatus onClick={showDetails} />
        {!attention ? <span className="h-4 w-48 animate-pulse rounded bg-muted" />
          : attention.worst ? <PlainButton type="button" onClick={() => onNavigate(attention.worst?.path || "/")} className="group flex min-w-0 flex-1 items-center gap-2 text-left">
            <span className={cn("h-2 w-2 shrink-0 rounded-full", attention.worst.tone === "danger" ? "bg-destructive" : "bg-warning")} />
            <span className="shrink-0 font-medium">{localize("需要关注 {n} 项", "{n} need attention", { n: attention.count })}</span>
            <span className={cn("min-w-0 truncate group-hover:underline", attention.worst.tone === "danger" ? "text-destructive" : "text-muted-foreground")}>{attention.worst.title}</span>
          </PlainButton>
          : <span className="flex min-w-0 flex-1 items-center gap-1.5 text-muted-foreground"><CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" /><span className="truncate">{localize("没有需要处理的事项", "Nothing needs attention")}</span></span>}
        <PlainButton type="button" onClick={showDetails} className="ml-auto inline-flex shrink-0 items-center gap-0.5 text-primary hover:underline">{localize("详情", "Details")}<ChevronDown className="h-3.5 w-3.5" /></PlainButton>
      </div>

      {operations.error && <p role="alert" className="rounded-xl border border-destructive/30 bg-destructive/5 p-3 text-sm text-destructive">{errorMessage(operations.error, t)}</p>}

      <section aria-label={localize("服务器", "Servers")}>
        <div className="mb-3 flex items-center"><h2 className="!text-base font-semibold">{localize("服务器", "Servers")}</h2><div className="ml-auto flex items-center gap-3">{withoutLines.length > 1 && <PlainButton type="button" disabled={measuring.length > 0} className="text-body-sm text-primary hover:underline disabled:text-muted-foreground disabled:no-underline" onClick={setupAllLines}>{measuring.length ? localize("正在测量，还有 {n} 台", "Measuring, {n} left", { n: withoutLines.length }) : localize("为全部主机开启三网", "Turn on carrier lines for all")}</PlainButton>}<PlainButton type="button" className="text-body-sm text-primary hover:underline" onClick={() => onNavigate("/hosts")}>{localize("管理", "Manage")}</PlainButton></div></div>
        <div className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(min(100%,300px),1fr))]">
          {overview.loading && !hostItems.length && [0, 1, 2].map((index) => <div key={index} className="h-44 animate-pulse rounded-xl bg-muted/60" />)}
          {sortedHosts.map((host) => <HostStatusCard key={host.hostId} host={host} lines={linesOf(host)} linesBusy={measuring.includes(host.hostId)} canEdit={canReadProbes} onSetupLines={() => void setupLines(host)} onEditPlan={() => setPlanHostId(host.hostId)} onNavigate={onNavigate} />)}
          {!overview.data && overview.loading && Array.from({ length: 2 }, (_, index) => <div key={index} className="min-h-44 animate-pulse rounded-xl border bg-muted/40" />)}
          {!overview.data && !overview.loading && overview.error && (
            <PlainButton type="button" onClick={refresh} className="grid min-h-24 place-items-center rounded-xl border border-dashed border-warning/50 text-sm text-muted-foreground transition-colors hover:text-foreground">
              <span className="flex flex-col items-center gap-2"><RefreshCw className="h-5 w-5" />{localize("服务器状态加载失败，点此重试", "Could not load server status; click to retry")}</span>
            </PlainButton>
          )}
          {overview.data && (
            <PlainButton type="button" onClick={() => onNavigate("/hosts")} className="grid min-h-24 place-items-center rounded-xl border border-dashed border-border text-sm text-muted-foreground transition-colors hover:border-primary/50 hover:text-primary">
              <span className="flex flex-col items-center gap-2">{hostItems.length ? <Plus className="h-5 w-5" /> : <Server className="h-6 w-6" />}{hostItems.length ? localize("添加服务器", "Add server") : localize("添加第一台服务器", "Add your first server")}</span>
            </PlainButton>
          )}
        </div>
      </section>

      <section aria-label={localize("资源趋势", "Resource trends")}>
        <div className="mb-3 flex flex-wrap items-center gap-3">
          <h2 className="!text-base font-semibold">{localize("资源趋势", "Resource trends")}</h2>
          <div className="ml-auto flex flex-wrap items-center gap-2">
            {onlineHosts.length > 1 && <Select aria-label={localize("趋势主机", "Trend host")} value={selectedTrendHost} onChange={(event) => setTrendHost(event.target.value)} className="h-8 max-w-44 rounded-lg border bg-background px-2 text-body-sm">
              {onlineHosts.map((host) => <option key={host.hostId} value={host.hostId}>{host.name || host.address}</option>)}
            </Select>}
            <div role="group" aria-label={localize("时间范围", "Time range")} className="flex gap-0.5 rounded-lg bg-muted p-0.5">
              {RANGES.map((item) => <PlainButton key={item.value} type="button" aria-pressed={range === item.value} onClick={() => setRange(item.value)} className={cn("h-7 rounded-md px-2.5 text-xs", range === item.value ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{tx(item.label, item.en)}</PlainButton>)}
            </div>
            {selectedTrendHost && <PlainButton type="button" className="text-body-sm text-primary hover:underline" onClick={() => onNavigate(`/hosts/${encodeURIComponent(selectedTrendHost)}/monitoring`)}>{localize("完整看板", "Full board")}</PlainButton>}
          </div>
        </div>
        {!overview.data ? <div className="h-[260px] animate-pulse rounded-xl bg-muted/60" /> : !selectedTrendHost ? <div className="grid h-24 place-items-center rounded-xl border border-dashed text-sm text-muted-foreground">{localize("暂无在线服务器", "No server online")}</div> : <TrendPanels hostId={selectedTrendHost} seconds={RANGES.find((item) => item.value === range)?.seconds ?? 86400} />}
      </section>

      <section ref={details} aria-label={localize("详情", "Details")} className="grid scroll-mt-3 items-start gap-3 [grid-template-columns:repeat(auto-fit,minmax(min(100%,300px),1fr))]">
        <DashboardAttention onNavigate={onNavigate} onSummary={setAttention} />
        <BriefCard onNavigate={onNavigate} />
        <Card className="min-w-0 rounded-2xl p-4">
          <div className="flex items-center"><h2 className="!text-base font-semibold">{localize("最近动态", "Recent activity")}</h2><PlainButton type="button" className="ml-auto text-body-sm text-primary hover:underline" onClick={() => onNavigate("/tasks")}>{localize("全部", "All")}</PlainButton></div>
          <ul className="mt-3 divide-y divide-border/60">
            {activity.map((item) => (
              <li key={item.key} className="flex items-start gap-3 py-2.5">
                <span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", DOT[item.tone])} />
                <div className="min-w-0 flex-1"><p className="truncate text-sm">{item.title}</p><p className={cn("truncate text-xs", item.tone === "danger" ? "text-destructive" : "text-muted-foreground")}>{item.detail}</p></div>
                {item.time && <span className="num shrink-0 text-xs text-muted-foreground">{item.time}</span>}
              </li>
            ))}
            {!activity.length && <li className="py-8 text-center text-sm text-muted-foreground">{localize("暂无动态，一切安静", "Nothing new, all quiet")}</li>}
          </ul>
        </Card>
      </section>
    </div>
  );
}
