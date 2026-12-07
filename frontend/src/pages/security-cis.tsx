import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useEffect, useMemo, useRef, useState } from "react";
import { ErrorNotice } from "@/components/error-notice";
import { SkeletonRows } from "@/components/ui/states";
import { Check, HelpCircle, Loader2, Play, Printer, RefreshCw, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { printElement } from "@/lib/print";
import "@/i18n/pages/security-cis";

/* CIS gap report: the panel's stored checks of each Linux host mapped to
   CIS Benchmark recommendations, with what is missing and where to fix it. */

export type CISStatus = "pass" | "fail" | "unknown";
export type CISControl = { id: string; chapter: string; title: string; want: string; fix: string; extra: boolean; severity: string };
export type CISResult = { id: string; status: CISStatus; current?: string };
export type CISHost = { hostId: string; name: string; pass: number; fail: number; unknown: number; percent: number; checkedAt?: string; results: CISResult[] };
export type CISReport = { generatedAt: string; controls: CISControl[]; hosts: CISHost[]; skipped: string[]; pass: number; fail: number; unknown: number };

export function readCIS(value: unknown): CISReport | null {
  const report = value && typeof value === "object" ? (value as { report?: CISReport }).report : undefined;
  if (!report || !Array.isArray(report.controls) || !Array.isArray(report.hosts)) return null;
  return { ...report, skipped: report.skipped || [] };
}

/** Failed controls, most severe first, each with the hosts that miss it. */
export function gaps(report: CISReport) {
  const rank: Record<string, number> = { critical: 0, high: 1, medium: 2, low: 3, info: 4 };
  return report.controls
    .map((control) => ({ control, hosts: report.hosts.flatMap((host) => { const result = host.results.find((item) => item.id === control.id); return result?.status === "fail" ? [{ host, current: result.current || "" }] : []; }) }))
    .filter((row) => row.hosts.length)
    .sort((a, b) => (rank[a.control.severity] ?? 5) - (rank[b.control.severity] ?? 5) || b.hosts.length - a.hosts.length);
}

/** Batch checks that fill in a host's unknown controls. */
export function missingChecks(report: CISReport) {
  const byFix: Record<string, string> = { hardening: "hardening", ssh: "ssh", keys: "ssh", firewall: "firewall", fail2ban: "fail2ban-refresh", vuln: "vuln" };
  const out: Record<string, string[]> = {};
  for (const host of report.hosts) {
    for (const result of host.results) {
      const action = result.status === "unknown" ? byFix[report.controls.find((control) => control.id === result.id)?.fix || ""] : undefined;
      if (action && !(out[action] || []).includes(host.hostId)) out[action] = [...(out[action] || []), host.hostId];
    }
  }
  return out;
}

const english: Record<string, [string, string]> = {
  aslr: ["Address space layout randomisation is on", "kernel.randomize_va_space = 2"],
  core_dumps: ["Core dumps of privileged programs are restricted", "fs.suid_dumpable = 0"],
  integrity: ["File integrity checking is in place", "An integrity baseline exists"],
  updates: ["All security updates are installed", "No security update pending"],
  source_route: ["Source-routed packets are refused", "net.ipv4.conf.all.accept_source_route = 0"],
  redirects: ["ICMP redirects are not accepted", "accept_redirects = 0 (IPv4 all and default, IPv6)"],
  send_redirects: ["ICMP redirects are not sent", "net.ipv4.conf.all.send_redirects = 0"],
  log_martians: ["Suspicious packets are logged", "net.ipv4.conf.all.log_martians = 1"],
  icmp_broadcasts: ["Broadcast ICMP requests are ignored", "net.ipv4.icmp_echo_ignore_broadcasts = 1"],
  bogus_icmp: ["Bogus ICMP responses are ignored", "net.ipv4.icmp_ignore_bogus_error_responses = 1"],
  syncookies: ["TCP SYN cookies are on", "net.ipv4.tcp_syncookies = 1"],
  firewall: ["A firewall denies other incoming traffic", "A firewall with incoming denied by default"],
  cron_perms: ["Cron configuration is root-only", "/etc/crontab and /etc/cron.d without group or other access"],
  sshd_config_perms: ["The SSH configuration is root-only", "/etc/ssh/sshd_config without group or other access"],
  ssh_root: ["root cannot log in over SSH with a password", "PermitRootLogin is not yes"],
  ssh_empty: ["SSH refuses empty passwords", "PermitEmptyPasswords no"],
  ssh_maxauthtries: ["SSH limits authentication attempts", "MaxAuthTries ≤ 4"],
  ssh_x11: ["SSH X11 forwarding is off", "X11Forwarding no"],
  ssh_loglevel: ["SSH logs enough to audit", "LogLevel INFO or VERBOSE"],
  ssh_grace: ["The SSH login grace time is short", "LoginGraceTime ≤ 60 seconds"],
  ssh_idle: ["SSH has an idle timeout", "ClientAliveInterval above 0"],
  sudoers_perms: ["The sudo configuration is root-readable only", "/etc/sudoers without other access"],
  brute_force: ["Brute-force protection (fail2ban running)", "fail2ban installed and running"],
  ssh_weak_keys: ["No weak SSH keys", "No DSA keys or RSA keys under 2048 bits"],
  passwd_perms: ["Only root can change /etc/passwd", "No group or other write access"],
  shadow_perms: ["Others cannot read /etc/shadow or /etc/gshadow", "No other access"],
};

export function CISGapPanel({ onOpenTab, onOpenHost }: { onOpenTab: (tab: "policies" | "keys") => void; onOpenHost: (hostId: string) => void }) {
  const { tx, t, language } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const refreshTimerRef = useRef<number | null>(null);
  useEffect(() => () => { if (refreshTimerRef.current !== null) window.clearTimeout(refreshTimerRef.current); }, []);
  const query = useV8Query((signal) => v8Api.call<unknown>("GET", "/api/v8/security/cis", undefined, { signal }).then(readCIS), [], { passSignal: true, refresh: tick, dedupKey: "security-cis" });
  const report = query.data;
  const en = language === "en-US";
  const title = (control: CISControl) => (en ? english[control.id]?.[0] : "") || control.title;
  const want = (control: CISControl) => (en ? english[control.id]?.[1] : "") || control.want;
  const chapters: Record<string, [string, string]> = { "1": ["1 初始设置", "1 Initial setup"], "3": ["3 网络配置", "3 Network configuration"], "5": ["5 访问、认证与授权", "5 Access, authentication and authorisation"], "6": ["6 系统维护", "6 System maintenance"] };
  const gapRows = useMemo(() => (report ? gaps(report) : []), [report]);
  const pending = useMemo(() => (report ? missingChecks(report) : {}), [report]);
  const pendingCount = Object.keys(pending).length;
  const fixTarget = (control: CISControl, hostId: string) => {
    if (control.fix === "keys") onOpenTab("keys");
    else if (control.fix === "vuln" || control.fix === "integrity") onOpenHost(hostId);
    else onOpenTab("policies");
  };
  const fixLabel = (fix: string) => ({ hardening: t("securityCis.policiesHardening"), ssh: t("securityCis.policiesSsh"), firewall: t("securityCis.policiesFirewall"), fail2ban: t("securityCis.policiesBruteForce"), integrity: t("securityCis.hostIntegrity"), vuln: t("securityCis.hostUpdates"), keys: t("securityCis.sshKeys") } as Record<string, string>)[fix] || fix;
  async function fill() {
    const actions = Object.entries(pending);
    if (!actions.length) return;
    if (!await confirm(t("securityCis.runReadOnlyChecks", { n: actions.length }), { title: t("securityCis.fillInChecks"), confirmLabel: t("securityCis.check") })) return;
    setBusy(true);
    let started = 0;
    try {
      for (const [action, hostIds] of actions) {
        await v8Api.startSecurityBatch({ action, hostIds });
        started++;
      }
      toast(t("securityCis.checksStarted", { n: started }), t("securityCis.followThemInThe"));
    } catch (error) {
      toast(t("securityCis.couldNotStart"), errorMessage(error, t));
    } finally {
      setBusy(false);
      if (started) {
        if (refreshTimerRef.current !== null) window.clearTimeout(refreshTimerRef.current);
        refreshTimerRef.current = window.setTimeout(() => {
          refreshTimerRef.current = null;
          setTick((value) => value + 1);
        }, 15000);
      }
    }
  }
  const cell = (result?: CISResult) => {
    if (result?.status === "pass") return <Check className="mx-auto h-4 w-4 text-success" aria-label={t("securityCis.pass")} />;
    if (result?.status === "fail") return <X className="mx-auto h-4 w-4 text-destructive" aria-label={t("securityCis.gap")} />;
    return <HelpCircle className="mx-auto h-4 w-4 text-muted-foreground/60" aria-label={t("securityCis.notChecked")} />;
  };
  if (query.loading && !report) return <SkeletonRows rows={6} />;
  if (query.error && !report) return <ErrorNotice error={query.error} onRetry={() => setTick((value) => value + 1)} />;
  if (!report) return null;
  const checked = report.pass + report.fail;
  return (
    <div ref={root} className="space-y-4">
      {confirmDialog}
      <Card>
        <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3 space-y-0">
          <div>
            <CardTitle className="text-base">{t("securityCis.cisGapReport")}</CardTitle>
            <CardDescription>{t("securityCis.thePanelSExisting", { t: formatTimestamp(report.generatedAt) })}</CardDescription>
          </div>
          <div data-print-hide className="flex flex-wrap gap-2">
            {pendingCount ? <Button size="sm" variant="outline" disabled={busy} onClick={() => void fill()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{t("securityCis.fillInChecks")}</Button> : null}
            <Button size="sm" variant="outline" onClick={() => setTick((value) => value + 1)} disabled={query.loading}><RefreshCw className={cn("h-4 w-4", query.loading && "animate-spin")} />{t("securityCis.refresh")}</Button>
            <Button size="sm" variant="outline" disabled={!report.hosts.length} onClick={() => printElement(root.current, t("securityCis.cisGapReport"))}><Printer className="h-4 w-4" />{t("securityCis.printPdf")}</Button>
          </div>
        </CardHeader>
        <CardContent className="space-y-3 text-sm">
          <div className="flex flex-wrap gap-2">
            <Badge variant={report.fail ? "danger" : "success"}>{t("securityCis.met", { p: checked ? Math.round((report.pass * 100) / checked) : 0 })}</Badge>
            <Badge variant="success">{t("securityCis.pass2", { n: report.pass })}</Badge>
            <Badge variant={report.fail ? "danger" : "secondary"}>{t("securityCis.gaps", { n: report.fail })}</Badge>
            <Badge variant="secondary">{t("securityCis.notChecked2", { n: report.unknown })}</Badge>
          </div>
          {report.skipped.length ? <p className="text-xs text-muted-foreground">{t("securityCis.notIncludedWindowsOr", { n: report.skipped.join(listSep()) })}</p> : null}
          {!report.hosts.length ? <p className="text-muted-foreground">{t("securityCis.noEnabledLinuxHosts")}</p> : (
            <div className="overflow-x-auto">
              <Table className="min-w-[560px]">
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("securityCis.recommendation")}</TableHead>
                    {report.hosts.map((host) => <TableHead key={host.hostId} className="text-center"><span className="block max-w-[110px] truncate" title={host.name}>{host.name}</span><span className={cn("num", host.percent < 0 ? "" : host.fail ? "text-destructive" : "text-success")}>{host.percent < 0 ? "—" : `${host.percent}%`}</span></TableHead>)}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {Object.entries(chapters).map(([chapter, [zh, enLabel]]) => {
                    const controls = report.controls.filter((control) => control.chapter === chapter);
                    if (!controls.length) return null;
                    return [
                      <TableRow key={`c${chapter}`}><TableCell colSpan={report.hosts.length + 1} className="text-xs font-semibold text-muted-foreground">{tx(zh, enLabel)}</TableCell></TableRow>,
                      ...controls.map((control) => (
                        <TableRow key={control.id}>
                          <TableCell><span>{title(control)}</span>{control.extra ? <span className="ml-1.5 text-xs text-muted-foreground">{t("securityCis.addition")}</span> : null}<span className="block text-xs text-muted-foreground">{want(control)}</span></TableCell>
                          {report.hosts.map((host) => { const result = host.results.find((item) => item.id === control.id); return <TableCell key={host.hostId} className="text-center" title={result?.current || undefined}>{cell(result)}</TableCell>; })}
                        </TableRow>
                      )),
                    ];
                  })}
                </TableBody>
              </Table>
            </div>
          )}
        </CardContent>
      </Card>
      {gapRows.length ? (
        <Card className="break-before-page">
          <CardHeader><CardTitle className="text-base">{t("securityCis.gapsToClose")}</CardTitle><CardDescription>{t("securityCis.mostSevereFirstFix")}</CardDescription></CardHeader>
          <CardContent className="space-y-3 text-sm">
            {gapRows.map(({ control, hosts }) => (
              <div key={control.id} className="rounded-lg border p-3">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant={control.severity === "critical" || control.severity === "high" ? "danger" : control.severity === "medium" ? "warning" : "secondary"}>{{ critical: t("securityCis.critical"), high: t("securityCis.high"), medium: t("securityCis.medium"), low: t("securityCis.low") }[control.severity] || control.severity}</Badge>
                  <span className="font-medium">{title(control)}</span>
                  <span className="text-xs text-muted-foreground">{t("securityCis.shouldBe", { w: want(control) })}</span>
                </div>
                <ul className="mt-2 space-y-1">
                  {hosts.map(({ host, current }) => (
                    <li key={host.hostId} className="flex flex-wrap items-center gap-2 text-xs">
                      <span className="font-medium">{host.name}</span>
                      {current ? <span className="break-all font-mono text-muted-foreground">{current}</span> : null}
                      <Button size="sm" variant="ghost" data-print-hide className="h-6 px-2 text-xs" onClick={() => fixTarget(control, host.hostId)}>{t("securityCis.fix")} · {fixLabel(control.fix)}</Button>
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </CardContent>
        </Card>
      ) : null}
    </div>
  );
}
