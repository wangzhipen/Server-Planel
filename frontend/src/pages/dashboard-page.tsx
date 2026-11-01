import { useEffect, useMemo, useState } from "react";
import { DashboardAttention } from "./dashboard-attention";
import { BriefCard } from "./aiops-autopilot";
import { carrierLabel, HostStatusCard, isPanelHost, type HostItem, type HostLine, type LinesState } from "./dashboard-host-card";
import { HostPlanDialog } from "./dashboard-host-plan";
import { useToast } from "@/components/ui/toast";
import { Plus, RefreshCw, Server, ShieldAlert } from "lucide-react";
import { accountApi } from "@/api/account";
import { taskTitle } from "@/pages/task-format";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";

type JsonRecord = Record<string, unknown>;

// Live rates age quickly but the overview runs per-host queries, and probes
// run once a minute at most: read the lines at half the pace.
const LIVE_REFRESH_MS = 30_000;

const RANGES = [
  { value: "1h", label: "1 小时", en: "1 hour" },
  { value: "24h", label: "24 小时", en: "24 hours" },
  { value: "7d", label: "7 天", en: "7 days" },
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

function greeting() {
  const hour = new Date().getHours();
  if (hour < 6) return localize("夜深了", "Good evening");
  if (hour < 12) return localize("早上好", "Good morning");
  if (hour < 18) return localize("下午好", "Good afternoon");
  return localize("晚上好", "Good evening");
}

/** CPU + memory area chart built from Prometheus range points. */
function TrendChart({ points, onShorterRange }: { points: JsonRecord[]; onShorterRange?: () => void }) {
  const rows = useMemo(() => {
    const map = new Map<string, { t: string; cpu?: number; memory?: number }>();
    for (const point of points) {
      const t = String(point.capturedAt || point.timestamp || "");
      const metric = String(point.metric || "");
      const value = num(point.value);
      if (!t || value === undefined || (metric !== "cpu" && metric !== "memory")) continue;
      const row = map.get(t) || { t };
      row[metric] = value;
      map.set(t, row);
    }
    return [...map.values()].sort((a, b) => a.t.localeCompare(b.t));
  }, [points]);
  const width = 800, height = 210, left = 44, top = 8, bottom = 190;
  const x = (index: number) => left + (index / Math.max(rows.length - 1, 1)) * (width - left - 8);
  const y = (value: number) => top + (bottom - top) * (1 - Math.max(0, Math.min(100, value)) / 100);
  const line = (key: "cpu" | "memory") => rows.map((row, index) => row[key] === undefined ? "" : `${index === 0 ? "M" : "L"}${x(index).toFixed(1)},${y(row[key]!).toFixed(1)}`).filter(Boolean).join(" ").replace(/^L/, "M");
  const area = (key: "cpu" | "memory") => { const path = line(key); return path ? `${path} L${x(rows.length - 1).toFixed(1)},${bottom} L${left},${bottom} Z` : ""; };
  const peak = rows.reduce<{ index: number; value: number } | undefined>((best, row, index) => row.cpu !== undefined && (!best || row.cpu > best.value) ? { index, value: row.cpu } : best, undefined);
  const ticks = rows.length > 1 ? [0, Math.floor((rows.length - 1) / 2), rows.length - 1] : [];
  if (rows.length < 2) {
    return <div className="grid h-[210px] place-items-center rounded-xl border border-dashed text-center text-sm text-muted-foreground"><div><p className="font-medium text-foreground">{rows.length ? localize("该时间范围内的数据点还不够", "Not enough data points in this range yet") : localize("监控历史正在积累", "Monitoring history is building up")}</p><p className="mt-1">{localize("Prometheus 每 15 秒采样一次，几分钟后即可看到趋势。", "Prometheus samples every 15 seconds; trends appear within a few minutes.")}</p>{onShorterRange && <button type="button" onClick={onShorterRange} className="mt-3 rounded-lg border px-3 py-1.5 text-xs font-medium text-foreground hover:border-primary/40 hover:bg-accent/50">{localize("查看最近 1 小时", "Show the last hour")}</button>}</div></div>;
  }
  return (
    <svg viewBox={`0 0 ${width} ${height + 18}`} className="block h-auto w-full" role="img" aria-label={localize("CPU 与内存使用率趋势图", "CPU and memory usage trend")}>
      {[0, 25, 50, 75, 100].map((value) => <g key={value}><line x1={left} x2={width - 8} y1={y(value)} y2={y(value)} className="stroke-border" strokeWidth="1" /><text x={left - 8} y={y(value) + 4} textAnchor="end" className="num fill-muted-foreground" fontSize="11">{value}%</text></g>)}
      <path d={area("memory")} className="fill-info" fillOpacity="0.1" />
      <path d={line("memory")} fill="none" className="stroke-info" strokeWidth="2" />
      <path d={area("cpu")} className="fill-primary" fillOpacity="0.12" />
      <path d={line("cpu")} fill="none" className="stroke-primary" strokeWidth="2" />
      {peak && peak.value > 0 && <g><line x1={x(peak.index)} x2={x(peak.index)} y1={top} y2={bottom} className="stroke-muted-foreground/50" strokeDasharray="3 4" /><circle cx={x(peak.index)} cy={y(peak.value)} r="4" className="fill-card stroke-primary" strokeWidth="2.5" /><text x={Math.min(x(peak.index) + 8, width - 120)} y={Math.max(y(peak.value) - 8, 18)} className="num fill-foreground" fontSize="12">{localize("峰值 CPU", "Peak CPU")} {peak.value.toFixed(1)}%</text></g>}
      {ticks.map((index) => <text key={index} x={x(index)} y={height + 12} textAnchor={index === 0 ? "start" : index === rows.length - 1 ? "end" : "middle"} className="num fill-muted-foreground" fontSize="11">{clock(rows[index].t)}</text>)}
    </svg>
  );
}


type Activity = { key: string; tone: "danger" | "warning" | "info" | "success" | "muted"; title: string; detail: string; time?: string };

const DOT: Record<Activity["tone"], string> = {
  danger: "bg-destructive",
  warning: "bg-warning",
  info: "bg-info",
  success: "bg-success",
  muted: "bg-muted-foreground/50",
};

/** A personal overview: servers first (with one-click terminal and files),
 * then one trend chart and a short feed of alerts and recent tasks. */
const mfaDismissKey = "server-panel-mfa-reminder-dismissed";

/** Reminds an administrator without two-step verification to turn it on. */
function MFAReminder({ onNavigate }: { onNavigate: (path: string) => void }) {
  const [dismissed, setDismissed] = useState(() => { try { return window.localStorage.getItem(mfaDismissKey) === "1"; } catch { return false; } });
  const profile = useV8Query((signal) => accountApi.profile({ signal }), [], { passSignal: true, dedupKey: "account-profile" });
  const data = profile.data?.profile;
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
  const [range, setRange] = useState<string>("24h");
  const [trendHost, setTrendHost] = useState("");
  const [attention, setAttention] = useState(0);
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

  const dashboard = record(operations.data?.dashboard);
  const hostCounts = record(dashboard.hosts);
  const risks = useMemo(() => operations.data?.risks || [], [operations.data]);
  const hostItems = (record(record(overview.data).overview).hosts as { items?: HostItem[] } | undefined)?.items || [];
  const sortedHosts = [...hostItems].sort((a, b) => (a.status === "online" ? 0 : 1) - (b.status === "online" ? 0 : 1) || Number(isPanelHost(b)) - Number(isPanelHost(a)));
  const onlineHosts = hostItems.filter((item) => item.status === "online");
  const selectedTrendHost = trendHost || onlineHosts[0]?.hostId || "";
  const trend = useV8Query(
    (signal) => selectedTrendHost ? v8Api.getMonitoringRange({ signal, query: `?hostId=${encodeURIComponent(selectedTrendHost)}&range=${range}` }) : Promise.resolve(undefined),
    [selectedTrendHost, range],
    { passSignal: true, enabled: Boolean(selectedTrendHost), dedupKey: `dashboard-trend:${selectedTrendHost}:${range}` },
  );
  const trendPoints = (record(trend.data).points as JsonRecord[] | undefined) || [];
  const total = num(hostCounts.total) ?? hostItems.length;
  const online = num(hostCounts.online) ?? onlineHosts.length;
  const offline = Math.max(0, total - online);
  const username = String(record(session.data?.user).username || localize("管理员", "Admin"));
  const refresh = () => { operations.reload(); overview.reload(); tasks.reload(); trend.reload(); if (canReadProbes) hostLines.reload(); };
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
        };
      });
    return [...riskItems, ...taskItems].slice(0, 5);
  }, [risks, tasks.data, t]);

  return (
    <div className="mx-auto max-w-[1400px] space-y-6">
      <header className="flex flex-wrap items-end gap-4">
        <div className="min-w-0">
          <h1 className="!text-2xl font-semibold tracking-tight">{greeting()}{localize("，", ", ")}{username}</h1>
          <p className="mt-1.5 text-sm text-muted-foreground">
            {/* No numbers before the first answer: "0 online, all clear" would be a false report. */}
            {!overview.data ? (overview.error ? <span className="text-warning">{localize("暂时没有拿到服务器状态", "Server status is not in yet")}</span> : <span className="inline-block h-4 w-40 animate-pulse rounded bg-muted align-middle" />) : <>
            {localize("{online} 台在线", "{online} online", { online })}
            {offline > 0 && <> · <span className="text-destructive">{localize("{count} 台离线", "{count} offline", { count: offline })}</span></>}
            {" · "}
            {risks.length ? <span className="text-warning">{localize("{count} 条告警", "{count} alerts", { count: risks.length })}</span> : attention ? <span className="text-warning">{localize("{count} 项需要关注", "{count} items need attention", { count: attention })}</span> : localize("一切正常", "All clear")}
            </>}
          </p>
        </div>
        <Button variant="outline" size="icon" className="ml-auto" aria-label={localize("刷新", "Refresh")} title={localize("刷新", "Refresh")} onClick={refresh}><RefreshCw className={cn("h-4 w-4", (operations.loading || overview.loading) && "animate-spin")} /></Button>
      </header>

      {planHost && <HostPlanDialog key={planHost.hostId} host={planHost} onClose={() => setPlanHostId("")} onSaved={overview.reload} />}
      <MFAReminder onNavigate={onNavigate} />
      <BriefCard onNavigate={onNavigate} />
      <DashboardAttention onNavigate={onNavigate} onCount={setAttention} />

      {operations.error && <p role="alert" className="rounded-xl border border-destructive/30 bg-destructive/5 p-3 text-sm text-destructive">{errorMessage(operations.error, t)}</p>}

      <section aria-label={localize("服务器", "Servers")}>
        <div className="mb-3 flex items-center"><h2 className="!text-base font-semibold">{localize("服务器", "Servers")}</h2><div className="ml-auto flex items-center gap-3">{withoutLines.length > 1 && <button type="button" disabled={measuring.length > 0} className="text-[13px] text-primary hover:underline disabled:text-muted-foreground disabled:no-underline" onClick={setupAllLines}>{measuring.length ? localize("正在测量，还有 {n} 台", "Measuring, {n} left", { n: withoutLines.length }) : localize("为全部主机开启三网", "Turn on carrier lines for all")}</button>}<button type="button" className="text-[13px] text-primary hover:underline" onClick={() => onNavigate("/hosts")}>{localize("管理", "Manage")}</button></div></div>
        <div className="grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,340px),1fr))]">
          {overview.loading && !hostItems.length && [0, 1, 2].map((index) => <div key={index} className="h-44 animate-pulse rounded-2xl bg-muted/60" />)}
          {sortedHosts.map((host) => <HostStatusCard key={host.hostId} host={host} lines={linesOf(host)} linesBusy={measuring.includes(host.hostId)} canEdit={canReadProbes} onSetupLines={() => void setupLines(host)} onEditPlan={() => setPlanHostId(host.hostId)} onNavigate={onNavigate} />)}
          {!overview.data && overview.loading && Array.from({ length: 2 }, (_, index) => <div key={index} className="min-h-44 animate-pulse rounded-2xl border bg-muted/40" />)}
          {!overview.data && !overview.loading && overview.error && (
            <button type="button" onClick={refresh} className="grid min-h-44 place-items-center rounded-2xl border border-dashed border-warning/50 text-sm text-muted-foreground transition-colors hover:text-foreground">
              <span className="flex flex-col items-center gap-2"><RefreshCw className="h-5 w-5" />{localize("服务器状态加载失败，点此重试", "Could not load server status; click to retry")}</span>
            </button>
          )}
          {overview.data && (
            <button type="button" onClick={() => onNavigate("/hosts")} className="grid min-h-44 place-items-center rounded-2xl border border-dashed border-border text-sm text-muted-foreground transition-colors hover:border-primary/50 hover:text-primary">
              <span className="flex flex-col items-center gap-2">{hostItems.length ? <Plus className="h-5 w-5" /> : <Server className="h-6 w-6" />}{hostItems.length ? localize("添加服务器", "Add server") : localize("添加第一台服务器", "Add your first server")}</span>
            </button>
          )}
        </div>
      </section>

      <section className="grid gap-4 xl:grid-cols-3">
        <Card className="min-w-0 rounded-2xl p-5 xl:col-span-2">
          <div className="flex flex-wrap items-center gap-3">
            <h2 className="!text-base font-semibold">{localize("资源趋势", "Resource trends")}</h2>
            <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground"><span className="h-2 w-2 rounded-full bg-primary" />CPU</span>
            <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground"><span className="h-2 w-2 rounded-full bg-info" />{localize("内存", "Memory")}</span>
            <div className="ml-auto flex flex-wrap items-center gap-2">
              {onlineHosts.length > 1 && <select aria-label={localize("趋势主机", "Trend host")} value={selectedTrendHost} onChange={(event) => setTrendHost(event.target.value)} className="h-8 max-w-44 rounded-lg border bg-background px-2 text-[13px]">
                {onlineHosts.map((host) => <option key={host.hostId} value={host.hostId}>{host.name || host.address}</option>)}
              </select>}
              <div role="group" aria-label={localize("时间范围", "Time range")} className="flex gap-0.5 rounded-lg bg-muted p-0.5">
                {RANGES.map((item) => <button key={item.value} type="button" aria-pressed={range === item.value} onClick={() => setRange(item.value)} className={cn("h-7 rounded-md px-2.5 text-xs", range === item.value ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{tx(item.label, item.en)}</button>)}
              </div>
            </div>
          </div>
          <div className="mt-4">{!overview.data ? <div className="h-[210px] animate-pulse rounded-xl bg-muted/60" /> : !selectedTrendHost ? <div className="grid h-[210px] place-items-center rounded-xl border border-dashed text-sm text-muted-foreground">{localize("暂无在线服务器", "No server online")}</div> : trend.loading && !trendPoints.length ? <div className="h-[210px] animate-pulse rounded-xl bg-muted/60" /> : <TrendChart points={trendPoints} onShorterRange={range !== "1h" ? () => setRange("1h") : undefined} />}</div>
        </Card>

        <Card className="min-w-0 rounded-2xl p-5">
          <div className="flex items-center"><h2 className="!text-base font-semibold">{localize("最近动态", "Recent activity")}</h2><button type="button" className="ml-auto text-[13px] text-primary hover:underline" onClick={() => onNavigate("/tasks")}>{localize("全部", "All")}</button></div>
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
