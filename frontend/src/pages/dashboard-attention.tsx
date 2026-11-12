import { useEffect, useMemo, useState } from "react";
import { Archive, ArrowUpDown, CalendarClock, CheckCircle2, ChevronRight, Lock, Radar, ShieldAlert } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { useV8Query } from "@/hooks/use-v8-query";
import { cn } from "@/lib/utils";
import { daysLeft, trafficPercent, type HostItem } from "./dashboard-host-card";
import { PlainButton } from "@/components/ui/plain-button";

export type AttentionSummary = { count: number; worst?: { title: string; path: string; tone: "danger" | "warning" } };
type Row = { key: string; tone: "danger" | "warning"; icon: typeof Radar; title: string; detail: string; path: string };

const VISIBLE_ROWS = 5;

/** A module this user may not read is left out; any other failure must show,
 * or a dead API would read as "all fine". */
const quiet = <T,>(promise: Promise<T>) => promise.catch((error: { status?: number }) => {
  if (error?.status === 403 || error?.status === 404) return undefined;
  throw error;
});

/** Things that need a look today, gathered from probes, certificates,
 * backups and the security center. Modules the user cannot read are simply
 * left out. */
export function DashboardAttention({ onNavigate, onSummary }: { onNavigate: (path: string) => void; onSummary?: (summary: AttentionSummary) => void }) {
  const { tx } = useI18n();
  const [showAll, setShowAll] = useState(false);
  const probes = useV8Query((signal) => quiet(v8Api.listProbeChecks({ signal })), [], { passSignal: true, dedupKey: "dashboard-probes" });
  const certs = useV8Query((signal) => quiet(v8Api.call<{ certs: Array<Record<string, unknown>> }>("GET", "/api/v8/site-ssl/certs", undefined, { signal })), [], { passSignal: true, dedupKey: "dashboard-certs" });
  const backups = useV8Query((signal) => quiet(v8Api.listBackupArtifacts({ signal })), [], { passSignal: true, dedupKey: "dashboard-backups" });
  const policies = useV8Query((signal) => quiet(v8Api.listBackupPolicies({ signal })), [], { passSignal: true, dedupKey: "dashboard-backup-policies" });
  const security = useV8Query((signal) => quiet(v8Api.getSecurityOverview({ signal })), [], { passSignal: true, dedupKey: "dashboard-security" });
  const monitoring = useV8Query((signal) => quiet(v8Api.getMonitoringOverview({ signal })), [], { passSignal: true, dedupKey: "dashboard-monitoring-overview" });

  const rows = useMemo<Row[]>(() => {
    const out: Row[] = [];
    for (const check of (probes.data?.checks || []) as Array<Record<string, unknown>>) {
      // Carrier lines show on the host cards; a bad night on one is not an outage.
      if (!check.enabled || check.inMaintenance || check.line) continue;
      if (check.state === "down") out.push({ key: `probe-${check.id}`, tone: "danger", icon: Radar, title: tx("拨测故障：{n}", "Probe down: {n}", { n: String(check.name) }), detail: String((check.spec as Record<string, unknown> | undefined)?.target || ""), path: "/probe" });
      else if (check.state === "slow") out.push({ key: `probe-${check.id}`, tone: "warning", icon: Radar, title: tx("响应变慢：{n}", "Slow: {n}", { n: String(check.name) }), detail: String((check.spec as Record<string, unknown> | undefined)?.target || ""), path: "/probe" });
    }
    for (const host of ((monitoring.data as { overview?: { hosts?: { items?: HostItem[] } } } | undefined)?.overview?.hosts?.items || [])) {
      const name = host.name || host.address;
      const days = host.plan?.expiresAt ? daysLeft(host.plan.expiresAt) : undefined;
      if (days !== undefined && days < 0) out.push({ key: `host-expiry-${host.hostId}`, tone: "danger", icon: CalendarClock, title: tx("服务器已过期：{n}", "Server expired: {n}", { n: name }), detail: tx("到期日 {d}", "Expired on {d}", { d: String(host.plan?.expiresAt) }), path: "/" });
      else if (days !== undefined && days <= 7) out.push({ key: `host-expiry-${host.hostId}`, tone: "warning", icon: CalendarClock, title: days === 0 ? tx("服务器今天到期：{n}", "Server expires today: {n}", { n: name }) : tx("服务器 {d} 天后到期：{n}", "Server expires in {d} days: {n}", { d: days, n: name }), detail: tx("到期日 {d}", "Expires on {d}", { d: String(host.plan?.expiresAt) }), path: "/" });
      const used = trafficPercent(host.plan, host.traffic);
      if (used !== undefined && used >= 90) out.push({ key: `host-traffic-${host.hostId}`, tone: used >= 100 ? "danger" : "warning", icon: ArrowUpDown, title: tx("{n} 本期流量已用 {p}%", "{n} has used {p}% of its traffic", { n: name, p: Math.round(used) }), detail: tx("超限后服务商可能限速或停机", "Past the limit a provider may throttle or suspend it"), path: "/" });
    }
    const now = Date.now();
    for (const cert of certs.data?.certs || []) {
      const notAfter = cert.notAfter ? new Date(String(cert.notAfter)).getTime() : 0;
      const days = notAfter ? Math.floor((notAfter - now) / 86_400_000) : undefined;
      if (cert.state === "failed" && !notAfter) out.push({ key: `cert-${cert.id}`, tone: "danger", icon: Lock, title: tx("证书申请失败：{d}", "Certificate failed: {d}", { d: String(cert.domain) }), detail: String(cert.lastError || ""), path: "/websites" });
      else if (days !== undefined && days < 0) out.push({ key: `cert-${cert.id}`, tone: "danger", icon: Lock, title: tx("证书已过期：{d}", "Certificate expired: {d}", { d: String(cert.domain) }), detail: tx("网站访问会出现安全警告", "Visitors see a security warning"), path: "/websites" });
      else if (days !== undefined && days <= 14) out.push({ key: `cert-${cert.id}`, tone: "warning", icon: Lock, title: tx("证书 {n} 天后到期：{d}", "Certificate expires in {n} days: {d}", { n: days, d: String(cert.domain) }), detail: cert.autoRenew ? tx("自动续期未成功：{e}", "Auto renewal has not succeeded: {e}", { e: String(cert.lastError || tx("等待重试", "retrying")) }) : tx("未开启自动续期，请更换证书", "No auto renewal; replace the certificate"), path: "/websites" });
      else if (cert.lastError && cert.state !== "issuing") out.push({ key: `cert-${cert.id}`, tone: "warning", icon: Lock, title: tx("证书续期出错：{d}", "Renewal problem: {d}", { d: String(cert.domain) }), detail: String(cert.lastError), path: "/websites" });
    }
    const since = now - 3 * 86_400_000;
    const failedBackups = (backups.data?.artifacts || []).filter((item) => item.state === "failed" && new Date(item.createdAt).getTime() > since);
    if (failedBackups.length) out.push({ key: "backups", tone: "danger", icon: Archive, title: tx("近 3 天有 {n} 次备份失败", "{n} backups failed in the last 3 days", { n: failedBackups.length }), detail: [...new Set(failedBackups.map((item) => item.name))].slice(0, 3).join("、"), path: "/backups" });
    // A policy that stopped producing backups fails nothing, so it needs its own check.
    for (const policy of ((policies.data as { policies?: Array<Record<string, unknown>> } | undefined)?.policies || [])) {
      if (!policy.enabled || policy.schedule === "manual") continue;
      const allowedDays = policy.schedule === "daily" ? 2 : 8;
      const succeeded = (backups.data?.artifacts || []).filter((item) => (item as { policyId?: string }).policyId === policy.id && item.state === "succeeded").map((item) => new Date(item.createdAt).getTime());
      const last = succeeded.length ? Math.max(...succeeded) : new Date(String(policy.createdAt)).getTime();
      if (last && now - last > allowedDays * 86_400_000) out.push({ key: `backup-policy-${policy.id}`, tone: "warning", icon: Archive, title: tx("备份策略「{n}」{d} 天没有成功的备份", "Backup policy {n}: no successful backup for {d} days", { n: String(policy.name), d: Math.floor((now - last) / 86_400_000) }), detail: tx("请到备份中心查看", "See the backup center"), path: "/backups" });
    }
    const overview = (security.data as { overview?: { open?: number; severity?: Record<string, number> } } | undefined)?.overview;
    const critical = (overview?.severity?.critical || 0) + (overview?.severity?.high || 0);
    if (critical > 0) out.push({ key: "security", tone: "danger", icon: ShieldAlert, title: tx("{n} 个高危安全事件待处理", "{n} high-risk security events open", { n: critical }), detail: tx("共 {n} 个未处理事件", "{n} open events in total", { n: overview?.open || critical }), path: "/security" });
    const unread = [
      probes.error && { name: tx("拨测", "probes"), path: "/probe" },
      certs.error && { name: tx("证书", "certificates"), path: "/websites" },
      (backups.error || policies.error) && { name: tx("备份", "backups"), path: "/backups" },
      security.error && { name: tx("安全中心", "security"), path: "/security" },
    ].filter(Boolean) as Array<{ name: string; path: string }>;
    if (unread.length) out.push({ key: "unread", tone: "warning", icon: ShieldAlert, title: tx("无法读取：{n}", "Could not read: {n}", { n: unread.map((item) => item.name).join(tx("、", ", ")) }), detail: tx("状态未知，不代表正常；刷新页面或查看对应模块", "State unknown, which does not mean fine; refresh or open the module"), path: unread[0].path });
    return out.sort((a, b) => (a.tone === b.tone ? 0 : a.tone === "danger" ? -1 : 1));
  }, [probes.data, probes.error, certs.data, certs.error, backups.data, backups.error, policies.data, policies.error, security.data, security.error, monitoring.data, tx]);

  const loading = probes.loading || certs.loading || backups.loading || policies.loading || security.loading;
  const first = rows[0];
  useEffect(() => {
    if (loading && !first) return;
    onSummary?.({ count: rows.length, worst: first && { title: first.title, path: first.path, tone: first.tone } });
  }, [rows.length, first?.title, first?.path, first?.tone, loading, onSummary]); // eslint-disable-line react-hooks/exhaustive-deps
  if (loading && !rows.length) return null;
  if (!rows.length) {
    return (
      <div className="flex items-center gap-2 rounded-2xl border border-success/30 bg-success/5 px-4 py-3 text-sm">
        <CheckCircle2 className="h-4 w-4 text-success" />
        {tx("没有需要处理的事项：服务器到期和流量、拨测、证书、备份和安全中心都正常。", "Nothing needs attention: server expiry and traffic, probes, certificates, backups and security are fine.")}
      </div>
    );
  }
  return (
    <section aria-label={tx("需要关注", "Needs attention")} className="min-w-0 rounded-2xl border border-border/70 bg-card p-4 shadow-elev1">
      <div className="mb-2 flex items-center gap-2"><h2 className="!text-base font-semibold">{tx("需要关注", "Needs attention")}</h2><span className="rounded-full bg-destructive/10 px-2 py-0.5 text-xs text-destructive">{rows.length}</span></div>
      <ul className="divide-y divide-border/60">
        {(showAll ? rows : rows.slice(0, VISIBLE_ROWS)).map((row) => {
          const Icon = row.icon;
          return (
            <li key={row.key}>
              <PlainButton type="button" onClick={() => onNavigate(row.path)} className="group flex w-full items-center gap-3 py-2.5 text-left">
                <span className={cn("grid h-8 w-8 shrink-0 place-items-center rounded-lg", row.tone === "danger" ? "bg-destructive/10 text-destructive" : "bg-warning/10 text-warning")}><Icon className="h-4 w-4" /></span>
                <span className="min-w-0 flex-1"><span className="block truncate text-sm font-medium group-hover:text-primary">{row.title}</span>{row.detail && <span className="block truncate text-xs text-muted-foreground">{row.detail}</span>}</span>
                <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground" />
              </PlainButton>
            </li>
          );
        })}
      </ul>
      {rows.length > VISIBLE_ROWS && <PlainButton type="button" className="pt-2 text-xs text-primary hover:underline" onClick={() => setShowAll((value) => !value)}>{showAll ? tx("收起", "Show fewer") : tx("还有 {n} 项", "{n} more", { n: rows.length - VISIBLE_ROWS })}</PlainButton>}
    </section>
  );
}
