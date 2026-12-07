import { Activity, DatabaseBackup, ShieldCheck, LockKeyhole } from "lucide-react";
import "@/i18n/pages/overview-trend";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/inspection-fixes";
import "@/i18n/pages/dashboard-metrics";

/* The overview's key numbers (administrators): site availability, backups,
   the certificate that expires first, the security score, and the health
   score of the last 30 days. */

export type ScorePoint = { date: string; score: number };
export type Metrics = {
  availability?: { checks: number; percent24h: number; percent7d: number };
  backups?: { policies: number; behind: string[]; unverified?: string[] };
  certificate?: { domain: string; hostId?: string; days: number; failed?: boolean };
  certificates: number;
  security?: { score: number; open: number; serious: number };
  history: ScorePoint[];
};

/** The health trend drawn to fit its own range (a few points of change
 * should show), as a line, the area under it and the last point. */
export function scoreTrend(history: ScorePoint[], width: number, height: number, pad = 3) {
  if (history.length < 2) return null;
  const scores = history.map((point) => Math.max(0, Math.min(100, point.score)));
  let low = Math.min(...scores), high = Math.max(...scores);
  if (high - low < 10) { const middle = (high + low) / 2; low = middle - 5; high = middle + 5; }
  low = Math.max(0, low - 2); high = Math.min(100, high + 2);
  const step = width / (history.length - 1);
  const y = (score: number) => pad + (1 - (score - low) / (high - low || 1)) * (height - 2 * pad);
  const points = scores.map((score, index) => [index * step, y(score)] as const);
  const line = points.map(([x, py]) => `${x.toFixed(1)},${py.toFixed(1)}`).join(" ");
  return { line, area: `0,${height} ${line} ${width},${height}`, last: points[points.length - 1], low: Math.round(Math.min(...scores)), high: Math.round(Math.max(...scores)) };
}

export function tone(value: "good" | "warn" | "bad" | "none") {
  return { good: "text-success", warn: "text-warning", bad: "text-destructive", none: "text-muted-foreground" }[value];
}

export function DashboardMetrics({ isAdmin, onNavigate }: { isAdmin: boolean; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const query = useV8Query<{ metrics?: Metrics }>((signal) => v8Api.call("GET", "/api/v8/aiops/metrics", undefined, { signal }), [], { passSignal: true, enabled: isAdmin, staleWhileRevalidate: true, dedupKey: "aiops-metrics" });
  const metrics = query.data?.metrics;
  if (!isAdmin || !metrics) return null;
  const availability = metrics.availability;
  const backups = metrics.backups;
  const cert = metrics.certificate;
  const security = metrics.security;
  const tiles = [
    {
      key: "availability", icon: Activity, label: t("dashboardMetrics.siteAvailability24h"), path: "/probe",
      value: availability ? `${availability.percent24h.toFixed(2)}%` : "—",
      detail: availability ? t("dashboardMetrics.checks7d", { n: availability.checks, p: availability.percent7d.toFixed(2) }) : t("dashboardMetrics.noProbeChecksYet"),
      tone: !availability ? "none" : availability.percent24h >= 99.9 ? "good" : availability.percent24h >= 99 ? "warn" : "bad",
    },
    {
      key: "backups", icon: DatabaseBackup, label: t("dashboardMetrics.backups"), path: "/backups",
      value: backups ? (backups.policies ? `${backups.policies - backups.behind.length}/${backups.policies}` : "0") : "—",
      detail: !backups ? t("dashboardMetrics.unavailable") : !backups.policies ? t("dashboardMetrics.noBackupPolicyYet") : backups.behind.length ? t("dashboardMetrics.behind", { names: backups.behind.slice(0, 3).join(listSep()) }) : backups.unverified?.length ? t("inspectionFixes.backupUnverified", { names: backups.unverified.slice(0, 3).join(listSep()) }) : t("dashboardMetrics.allOnSchedule"),
      tone: !backups ? "none" : !backups.policies ? "warn" : backups.behind.length ? "bad" : backups.unverified?.length ? "warn" : "good",
    },
    {
      key: "certificate", icon: LockKeyhole, label: t("dashboardMetrics.nextCertificateExpiry"), path: "/websites",
      value: !cert ? "—" : cert.failed ? t("dashboardMetrics.failed") : cert.days < 0 ? t("dashboardMetrics.expired") : t("dashboardMetrics.days", { d: Math.floor(cert.days) }),
      detail: cert ? cert.domain : metrics.certificates ? "" : t("dashboardMetrics.noCertificatesYet"),
      tone: !cert ? "none" : cert.failed || cert.days < 7 ? "bad" : cert.days < 30 ? "warn" : "good",
    },
    {
      key: "security", icon: ShieldCheck, label: t("dashboardMetrics.securityScore"), path: "/security",
      value: security ? String(security.score) : "—",
      detail: !security ? t("dashboardMetrics.unavailable") : security.open ? t("dashboardMetrics.openSerious", { n: security.open, h: security.serious }) : t("dashboardMetrics.nothingOpen"),
      tone: !security ? "none" : security.serious ? "bad" : security.score < 80 ? "warn" : "good",
    },
  ] as const;
  const history = metrics.history || [];
  return (
    <section aria-label={t("dashboardMetrics.keyNumbers")} className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(min(100%,180px),1fr))]">
      {tiles.map((tile) => (
        <PlainButton key={tile.key} type="button" onClick={() => onNavigate(tile.path)} className="min-w-0 rounded-xl border bg-card px-3.5 py-2.5 text-left shadow-elev1 transition-colors hover:border-primary/40">
          <span className="flex items-center gap-1.5 text-xs text-muted-foreground"><tile.icon className="h-3.5 w-3.5" />{tile.label}</span>
          <span className={cn("num mt-0.5 block text-lg font-semibold", tone(tile.tone))}>{tile.value}</span>
          <span className="block truncate text-xs text-muted-foreground" title={tile.detail}>{tile.detail || " "}</span>
        </PlainButton>
      ))}
      <HealthTrend history={history} />
    </section>
  );
}

