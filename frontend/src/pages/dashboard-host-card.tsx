import type { ReactNode } from "react";
import { ArrowDown, ArrowUp, ArrowUpDown, CalendarClock, Cpu, FolderOpen, HardDrive, Loader2, MemoryStick, Radar, RefreshCw, TerminalSquare } from "lucide-react";
import { OSIcon } from "@/components/os-icon";
import { Button } from "@/components/ui/button";
import { localize, translate, useI18n } from "@/i18n";
import "@/i18n/pages/dashboard-header";
import "@/i18n/pages/batch465";
import { statusLabel } from "@/i18n/status";
import "@/i18n/pages/inspection-fixes";
import { formatBytes, formatRate, formatTimestamp, uiLocale } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/dashboard-host-card";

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
  { id: "unicom", dot: "bg-rose-500", pattern: /联通|unicom/i, label: () => translate("dashboardHostCard.unicom") },
  { id: "telecom", dot: "bg-sky-500", pattern: /电信|telecom|chinanet/i, label: () => translate("dashboardHostCard.telecom") },
  { id: "mobile", dot: "bg-emerald-500", pattern: /移动|mobile|cmcc/i, label: () => translate("dashboardHostCard.mobile") },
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
  if (!latest) return samples.length ? translate("dashboardHostCard.notRun") : "—";
  if (!latest.ok) return translate("dashboardHostCard.failed");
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
  if (days >= 1) return translate("dashboardHostCard.upD", { n: days });
  const hours = Math.floor(seconds / 3600);
  if (hours >= 1) return translate("dashboardHostCard.upH", { n: hours });
  return translate("dashboardHostCard.upM", { n: Math.max(1, Math.floor(seconds / 60)) });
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
  const labels: Record<string, string> = { month: translate("dashboardHostCard.mo"), quarter: translate("dashboardHostCard.quarter"), halfyear: translate("dashboardHostCard.n6Mo"), year: translate("dashboardHostCard.yr"), "2year": translate("dashboardHostCard.n2Yr"), "3year": translate("dashboardHostCard.n3Yr"), "5year": translate("dashboardHostCard.n5Yr") };
  return labels[cycle || ""] || "";
}

/** "$1 / 五年"; a one-off has no cycle and a free server has no price. */
export function priceText(plan: HostPlan | undefined) {
  if (plan?.cycle === "free") return translate("dashboardHostCard.free");
  if (!plan?.price) return "";
  const amount = `${plan.currency || ""}${plan.price}`;
  if (plan.cycle === "once") return translate("dashboardHostCard.oneOff", { amount });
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
  if (!expiresAt) return plan?.price || plan?.cycle === "free" || plan?.cycle === "once" ? { text: translate("dashboardHostCard.noExpiry"), tone: "normal", date: "" } : undefined;
  const days = daysLeft(expiresAt, now);
  if (days === undefined) return undefined;
  const date = new Date(`${expiresAt}T00:00:00`).toLocaleDateString(uiLocale());
  if (days < 0) return { text: translate("dashboardHostCard.expiredDAgo", { n: -days }), tone: "bad", date };
  if (days === 0) return { text: translate("dashboardHostCard.expiresToday"), tone: "bad", date };
  return { text: translate("dashboardHostCard.dLeft", { n: days }), tone: days <= 7 ? "warn" : "normal", date };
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
  if (value.includes("stale")) return translate("dashboardHostCard.monitoringDataIsStale");
  if (value.includes("first prometheus sample")) return translate("dashboardHostCard.waitingForTheFirst");
  if (value.includes("metrics are unavailable")) return translate("dashboardHostCard.theAgentHasNot");
  if (value.includes("agent is not connected")) return translate("dashboardHeader.agentNotConnected");
  if (value.includes("unreachable") || value.includes("ssh")) return translate("dashboardHostCard.sshUnreachable");
  return reason || translate("dashboardHostCard.hostTemporarilyUnreachable");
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
        <span className={cn("num ml-auto shrink-0 text-body-sm font-medium text-foreground", tone === "warn" && "text-warning", tone === "bad" && "text-destructive")}>{value}</span>
      </div>
      {bar && <div className="mt-1 h-1 overflow-hidden rounded-full bg-muted" aria-hidden="true"><div className={cn("h-full rounded-full transition-[width] duration-500", TONE_BG[tone])} style={{ width: `${Math.max(0, Math.min(100, percent ?? 0))}%` }} /></div>}
      {onDetail
        ? <PlainButton type="button" title={title} onClick={onDetail} className="num mt-1 block !min-h-0 w-full truncate text-left text-micro text-muted-foreground hover:text-primary">{detail}</PlainButton>
        : <p title={title} className="num mt-1 truncate text-micro text-muted-foreground">{detail}</p>}
    </div>
  );
}

