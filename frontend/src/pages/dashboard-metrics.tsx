import { Activity, DatabaseBackup, ShieldCheck, LockKeyhole } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";

/* The overview's key numbers (administrators): site availability, backups,
   the certificate that expires first, the security score, and the health
   score of the last 30 days. */

export type ScorePoint = { date: string; score: number };
export type Metrics = {
  availability?: { checks: number; percent24h: number; percent7d: number };
  backups?: { policies: number; behind: string[] };
  certificate?: { domain: string; hostId?: string; days: number; failed?: boolean };
  certificates: number;
  security?: { score: number; open: number; serious: number };
  history: ScorePoint[];
};

/** Points of a sparkline in a width × height box; scores are 0–100. */
export function sparkPoints(history: ScorePoint[], width: number, height: number) {
  if (history.length < 2) return "";
  const step = width / (history.length - 1);
  return history.map((point, index) => `${(index * step).toFixed(1)},${(height - (Math.max(0, Math.min(100, point.score)) / 100) * height).toFixed(1)}`).join(" ");
}

export function tone(value: "good" | "warn" | "bad" | "none") {
  return { good: "text-success", warn: "text-warning", bad: "text-destructive", none: "text-muted-foreground" }[value];
}

export function DashboardMetrics({ isAdmin, onNavigate }: { isAdmin: boolean; onNavigate: (path: string) => void }) {
  const { tx } = useI18n();
  const query = useV8Query<{ metrics?: Metrics }>((signal) => v8Api.call("GET", "/api/v8/aiops/metrics", undefined, { signal }), [], { passSignal: true, enabled: isAdmin, staleWhileRevalidate: true, dedupKey: "aiops-metrics" });
  const metrics = query.data?.metrics;
  if (!isAdmin || !metrics) return null;
  const availability = metrics.availability;
  const backups = metrics.backups;
  const cert = metrics.certificate;
  const security = metrics.security;
  const tiles = [
    {
      key: "availability", icon: Activity, label: tx("网站可用率（24 小时）", "Site availability (24h)"), path: "/probe",
      value: availability ? `${availability.percent24h.toFixed(2)}%` : "—",
      detail: availability ? tx("{n} 个拨测 · 7 天 {p}%", "{n} checks · 7d {p}%", { n: availability.checks, p: availability.percent7d.toFixed(2) }) : tx("还没有拨测", "No probe checks yet"),
      tone: !availability ? "none" : availability.percent24h >= 99.9 ? "good" : availability.percent24h >= 99 ? "warn" : "bad",
    },
    {
      key: "backups", icon: DatabaseBackup, label: tx("备份", "Backups"), path: "/backups",
      value: backups ? (backups.policies ? `${backups.policies - backups.behind.length}/${backups.policies}` : "0") : "—",
      detail: !backups ? tx("无法读取", "Unavailable") : !backups.policies ? tx("还没有备份策略", "No backup policy yet") : backups.behind.length ? tx("超期或未成功：{names}", "Behind: {names}", { names: backups.behind.slice(0, 3).join("、") }) : tx("全部按计划完成", "All on schedule"),
      tone: !backups ? "none" : !backups.policies ? "warn" : backups.behind.length ? "bad" : "good",
    },
    {
      key: "certificate", icon: LockKeyhole, label: tx("最近到期的证书", "Next certificate expiry"), path: "/websites",
      value: !cert ? "—" : cert.failed ? tx("签发失败", "Failed") : cert.days < 0 ? tx("已过期", "Expired") : tx("{d} 天", "{d} days", { d: Math.floor(cert.days) }),
      detail: cert ? cert.domain : metrics.certificates ? "" : tx("还没有证书", "No certificates yet"),
      tone: !cert ? "none" : cert.failed || cert.days < 7 ? "bad" : cert.days < 30 ? "warn" : "good",
    },
    {
      key: "security", icon: ShieldCheck, label: tx("安全评分", "Security score"), path: "/security",
      value: security ? String(security.score) : "—",
      detail: !security ? tx("无法读取", "Unavailable") : security.open ? tx("待处理 {n} 个，高危 {h} 个", "{n} open, {h} serious", { n: security.open, h: security.serious }) : tx("没有待处理问题", "Nothing open"),
      tone: !security ? "none" : security.serious ? "bad" : security.score < 80 ? "warn" : "good",
    },
  ] as const;
  const history = metrics.history || [];
  const latest = history[history.length - 1];
  const first = history[0];
  return (
    <section aria-label={tx("关键指标", "Key numbers")} className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(min(100%,180px),1fr))]">
      {tiles.map((tile) => (
        <PlainButton key={tile.key} type="button" onClick={() => onNavigate(tile.path)} className="min-w-0 rounded-xl border bg-card px-3.5 py-2.5 text-left shadow-elev1 transition-colors hover:border-primary/40">
          <span className="flex items-center gap-1.5 text-xs text-muted-foreground"><tile.icon className="h-3.5 w-3.5" />{tile.label}</span>
          <span className={cn("num mt-0.5 block text-lg font-semibold", tone(tile.tone))}>{tile.value}</span>
          <span className="block truncate text-xs text-muted-foreground" title={tile.detail}>{tile.detail || " "}</span>
        </PlainButton>
      ))}
      <div className="min-w-0 rounded-xl border bg-card px-3.5 py-2.5 shadow-elev1">
        <span className="block text-xs text-muted-foreground">{tx("健康分趋势（{n} 天）", "Health score ({n} days)", { n: history.length })}</span>
        {history.length >= 2 ? (
          <>
            <svg viewBox="0 0 120 32" preserveAspectRatio="none" className="mt-1 h-8 w-full text-primary" role="img" aria-label={tx("从 {a} 到 {b}", "From {a} to {b}", { a: first.score, b: latest.score })}>
              <polyline points={sparkPoints(history, 120, 32)} fill="none" stroke="currentColor" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
            </svg>
            <span className="block text-xs text-muted-foreground">{tx("今天 {s} 分", "{s} today", { s: latest.score })}{latest.score !== first.score ? ` · ${latest.score > first.score ? "↑" : "↓"}${Math.abs(latest.score - first.score)}` : ""}</span>
          </>
        ) : <span className="mt-1 block text-xs text-muted-foreground">{tx("每小时记录一次，明天起显示趋势", "Recorded hourly; the trend shows from tomorrow")}</span>}
      </div>
    </section>
  );
}
