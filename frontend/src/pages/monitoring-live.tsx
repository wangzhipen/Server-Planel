import { useCallback, useEffect, useRef, useState } from "react";
import { Activity, Cpu, HardDrive, MemoryStick, Pause, Play, Wifi } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatBytes, formatDuration, formatPercent, formatRate } from "@/lib/formatters";

type JsonRecord = Record<string, unknown>;

/** One point of the in-browser rolling window built from successive live samples. */
export interface LivePoint {
  at: number;
  cpu?: number;
  memory?: number;
  load?: number;
  rx?: number;
  tx?: number;
  read?: number;
  write?: number;
  iowait?: number;
}

const WINDOW = 120;
const INTERVALS = [2, 5, 10, 30] as const;

function record(value: unknown): JsonRecord {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as JsonRecord) : {};
}
function list(value: unknown): JsonRecord[] {
  return Array.isArray(value) ? (value.filter((item) => item && typeof item === "object") as JsonRecord[]) : [];
}
function num(value: unknown): number | undefined {
  const number = typeof value === "number" ? value : typeof value === "string" && value.trim() !== "" ? Number(value) : NaN;
  return Number.isFinite(number) ? number : undefined;
}
function sum(items: JsonRecord[], key: string) {
  const values = items.map((item) => num(item[key])).filter((value): value is number => value !== undefined);
  return values.length ? values.reduce((total, value) => total + value, 0) : undefined;
}
/** Loopback and container bridges inflate totals without reflecting host traffic. */
function physicalInterface(name: string) {
  return name !== "lo" && !/^(veth|docker|br-|virbr|cni|flannel|cali)/.test(name);
}

export function livePointFromSample(sample: unknown): LivePoint {
  const current = record(sample);
  const networks = list(current.network).filter((item) => physicalInterface(String(item.interface || "")));
  const disks = list(current.diskIO);
  const capturedAt = Date.parse(String(current.capturedAt || ""));
  return {
    at: Number.isFinite(capturedAt) ? capturedAt : Date.now(),
    cpu: num(record(current.cpu).usage),
    memory: num(record(current.memory).usage),
    load: num(record(current.load).one),
    rx: sum(networks, "receiveRateBytes"),
    tx: sum(networks, "transmitRateBytes"),
    read: sum(disks, "readRateBytes"),
    write: sum(disks, "writeRateBytes"),
    iowait: num(record(current.cpu).iowait),
  };
}

/** Appends a point unless it repeats the last sample time, keeping at most WINDOW points. */
export function appendLivePoint(points: LivePoint[], point: LivePoint, limit = WINDOW) {
  if (points.length && points[points.length - 1].at === point.at) return points;
  const next = [...points, point];
  return next.length > limit ? next.slice(next.length - limit) : next;
}

