// A host's overview tab: state, resources and quick links.
import { useEffect } from "react";
import { Activity, ChevronRight, HardDrive, Network } from "lucide-react";
import { v8Api, type V8Host } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { PlainButton } from "@/components/ui/plain-button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n, localize, listSep } from "@/i18n";
import "@/i18n/pages/usability-fixes";
import { formatBytes, formatRate, formatTimestamp } from "@/lib/formatters";
import { interfaceKind } from "@/lib/host-network";
import { type JsonRecord, record, stringValue } from "@/pages/host-workspace/shared";
import { HostClockCard } from "@/pages/host-workspace/host-clock";
import { HostAuditCard } from "@/pages/host-workspace/host-audit";
import { HostGuardCard } from "@/pages/host-workspace/host-guard";
import { isWindowsHost } from "@/pages/host-workspace/workspace-tabs";
import { displayKernel, preferredAddresses, systemDisk } from "@/pages/host-workspace/overview-facts";
import "@/i18n/pages/overview";
import "@/i18n/pages/windows-workbench";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-hosts";
import "@/i18n/pages/shared-dashboard";

type OverviewMetric = { available?: boolean; value?: number };

function finiteNumber(value: unknown) {
  const parsed = typeof value === "number" ? value : Number(value);
  return Number.isFinite(parsed) ? parsed : undefined;
}

function percentOf(used: unknown, total: unknown) {
  const usedValue = finiteNumber(used);
  const totalValue = finiteNumber(total);
  return usedValue !== undefined && totalValue && totalValue > 0 ? (usedValue / totalValue) * 100 : undefined;
}

function percentText(value: number | undefined) {
  return value === undefined ? "—" : `${value < 10 ? value.toFixed(1) : Math.round(value)}%`;
}

/** Host workbench overview. Usage comes from live monitoring (the same
 * samples as the dashboard); memory and disk fall back to the Agent's
 * byte counts so the gauges are never blank while a sample is pending. */
