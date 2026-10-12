import { useMemo, useState } from "react";
import { ArrowUpRight, Bot, Boxes, HardDriveDownload, Plus, RefreshCw, Server, TerminalSquare } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { formatRate, formatTimestamp } from "@/lib/formatters";

type JsonRecord = Record<string, unknown>;
type MetricValue = { available?: boolean; value?: number };
type HostItem = { hostId: string; name: string; address: string; status: string; collectionMode?: string; reason?: string; lastSampleAt?: string; metrics?: Record<string, MetricValue> };

const RANGES = [
  { value: "1h", label: "1 小时" },
  { value: "24h", label: "24 小时" },
  { value: "7d", label: "7 天" },
] as const;

function record(value: unknown): JsonRecord {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as JsonRecord) : {};
}

function num(value: unknown): number | undefined {
  const parsed = typeof value === "number" ? value : Number(value);
  return Number.isFinite(parsed) ? parsed : undefined;
}

function pct(value: number | undefined) {
  return value === undefined ? "—" : `${value < 10 ? value.toFixed(1) : Math.round(value)}%`;
}

function tone(value: number | undefined) {
  if (value === undefined) return "bg-muted-foreground/30";
  if (value >= 90) return "bg-destructive";
  if (value >= 75) return "bg-warning";
  return "";
}

/** Short local clock: "09:31" today, "10-11 09:31" otherwise. */
function clock(value: unknown) {
  const date = new Date(String(value || ""));
  if (Number.isNaN(date.getTime()) || date.getFullYear() < 2000) return "—";
  const hm = date.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false });
  const today = new Date();
  return date.toDateString() === today.toDateString() ? hm : `${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")} ${hm}`;
}

/** Monitoring reasons arrive as English diagnostics; show operators Chinese. */
function reasonText(reason: string | undefined) {
  const value = String(reason || "").toLowerCase();
  if (value.includes("stale")) return "监控数据已过期，主机长时间未上报";
  if (value.includes("first prometheus sample")) return "等待首个监控样本";
  if (value.includes("unreachable") || value.includes("ssh")) return "SSH 无法连接";
  return reason || "主机暂时无法连接";
}

function greeting() {
  const hour = new Date().getHours();
  if (hour < 6) return "夜深了";
  if (hour < 12) return "早上好";
  if (hour < 18) return "下午好";
  return "晚上好";
}

function UsageBar({ label, value, color }: { label: string; value: number | undefined; color: string }) {
  const warn = tone(value);
  return (
    <div>
      <div className="flex text-xs text-muted-foreground">
        <span>{label}</span>
        <span className={cn("num ml-auto text-foreground", value !== undefined && value >= 75 && "font-semibold text-warning", value !== undefined && value >= 90 && "text-destructive")}>{pct(value)}</span>
      </div>
      <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden="true">
        <div className={cn("h-full rounded-full transition-[width] duration-500", warn || color)} style={{ width: `${Math.max(0, Math.min(100, value ?? 0))}%` }} />
      </div>
    </div>
  );
}