function Flag({ code, title }: { code: string; title: string }) {
  // Taiwan is shown by its code: the flag artwork is not used on this panel.
  if (code === "TW") return <span title={title} className="num shrink-0 rounded bg-muted px-1 text-micro leading-4 text-muted-foreground">TW</span>;
  return <img src={`${import.meta.env.BASE_URL}flags/${code}.svg`} alt={title || code} title={title} loading="lazy" className="h-3 w-[1.125rem] shrink-0 rounded-[2px] object-cover ring-1 ring-border/60" onError={(event) => { event.currentTarget.style.display = "none"; }} />;
}

function Squares({ samples, tone, describe }: { samples: LineSample[]; tone: (sample: LineSample) => Tone; describe: (sample: LineSample) => string }) {
  const recent = samples.slice(-LINE_SQUARES);
  return (
    <div className="flex min-w-0 flex-1 gap-px" aria-hidden="true">
      {Array.from({ length: LINE_SQUARES - recent.length }, (_, index) => <span key={`empty-${index}`} className={cn("h-2 min-w-0 flex-1 rounded-[2px]", TONE_BG.none)} />)}
      {recent.map((sample) => <span key={sample.at} title={`${formatTimestamp(sample.at)} · ${describe(sample)}`} className={cn("h-2 min-w-0 flex-1 rounded-[2px]", TONE_BG[tone(sample)])} />)}
    </div>
  );
}

const TONE_ORDER: Tone[] = ["none", "good", "warn", "bad"];

/** One square for one run: slow and lossy both show, whichever is worse. */
export function worseTone(sample: LineSample): Tone {
  const latency = latencyTone(sample);
  const loss = lossTone(sample);
  return TONE_ORDER.indexOf(loss) > TONE_ORDER.indexOf(latency) ? loss : latency;
}

function LineRow({ line, describe }: { line: HostLine; describe: (sample: LineSample) => string }) {
  const carrier = CARRIERS[carrierIndex(line)];
  const label = line.carrier && carrier ? carrier.label() : line.name;
  return (
    <li className="flex min-w-0 items-center gap-1.5 text-micro">
      <span className={cn("h-1.5 w-1.5 shrink-0 rounded-full", carrier?.dot || "bg-muted-foreground/50")} />
      <span title={line.target ? `${line.name} · ${line.target}` : line.name} className="w-9 shrink-0 truncate">{label}</span>
      <Squares samples={line.samples} tone={worseTone} describe={describe} />
      <span className="num w-[3.25rem] shrink-0 text-right" title={translate("dashboardHostCard.latency")}>{latencyText(line.samples)}</span>
      <span className="num w-9 shrink-0 text-right text-muted-foreground" title={translate("dashboardHostCard.packetLoss")}>{lossText(line.samples)}</span>
    </li>
  );
}

function HostLines({ lines, busy, onSetup, onConfigure, onOpenProbes }: { lines: LinesState; busy: boolean; onSetup: () => void; onConfigure: () => void; onOpenProbes: () => void }) {
  if (lines.state === "hidden") return null;
  if (lines.state === "loading") return <div className="mt-2 h-14 animate-pulse rounded-lg bg-muted/50" />;
  if (lines.state === "error") return <p className="mt-2 rounded-lg bg-muted/50 p-2 text-xs text-muted-foreground">{translate("dashboardHostCard.lineProbeDataIs")}</p>;
  if (!lines.items.length) {
    return (
      <div className="mt-2 flex items-center gap-2 rounded-lg border border-dashed px-2 py-1 text-xs text-muted-foreground">
        <Radar className="h-3.5 w-3.5 shrink-0" />
        <span className="min-w-0 flex-1 truncate">{busy ? translate("dashboardHostCard.measuringCarrierTargetsAbout") : translate("dashboardHostCard.carrierLinesAreOff")}</span>
        <PlainButton type="button" onClick={onConfigure} className="shrink-0 hover:text-primary">{translate("dashboardHostCard.chooseTarget")}</PlainButton>
        <PlainButton type="button" disabled={busy} onClick={onSetup} className="inline-flex shrink-0 items-center gap-1 text-primary hover:underline disabled:text-muted-foreground disabled:no-underline">{busy && <Loader2 className="h-3 w-3 animate-spin" />}{translate("dashboardHostCard.turnOn")}</PlainButton>
      </div>
    );
  }
  const { shown, hidden } = pickLines(lines.items);
  const hasCarriers = lines.items.some((line) => line.carrier);
  const describeLatency = (sample: LineSample) => sample.skipped ? translate("dashboardHostCard.notRun") : sample.ok ? `${Math.round(sample.latencyMs)} ms` : translate("dashboardHostCard.failed");
  const describe = (sample: LineSample) => sample.skipped || sample.lossPercent === undefined ? describeLatency(sample) : `${describeLatency(sample)} · ${translate("dashboardHostCard.loss")} ${sample.lossPercent}%`;
  return (
    <>
      <div className="mt-2 flex items-stretch gap-1 rounded-lg bg-muted/50 py-1.5 pl-2 pr-1">
        <ul className="min-w-0 flex-1 space-y-1">{shown.map((line) => <LineRow key={line.checkId} line={line} describe={describe} />)}</ul>
        <PlainButton type="button" disabled={busy} onClick={onSetup} aria-label={translate("dashboardHostCard.pickTargetsAgain")} title={translate("dashboardHostCard.measureAgainAndKeep")} className="grid w-5 shrink-0 place-items-center rounded text-muted-foreground hover:text-primary disabled:opacity-50"><RefreshCw className={cn("h-3 w-3", busy && "animate-spin")} /></PlainButton>
      </div>
      {hidden > 0 && <PlainButton type="button" onClick={onOpenProbes} className="mt-1 self-start text-micro text-muted-foreground hover:text-primary">{translate("dashboardHostCard.moreLinesInProbes", { n: hidden })}</PlainButton>}
    </>
  );
}