export function WorkspaceOverview({
  host,
  capabilities,
  onNavigate,
}: {
  host?: V8Host;
  capabilities?: JsonRecord;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const hostId = host?.id || "";
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
  const monitoring = useV8Query(
    (signal) => v8Api.getMonitoringOverview({ signal }),
    [],
    { passSignal: true, dedupKey: "dashboard-monitoring-overview", enabled: Boolean(hostId) },
  );
  useEffect(() => {
    if (!hostId) return;
    const timer = window.setInterval(() => monitoring.reload(), 15000);
    return () => window.clearInterval(timer);
  }, [hostId, monitoring.reload]);
  const system = record(record(capabilities).system);
  const agent = record(record(capabilities).agent);
  const memory = record(system.memory);
  const disks = Array.isArray(system.disks) ? (system.disks as JsonRecord[]) : [];
  const windows = isWindowsHost(system.os, host?.os);
  const rootDisk = systemDisk(disks, windows);
  const hostItems = (record(record(record(monitoring.data).overview).hosts).items as Array<{ hostId?: string; metrics?: Record<string, OverviewMetric>; detail?: JsonRecord }> | undefined) || [];
  const liveHost = hostItems.find((item) => item.hostId === hostId);
  const live = liveHost?.metrics || {};
  // The latest monitoring sample fills what the inventory has not reported yet.
  const detail = record(liveHost?.detail);
  const liveValue = (key: string) => (live[key]?.available ? finiteNumber(live[key]?.value) : undefined);

  const memoryTotal = memory.totalBytes ?? memory.total_bytes ?? memory.total ?? detail.memoryTotalBytes;
  const memoryUsed = memory.usedBytes ?? memory.used_bytes ?? memory.used ?? detail.memoryUsedBytes;
  const cpuUsage = liveValue("cpu") ?? finiteNumber(system.cpuUsage ?? system.cpuPercent);
  const memoryUsage = liveValue("memory") ?? finiteNumber(memory.usedPercent ?? memory.percent) ?? percentOf(memoryUsed, memoryTotal);
  const diskTotal = rootDisk ? rootDisk.totalBytes ?? rootDisk.total_bytes : detail.diskTotalBytes;
  const diskUsed = rootDisk ? rootDisk.usedBytes ?? rootDisk.used_bytes : detail.diskUsedBytes;
  const diskFree = rootDisk ? finiteNumber(rootDisk.freeBytes ?? rootDisk.free_bytes) : undefined;
  const diskMount = String(rootDisk?.mount || rootDisk?.mountpoint || detail.diskMount || (windows ? "C:" : "/"));
  const diskUsage = liveValue("disk") ?? finiteNumber(rootDisk?.usagePercent ?? rootDisk?.percent) ?? percentOf(diskUsed, diskTotal);
  const cores = /\((\d+) cores?\)/.exec(String(system.cpuModel || ""))?.[1] ?? (finiteNumber(detail.cpuCores) ? String(detail.cpuCores) : undefined);
  // Windows has no load average; the collector reports 0.
  const load = windows ? undefined : liveValue("load");
  const interfaces = Array.isArray(system.network) ? (system.network as JsonRecord[]).filter((item) => String(item.key || "").startsWith("interface:")) : [];
  // Physical NICs first, Docker bridges and virtual links last.
  const nicRank = (name: unknown) => ({ physical: 0, wireless: 1, other: 2, virtual: 3, docker: 4, loopback: 5 })[interfaceKind(String(name || ""))];
  const interfaceAddresses = interfaces
    .filter((item) => item.name !== "lo")
    .sort((left, right) => nicRank(left.name) - nicRank(right.name))
    .flatMap((item) => (Array.isArray(item.addresses) ? (item.addresses as string[]) : []));
  const addresses = preferredAddresses(interfaceAddresses, Array.isArray(system.ips) ? (system.ips as string[]) : []);
  const facts: Array<[string, unknown]> = [
    [t("hosts.hostname"), system.hostname || host?.name],
    [t("hosts.os"), [system.os, system.osVersion].filter(Boolean).join(" ") || host?.os],
    [t("hosts.kernel"), displayKernel(system.kernel, system.osVersion)],
    [t("hosts.architecture"), system.architecture],
    [t("core.cpu"), [String(system.cpuModel || system.cpu || "").replace(/\s*\(\d+ cores?\)/, ""), cores ?translate("overview.cores", { count: cores }) : ""].filter(Boolean).join(" · ")],
    [t("core.memory"), finiteNumber(memoryTotal) ? formatBytes(finiteNumber(memoryTotal)!) : undefined],
    [translate("overview.systemDisk"), finiteNumber(diskTotal) ? `${diskMount} · ${formatBytes(finiteNumber(diskTotal)!)}` : undefined],
    [t("hosts.lastHeartbeat"), agent.lastHeartbeat ? formatTimestamp(agent.lastHeartbeat) : undefined],
    ["IP", addresses.slice(0, 3).join(listSep()) || host?.address],
  ];
  return (
    <div className="space-y-4">
      <section className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <RingMetric
          label={t("dashboard.cpu")}
          value={percentText(cpuUsage)}
          detail={[cores ? translate("overview.cores", { count: cores }) : "", load !== undefined ? translate("overview.load", { value: load.toFixed(2) }) : ""].filter(Boolean).join(" · ")}
          color="stroke-primary"
        />
        <RingMetric
          label={t("dashboard.memory")}
          value={percentText(memoryUsage)}
          detail={finiteNumber(memoryUsed) !== undefined && finiteNumber(memoryTotal) ? `${formatBytes(finiteNumber(memoryUsed)!)} / ${formatBytes(finiteNumber(memoryTotal)!)}` : ""}
          color="stroke-info"
        />
        <RingMetric
          label={t("dashboard.disk")}
          value={percentText(diskUsage)}
          // The percentage is used ÷ (used + free), as df and the disk alerts
          // count it; the root-reserved blocks are in neither, so "used / total"
          // would not add up to it.
          detail={finiteNumber(diskUsed) !== undefined && diskFree !== undefined ? t("usabilityFixes.diskUsedFree", { used: formatBytes(finiteNumber(diskUsed)!), free: formatBytes(diskFree) }) : finiteNumber(diskUsed) !== undefined && finiteNumber(diskTotal) ? `${formatBytes(finiteNumber(diskUsed)!)} / ${formatBytes(finiteNumber(diskTotal)!)}` : ""}
          color="stroke-success"
        />
        <Metric
          icon={Network}
          label={t("core.network")}
          value={liveValue("networkReceive") !== undefined || liveValue("networkTransmit") !== undefined ? `↓ ${formatRate(liveValue("networkReceive"))}  ↑ ${formatRate(liveValue("networkTransmit"))}` : interfaces.length ? translate("overview.interfaces", { count: interfaces.length }) : "—"}
        />
      </section>
      <Card>
        <CardHeader>
          <CardTitle>{translate("overview.hostDetails")}</CardTitle>
        </CardHeader>
        <CardContent>
          <dl className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {facts.map(([label, value]) => (
              <div key={label} className="rounded-xl border border-border/70 bg-muted/30 p-3 transition-colors hover:bg-accent/40">
                <dt className="text-xs font-medium text-muted-foreground">{label}</dt>
                <dd className="mt-1 truncate text-sm font-semibold" title={stringValue(value)}>
                  {stringValue(value || null)}
                </dd>
              </div>
            ))}
          </dl>
          <div className="mt-3 border-t pt-3">
            <Button
              variant="ghost"
              onClick={() => onNavigate(`/monitor?hostId=${encodeURIComponent(host?.id || "")}`)}
            >
              {t("core.viewDetailedMonitoring")}
              <ChevronRight className="h-4 w-4" />
            </Button>
          </div>
        </CardContent>
      </Card>
      {(windows || disks.length > 1) && disks.length > 0 && (
        <Card>
          <CardHeader className="flex flex-row items-center justify-between gap-2 pb-2">
            <CardTitle className="flex items-center gap-2 text-base">
              <HardDrive className="h-4 w-4 text-primary" />
              {windows ? t("winWb.overviewWinDrives") : t("winWb.overviewLinuxDisks")}
            </CardTitle>
            {hostId && (
              <Button size="sm" variant="ghost" onClick={() => onNavigate(`/hosts/${encodeURIComponent(hostId)}/storage`)}>
                {t("winWb.overviewDiskStorage")}
                <ChevronRight className="h-4 w-4" />
              </Button>
            )}
          </CardHeader>
          <CardContent>
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              {disks.map((d, idx) => {
                const mount = String(d.mount || d.mountpoint || d.device || `#${idx + 1}`);
                const total = finiteNumber(d.totalBytes ?? d.total_bytes);
                const used = finiteNumber(d.usedBytes ?? d.used_bytes);
                const free = finiteNumber(d.freeBytes ?? d.free_bytes);
                const pct = finiteNumber(d.usagePercent ?? d.percent) ?? percentOf(used, total) ?? 0;
                const fs = String(d.fstype || d.filesystem || "");
                const targetPath = windows && /^[A-Za-z]:$/.test(mount) ? `${mount}\\` : mount;
                return (
                  <PlainButton
                    key={`${mount}-${idx}`}
                    type="button"
                    onClick={() => hostId && onNavigate(`/hosts/${encodeURIComponent(hostId)}/files?path=${encodeURIComponent(targetPath)}`)}
                    className="rounded-xl border border-border/70 bg-muted/30 p-3 text-left transition-colors hover:border-primary/40 hover:bg-accent/40"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-mono text-sm font-semibold">{mount}</span>
                      <span className={`text-xs font-semibold tabular-nums ${pct >= 90 ? "text-destructive" : pct >= 75 ? "text-warning" : "text-muted-foreground"}`}>{Math.round(pct)}%</span>
                    </div>
                    <div className="mt-2 h-1.5 w-full overflow-hidden rounded-full bg-muted">
                      <div className={`h-full rounded-full ${pct >= 90 ? "bg-destructive" : pct >= 75 ? "bg-warning" : "bg-primary"}`} style={{ width: `${Math.max(2, Math.min(100, Math.round(pct)))}%` }} />
                    </div>
                    <div className="mt-2 flex items-center justify-between gap-2 text-micro text-muted-foreground tabular-nums">
                      <span>{used !== undefined && total ? `${formatBytes(used)} / ${formatBytes(total)}` : total ? formatBytes(total) : "—"}</span>
                      <span>{free !== undefined ? `${t("winWb.overviewFree")} ${formatBytes(free)}` : fs}</span>
                    </div>
                  </PlainButton>
                );
              })}
            </div>
          </CardContent>
        </Card>
      )}
      {hostId && <HostAuditCard hostId={hostId} isAdmin={isAdmin} />}
      {hostId && !windows && <HostGuardCard hostId={hostId} canEdit={isAdmin} />}
      {isAdmin && hostId && !windows && <HostClockCard hostId={hostId} />}
    </div>
  );
}

/** Circular usage gauge; switches to warning/danger colour at 75%/90%. */
function RingMetric({ label, value, detail, color }: { label: string; value: string; detail?: string; color: string }) {
  const match = /(-?\d+(?:\.\d+)?)\s*%/.exec(value);
  const percent = match ? Math.max(0, Math.min(100, Number(match[1]))) : undefined;
  const circumference = 2 * Math.PI * 30;
  const stroke = percent === undefined ? "stroke-muted-foreground/30" : percent >= 90 ? "stroke-destructive" : percent >= 75 ? "stroke-warning" : color;
  return (
    <Card className="flex items-center gap-4 p-4">
      <svg width="76" height="76" viewBox="0 0 76 76" role="img" aria-label={`${label} ${percent === undefined ? translate("overview.unknown") : `${percent}%`}`} className="shrink-0">
        <circle cx="38" cy="38" r="30" fill="none" className="stroke-muted" strokeWidth="8" />
        <circle cx="38" cy="38" r="30" fill="none" className={`${stroke} transition-[stroke-dasharray] duration-700`} strokeWidth="8" strokeLinecap="round" strokeDasharray={`${((percent ?? 0) / 100) * circumference} ${circumference}`} transform="rotate(-90 38 38)" />
        <text x="38" y="43" textAnchor="middle" className="num fill-foreground" fontSize="15" fontWeight="600">{percent === undefined ? "—" : `${percent < 10 ? percent.toFixed(1) : Math.round(percent)}%`}</text>
      </svg>
      <div className="min-w-0">
        <p className="whitespace-nowrap text-sm font-semibold">{label}</p>
        {detail && <p className="num mt-1 truncate text-xs text-muted-foreground" title={detail}>{detail}</p>}
      </div>
    </Card>
  );
}

function Metric({
  icon: Icon,
  label,
  value,
}: {
  icon: typeof Activity;
  label: string;
  value: string;
}) {
  // Percent-like values (e.g. "42.5%" or "1.5% (4 cores)") get a usage bar.
  const percentMatch = /(-?\d+(?:\.\d+)?)\s*%/.exec(value);
  const percent = percentMatch ? Math.max(0, Math.min(100, Number(percentMatch[1]))) : undefined;
  const tone = percent === undefined ? "" : percent >= 90 ? "bg-destructive" : percent >= 70 ? "bg-warning" : "bg-success";
  return (
    <Card className="group overflow-hidden hover:shadow-elev3">
      <CardContent className="p-4">
        <div className="flex min-w-0 items-center gap-2.5">
          <span className="grid h-8 w-8 shrink-0 place-items-center rounded-lg bg-accent text-accent-foreground ring-1 ring-primary/10 transition-transform duration-200 group-hover:scale-105">
            <Icon className="h-4 w-4" />
          </span>
          <p className="min-w-0 truncate text-xs font-medium text-muted-foreground" title={label}>{label}</p>
        </div>
        <p className="mt-3 break-words text-lg font-semibold leading-tight tabular-nums tracking-tight" title={value}>{value}</p>
        {percent !== undefined && <div className="mt-2.5 h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden="true"><div className={`h-full rounded-full transition-[width] duration-500 ${tone}`} style={{ width: `${percent}%` }} /></div>}
      </CardContent>
    </Card>
  );
}