/** The health score over the last days: the latest score, the change since
 * the first day, and a line scaled to its own range. */
function HealthTrend({ history }: { history: ScorePoint[] }) {
  const { t } = useI18n();
  const trend = scoreTrend(history, 160, 40);
  const latest = history[history.length - 1];
  const first = history[0];
  const change = latest && first ? latest.score - first.score : 0;
  const color = !latest ? "text-muted-foreground" : latest.score >= 80 ? "text-success" : latest.score >= 60 ? "text-warning" : "text-destructive";
  const day = (date?: string) => (date || "").slice(5, 10);
  return (
    <div className="min-w-0 rounded-xl border bg-card px-3.5 py-2.5 shadow-elev1">
      <span className="flex items-center justify-between gap-2 text-xs text-muted-foreground"><span className="truncate">{t("overviewTrend.title", { n: history.length })}</span>
        {trend && change !== 0 && <span className={cn("shrink-0 rounded px-1 tabular-nums", change > 0 ? "bg-success/10 text-success" : "bg-destructive/10 text-destructive")}>{change > 0 ? "↑" : "↓"}{Math.abs(change)}</span>}</span>
      {trend && latest ? (
        <div className="mt-0.5 flex items-end gap-2.5">
          <span className={cn("num shrink-0 text-lg font-semibold leading-tight", color)}>{latest.score}</span>
          <div className={cn("relative min-w-0 flex-1", color)} title={t("overviewTrend.lowHigh", { a: trend.low, b: trend.high })}>
            <svg viewBox="0 0 160 40" preserveAspectRatio="none" className={cn("block h-9 w-full overflow-visible", color)} role="img" aria-label={t("overviewTrend.range", { a: first.score, b: latest.score })}>
              <defs><linearGradient id="health-trend-fill" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stopColor="currentColor" stopOpacity="0.28" /><stop offset="1" stopColor="currentColor" stopOpacity="0" /></linearGradient></defs>
              <polygon points={trend.area} fill="url(#health-trend-fill)" />
              <polyline points={trend.line} fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
            </svg>
            {/* The last point, kept round however wide the line is stretched. */}
            <span className="pointer-events-none absolute h-1.5 w-1.5 -translate-x-1/2 -translate-y-1/2 rounded-full bg-current ring-2 ring-card" style={{ left: `${(trend.last[0] / 160) * 100}%`, top: `${(trend.last[1] / 40) * 2.25}rem` }} />
            <span className="mt-0.5 flex justify-between gap-1 whitespace-nowrap text-micro text-muted-foreground tabular-nums"><span>{day(first.date)}</span><span>{t("overviewTrend.today")}</span></span>
          </div>
        </div>
      ) : <span className="mt-1 block text-xs text-muted-foreground">{t("overviewTrend.waiting")}</span>}
    </div>
  );
}