function Spark({ points, keys, colors, max, format }: { points: LivePoint[]; keys: Array<keyof LivePoint>; colors: string[]; max?: number; format: (value?: number) => string }) {
  const width = 600;
  const height = 120;
  const values = points.flatMap((point) => keys.map((key) => (key === "at" ? undefined : point[key]))).filter((value): value is number => value !== undefined);
  const top = max ?? Math.max(1, ...values) * 1.15;
  const last = points[points.length - 1];
  return (
    <div>
      <svg viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" className="h-28 w-full" role="img">
        {[0.25, 0.5, 0.75].map((ratio) => <line key={ratio} x1={0} x2={width} y1={height * ratio} y2={height * ratio} stroke="currentColor" strokeOpacity={0.08} />)}
        {keys.map((key, index) => {
          let pen = false;
          const path = points.map((point, position) => {
            const value = point[key];
            if (value === undefined || key === "at") { pen = false; return ""; }
            const x = points.length <= 1 ? width : (position / (WINDOW - 1)) * width + (WINDOW - points.length) / (WINDOW - 1) * width;
            const y = height - Math.min(1, value / top) * (height - 6) - 3;
            const command = pen ? "L" : "M";
            pen = true;
            return `${command}${x.toFixed(1)},${y.toFixed(1)}`;
          }).join(" ");
          const area = path ? `${path} L${width},${height} L${(WINDOW - points.length) / (WINDOW - 1) * width},${height} Z` : "";
          return <g key={String(key)}>{index === 0 && area ? <path d={area} fill={colors[index]} fillOpacity={0.08} /> : null}<path d={path} fill="none" stroke={colors[index]} strokeWidth={2} vectorEffect="non-scaling-stroke" strokeLinejoin="round" /></g>;
        })}
      </svg>
      <div className="mt-1 flex flex-wrap gap-3 text-xs text-muted-foreground">
        {keys.map((key, index) => <span key={String(key)} className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-full" style={{ backgroundColor: colors[index] }} />{format(last?.[key] as number | undefined)}</span>)}
        <span className="ml-auto">max {format(max ?? (values.length ? Math.max(...values) : undefined))}</span>
      </div>
    </div>
  );
}

function Stat({ icon: Icon, label, value, detail, tone }: { icon: typeof Activity; label: string; value: string; detail?: string; tone?: "warn" | "danger" }) {
  return (
    <Card className={tone === "danger" ? "border-red-300 dark:border-red-900" : tone === "warn" ? "border-amber-300 dark:border-amber-900" : undefined}>
      <CardContent className="flex items-start gap-3 py-4">
        <Icon className="mt-0.5 h-4 w-4 text-muted-foreground" />
        <div className="min-w-0">
          <p className="text-xs text-muted-foreground">{label}</p>
          <p className="text-xl font-semibold tabular-nums">{value}</p>
          {detail ? <p className="truncate text-xs text-muted-foreground">{detail}</p> : null}
        </div>
      </CardContent>
    </Card>
  );
}

function tone(value: number | undefined, warn: number, danger: number) {
  if (value === undefined) return undefined;
  return value >= danger ? "danger" : value >= warn ? "warn" : undefined;
}

/**
 * LiveMonitor polls the live sampling endpoint (`live=1`) on a fixed cadence
 * and keeps a rolling window in the browser, so the real-time view reflects
 * fresh host data for Direct SSH and Linux Agent hosts alike.
 */
export function LiveMonitor({ hostId, enabled }: { hostId: string; enabled: boolean }) {
  const { t, tx } = useI18n();
  const [intervalSeconds, setIntervalSeconds] = useState<number>(() => {
    try { const stored = Number(window.localStorage.getItem("server-panel-monitor-interval")); return INTERVALS.includes(stored as (typeof INTERVALS)[number]) ? stored : 5; } catch { return 5; }
  });
  const [paused, setPaused] = useState(false);
  const [points, setPoints] = useState<LivePoint[]>([]);
  const [sample, setSample] = useState<JsonRecord | undefined>();
  const [envelope, setEnvelope] = useState<JsonRecord>({});
  const [error, setError] = useState<string>("");
  const [fetching, setFetching] = useState(false);
  const inflight = useRef<AbortController | null>(null);

  useEffect(() => { setPoints([]); setSample(undefined); setEnvelope({}); setError(""); }, [hostId]);
  useEffect(() => { try { window.localStorage.setItem("server-panel-monitor-interval", String(intervalSeconds)); } catch { /* storage unavailable */ } }, [intervalSeconds]);

  const poll = useCallback(async () => {
    if (!hostId || !enabled || inflight.current) return;
    const controller = new AbortController();
    inflight.current = controller;
    setFetching(true);
    try {
      const response = record(await v8Api.getMonitoringCurrent({ query: { hostId, live: "1" }, signal: controller.signal }));
      if (response.success === false) throw new Error(String(response.message || response.error || "monitoring failed"));
      const next = record(response.sample);
      setEnvelope(response);
      if (Object.keys(next).length) {
        setSample(next);
        setPoints((previous) => appendLivePoint(previous, livePointFromSample(next)));
      }
      setError("");
    } catch (failure) {
      if (!controller.signal.aborted) setError(errorMessage(failure, t));
    } finally {
      if (inflight.current === controller) inflight.current = null;
      setFetching(false);
    }
  }, [enabled, hostId, t]);

  useEffect(() => {
    if (!enabled || paused || !hostId) return;
    void poll();
    const timer = window.setInterval(() => { if (document.visibilityState === "visible") void poll(); }, intervalSeconds * 1000);
    return () => { window.clearInterval(timer); inflight.current?.abort(); inflight.current = null; };
  }, [enabled, hostId, intervalSeconds, paused, poll]);

  const cpu = record(sample?.cpu);
  const memory = record(sample?.memory);
  const swap = record(sample?.swap);
  const load = record(sample?.load);
  const latest = points[points.length - 1];
  const disks = list(sample?.disk);
  const diskIO = list(sample?.diskIO);
  const networks = list(sample?.network);
  const processes = list(sample?.processTop);
  const fullest = disks.reduce<JsonRecord | undefined>((top, item) => (num(item.usage) ?? 0) > (num(top?.usage) ?? -1) ? item : top, undefined);
  const cores = num(cpu.cores);
  const loadPerCore = latest?.load !== undefined && cores ? latest.load / cores : undefined;
  const source = String(sample?.source || envelope.source || "");
  const ageSeconds = latest ? Math.max(0, Math.round((Date.now() - latest.at) / 1000)) : undefined;
  const stale = ageSeconds !== undefined && ageSeconds > Math.max(60, intervalSeconds * 4);

  return (
    <div className="space-y-4">
      <Card>
        <CardContent className="flex flex-wrap items-center gap-3 py-3 text-sm">
          <span className={`h-2.5 w-2.5 rounded-full ${paused ? "bg-muted-foreground" : error ? "bg-red-500" : stale ? "bg-amber-500" : "animate-pulse bg-emerald-500"}`} />
          <span className="font-medium">{paused ? tx("已暂停", "Paused") : error ? tx("采集失败", "Collection failed") : stale ? tx("数据延迟", "Delayed") : tx("实时采集中", "Live")}</span>
          <span className="text-xs text-muted-foreground">
            {tx("来源", "Source")}：{source === "agent" ? "Agent" : source === "direct_ssh" ? "SSH" : source || "—"}
            {ageSeconds !== undefined ? ` · ${tx("{n} 秒前", "{n}s ago", { n: ageSeconds })}` : ""}
            {` · ${tx("窗口 {n} 点", "{n} points", { n: points.length })}`}
          </span>
          <div className="ml-auto flex flex-wrap items-center gap-1">
            <span className="text-xs text-muted-foreground">{tx("刷新间隔", "Interval")}</span>
            {INTERVALS.map((value) => <Button key={value} size="sm" variant={intervalSeconds === value ? "default" : "outline"} onClick={() => setIntervalSeconds(value)}>{value}s</Button>)}
            <Button size="sm" variant="outline" onClick={() => setPaused((value) => !value)} aria-label={paused ? tx("继续", "Resume") : tx("暂停", "Pause")}>{paused ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}</Button>
            <Button size="sm" variant="outline" onClick={() => void poll()} loading={fetching}>{tx("立即采集", "Sample now")}</Button>
          </div>
        </CardContent>
      </Card>
      {error ? <Card className="border-red-300 dark:border-red-900"><CardContent className="py-3 text-sm text-red-600 dark:text-red-400">{error}</CardContent></Card> : null}
      {!sample ? (
        <Card><CardContent className="py-12 text-center text-sm text-muted-foreground">{fetching ? tx("正在采集首个样本…", "Collecting the first sample…") : tx("暂无监控数据，等待 Agent 或 SSH 采集器返回样本。", "No monitoring data yet. Waiting for the Agent or SSH collector.")}</CardContent></Card>
      ) : (
        <>
          <section className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <Stat icon={Cpu} label={tx("CPU 使用率", "CPU usage")} value={formatPercent(cpu.usage)} detail={tx("{n} 核 · IOWait {w}", "{n} cores · IOWait {w}", { n: cores ?? "—", w: formatPercent(cpu.iowait) })} tone={tone(num(cpu.usage), 75, 90)} />
            <Stat icon={MemoryStick} label={tx("内存使用率", "Memory usage")} value={formatPercent(memory.usage)} detail={`${formatBytes(memory.usedBytes)} / ${formatBytes(memory.totalBytes)}`} tone={tone(num(memory.usage), 80, 92)} />
            <Stat icon={HardDrive} label={tx("磁盘（最满分区）", "Disk (fullest mount)")} value={formatPercent(fullest?.usage)} detail={fullest ? `${String(fullest.mount)} · ${formatBytes(fullest.freeBytes)} ${tx("可用", "free")}` : undefined} tone={tone(num(fullest?.usage), 80, 90)} />
            <Stat icon={Activity} label={tx("系统负载 1/5/15", "Load 1/5/15")} value={`${num(load.one)?.toFixed(2) ?? "—"} / ${num(load.five)?.toFixed(2) ?? "—"} / ${num(load.fifteen)?.toFixed(2) ?? "—"}`} detail={loadPerCore !== undefined ? tx("每核 {v}", "{v} per core", { v: loadPerCore.toFixed(2) }) : undefined} tone={tone(loadPerCore, 1, 2)} />
            <Stat icon={Wifi} label={tx("网络 接收 / 发送", "Network in / out")} value={`${formatRate(latest?.rx)} / ${formatRate(latest?.tx)}`} detail={tx("TCP 连接 {n}", "{n} TCP connections", { n: String(sample.tcpConnections ?? "—") })} />
            <Stat icon={HardDrive} label={tx("磁盘 读 / 写", "Disk read / write")} value={`${formatRate(latest?.read)} / ${formatRate(latest?.write)}`} />
            <Stat icon={MemoryStick} label="Swap" value={`${formatBytes(swap.usedBytes)} / ${formatBytes(swap.totalBytes)}`} tone={tone(num(swap.totalBytes) ? ((num(swap.usedBytes) ?? 0) / (num(swap.totalBytes) ?? 1)) * 100 : undefined, 50, 80)} />
            <Stat icon={Activity} label={tx("运行时间 · 进程", "Uptime · processes")} value={formatDuration(sample.uptimeSeconds)} detail={tx("{n} 个进程", "{n} processes", { n: String(sample.processCount ?? "—") })} />
          </section>
          <section className="grid gap-3 lg:grid-cols-2">
            <Card><CardHeader className="pb-1"><CardTitle className="text-sm">{tx("CPU 与内存（%）", "CPU and memory (%)")}</CardTitle></CardHeader><CardContent><Spark points={points} keys={["cpu", "memory", "iowait"]} colors={["#2563eb", "#7c3aed", "#f59e0b"]} max={100} format={(value) => formatPercent(value)} /></CardContent></Card>
            <Card><CardHeader className="pb-1"><CardTitle className="text-sm">{tx("网络吞吐", "Network throughput")}</CardTitle></CardHeader><CardContent><Spark points={points} keys={["rx", "tx"]} colors={["#059669", "#0ea5e9"]} format={formatRate} /></CardContent></Card>
            <Card><CardHeader className="pb-1"><CardTitle className="text-sm">{tx("磁盘 IO", "Disk IO")}</CardTitle></CardHeader><CardContent><Spark points={points} keys={["read", "write"]} colors={["#d97706", "#dc2626"]} format={formatRate} /></CardContent></Card>
            <Card><CardHeader className="pb-1"><CardTitle className="text-sm">{tx("1 分钟负载", "1-minute load")}</CardTitle></CardHeader><CardContent><Spark points={points} keys={["load"]} colors={["#db2777"]} format={(value) => value === undefined ? "—" : value.toFixed(2)} /></CardContent></Card>
          </section>
          <section className="grid gap-3 xl:grid-cols-2">
            <Card>
              <CardHeader className="pb-2"><CardTitle className="text-sm">{tx("资源占用最高的进程", "Top processes")}</CardTitle><CardDescription>{tx("按 CPU 排序", "Sorted by CPU")}</CardDescription></CardHeader>
              <CardContent className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>PID</TableHead><TableHead>{tx("用户", "User")}</TableHead><TableHead>{tx("进程", "Process")}</TableHead><TableHead className="text-right">CPU</TableHead><TableHead className="text-right">{tx("内存", "Memory")}</TableHead></TableRow></TableHeader>
                <TableBody>{processes.length ? processes.map((item, index) => <TableRow key={`${String(item.pid)}-${index}`}><TableCell className="tabular-nums">{String(item.pid ?? "—")}</TableCell><TableCell>{String(item.user ?? "—")}</TableCell><TableCell className="max-w-[220px] truncate font-mono text-xs">{String(item.name ?? "—")}</TableCell><TableCell className="text-right tabular-nums">{formatPercent(item.cpu)}</TableCell><TableCell className="text-right tabular-nums">{formatPercent(item.memory)}</TableCell></TableRow>) : <TableRow><TableCell colSpan={5} className="text-center text-muted-foreground">{tx("未采集到进程数据", "No process data")}</TableCell></TableRow>}</TableBody></Table></CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2"><CardTitle className="text-sm">{tx("网络接口", "Network interfaces")}</CardTitle><CardDescription>{tx("速率由相邻两次采样计算", "Rates are computed from consecutive samples")}</CardDescription></CardHeader>
              <CardContent className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>{tx("接口", "Interface")}</TableHead><TableHead>{tx("地址", "Address")}</TableHead><TableHead className="text-right">{tx("接收", "In")}</TableHead><TableHead className="text-right">{tx("发送", "Out")}</TableHead><TableHead className="text-right">{tx("错误/丢包", "Errors/drops")}</TableHead></TableRow></TableHeader>
                <TableBody>{networks.length ? networks.map((item) => { const faults = (num(item.receiveErrors) ?? 0) + (num(item.transmitErrors) ?? 0) + (num(item.receiveDrops) ?? 0) + (num(item.transmitDrops) ?? 0); return <TableRow key={String(item.interface)}><TableCell className="font-mono text-xs">{String(item.interface)}</TableCell><TableCell className="max-w-[180px] truncate text-xs">{Array.isArray(item.addresses) ? item.addresses.join(", ") : "—"}</TableCell><TableCell className="text-right tabular-nums">{formatRate(item.receiveRateBytes)}</TableCell><TableCell className="text-right tabular-nums">{formatRate(item.transmitRateBytes)}</TableCell><TableCell className="text-right">{faults ? <Badge variant="warning">{faults}</Badge> : "0"}</TableCell></TableRow>; }) : <TableRow><TableCell colSpan={5} className="text-center text-muted-foreground">{tx("未采集到网络接口", "No interfaces")}</TableCell></TableRow>}</TableBody></Table></CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2"><CardTitle className="text-sm">{tx("磁盘挂载点", "Mounts")}</CardTitle></CardHeader>
              <CardContent className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>{tx("挂载点", "Mount")}</TableHead><TableHead>{tx("文件系统", "Filesystem")}</TableHead><TableHead className="text-right">{tx("已用 / 容量", "Used / size")}</TableHead><TableHead className="w-40">{tx("使用率", "Usage")}</TableHead></TableRow></TableHeader>
                <TableBody>{disks.length ? disks.map((item, index) => { const usage = num(item.usage) ?? 0; return <TableRow key={`${String(item.mount)}-${index}`}><TableCell className="font-mono text-xs">{String(item.mount ?? "—")}</TableCell><TableCell className="max-w-[160px] truncate text-xs">{String(item.filesystem ?? "—")}</TableCell><TableCell className="text-right tabular-nums">{formatBytes(item.usedBytes)} / {formatBytes(item.totalBytes)}</TableCell><TableCell><div className="flex items-center gap-2"><div className="h-1.5 flex-1 overflow-hidden rounded bg-muted"><div className={`h-full ${usage >= 90 ? "bg-red-500" : usage >= 80 ? "bg-amber-500" : "bg-emerald-500"}`} style={{ width: `${Math.min(100, usage)}%` }} /></div><span className="w-12 text-right text-xs tabular-nums">{formatPercent(usage)}</span></div></TableCell></TableRow>; }) : <TableRow><TableCell colSpan={4} className="text-center text-muted-foreground">{tx("未采集到挂载点", "No mounts")}</TableCell></TableRow>}</TableBody></Table></CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2"><CardTitle className="text-sm">{tx("块设备 IO", "Block device IO")}</CardTitle></CardHeader>
              <CardContent className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>{tx("设备", "Device")}</TableHead><TableHead className="text-right">{tx("读取速率", "Read")}</TableHead><TableHead className="text-right">{tx("写入速率", "Write")}</TableHead><TableHead className="text-right">{tx("累计读 / 写", "Total read / write")}</TableHead></TableRow></TableHeader>
                <TableBody>{diskIO.length ? diskIO.map((item) => <TableRow key={String(item.device)}><TableCell className="font-mono text-xs">{String(item.device)}</TableCell><TableCell className="text-right tabular-nums">{formatRate(item.readRateBytes)}</TableCell><TableCell className="text-right tabular-nums">{formatRate(item.writeRateBytes)}</TableCell><TableCell className="text-right tabular-nums text-xs">{formatBytes(item.readBytes)} / {formatBytes(item.writeBytes)}</TableCell></TableRow>) : <TableRow><TableCell colSpan={4} className="text-center text-muted-foreground">{tx("未采集到块设备", "No block devices")}</TableCell></TableRow>}</TableBody></Table></CardContent>
            </Card>
          </section>
        </>
      )}
    </div>
  );
}
