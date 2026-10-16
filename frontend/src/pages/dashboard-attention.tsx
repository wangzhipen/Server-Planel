import { useEffect, useMemo } from "react";
import { Archive, CheckCircle2, ChevronRight, Lock, Radar, ShieldAlert } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { useV8Query } from "@/hooks/use-v8-query";
import { cn } from "@/lib/utils";

type Row = { key: string; tone: "danger" | "warning"; icon: typeof Radar; title: string; detail: string; path: string };

const quiet = <T,>(promise: Promise<T>) => promise.catch(() => undefined);

/** Things that need a look today, gathered from probes, certificates,
 * backups and the security center. Modules the user cannot read are simply
 * left out. */
export function DashboardAttention({ onNavigate, onCount }: { onNavigate: (path: string) => void; onCount?: (count: number) => void }) {
  const { tx } = useI18n();
  const probes = useV8Query((signal) => quiet(v8Api.listProbeChecks({ signal })), [], { passSignal: true, dedupKey: "dashboard-probes" });
  const certs = useV8Query((signal) => quiet(v8Api.call<{ certs: Array<Record<string, unknown>> }>("GET", "/api/v8/site-ssl/certs", undefined, { signal })), [], { passSignal: true, dedupKey: "dashboard-certs" });
  const backups = useV8Query((signal) => quiet(v8Api.listBackupArtifacts({ signal })), [], { passSignal: true, dedupKey: "dashboard-backups" });
  const security = useV8Query((signal) => quiet(v8Api.getSecurityOverview({ signal })), [], { passSignal: true, dedupKey: "dashboard-security" });

  const rows = useMemo<Row[]>(() => {
    const out: Row[] = [];
    for (const check of (probes.data?.checks || []) as Array<Record<string, unknown>>) {
      if (!check.enabled || check.inMaintenance) continue;
      if (check.state === "down") out.push({ key: `probe-${check.id}`, tone: "danger", icon: Radar, title: tx("拨测故障：{n}", "Probe down: {n}", { n: String(check.name) }), detail: String((check.spec as Record<string, unknown> | undefined)?.target || ""), path: "/probe" });
      else if (check.state === "slow") out.push({ key: `probe-${check.id}`, tone: "warning", icon: Radar, title: tx("响应变慢：{n}", "Slow: {n}", { n: String(check.name) }), detail: String((check.spec as Record<string, unknown> | undefined)?.target || ""), path: "/probe" });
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
    if (failedBackups.length) out.push({ key: "backups", tone: "danger", icon: Archive, title: tx("近 3 天有 {n} 次备份失败", "{n} backups failed in the last 3 days", { n: failedBackups.length }), detail: failedBackups.slice(0, 3).map((item) => item.name).join("、"), path: "/backups" });
    const overview = (security.data as { overview?: { open?: number; severity?: Record<string, number> } } | undefined)?.overview;
    const critical = (overview?.severity?.critical || 0) + (overview?.severity?.high || 0);
    if (critical > 0) out.push({ key: "security", tone: "danger", icon: ShieldAlert, title: tx("{n} 个高危安全事件待处理", "{n} high-risk security events open", { n: critical }), detail: tx("共 {n} 个未处理事件", "{n} open events in total", { n: overview?.open || critical }), path: "/security" });
    return out.sort((a, b) => (a.tone === b.tone ? 0 : a.tone === "danger" ? -1 : 1));
  }, [probes.data, certs.data, backups.data, security.data, tx]);

  useEffect(() => { onCount?.(rows.length); }, [rows.length, onCount]);
  const loading = probes.loading || certs.loading || backups.loading || security.loading;
  if (loading && !rows.length) return null;
  if (!rows.length) {
    return (
      <div className="flex items-center gap-2 rounded-2xl border border-success/30 bg-success/5 px-4 py-3 text-sm">
        <CheckCircle2 className="h-4 w-4 text-success" />
        {tx("没有需要处理的事项：拨测、证书、备份和安全中心都正常。", "Nothing needs attention: probes, certificates, backups and security are fine.")}
      </div>
    );
  }
  return (
    <section aria-label={tx("需要关注", "Needs attention")} className="rounded-2xl border border-border/70 bg-card p-5 shadow-elev1">
      <div className="mb-2 flex items-center gap-2"><h2 className="!text-base font-semibold">{tx("需要关注", "Needs attention")}</h2><span className="rounded-full bg-destructive/10 px-2 py-0.5 text-xs text-destructive">{rows.length}</span></div>
      <ul className="divide-y divide-border/60">
        {rows.slice(0, 8).map((row) => {
          const Icon = row.icon;
          return (
            <li key={row.key}>
              <button type="button" onClick={() => onNavigate(row.path)} className="group flex w-full items-center gap-3 py-2.5 text-left">
                <span className={cn("grid h-8 w-8 shrink-0 place-items-center rounded-lg", row.tone === "danger" ? "bg-destructive/10 text-destructive" : "bg-warning/10 text-warning")}><Icon className="h-4 w-4" /></span>
                <span className="min-w-0 flex-1"><span className="block truncate text-sm font-medium group-hover:text-primary">{row.title}</span>{row.detail && <span className="block truncate text-xs text-muted-foreground">{row.detail}</span>}</span>
                <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground" />
              </button>
            </li>
          );
        })}
      </ul>
      {rows.length > 8 && <p className="pt-2 text-xs text-muted-foreground">{tx("还有 {n} 项未显示", "{n} more not shown", { n: rows.length - 8 })}</p>}
    </section>
  );
}