function Kpi({ label, value, suffix, badge, badgeTone, children }: { label: string; value: string; suffix?: string; badge?: string; badgeTone?: "success" | "danger" | "info" | "warning"; children?: React.ReactNode }) {
  const badgeClass = {
    success: "bg-success/10 text-success",
    danger: "bg-destructive/10 text-destructive",
    info: "bg-primary/10 text-accent-foreground",
    warning: "bg-warning/10 text-warning",
  }[badgeTone || "info"];
  return (
    <Card className="p-5">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[13px] text-muted-foreground">{label}</span>
        {badge && <span className={cn("rounded-full px-2.5 py-0.5 text-xs font-medium", badgeClass)}>{badge}</span>}
      </div>
      <div className="mt-2.5 flex items-baseline gap-1.5">
        <span className="num text-[2rem] font-semibold leading-none tracking-tight">{value}</span>
        {suffix && <span className="text-sm text-muted-foreground">{suffix}</span>}
      </div>
      <div className="mt-3 min-h-[1.5rem] text-[13px] text-muted-foreground">{children}</div>
    </Card>
  );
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
    return <div className="grid h-[210px] place-items-center rounded-xl border border-dashed text-center text-sm text-muted-foreground"><div><p className="font-medium text-foreground">{rows.length ? "该时间范围内的数据点还不够" : "监控历史正在积累"}</p><p className="mt-1">Prometheus 每 15 秒采样一次，几分钟后即可看到趋势。</p>{onShorterRange && <button type="button" onClick={onShorterRange} className="mt-3 rounded-lg border px-3 py-1.5 text-xs font-medium text-foreground hover:border-primary/40 hover:bg-accent/50">查看最近 1 小时</button>}</div></div>;
  }
  return (
    <svg viewBox={`0 0 ${width} ${height + 18}`} className="block h-auto w-full" role="img" aria-label="CPU 与内存使用率趋势图">
      {[0, 25, 50, 75, 100].map((value) => <g key={value}><line x1={left} x2={width - 8} y1={y(value)} y2={y(value)} className="stroke-border" strokeWidth="1" /><text x={left - 8} y={y(value) + 4} textAnchor="end" className="num fill-muted-foreground" fontSize="11">{value}%</text></g>)}
      <path d={area("memory")} className="fill-info" fillOpacity="0.1" />
      <path d={line("memory")} fill="none" className="stroke-info" strokeWidth="2" />
      <path d={area("cpu")} className="fill-primary" fillOpacity="0.12" />
      <path d={line("cpu")} fill="none" className="stroke-primary" strokeWidth="2" />
      {peak && peak.value > 0 && <g><line x1={x(peak.index)} x2={x(peak.index)} y1={top} y2={bottom} className="stroke-muted-foreground/50" strokeDasharray="3 4" /><circle cx={x(peak.index)} cy={y(peak.value)} r="4" className="fill-card stroke-primary" strokeWidth="2.5" /><text x={Math.min(x(peak.index) + 8, width - 120)} y={Math.max(y(peak.value) - 8, 18)} className="num fill-foreground" fontSize="12">峰值 CPU {peak.value.toFixed(1)}%</text></g>}
      {ticks.map((index) => <text key={index} x={x(index)} y={height + 12} textAnchor={index === 0 ? "start" : index === rows.length - 1 ? "end" : "middle"} className="num fill-muted-foreground" fontSize="11">{clock(rows[index].t)}</text>)}
    </svg>
  );
}