/** When this period's traffic is used up at the rate so far, if that is before
 * the period ends (monitoring.TrafficRunsOut alerts on the same). */
export function trafficRunsOut(plan: HostPlan | undefined, traffic: HostTraffic | undefined, now = new Date()) {
  const percent = trafficPercent(plan, traffic);
  if (!traffic || percent === undefined || percent < 50 || percent >= 100) return undefined;
  const start = new Date(`${traffic.periodStart}T00:00:00`);
  const elapsed = now.getTime() - start.getTime();
  if (!(elapsed >= 3 * 86_400_000)) return undefined;
  const last = new Date(start.getFullYear(), start.getMonth() + 2, 0).getDate();
  const end = new Date(start.getFullYear(), start.getMonth() + 1, Math.min(plan?.trafficResetDay || 1, last));
  const runsOut = new Date(start.getTime() + (elapsed * 100) / percent);
  return runsOut < end ? runsOut : undefined;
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
  const cores = detail?.cpuCores ? translate("dashboardHostCard.cores", { n: detail.cpuCores }) : "";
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
  const trafficModeText = plan?.trafficMode === "out" ? translate("dashboardHostCard.outboundOnly") : plan?.trafficMode === "max" ? translate("dashboardHostCard.largerDirection") : translate("dashboardHostCard.bothDirections");
  const trafficTitle = traffic
    ? [translate("dashboardHostCard.thisPeriodSince", { date: new Date(`${traffic.periodStart}T00:00:00`).toLocaleDateString(uiLocale()) }), translate("dashboardHostCard.resetsOnDay", { n: plan?.trafficResetDay || 1 }), trafficModeText].join(" · ")
    : translate("dashboardHostCard.totalSinceBoot");
  const runsOut = trafficRunsOut(plan, traffic);
  const runsOutText = runsOut ? t("trafficForecast.runsOut", { date: runsOut.toLocaleDateString(uiLocale()) }) : "";
  const trafficDetail = counted === undefined ? "—" : traffic ? (limit ? `${formatBytes(traffic.usedBytes)} / ${formatBytes(limit)}` : t("inspectionFixes.trafficNoLimit")) : translate("dashboardHostCard.totalSinceBoot");
  const expiry = expiryState(plan);
  const price = priceText(plan);
  const expiryClass = expiry?.tone === "bad" ? "text-destructive" : expiry?.tone === "warn" ? "text-warning" : "";
  const iconClass = "h-3.5 w-3.5 shrink-0";
  const facts = [!isOnline && expiry?.text, subtitle, uptime, cores, agent, isPanelHost(host) ? translate("dashboardHostCard.panelServer") : host.address].filter(Boolean).join(" · ");
  const rates = hasCounters ? translate("dashboardHostCard.sinceBootUpDown", { sent: formatBytes(sent), received: formatBytes(received) }) : translate("dashboardHostCard.liveUploadDownload");
  const planLine = [expiry?.date && translate("dashboardHostCard.expires", { date: expiry.date }), price].filter(Boolean).join(" · ");
  return (
    <article className="flex min-w-0 flex-col rounded-xl border border-border/70 bg-card p-3 shadow-elev1 transition-shadow duration-200 hover:shadow-elev2">
      <div className="flex items-center gap-2.5">
        <span className="status-dot" data-status={isOnline ? "online" : host.status === "offline" || host.status === "stale" ? "offline" : "unknown"} />
        <PlainButton type="button" onClick={() => onNavigate(path("overview"))} className="min-w-0 truncate text-left text-title font-semibold hover:text-primary">{host.name || host.address}</PlainButton>
        <OSIcon os={detail?.os} title={system} />
        {flag && <Flag code={flag} title={place} />}
        {!isOnline && <Pill className="ml-auto shrink-0 bg-destructive/10 text-destructive">{host.status === "stale" ? translate("dashboardHostCard.offline") : statusLabel(host.status, t)}</Pill>}
        {isOnline && (
          <div className="ml-auto flex shrink-0 gap-0.5">
            <Button variant="ghost" size="icon" className="h-6 w-6" aria-label={translate("dashboardHostCard.terminal")} title={translate("dashboardHostCard.terminal")} onClick={() => onNavigate(path("terminal"))}><TerminalSquare className="h-4 w-4" /></Button>
            <Button variant="ghost" size="icon" className="h-6 w-6" aria-label={translate("dashboardHostCard.files")} title={translate("dashboardHostCard.files")} onClick={() => onNavigate(path("files"))}><FolderOpen className="h-4 w-4" /></Button>
          </div>
        )}
      </div>
      <p title={facts} className={cn("num mt-0.5 truncate text-xs text-muted-foreground", !isOnline && expiry && expiryClass)}>{facts}</p>
      {isOnline ? (
        <>
          <div className="mt-2 grid grid-cols-2 gap-x-3 gap-y-1.5">
            <Resource icon={<Cpu className={iconClass} />} label="CPU" value={percentText(cpu)} bar percent={cpu} detail={load || "—"} title={load ? translate("dashboardHostCard.load1515") : undefined} />
            <Resource icon={<MemoryStick className={iconClass} />} label={translate("dashboardHostCard.memory")} value={percentText(memory)} bar percent={memory} detail={usedOfTotal(detail?.memoryUsedBytes, detail?.memoryTotalBytes)} />
            <Resource icon={<HardDrive className={iconClass} />} label={translate("dashboardHostCard.disk")} value={percentText(disk)} bar percent={disk} detail={usedOfTotal(detail?.diskUsedBytes, detail?.diskTotalBytes)} title={detail?.diskMount} />
            <Resource icon={<ArrowUpDown className={iconClass} />} label={translate("dashboardHostCard.traffic")} value={usedPercent !== undefined ? percentText(usedPercent) : counted === undefined ? "—" : formatBytes(counted)} bar={limit > 0} percent={usedPercent} detail={trafficDetail} title={canEdit ? `${runsOutText ? `${runsOutText} · ` : ""}${trafficTitle} · ${translate("dashboardHostCard.clickToSetThe")}` : [runsOutText, trafficTitle].filter(Boolean).join(" · ")} onDetail={canEdit ? onEditPlan : undefined} />
          </div>
          <div className="mt-2 flex min-w-0 items-center gap-2.5 text-xs">
            <span title={rates} className="num flex min-w-0 items-center gap-1"><ArrowUp className="h-3 w-3 shrink-0 text-success" /><span className="truncate">{formatRate(transmit)}</span></span>
            <span title={rates} className="num flex min-w-0 items-center gap-1"><ArrowDown className="h-3 w-3 shrink-0 text-info" /><span className="truncate">{formatRate(receive)}</span></span>
            {canEdit
              ? <PlainButton type="button" onClick={onEditPlan} title={[planLine, translate("dashboardHostCard.clickToEditExpiry")].filter(Boolean).join(" · ")} className="ml-auto flex min-w-0 items-center gap-1 hover:text-primary"><CalendarClock className="h-3 w-3 shrink-0 text-muted-foreground" /><span className={cn("truncate", expiryClass, !expiry && "text-muted-foreground")}>{expiry?.text || translate("dashboardHostCard.noExpiry2")}</span></PlainButton>
              : expiry && <span title={planLine} className={cn("ml-auto truncate", expiryClass)}>{expiry.text}</span>}
          </div>
          <HostLines lines={lines} busy={linesBusy} onSetup={() => onSetupLines?.()} onConfigure={() => onNavigate(`/probe?line=${encodeURIComponent(isPanelHost(host) ? "panel" : host.hostId)}`)} onOpenProbes={() => onNavigate("/probe")} />
        </>
      ) : (
        <div className="mt-2 flex-1 rounded-lg bg-muted/50 p-2.5">
          <p className="text-body-sm font-medium">{reasonText(host.reason)}</p>
          <p className="mt-1 text-xs text-muted-foreground">{translate("dashboardHostCard.lastSampleCheckThe", { time: host.lastSampleAt ? formatTimestamp(host.lastSampleAt) : "—" })}</p>
          {canEdit && <PlainButton type="button" onClick={onEditPlan} className="mt-2 text-xs text-muted-foreground hover:text-primary">{price ? `${price} · ` : ""}{translate("dashboardHostCard.editExpiryPriceAnd")}</PlainButton>}
        </div>
      )}
    </article>
  );
}
