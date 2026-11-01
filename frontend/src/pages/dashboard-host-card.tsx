import type { ReactNode } from "react";
import { ArrowDown, ArrowUp, ArrowUpDown, Cpu, Download, FolderOpen, HardDrive, Laptop, MemoryStick, Radar, Server, TerminalSquare, Upload } from "lucide-react";
import { Button } from "@/components/ui/button";
import { localize, useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { formatBytes, formatRate, formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";

type MetricValue = { available?: boolean; value?: number };
export type HostDetail = { os?: string; osVersion?: string; architecture?: string; cpuCores?: number; uptimeSeconds?: number; load?: number[]; memoryUsedBytes?: number; memoryTotalBytes?: number; diskMount?: string; diskUsedBytes?: number; diskTotalBytes?: number; networkReceiveBytes?: number; networkTransmitBytes?: number };
export type HostItem = { hostId: string; name: string; address: string; status: string; collectionMode?: string; reason?: string; lastSampleAt?: string; metrics?: Record<string, MetricValue>; detail?: HostDetail };
export type LineSample = { at: string; ok: boolean; skipped?: boolean; latencyMs: number; lossPercent?: number };
export type HostLine = { checkId: string; name: string; kind: string; samples: LineSample[] };
/** Probe lines as a card sees them; "hidden" for accounts that cannot read probes. */
export type LinesState = { state: "hidden" | "loading" | "error" | "ready"; items: HostLine[] };
type Tone = "good" | "warn" | "bad" | "none";

const LINE_ROWS = 3;
const LINE_SQUARES = 20;
const TONE_BG: Record<Tone, string> = { good: "bg-success/70", warn: "bg-warning/70", bad: "bg-destructive/70", none: "bg-muted-foreground/15" };
const CARRIERS = [
  { id: "unicom", dot: "bg-rose-500", pattern: /联通|unicom/i },
  { id: "telecom", dot: "bg-sky-500", pattern: /电信|telecom|chinanet/i },
  { id: "mobile", dot: "bg-emerald-500", pattern: /移动|mobile|cmcc/i },
];

// The panel registers its own server as a host at the loopback address.
export const isPanelHost = (host: Pick<HostItem, "address">) => host.address === "127.0.0.1";

export function usageTone(value: number | undefined): Tone {
  if (value === undefined) return "none";
  return value >= 90 ? "bad" : value >= 75 ? "warn" : "good";
}

export function latencyTone(sample: LineSample): Tone {
  if (sample.skipped) return "none";
  if (!sample.ok) return "bad";
  return sample.latencyMs < 150 ? "good" : sample.latencyMs < 250 ? "warn" : "bad";
}

export function lossTone(sample: LineSample): Tone {
  if (sample.skipped || sample.lossPercent === undefined) return "none";
  return sample.lossPercent <= 0 ? "good" : sample.lossPercent < 10 ? "warn" : "bad";
}

const carrierIndex = (name: string) => {
  const index = CARRIERS.findIndex((carrier) => carrier.pattern.test(name));
  return index < 0 ? CARRIERS.length : index;
};

/** The rows a card has room for: carriers first in the usual order, then ping before TCP. */
export function pickLines(lines: HostLine[]) {
  const sorted = [...lines].sort((a, b) => carrierIndex(a.name) - carrierIndex(b.name) || Number(a.kind !== "ping") - Number(b.kind !== "ping") || a.name.localeCompare(b.name));
  return { shown: sorted.slice(0, LINE_ROWS), hidden: Math.max(0, sorted.length - LINE_ROWS) };
}

/** The latest run a node could actually make; older skips say nothing about the line. */
export function latencyText(samples: LineSample[]) {
  const latest = [...samples].reverse().find((sample) => !sample.skipped);
  if (!latest) return samples.length ? localize("未执行", "Not run") : "—";
  if (!latest.ok) return localize("失败", "Failed");
  return latest.latencyMs < 1 ? "<1 ms" : `${Math.round(latest.latencyMs)} ms`;
}

/** Average loss over the row's squares; a single run says little about loss. */
export function lossText(samples: LineSample[]) {
  const known = samples.filter((sample) => !sample.skipped && sample.lossPercent !== undefined);
  if (!known.length) return "—";
  return `${(known.reduce((sum, sample) => sum + (sample.lossPercent as number), 0) / known.length).toFixed(1)}%`;
}

export function uptimeText(seconds: number | undefined) {
  if (!seconds || !Number.isFinite(seconds) || seconds <= 0) return "";
  const days = Math.floor(seconds / 86400);
  if (days >= 1) return localize("运行 {n} 天", "Up {n}d", { n: days });
  const hours = Math.floor(seconds / 3600);
  if (hours >= 1) return localize("运行 {n} 小时", "Up {n}h", { n: hours });
  return localize("运行 {n} 分钟", "Up {n}m", { n: Math.max(1, Math.floor(seconds / 60)) });
}

/** "Ubuntu 22.04"; Windows names itself in full and its build number says little here. */
export function systemName(detail: HostDetail | undefined) {
  const os = (detail?.os || "").trim();
  if (!os) return "";
  if (/windows/i.test(os)) return os.replace(/^microsoft\s+/i, "");
  return [os, detail?.osVersion].filter(Boolean).join(" ");
}

export function usedOfTotal(used: number | undefined, total: number | undefined) {
  return total && total > 0 ? `${formatBytes(used ?? 0)} / ${formatBytes(total)}` : "—";
}

/** Monitoring reasons arrive as English diagnostics; show operators Chinese. */
function reasonText(reason: string | undefined) {
  const value = String(reason || "").toLowerCase();
  if (value.includes("stale")) return localize("监控数据已过期，主机长时间未上报", "Monitoring data is stale; the host has not reported for a long time");
  if (value.includes("first prometheus sample")) return localize("等待首个监控样本", "Waiting for the first sample");
  if (value.includes("metrics are unavailable")) return localize("Agent 暂未上报监控数据", "The Agent has not reported metrics");
  if (value.includes("unreachable") || value.includes("ssh")) return localize("SSH 无法连接", "SSH unreachable");
  return reason || localize("主机暂时无法连接", "Host temporarily unreachable");
}

function Pill({ children, title, className }: { children: ReactNode; title?: string; className?: string }) {
  return <span title={title} className={cn("num max-w-[11rem] truncate rounded-full bg-muted px-2.5 py-0.5 text-xs text-muted-foreground", className)}>{children}</span>;
}

function Resource({ icon, label, value, bar, percent, detail, title }: { icon: ReactNode; label: string; value: string; bar?: boolean; percent?: number; detail: string; title?: string }) {
  const tone = usageTone(percent);
  return (
    <div className="min-w-0">
      <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
        {icon}<span className="truncate">{label}</span>
        <span className={cn("num ml-auto shrink-0 text-[13px] font-medium text-foreground", tone === "warn" && "text-warning", tone === "bad" && "text-destructive")}>{value}</span>
      </div>
      {bar && <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden="true"><div className={cn("h-full rounded-full transition-[width] duration-500", TONE_BG[tone])} style={{ width: `${Math.max(0, Math.min(100, percent ?? 0))}%` }} /></div>}
      <p title={title} className="num mt-1.5 truncate text-xs text-muted-foreground">{detail}</p>
    </div>
  );
}

function Tile({ children, title }: { children: ReactNode; title?: string }) {
  return <div title={title} className="min-w-0 space-y-1 rounded-xl bg-muted/50 px-2.5 py-2 text-xs">{children}</div>;
}

function TileRow({ icon, children }: { icon: ReactNode; children: ReactNode }) {
  return <p className="num flex min-w-0 items-center gap-1.5">{icon}<span className="truncate">{children}</span></p>;
}

function Squares({ samples, tone, describe }: { samples: LineSample[]; tone: (sample: LineSample) => Tone; describe: (sample: LineSample) => string }) {
  const recent = samples.slice(-LINE_SQUARES);
  return (
    <div className="mt-1 flex gap-px" aria-hidden="true">
      {Array.from({ length: LINE_SQUARES - recent.length }, (_, index) => <span key={`empty-${index}`} className={cn("h-2 min-w-0 flex-1 rounded-[2px]", TONE_BG.none)} />)}
      {recent.map((sample) => <span key={sample.at} title={`${formatTimestamp(sample.at)} · ${describe(sample)}`} className={cn("h-2 min-w-0 flex-1 rounded-[2px]", TONE_BG[tone(sample)])} />)}
    </div>
  );
}

function LineRow({ line, value, tone, describe }: { line: HostLine; value: string; tone: (sample: LineSample) => Tone; describe: (sample: LineSample) => string }) {
  const carrier = CARRIERS[carrierIndex(line.name)];
  return (
    <li className="min-w-0">
      <div className="flex items-center gap-1.5 text-xs">
        <span className={cn("h-1.5 w-1.5 shrink-0 rounded-full", carrier?.dot || "bg-muted-foreground/50")} />
        <span title={line.name} className="min-w-0 flex-1 truncate">{line.name}</span>
        <span className="num shrink-0">{value}</span>
      </div>
      <Squares samples={line.samples} tone={tone} describe={describe} />
    </li>
  );
}

function LinePanel({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="min-w-0 rounded-xl bg-muted/50 p-2.5">
      <p className="mb-1.5 text-xs text-muted-foreground">{title}</p>
      <ul className="space-y-2">{children}</ul>
    </div>
  );
}

function HostLines({ lines, onConfigure, onOpenProbes }: { lines: LinesState; onConfigure: () => void; onOpenProbes: () => void }) {
  if (lines.state === "hidden") return null;
  if (lines.state === "loading") return <div className="mt-2 h-24 animate-pulse rounded-xl bg-muted/50" />;
  if (lines.state === "error") return <p className="mt-2 rounded-xl bg-muted/50 p-3 text-xs text-muted-foreground">{localize("线路拨测数据暂时读取不到", "Line probe data is not available right now")}</p>;
  if (!lines.items.length) {
    return (
      <div className="mt-2 flex items-center gap-3 rounded-xl border border-dashed p-3">
        <Radar className="h-4 w-4 shrink-0 text-muted-foreground" />
        <p className="min-w-0 flex-1 text-xs text-muted-foreground">{localize("还没有从这台主机发起的 Ping 拨测，配置后这里显示延迟和丢包", "No ping probe runs from this host yet. Add one to see latency and loss here")}</p>
        <Button variant="outline" size="sm" className="shrink-0" onClick={onConfigure}>{localize("去配置", "Set up")}</Button>
      </div>
    );
  }
  const { shown, hidden } = pickLines(lines.items);
  const describeLatency = (sample: LineSample) => sample.skipped ? localize("未执行", "Not run") : sample.ok ? `${Math.round(sample.latencyMs)} ms` : localize("失败", "Failed");
  const describeLoss = (sample: LineSample) => sample.skipped ? localize("未执行", "Not run") : sample.lossPercent === undefined ? localize("没有丢包数据", "No loss data") : `${sample.lossPercent}%`;
  return (
    <>
      <div className="mt-2 grid grid-cols-2 gap-2">
        <LinePanel title={localize("延迟", "Latency")}>{shown.map((line) => <LineRow key={line.checkId} line={line} value={latencyText(line.samples)} tone={latencyTone} describe={describeLatency} />)}</LinePanel>
        <LinePanel title={localize("丢包", "Packet loss")}>{shown.map((line) => <LineRow key={line.checkId} line={line} value={lossText(line.samples)} tone={lossTone} describe={describeLoss} />)}</LinePanel>
      </div>
      {hidden > 0 && <button type="button" onClick={onOpenProbes} className="mt-1.5 text-xs text-muted-foreground hover:text-primary">{localize("还有 {n} 条线路，去拨测查看", "{n} more lines in Probes", { n: hidden })}</button>}
    </>
  );
}

/** One server at a glance: resources, traffic, and how its network lines are doing. */
export function HostStatusCard({ host, lines, onNavigate }: { host: HostItem; lines: LinesState; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const metric = (key: string) => {
    const item = host.metrics?.[key];
    if (!item?.available || item.value === null || item.value === undefined) return undefined;
    return Number.isFinite(Number(item.value)) ? Number(item.value) : undefined;
  };
  const percentText = (value: number | undefined) => (value === undefined ? "—" : `${value.toFixed(1)}%`);
  const path = (page: string) => `/hosts/${encodeURIComponent(host.hostId)}/${page}`;
  const isOnline = host.status === "online";
  const detail = host.detail;
  const cpu = metric("cpu");
  const memory = metric("memory");
  const disk = metric("disk");
  const receive = metric("networkReceive");
  const transmit = metric("networkTransmit");
  const hasCounters = receive !== undefined || transmit !== undefined;
  const received = detail?.networkReceiveBytes ?? 0;
  const sent = detail?.networkTransmitBytes ?? 0;
  const load = detail?.load?.length === 3 ? detail.load.map((value) => value.toFixed(2)).join(", ") : "";
  const cores = detail?.cpuCores ? localize("{n} 核", "{n} cores", { n: detail.cpuCores }) : "";
  const system = systemName(detail);
  const uptime = uptimeText(detail?.uptimeSeconds);
  const mode = host.collectionMode === "agent" ? "Agent" : "SSH";
  const SystemIcon = /windows/i.test(detail?.os || "") ? Laptop : Server;
  const iconClass = "h-3.5 w-3.5 shrink-0";
  return (
    <article className="flex min-w-0 flex-col rounded-2xl border border-border/70 bg-card p-4 shadow-elev1 transition-shadow duration-200 hover:shadow-elev2 sm:p-5">
      <div className="flex items-center gap-2.5">
        <span className="status-dot" data-status={isOnline ? "online" : host.status === "offline" || host.status === "stale" ? "offline" : "unknown"} />
        <button type="button" onClick={() => onNavigate(path("overview"))} className="min-w-0 truncate text-left text-[15px] font-semibold hover:text-primary">{host.name || host.address}</button>
        {system && <SystemIcon className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-label={system} />}
        {isOnline && (
          <div className="ml-auto flex shrink-0 gap-0.5">
            <Button variant="ghost" size="icon" className="h-7 w-7" aria-label={localize("终端", "Terminal")} title={localize("终端", "Terminal")} onClick={() => onNavigate(path("terminal"))}><TerminalSquare className="h-4 w-4" /></Button>
            <Button variant="ghost" size="icon" className="h-7 w-7" aria-label={localize("文件", "Files")} title={localize("文件", "Files")} onClick={() => onNavigate(path("files"))}><FolderOpen className="h-4 w-4" /></Button>
          </div>
        )}
      </div>
      <div className="mt-2 flex flex-wrap gap-1.5">
        {!isOnline && <Pill className="bg-destructive/10 text-destructive">{host.status === "stale" ? localize("离线", "Offline") : statusLabel(host.status, t)}</Pill>}
        {uptime && <Pill>{uptime}</Pill>}
        {cores && <Pill>{cores}</Pill>}
        <Pill title={host.address}>{isPanelHost(host) ? localize("面板服务器", "Panel server") : host.address}</Pill>
      </div>
      {isOnline ? (
        <>
          <div className="mt-4 grid grid-cols-2 gap-x-4 gap-y-3">
            <Resource icon={<Cpu className={iconClass} />} label="CPU" value={percentText(cpu)} bar percent={cpu} detail={load || "—"} title={load ? localize("负载 1 / 5 / 15 分钟", "Load, 1 / 5 / 15 minutes") : undefined} />
            <Resource icon={<MemoryStick className={iconClass} />} label={localize("内存", "Memory")} value={percentText(memory)} bar percent={memory} detail={usedOfTotal(detail?.memoryUsedBytes, detail?.memoryTotalBytes)} />
            <Resource icon={<HardDrive className={iconClass} />} label={localize("硬盘", "Disk")} value={percentText(disk)} bar percent={disk} detail={usedOfTotal(detail?.diskUsedBytes, detail?.diskTotalBytes)} title={detail?.diskMount} />
            <Resource icon={<ArrowUpDown className={iconClass} />} label={localize("流量", "Traffic")} value={hasCounters ? formatBytes(received + sent) : "—"} detail={hasCounters ? localize("开机以来累计", "Total since boot") : "—"} />
          </div>
          <div className="mt-4 grid grid-cols-3 gap-2">
            <Tile title={localize("实时上行 / 下行", "Live upload / download")}>
              <TileRow icon={<ArrowUp className="h-3 w-3 shrink-0 text-success" />}>{formatRate(transmit)}</TileRow>
              <TileRow icon={<ArrowDown className="h-3 w-3 shrink-0 text-info" />}>{formatRate(receive)}</TileRow>
            </Tile>
            <Tile title={localize("开机以来上传 / 下载", "Uploaded / downloaded since boot")}>
              <TileRow icon={<Upload className="h-3 w-3 shrink-0 text-muted-foreground" />}>{hasCounters ? formatBytes(sent) : "—"}</TileRow>
              <TileRow icon={<Download className="h-3 w-3 shrink-0 text-muted-foreground" />}>{hasCounters ? formatBytes(received) : "—"}</TileRow>
            </Tile>
            <Tile title={[system, detail?.architecture, mode].filter(Boolean).join(" · ")}>
              <p className="truncate">{system || "—"}</p>
              <p className="num truncate text-muted-foreground">{detail?.architecture || mode}</p>
            </Tile>
          </div>
          <HostLines lines={lines} onConfigure={() => onNavigate(`/probe?line=${encodeURIComponent(isPanelHost(host) ? "panel" : host.hostId)}`)} onOpenProbes={() => onNavigate("/probe")} />
        </>
      ) : (
        <div className="mt-4 flex-1 rounded-xl bg-muted/50 p-3">
          <p className="text-[13px] font-medium">{reasonText(host.reason)}</p>
          <p className="mt-1 text-xs text-muted-foreground">{localize("最后采样 {time}，请检查 Agent 或网络。", "Last sample {time}; check the Agent or network.", { time: host.lastSampleAt ? formatTimestamp(host.lastSampleAt) : "—" })}</p>
        </div>
      )}
    </article>
  );
}
