import type { ReactNode } from "react";
import { ArrowDown, ArrowUp, ArrowUpDown, CalendarClock, Cpu, Download, FolderOpen, HardDrive, Loader2, MemoryStick, Radar, TerminalSquare, Upload, Wallet } from "lucide-react";
import { OSIcon } from "@/components/os-icon";
import { Button } from "@/components/ui/button";
import { localize, useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { formatBytes, formatRate, formatTimestamp, uiLocale } from "@/lib/formatters";
import { cn } from "@/lib/utils";

type MetricValue = { available?: boolean; value?: number };
export type HostDetail = { os?: string; osVersion?: string; architecture?: string; agentVersion?: string; cpuCores?: number; uptimeSeconds?: number; load?: number[]; memoryUsedBytes?: number; memoryTotalBytes?: number; diskMount?: string; diskUsedBytes?: number; diskTotalBytes?: number; networkReceiveBytes?: number; networkTransmitBytes?: number };
export type HostPlace = { countryCode?: string; country?: string; region?: string; city?: string };
export type HostPlan = { price?: number; currency?: string; cycle?: string; expiresAt?: string; trafficLimitBytes?: number; trafficResetDay?: number; trafficMode?: string };
export type HostTraffic = { periodStart: string; receiveBytes: number; transmitBytes: number; usedBytes: number };
export type HostItem = { hostId: string; name: string; address: string; status: string; collectionMode?: string; reason?: string; lastSampleAt?: string; metrics?: Record<string, MetricValue>; detail?: HostDetail; place?: HostPlace; plan?: HostPlan; traffic?: HostTraffic };
export type LineSample = { at: string; ok: boolean; skipped?: boolean; latencyMs: number; lossPercent?: number };
export type HostLine = { checkId: string; name: string; kind: string; target?: string; carrier?: string; samples: LineSample[] };
/** Probe lines as a card sees them; "hidden" for accounts that cannot read probes. */
export type LinesState = { state: "hidden" | "loading" | "error" | "ready"; items: HostLine[] };
type Tone = "good" | "warn" | "bad" | "none";

const LINE_ROWS = 3;
const LINE_SQUARES = 20;
const TONE_BG: Record<Tone, string> = { good: "bg-success/70", warn: "bg-warning/70", bad: "bg-destructive/70", none: "bg-muted-foreground/15" };
const CARRIERS = [
  { id: "unicom", dot: "bg-rose-500", pattern: /联通|unicom/i, label: () => localize("联通", "Unicom") },
  { id: "telecom", dot: "bg-sky-500", pattern: /电信|telecom|chinanet/i, label: () => localize("电信", "Telecom") },
  { id: "mobile", dot: "bg-emerald-500", pattern: /移动|mobile|cmcc/i, label: () => localize("移动", "Mobile") },
];

export const carrierLabel = (id: string) => CARRIERS.find((carrier) => carrier.id === id)?.label() || id;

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

const carrierIndex = (line: Pick<HostLine, "name" | "carrier">) => {
  const index = CARRIERS.findIndex((carrier) => (line.carrier ? carrier.id === line.carrier : carrier.pattern.test(line.name)));
  return index < 0 ? CARRIERS.length : index;
};

/** The rows a card has room for: carriers first in the usual order, then ping before TCP. */
export function pickLines(lines: HostLine[]) {
  const sorted = [...lines].sort((a, b) => Number(!a.carrier) - Number(!b.carrier) || carrierIndex(a) - carrierIndex(b) || Number(a.kind !== "ping") - Number(b.kind !== "ping") || a.name.localeCompare(b.name));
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

/** The running version, as "Agent v1.2.3"; hosts reached over SSH run no Agent. */
export function agentText(host: Pick<HostItem, "collectionMode" | "detail">) {
  if (host.collectionMode !== "agent") return "SSH";
  const version = (host.detail?.agentVersion || "").trim();
  if (!version) return "Agent";
  // A release build carries its commit too; the release number says enough.
  const release = version.match(/\br\d+\b/)?.[0];
  return `Agent ${release || `${/^\d/.test(version) ? "v" : ""}${version}`}`;
}

/** Flags exist for the codes in public/flags; anything else has no image. */
export function flagCode(place: HostPlace | undefined) {
  const code = (place?.countryCode || "").trim().toUpperCase();
  return /^[A-Z]{2}$/.test(code) ? code : "";
}

export const placeText = (place: HostPlace | undefined) => [place?.country, place?.region, place?.city].filter((part, index, all) => part && all.indexOf(part) === index).join(" · ");

function cycleText(cycle: string | undefined) {
  const labels: Record<string, string> = { month: localize("月", "mo"), quarter: localize("季", "quarter"), halfyear: localize("半年", "6 mo"), year: localize("年", "yr"), "2year": localize("两年", "2 yr"), "3year": localize("三年", "3 yr"), "5year": localize("五年", "5 yr") };
  return labels[cycle || ""] || "";
}

/** "$1 / 五年"; a one-off has no cycle and a free server has no price. */
export function priceText(plan: HostPlan | undefined) {
  if (plan?.cycle === "free") return localize("免费", "Free");
  if (!plan?.price) return "";
  const amount = `${plan.currency || ""}${plan.price}`;
  if (plan.cycle === "once") return localize("{amount} 一次性", "{amount} one-off", { amount });
  const cycle = cycleText(plan.cycle);
  return cycle ? `${amount} / ${cycle}` : amount;
}

/** Days until the date, counted in the viewer's calendar: it expires at the end of that day. */
export function daysLeft(expiresAt: string, now = new Date()) {
  const [year, month, day] = expiresAt.split("-").map(Number);
  if (!year || !month || !day) return undefined;
  return Math.round((Date.UTC(year, month - 1, day) - Date.UTC(now.getFullYear(), now.getMonth(), now.getDate())) / 86_400_000);
}

export function expiryState(plan: HostPlan | undefined, now = new Date()): { text: string; tone: "normal" | "warn" | "bad"; date: string } | undefined {
  const expiresAt = plan?.expiresAt;
  if (!expiresAt) return plan?.price || plan?.cycle === "free" || plan?.cycle === "once" ? { text: localize("长期", "No expiry"), tone: "normal", date: "" } : undefined;
  const days = daysLeft(expiresAt, now);
  if (days === undefined) return undefined;
  const date = new Date(`${expiresAt}T00:00:00`).toLocaleDateString(uiLocale());
  if (days < 0) return { text: localize("已过期 {n} 天", "Expired {n}d ago", { n: -days }), tone: "bad", date };
  if (days === 0) return { text: localize("今天到期", "Expires today"), tone: "bad", date };
  return { text: localize("剩 {n} 天", "{n}d left", { n: days }), tone: days <= 7 ? "warn" : "normal", date };
}

/** How the period's allowance stands; undefined while nothing has been counted or there is no limit. */
export function trafficPercent(plan: HostPlan | undefined, traffic: HostTraffic | undefined) {
  if (!plan?.trafficLimitBytes || !traffic) return undefined;
  return (traffic.usedBytes / plan.trafficLimitBytes) * 100;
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

function Resource({ icon, label, value, bar, percent, detail, title, onDetail }: { icon: ReactNode; label: string; value: string; bar?: boolean; percent?: number; detail: string; title?: string; onDetail?: () => void }) {
  const tone = usageTone(percent);
  return (
    <div className="min-w-0">
      <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
        {icon}<span className="truncate">{label}</span>
        <span className={cn("num ml-auto shrink-0 text-[13px] font-medium text-foreground", tone === "warn" && "text-warning", tone === "bad" && "text-destructive")}>{value}</span>
      </div>
      {bar && <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden="true"><div className={cn("h-full rounded-full transition-[width] duration-500", TONE_BG[tone])} style={{ width: `${Math.max(0, Math.min(100, percent ?? 0))}%` }} /></div>}
      {onDetail
        ? <button type="button" title={title} onClick={onDetail} className="num mt-1.5 block !min-h-0 w-full truncate text-left text-xs text-muted-foreground hover:text-primary">{detail}</button>
        : <p title={title} className="num mt-1.5 truncate text-xs text-muted-foreground">{detail}</p>}
    </div>
  );
}

function Tile({ children, title }: { children: ReactNode; title?: string }) {
  return <div title={title} className="min-w-0 space-y-1 rounded-xl bg-muted/50 px-2.5 py-2 text-xs">{children}</div>;
}

function TileRow({ icon, children }: { icon: ReactNode; children: ReactNode }) {
  return <p className="num flex min-w-0 items-center gap-1.5">{icon}<span className="truncate">{children}</span></p>;
}

function Flag({ code, title }: { code: string; title: string }) {
  // Taiwan is shown by its code: the flag artwork is not used on this panel.
  if (code === "TW") return <span title={title} className="num shrink-0 rounded bg-muted px-1 text-[10px] leading-4 text-muted-foreground">TW</span>;
  return <img src={`${import.meta.env.BASE_URL}flags/${code}.svg`} alt={title || code} title={title} loading="lazy" className="h-3 w-[1.125rem] shrink-0 rounded-[2px] object-cover ring-1 ring-border/60" onError={(event) => { event.currentTarget.style.display = "none"; }} />;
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
  const carrier = CARRIERS[carrierIndex(line)];
  const label = line.carrier && carrier ? carrier.label() : line.name;
  return (
    <li className="min-w-0">
      <div className="flex items-center gap-1.5 text-xs">
        <span className={cn("h-1.5 w-1.5 shrink-0 rounded-full", carrier?.dot || "bg-muted-foreground/50")} />
        <span title={line.target ? `${line.name} · ${line.target}` : line.name} className="min-w-0 flex-1 truncate">{label}</span>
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

function HostLines({ lines, busy, onSetup, onConfigure, onOpenProbes }: { lines: LinesState; busy: boolean; onSetup: () => void; onConfigure: () => void; onOpenProbes: () => void }) {
  if (lines.state === "hidden") return null;
  if (lines.state === "loading") return <div className="mt-2 h-24 animate-pulse rounded-xl bg-muted/50" />;
  if (lines.state === "error") return <p className="mt-2 rounded-xl bg-muted/50 p-3 text-xs text-muted-foreground">{localize("线路拨测数据暂时读取不到", "Line probe data is not available right now")}</p>;
  if (!lines.items.length) {
    return (
      <div className="mt-2 rounded-xl border border-dashed p-3">
        <div className="flex items-center gap-3">
          <Radar className="h-4 w-4 shrink-0 text-muted-foreground" />
          <p className="min-w-0 flex-1 text-xs text-muted-foreground">{busy ? localize("正在从这台主机测量三网节点，大约半分钟", "Measuring carrier targets from this host; about half a minute") : localize("开启后，这台主机每 5 分钟测一次到联通、电信、移动的延迟和丢包", "Measures latency and loss to China Unicom, Telecom and Mobile from this host every 5 minutes")}</p>
          <Button variant="outline" size="sm" className="shrink-0" disabled={busy} onClick={onSetup}>{busy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{localize("开启三网监测", "Turn on")}</Button>
        </div>
        <button type="button" onClick={onConfigure} className="mt-1.5 pl-7 text-xs text-muted-foreground hover:text-primary">{localize("或自己指定目标", "Or choose a target yourself")}</button>
      </div>
    );
  }
  const { shown, hidden } = pickLines(lines.items);
  const hasCarriers = lines.items.some((line) => line.carrier);
  const describeLatency = (sample: LineSample) => sample.skipped ? localize("未执行", "Not run") : sample.ok ? `${Math.round(sample.latencyMs)} ms` : localize("失败", "Failed");
  const describeLoss = (sample: LineSample) => sample.skipped ? localize("未执行", "Not run") : sample.lossPercent === undefined ? localize("没有丢包数据", "No loss data") : `${sample.lossPercent}%`;
  return (
    <>
      <div className="mt-2 grid grid-cols-2 gap-2">
        <LinePanel title={localize("延迟", "Latency")}>{shown.map((line) => <LineRow key={line.checkId} line={line} value={latencyText(line.samples)} tone={latencyTone} describe={describeLatency} />)}</LinePanel>
        <LinePanel title={localize("丢包", "Packet loss")}>{shown.map((line) => <LineRow key={line.checkId} line={line} value={lossText(line.samples)} tone={lossTone} describe={describeLoss} />)}</LinePanel>
      </div>
      <div className="mt-1.5 flex flex-wrap gap-x-3 text-xs text-muted-foreground">
        <button type="button" disabled={busy} onClick={onSetup} title={localize("重新测量并选择延迟和丢包最好的节点", "Measure again and keep the best targets")} className="inline-flex items-center gap-1 hover:text-primary disabled:hover:text-muted-foreground">{busy && <Loader2 className="h-3 w-3 animate-spin" />}{busy ? localize("正在测量…", "Measuring…") : hasCarriers ? localize("重新选点", "Pick targets again") : localize("开启三网监测", "Turn on carrier lines")}</button>
        {hidden > 0 && <button type="button" onClick={onOpenProbes} className="hover:text-primary">{localize("还有 {n} 条线路，去拨测查看", "{n} more lines in Probes", { n: hidden })}</button>}
      </div>
    </>
  );
}

/** One server at a glance: resources, traffic, and how its network lines are doing. */
export function HostStatusCard({ host, lines, linesBusy = false, canEdit = false, onSetupLines, onEditPlan, onNavigate }: { host: HostItem; lines: LinesState; linesBusy?: boolean; canEdit?: boolean; onSetupLines?: () => void; onEditPlan?: () => void; onNavigate: (path: string) => void }) {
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
  const agent = agentText(host);
  const subtitle = [system, detail?.architecture].filter(Boolean).join(" · ");
  const flag = flagCode(host.place);
  const place = placeText(host.place);
  const plan = host.plan;
  const traffic = host.traffic;
  const limit = plan?.trafficLimitBytes || 0;
  const usedPercent = trafficPercent(plan, traffic);
  const counted = traffic ? traffic.usedBytes : hasCounters ? received + sent : undefined;
  const trafficModeText = plan?.trafficMode === "out" ? localize("仅计上行", "outbound only") : plan?.trafficMode === "max" ? localize("上下行取大", "larger direction") : localize("上下行合计", "both directions");
  const trafficTitle = traffic
    ? [localize("本期自 {date} 起", "This period since {date}", { date: new Date(`${traffic.periodStart}T00:00:00`).toLocaleDateString(uiLocale()) }), localize("每月 {n} 日重置", "Resets on day {n}", { n: plan?.trafficResetDay || 1 }), trafficModeText].join(" · ")
    : localize("开机以来累计", "Total since boot");
  const trafficDetail = counted === undefined ? "—" : traffic ? `${formatBytes(traffic.usedBytes)} / ${limit ? formatBytes(limit) : "∞"}` : localize("开机以来累计", "Total since boot");
  const expiry = expiryState(plan);
  const price = priceText(plan);
  const expiryClass = expiry?.tone === "bad" ? "text-destructive" : expiry?.tone === "warn" ? "text-warning" : "";
  const iconClass = "h-3.5 w-3.5 shrink-0";
  return (
    <article className="flex min-w-0 flex-col rounded-2xl border border-border/70 bg-card p-4 shadow-elev1 transition-shadow duration-200 hover:shadow-elev2 sm:p-5">
      <div className="flex items-center gap-2.5">
        <span className="status-dot" data-status={isOnline ? "online" : host.status === "offline" || host.status === "stale" ? "offline" : "unknown"} />
        <button type="button" onClick={() => onNavigate(path("overview"))} className="min-w-0 truncate text-left text-[15px] font-semibold hover:text-primary">{host.name || host.address}</button>
        <OSIcon os={detail?.os} title={system} />
        {flag && <Flag code={flag} title={place} />}
        {isOnline && (
          <div className="ml-auto flex shrink-0 gap-0.5">
            <Button variant="ghost" size="icon" className="h-7 w-7" aria-label={localize("终端", "Terminal")} title={localize("终端", "Terminal")} onClick={() => onNavigate(path("terminal"))}><TerminalSquare className="h-4 w-4" /></Button>
            <Button variant="ghost" size="icon" className="h-7 w-7" aria-label={localize("文件", "Files")} title={localize("文件", "Files")} onClick={() => onNavigate(path("files"))}><FolderOpen className="h-4 w-4" /></Button>
          </div>
        )}
      </div>
      {subtitle && <p title={subtitle} className="num mt-0.5 truncate pl-[1.125rem] text-xs text-muted-foreground">{subtitle}</p>}
      <div className="mt-2 flex flex-wrap gap-1.5">
        {!isOnline && <Pill className="bg-destructive/10 text-destructive">{host.status === "stale" ? localize("离线", "Offline") : statusLabel(host.status, t)}</Pill>}
        {uptime && <Pill>{uptime}</Pill>}
        {cores && <Pill>{cores}</Pill>}
        <Pill title={localize("采集方式和版本", "How it reports, and which version")}>{agent}</Pill>
        <Pill title={host.address}>{isPanelHost(host) ? localize("面板服务器", "Panel server") : host.address}</Pill>
        {!isOnline && expiry && <Pill title={expiry.date} className={expiryClass}>{expiry.text}</Pill>}
      </div>
      {isOnline ? (
        <>
          <div className="mt-4 grid grid-cols-2 gap-x-4 gap-y-3">
            <Resource icon={<Cpu className={iconClass} />} label="CPU" value={percentText(cpu)} bar percent={cpu} detail={load || "—"} title={load ? localize("负载 1 / 5 / 15 分钟", "Load, 1 / 5 / 15 minutes") : undefined} />
            <Resource icon={<MemoryStick className={iconClass} />} label={localize("内存", "Memory")} value={percentText(memory)} bar percent={memory} detail={usedOfTotal(detail?.memoryUsedBytes, detail?.memoryTotalBytes)} />
            <Resource icon={<HardDrive className={iconClass} />} label={localize("硬盘", "Disk")} value={percentText(disk)} bar percent={disk} detail={usedOfTotal(detail?.diskUsedBytes, detail?.diskTotalBytes)} title={detail?.diskMount} />
            <Resource icon={<ArrowUpDown className={iconClass} />} label={localize("流量", "Traffic")} value={usedPercent !== undefined ? percentText(usedPercent) : counted === undefined ? "—" : formatBytes(counted)} bar={limit > 0} percent={usedPercent} detail={trafficDetail} title={canEdit ? `${trafficTitle} · ${localize("点击设置限额", "Click to set the limit")}` : trafficTitle} onDetail={canEdit ? onEditPlan : undefined} />
          </div>
          <div className="mt-4 grid grid-cols-2 gap-2">
            <Tile title={localize("实时上行 / 下行", "Live upload / download")}>
              <TileRow icon={<ArrowUp className="h-3 w-3 shrink-0 text-success" />}>{formatRate(transmit)}</TileRow>
              <TileRow icon={<ArrowDown className="h-3 w-3 shrink-0 text-info" />}>{formatRate(receive)}</TileRow>
            </Tile>
            <Tile title={localize("开机以来上传 / 下载", "Uploaded / downloaded since boot")}>
              <TileRow icon={<Upload className="h-3 w-3 shrink-0 text-muted-foreground" />}>{hasCounters ? formatBytes(sent) : "—"}</TileRow>
              <TileRow icon={<Download className="h-3 w-3 shrink-0 text-muted-foreground" />}>{hasCounters ? formatBytes(received) : "—"}</TileRow>
            </Tile>
            {canEdit && (
              <button type="button" onClick={onEditPlan} title={[expiry?.date && localize("到期 {date}", "Expires {date}", { date: expiry.date }), localize("点击编辑到期、价格和流量", "Click to edit expiry, price and traffic")].filter(Boolean).join(" · ")} className="col-span-2 flex min-w-0 items-center gap-4 rounded-xl bg-muted/50 px-2.5 py-2 text-left text-xs transition-colors hover:bg-muted">
                <TileRow icon={<CalendarClock className="h-3 w-3 shrink-0 text-muted-foreground" />}><span className={cn(expiryClass, !expiry && "text-muted-foreground")}>{expiry?.text || localize("到期未设置", "No expiry set")}</span></TileRow>
                <TileRow icon={<Wallet className="h-3 w-3 shrink-0 text-muted-foreground" />}><span className={cn(!price && "text-muted-foreground")}>{price || localize("价格未设置", "No price set")}</span></TileRow>
              </button>
            )}
          </div>
          <HostLines lines={lines} busy={linesBusy} onSetup={() => onSetupLines?.()} onConfigure={() => onNavigate(`/probe?line=${encodeURIComponent(isPanelHost(host) ? "panel" : host.hostId)}`)} onOpenProbes={() => onNavigate("/probe")} />
        </>
      ) : (
        <div className="mt-4 flex-1 rounded-xl bg-muted/50 p-3">
          <p className="text-[13px] font-medium">{reasonText(host.reason)}</p>
          <p className="mt-1 text-xs text-muted-foreground">{localize("最后采样 {time}，请检查 Agent 或网络。", "Last sample {time}; check the Agent or network.", { time: host.lastSampleAt ? formatTimestamp(host.lastSampleAt) : "—" })}</p>
          {canEdit && <button type="button" onClick={onEditPlan} className="mt-2 text-xs text-muted-foreground hover:text-primary">{price ? `${price} · ` : ""}{localize("编辑到期、价格和流量", "Edit expiry, price and traffic")}</button>}
        </div>
      )}
    </article>
  );
}