export function DashboardPage({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const [range, setRange] = useState<string>("24h");
  const [trendHost, setTrendHost] = useState("");
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const operations = useV8Query((signal) => v8Api.getDashboardOperations({ signal }).then((response) => {
    if (response.success !== true) throw new Error(t("dashboard.dataUnavailable"));
    return response;
  }), [], { passSignal: true, dedupKey: "dashboard-operations" });
  const overview = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, dedupKey: "dashboard-monitoring-overview" });
  const tasks = useV8Query((signal) => v8Api.listTasks({ signal, query: "?limit=30" }), [], { passSignal: true, dedupKey: "dashboard-recent-tasks" });
  const backups = useV8Query((signal) => v8Api.getBackupOverview({ signal }), [], { passSignal: true, dedupKey: "dashboard-backup-overview" });
  const apps = useV8Query((signal) => v8Api.listAppInstances({ signal }), [], { passSignal: true, dedupKey: "dashboard-app-instances" });

  const dashboard = record(operations.data?.dashboard);
  const hostCounts = record(dashboard.hosts);
  const monitoring = record(dashboard.monitoring);
  const risks = operations.data?.risks || [];
  const hostItems = (record(record(overview.data).overview).hosts as { items?: HostItem[] } | undefined)?.items || [];
  const sortedHosts = [...hostItems].sort((a, b) => (a.status === "online" ? 0 : 1) - (b.status === "online" ? 0 : 1));
  const onlineHosts = hostItems.filter((item) => item.status === "online");
  const selectedTrendHost = trendHost || onlineHosts[0]?.hostId || "";
  const trend = useV8Query(
    (signal) => selectedTrendHost ? v8Api.getMonitoringRange({ signal, query: `?hostId=${encodeURIComponent(selectedTrendHost)}&range=${range}` }) : Promise.resolve(undefined),
    [selectedTrendHost, range],
    { passSignal: true, enabled: Boolean(selectedTrendHost), dedupKey: `dashboard-trend:${selectedTrendHost}:${range}` },
  );
  const trendPoints = (record(trend.data).points as JsonRecord[] | undefined) || [];
  const taskItems = ([...(tasks.data?.tasks || [])] as JsonRecord[]).sort((a, b) => String(b.createdAt || "").localeCompare(String(a.createdAt || ""))).slice(0, 6);
  const failedTasks = taskItems.filter((item) => String(item.status).toLowerCase() === "failed").length;
  const backupData = record(backups.data);
  const appInstances = apps.data?.instances || [];
  const runningApps = appInstances.filter((item) => item.status === "running").length;
  const total = num(hostCounts.total) ?? hostItems.length;
  const online = num(hostCounts.online) ?? onlineHosts.length;
  const username = String(record(session.data?.user).username || "管理员");
  const criticalRisks = risks.filter((risk) => ["critical", "high"].includes(String(risk.severity).toLowerCase())).length;
  const firstOnline = onlineHosts[0];
  const refresh = () => { operations.reload(); overview.reload(); tasks.reload(); backups.reload(); trend.reload(); };

  return (
    <div className="mx-auto max-w-[1600px] space-y-5">
      <header className="flex flex-wrap items-end gap-4">
        <div className="min-w-0">
          <h1 className="!text-2xl font-bold tracking-tight">{greeting()}，{username}</h1>
          <p className="mt-1 text-sm text-muted-foreground">
            {total} 台主机 · {online} 台在线 · {risks.length} 条待处理告警
            {operations.data && <> · 同步于 {clock(dashboard.capturedAt)}</>}
          </p>
        </div>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Button variant="outline" size="icon" aria-label="刷新" title="刷新" onClick={refresh}><RefreshCw className={cn("h-4 w-4", operations.loading && "animate-spin")} /></Button>
          <Button onClick={() => onNavigate("/hosts")}><Plus className="h-4 w-4" />添加主机</Button>
        </div>
      </header>

      {operations.error && <p role="alert" className="rounded-xl border border-destructive/30 bg-destructive/5 p-3 text-sm text-destructive">{errorMessage(operations.error, t)}</p>}

      <section aria-label="关键指标" className="grid gap-4 [grid-template-columns:repeat(auto-fit,minmax(220px,1fr))]">
        <Kpi label="主机在线" value={String(online)} suffix={`/ ${total}`} badge={online === total ? "全部在线" : `${total - online} 台离线`} badgeTone={online === total ? "success" : "danger"}>
          <div className="flex gap-1" aria-hidden="true">{Array.from({ length: Math.max(total, 1) }, (_, index) => <span key={index} className={cn("h-1.5 flex-1 rounded-full", index < online ? "bg-success" : "bg-muted")} />)}</div>
        </Kpi>
        <Kpi label="待处理告警" value={String(risks.length)} badge={criticalRisks ? `${criticalRisks} 严重` : risks.length ? "需关注" : "无告警"} badgeTone={criticalRisks ? "danger" : risks.length ? "warning" : "success"}>
          <span className="line-clamp-1">{risks[0]?.message || "所有主机运行正常"}</span>
        </Kpi>
        <Kpi label="平均资源使用" value={pct(num(monitoring.cpuUsage))} suffix="CPU" badge={`内存 ${pct(num(monitoring.memoryUsage))}`} badgeTone="info">
          <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className="h-full rounded-full bg-primary" style={{ width: `${Math.min(100, num(monitoring.cpuUsage) ?? 0)}%` }} /></div>
        </Kpi>
        <Kpi label="备份归档" value={String(num(backupData.artifactCount) ?? "—")} suffix="个" badge={num(backupData.failedCount) ? `${backupData.failedCount} 失败` : "均已成功"} badgeTone={num(backupData.failedCount) ? "danger" : "success"}>
          应用实例 {runningApps}/{appInstances.length} 运行 · 最近任务失败 {failedTasks}
        </Kpi>
      </section>

      <section className="grid gap-4 xl:grid-cols-3">
        <Card className="min-w-0 p-5 xl:col-span-2">
          <div className="flex flex-wrap items-center gap-3">
            <div>
              <h2 className="!text-base font-semibold">资源趋势</h2>
              <p className="mt-0.5 text-[13px] text-muted-foreground">CPU 与内存使用率 · Prometheus 历史数据</p>
            </div>
            <div className="ml-auto flex flex-wrap items-center gap-2">
              <select aria-label="趋势主机" value={selectedTrendHost} onChange={(event) => setTrendHost(event.target.value)} className="h-9 max-w-48 rounded-lg border bg-background px-2 text-[13px]">
                {onlineHosts.map((host) => <option key={host.hostId} value={host.hostId}>{host.name || host.address}</option>)}
              </select>
              <div role="group" aria-label="时间范围" className="flex gap-0.5 rounded-lg bg-muted p-1">
                {RANGES.map((item) => <button key={item.value} type="button" aria-pressed={range === item.value} onClick={() => setRange(item.value)} className={cn("h-7 rounded-md px-2.5 text-xs", range === item.value ? "bg-card font-semibold text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{item.label}</button>)}
              </div>
            </div>
          </div>
          <div className="mt-2 flex gap-4 text-[13px] text-muted-foreground">
            <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-[3px] bg-primary" />CPU</span>
            <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-[3px] bg-info" />内存</span>
          </div>
          <div className="mt-3">{trend.loading && !trendPoints.length ? <div className="h-[210px] animate-pulse rounded-xl bg-muted/60" /> : <TrendChart points={trendPoints} onShorterRange={range !== "1h" ? () => setRange("1h") : undefined} />}</div>
        </Card>

        <Card className="min-w-0 p-5">
          <div className="flex items-center"><h2 className="!text-base font-semibold">告警与事件</h2><button type="button" className="ml-auto text-[13px] text-primary hover:underline" onClick={() => onNavigate("/notifications")}>全部</button></div>
          <ul className="mt-3 space-y-2.5">
            {risks.slice(0, 5).map((risk, index) => {
              const severity = String(risk.severity).toLowerCase();
              const dot = ["critical", "high"].includes(severity) ? "bg-destructive" : severity === "medium" || severity === "warning" ? "bg-warning" : "bg-info";
              const box = ["critical", "high"].includes(severity) ? "bg-destructive/[0.06]" : severity === "medium" || severity === "warning" ? "bg-warning/[0.08]" : "bg-muted/60";
              return <li key={`${risk.code}-${index}`} className={cn("flex gap-3 rounded-xl p-3", box)}><span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", dot)} /><div className="min-w-0"><p className="text-sm font-medium">{risk.message}</p><p className="mt-0.5 text-xs text-muted-foreground">{statusLabel(severity, t)} · {risk.code}</p></div></li>;
            })}
            {!risks.length && <li className="rounded-xl bg-success/[0.07] p-4 text-sm"><p className="font-medium text-success">一切正常</p><p className="mt-1 text-xs text-muted-foreground">没有待处理的告警或风险。</p></li>}
          </ul>
        </Card>
      </section>

      <section aria-label="主机集群">
        <div className="mb-3 flex items-center"><h2 className="!text-base font-semibold">主机集群</h2><span className="ml-2 text-[13px] text-muted-foreground">在线优先</span><button type="button" className="ml-auto text-[13px] text-primary hover:underline" onClick={() => onNavigate("/hosts")}>管理主机</button></div>
        {overview.loading && !hostItems.length && <div className="grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(260px,1fr))]">{[0, 1, 2].map((index) => <div key={index} className="h-48 animate-pulse rounded-xl bg-muted/60" />)}</div>}
        {!overview.loading && !hostItems.length && <Card className="p-8 text-center"><Server className="mx-auto h-8 w-8 text-muted-foreground" /><p className="mt-3 font-medium">还没有主机</p><p className="mt-1 text-sm text-muted-foreground">添加第一台服务器，开始集中管理。</p><Button className="mt-4" onClick={() => onNavigate("/hosts")}><Plus className="h-4 w-4" />添加主机</Button></Card>}
        <div className="grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(260px,1fr))]">
          {sortedHosts.map((host) => {
            const metrics = host.metrics || {};
            const value = (key: string) => metrics[key]?.available ? num(metrics[key]?.value) : undefined;
            const isOnline = host.status === "online";
            return (
              <button key={host.hostId} type="button" onClick={() => onNavigate(`/hosts/${encodeURIComponent(host.hostId)}/overview`)} className="group rounded-xl border border-border/80 bg-card p-4 text-left shadow-elev2 transition-[box-shadow,border-color] duration-200 hover:border-primary/40 hover:shadow-elev3">
                <div className="flex items-center gap-2.5">
                  <span className="status-dot" data-status={isOnline ? "online" : host.status === "offline" || host.status === "stale" ? "offline" : "unknown"} />
                  <div className="min-w-0 flex-1"><p className="truncate text-[15px] font-semibold">{host.name || host.address}</p><p className="num truncate text-xs text-muted-foreground">{host.address}</p></div>
                  <span className={cn("shrink-0 rounded-full px-2 py-0.5 text-xs font-medium", isOnline ? "bg-muted text-muted-foreground" : "bg-destructive/10 text-destructive")}>{isOnline ? (host.collectionMode === "agent" ? "Agent" : "直连") : host.status === "stale" ? "离线" : statusLabel(host.status, t)}</span>
                </div>
                {isOnline ? (
                  <>
                    <div className="mt-4 space-y-2.5">
                      <UsageBar label="CPU" value={value("cpu")} color="bg-primary" />
                      <UsageBar label="内存" value={value("memory")} color="bg-info" />
                      <UsageBar label="磁盘" value={value("disk")} color="bg-success" />
                    </div>
                    <div className="mt-3.5 flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
                      <span>负载 <b className="num font-medium text-foreground">{value("load")?.toFixed(2) ?? "—"}</b></span>
                      <span>入 <b className="num font-medium text-foreground">{value("networkReceive") === undefined ? "—" : formatRate(value("networkReceive"))}</b></span>
                      <span>出 <b className="num font-medium text-foreground">{value("networkTransmit") === undefined ? "—" : formatRate(value("networkTransmit"))}</b></span>
                    </div>
                  </>
                ) : (
                  <div className="mt-4 rounded-lg border border-dashed border-destructive/30 p-3">
                    <p className="text-[13px] font-medium">{reasonText(host.reason)}</p>
                    <p className="mt-1 text-xs text-muted-foreground">最后采样 {host.lastSampleAt ? formatTimestamp(host.lastSampleAt) : "—"}。可重新注册 Agent 或改为 SSH 直连。</p>
                  </div>
                )}
              </button>
            );
          })}
        </div>
      </section>

      <section className="grid gap-4 [grid-template-columns:repeat(auto-fit,minmax(320px,1fr))]">
        <Card className="p-5">
          <div className="flex items-center"><h2 className="!text-base font-semibold">最近任务</h2><button type="button" className="ml-auto text-[13px] text-primary hover:underline" onClick={() => onNavigate("/tasks")}>任务中心</button></div>
          <ol className="mt-3">
            {taskItems.map((task, index) => {
              const status = String(task.status || "").toLowerCase();
              const dot = status === "failed" ? "bg-destructive" : status === "running" || status === "queued" ? "bg-warning" : status === "cancelled" ? "bg-muted-foreground/50" : "bg-success";
              return (
                <li key={String(task.id || index)} className={cn("relative ml-1.5 flex gap-3 border-l-2 pl-4", index < taskItems.length - 1 ? "pb-3.5" : "border-transparent")}>
                  <span className={cn("absolute -left-[7px] top-1 h-3 w-3 rounded-full border-2 border-card", dot)} />
                  <div className="min-w-0 flex-1"><p className="truncate text-sm font-medium">{String(task.name || task.id)}</p><p className={cn("truncate text-xs", status === "failed" ? "text-destructive" : "text-muted-foreground")}>{statusLabel(status, t)}{task.message ? ` · ${String(task.message)}` : ""}</p></div>
                  <span className="num shrink-0 text-xs text-muted-foreground">{clock(task.createdAt)}</span>
                </li>
              );
            })}
            {!taskItems.length && <li className="py-6 text-center text-sm text-muted-foreground">暂无任务记录</li>}
          </ol>
        </Card>
        <Card className="p-5">
          <h2 className="!text-base font-semibold">快捷操作</h2>
          <div className="mt-3 grid grid-cols-2 gap-2.5">
            {[
              { icon: TerminalSquare, label: "打开终端", hint: firstOnline ? firstOnline.name || firstOnline.address : "暂无在线主机", path: firstOnline ? `/hosts/${encodeURIComponent(firstOnline.hostId)}/terminal` : "/hosts" },
              { icon: Boxes, label: "部署应用", hint: "Nginx · Redis · PostgreSQL", path: "/apps" },
              { icon: HardDriveDownload, label: "备份与恢复", hint: "面板、文件与数据库", path: "/backups" },
              { icon: Bot, label: "AI 诊断", hint: "只读分析当前告警", path: "/ai" },
            ].map((action) => (
              <button key={action.label} type="button" onClick={() => onNavigate(action.path)} className="group flex flex-col items-start gap-2 rounded-xl border border-border/80 p-3.5 text-left transition-colors hover:border-primary/40 hover:bg-accent/40">
                <span className="flex w-full items-center"><action.icon className="h-5 w-5 text-primary" /><ArrowUpRight className="ml-auto h-4 w-4 text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100" /></span>
                <span className="text-sm font-medium">{action.label}</span>
                <span className="w-full truncate text-xs text-muted-foreground">{action.hint}</span>
              </button>
            ))}
          </div>
        </Card>
      </section>
    </div>
  );
}
