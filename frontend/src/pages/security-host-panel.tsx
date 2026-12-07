import { LoadingState } from "@/components/ui/states";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { ClamSignatures } from "@/pages/security-clam-signatures";
import { ErrorNotice } from "@/components/error-notice";
import { useEffect, useMemo, useState } from "react";
import { Ban, Download, Loader2, Play, RefreshCw, ShieldCheck, Unlock } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { cn } from "@/lib/utils";
import { TaskProgress, impactOf } from "@/pages/security-fleet";
import { SSHCard } from "@/pages/security-policy";
import { FirewallCard } from "@/pages/security-firewall";
import { VulnCard } from "@/pages/security-vuln";
import { IntegrityCard } from "@/pages/security-integrity";
import { HardeningCard, ScanCard, WebLogCard } from "@/pages/security-hardening";
import { TamperOverviewCard } from "@/pages/security-site";
import { DeepChecksCard, GuardCard } from "@/pages/security-guard";
import { WindowsSecurityCard } from "@/pages/security-windows";
import { LoadFailed } from "@/components/load-failed";
import { IsolationCard } from "@/pages/security-isolation";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/security-host-panel";

type JsonRecord = Record<string, unknown>;

interface Tools { lynis: boolean; lynisVersion?: string; clamav: boolean; clamavVersion?: string; clamavReady?: boolean; fail2ban: boolean; fail2banActive: boolean; fail2banPanel: boolean; rkhunter?: boolean; rkhunterVersion?: string; trivy?: boolean; docker?: boolean; error?: string }
interface Job { id: string; hostId: string; tool: string; scope: string; status: string; startedBy: string; startedAt: string; finishedAt?: string; summary?: Record<string, number>; error?: string }
interface LynisItem { test: string; text: string; details?: string; solution?: string }
interface LynisReport { hardeningIndex: number; version: string; os: string; tests: number; warnings: LynisItem[]; suggestions: LynisItem[] }
interface Detection { signature: string; sha256: string; size: number; modified: string; path: string }
interface ClamReport { verified?: boolean; scope: string; detections: Detection[]; error?: string; freshclamError?: string }
interface Jail { name: string; currentlyFailed: number; totalFailed: number; currentlyBanned: number; totalBanned: number; banned: string[] }
interface BanReport { installed: boolean; running: boolean; jails: Jail[] }

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

const isIP = (value: string) => /^(\d{1,3}\.){3}\d{1,3}$/.test(value) || (value.includes(":") && /^[0-9a-fA-F:]+$/.test(value));

export function SecurityHostPanel({ hostIds, hostLabel, onChanged, initialHost = "", onBack }: { hostIds: string[]; hostLabel: (id: string) => string; onChanged: () => void; initialHost?: string; onBack?: () => void }) {
  const { t } = useI18n();
  const [hostId, setHostId] = useState(initialHost);
  useEffect(() => { if (!hostId && hostIds.length) setHostId(hostIds[0]); }, [hostId, hostIds]);
  if (!hostIds.length) return <Card><CardContent className="py-10 text-center text-sm text-muted-foreground">{t("securityHostPanel.noHostsYet")}</CardContent></Card>;
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        {onBack ? <Button size="sm" variant="ghost" onClick={onBack}>{t("securityHostPanel.allHosts")}</Button> : null}
        <span className="text-sm text-muted-foreground">{t("securityHostPanel.host")}</span>
        <Select className="w-auto h-9 rounded-lg border bg-background px-2 text-sm" value={hostId} onChange={(event) => setHostId(event.target.value)} aria-label={t("securityHostPanel.host")}>
          {hostIds.map((id) => <option key={id} value={id}>{hostLabel(id)}</option>)}
        </Select>
      </div>
      {hostId ? <HostView key={hostId} hostId={hostId} onChanged={onChanged} /> : null}
    </div>
  );
}

/** Windows hosts get the Windows baseline check; Linux hosts the full tool set. */
function HostView({ hostId, onChanged }: { hostId: string; onChanged: () => void }) {
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const host = hosts.data?.hosts.find((item) => item.id === hostId);
  if (!hosts.data) return <LoadingState />;
  return /windows/i.test(String(host?.os || "")) ? <WindowsProtection hostId={hostId} onChanged={onChanged} /> : <HostProtection hostId={hostId} hostName={String(host?.name || "")} onChanged={onChanged} />;
}

function WindowsProtection({ hostId, onChanged }: { hostId: string; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [tick, setTick] = useState(0);
  const [taskId, setTaskId] = useState("");
  const refresh = () => { setTick((value) => value + 1); onChanged(); };
  const check = async () => {
    try {
      const task = record(await v8Api.startSecurityBatch({ action: "windows", hostIds: [hostId] })).task as JsonRecord;
      setTaskId(String(task.id));
    } catch (error) {
      toast(t("securityHostPanel.couldNotStart"), errorMessage(error, t));
    }
  };
  const [confirm, confirmDialog] = useConfirm();
  const fix = async (code: string) => {
    const ok = await confirm(code === "all"
      ? t("securityHostPanel.fixesEligibleProblemsAnd")
      : t("securityHostPanel.thePanelAppliesThis"), { title: t("securityHostPanel.fix"), confirmLabel: t("securityHostPanel.fix2") });
    if (!ok) return;
    try {
      const task = record(await v8Api.startSecurityBatch({ action: "windows-fix", hostIds: [hostId], param: code })).task as JsonRecord;
      setTaskId(String(task.id));
    } catch (error) {
      toast(t("securityHostPanel.couldNotStart"), errorMessage(error, t));
    }
  };
  return (
    <div className="space-y-4">
      {confirmDialog}
      <p className="text-sm text-muted-foreground">{t("securityHostPanel.windowsHostsHaveNo")}</p>
      {taskId ? <TaskProgress taskId={taskId} onFinished={() => { setTaskId(""); refresh(); }} onStep={refresh} onReplace={setTaskId} /> : null}
      <WindowsSecurityCard hostId={hostId} tick={tick} running={Boolean(taskId)} onCheck={() => void check()} onFix={(code) => void fix(code)} />
    </div>
  );
}

function HostProtection({ hostId, hostName, onChanged }: { hostId: string; hostName: string; onChanged: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [tick, setTick] = useState(0);
  const tools = useV8Query((signal) => v8Api.getSecurityTools(hostId, { signal, query: tick ? "?fresh=1" : "" }).then((value) => record(value).tools as Tools), [hostId], { passSignal: true, refresh: tick, dedupKey: `security-tools:${hostId}` });
  const jobs = useV8Query((signal) => v8Api.listSecurityJobs({ signal, query: `?hostId=${encodeURIComponent(hostId)}&limit=10` }).then((value) => (record(value).jobs || []) as Job[]), [hostId], { passSignal: true, refresh: tick, dedupKey: `security-jobs:${hostId}` });
  const running = (jobs.data || []).filter((job) => job.status === "running");
  // While a scan runs, refresh every 15 seconds; the panel collects results every 30.
  useEffect(() => {
    if (!running.length) return;
    const timer = window.setInterval(() => setTick((value) => value + 1), 15000);
    return () => window.clearInterval(timer);
  }, [running.length]);
  const refresh = () => { setTick((value) => value + 1); onChanged(); };
  const [confirm, confirmDialog] = useConfirm();
  const [taskId, setTaskId] = useState("");
  const installingTool = running.find((job) => job.tool.startsWith("install-"))?.tool.slice("install-".length) || "";
  const batch = async (action: string) => {
    try {
      const task = record(await v8Api.startSecurityBatch({ action, hostIds: [hostId] })).task as JsonRecord;
      setTaskId(String(task.id));
      refresh();
    } catch (error) {
      toast(t("securityHostPanel.couldNotStart"), errorMessage(error, t));
    }
  };
  const install = async (tool: string, name: string) => {
    let precheck = "";
    try {
      const result = record(await v8Api.getSecurityPrecheck(hostId)).precheck as { os: string; packageManager: string; freeMb: number; problems: string[]; compatible: boolean };
      precheck = `${t("securityHostPanel.preCheck")}：${result.os} · ${result.packageManager} · /var ${result.freeMb} MB` + (result.problems.length ? `\n${t("securityHostPanel.problems")}：${result.problems.join("；")}` : "");
      if (!result.compatible) { toast(t("securityHostPanel.hostNotCompatible"), result.problems.join("；")); return; }
    } catch (error) {
      toast(t("securityHostPanel.preCheckFailed"), errorMessage(error, t));
      return;
    }
    if (!await confirm(`${precheck}\n${t("securityHostPanel.impact")}：${impactOf("install-" + tool, tx)}`, { title: t("securityHostPanel.install", { name }), confirmLabel: t("securityHostPanel.install2") })) return;
    await batch("install-" + tool);
  };
  const rollbackFirewall = async () => {
    if (!await confirm(impactOf("fw-rollback", tx), { title: t("securityHostPanel.restoreFirewallRules"), confirmLabel: t("securityHostPanel.restore"), destructive: true })) return;
    await batch("fw-rollback");
  };
  const fullScan = async () => {
    if (!await confirm(impactOf("fullscan", tx), { title: t("securityHostPanel.serverSecurityScan"), confirmLabel: t("securityHostPanel.start") })) return;
    await batch("fullscan");
  };
  const rollbackHardening = async () => {
    if (!await confirm(impactOf("hardening-rollback", tx), { title: t("securityHostPanel.rollBackHardening"), confirmLabel: t("securityHostPanel.rollBack"), destructive: true })) return;
    await batch("hardening-rollback");
  };
  const acceptBaseline = async () => {
    if (!await confirm(impactOf("integrity-accept", tx), { title: t("securityHostPanel.acceptAsBaseline"), confirmLabel: t("securityHostPanel.accept") })) return;
    await batch("integrity-accept");
  };
  const patch = async () => {
    if (!await confirm(impactOf("patch", tx), { title: t("securityHostPanel.installSecurityUpdates"), confirmLabel: t("securityHostPanel.install2"), destructive: true })) return;
    await batch("patch");
  };
  const scan = async (tool: string, scope = "") => {
    await batch(tool === "clamav" ? `clamav-${scope || "quick"}` : tool);
  };
  const data = tools.data;
  // The checks are split into sections instead of one long column of cards.
  const [section, setSection] = useState<"scan" | "config" | "protect" | "tools">("scan");
  const sections = [["scan", t("securityHostPanel.scans")], ["config", t("securityHostPanel.vulnerabilitiesSettings")], ["protect", t("securityHostPanel.intrusionProtection")], ["tools", t("securityHostPanel.components")]] as const;
  return (
    <div className="space-y-4">
      {confirmDialog}
      <div className="flex items-center justify-between">
        <p className="text-sm text-muted-foreground">{data?.error ? <span className="text-destructive">{t("securityHostPanel.cannotReachTheHost", { e: data.error })}</span> : t("securityHostPanel.thePanelSOwn")}</p>
        <Button variant="outline" size="sm" onClick={refresh}>{tools.loading ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{t("securityHostPanel.refresh")}</Button>
      </div>
      {tools.error ? <ErrorNotice error={tools.error} onRetry={tools.reload} compact /> : null}
      {taskId ? <TaskProgress taskId={taskId} onFinished={refresh} onStep={refresh} onReplace={setTaskId} /> : null}
      <TabBar>
        {sections.map(([key, label]) => (
          <TabBarItem key={key} active={section === key} onClick={() => setSection(key)}>{label}</TabBarItem>
        ))}
      </TabBar>
      {section === "scan" ? <>
      <ScanCard hostId={hostId} tick={tick} onScan={() => void fullScan()} />
      {jobs.error && !jobs.data ? <LoadFailed error={jobs.error} onRetry={jobs.reload} /> : <RecentScans jobs={jobs.data} />}
      </> : null}
      {section === "protect" ? <>
      <IsolationCard hostId={hostId} hostName={hostName} onChanged={onChanged} />
      <GuardCard hostId={hostId} tick={tick} onChanged={refresh} />
      <div className="grid gap-4 xl:grid-cols-2">
        <BanCard hostId={hostId} tick={tick} tools={data} onInstall={() => void install("fail2ban", "fail2ban")} installing={installingTool === "fail2ban"} onChanged={refresh} />
        <IntegrityCard hostId={hostId} tick={tick} onCheck={() => void batch("integrity")} onAccept={() => void acceptBaseline()} />
      </div>
      <WebLogCard hostId={hostId} tick={tick} onCheck={() => void batch("weblog")} />
      <DeepChecksCard hostId={hostId} tick={tick} rkhunter={data?.rkhunter} running={running.map((job) => job.tool)} onRun={(action) => void batch(action)} onInstallRkhunter={() => void install("rkhunter", "Rootkit Hunter")} installing={installingTool === "rkhunter"} />
      <TamperOverviewCard hostId={hostId} tick={tick} />
      </> : null}
      {section === "tools" ? <div className="grid gap-4 xl:grid-cols-2">
        <LynisCard hostId={hostId} tick={tick} installed={data?.lynis} version={data?.lynisVersion} running={running.some((job) => job.tool === "lynis")} onScan={() => void scan("lynis")} onInstall={() => void install("lynis", "Lynis")} installing={installingTool === "lynis"} />
        <ClamCard hostId={hostId} tick={tick} installed={data?.clamav} version={data?.clamavVersion} ready={data?.clamavReady} running={running.some((job) => job.tool === "clamav")} onScan={(scope) => void scan("clamav", scope)} onInstall={() => void install("clamav", "ClamAV")} installing={installingTool === "clamav"} onChanged={refresh} />
      </div> : null}
      {section === "config" ? <>
      <VulnCard hostId={hostId} tick={tick} onCheck={() => void batch("vuln")} onPatch={() => void patch()} />
      <div className="grid gap-4 xl:grid-cols-2">
        <SSHCard hostId={hostId} tick={tick} onCheck={() => void batch("ssh")} running={false} />
        <FirewallCard hostId={hostId} tick={tick} onCheck={() => void batch("firewall")} onRollback={() => void rollbackFirewall()} />
      </div>
      <HardeningCard hostId={hostId} tick={tick} onCheck={() => void batch("hardening")} onRollback={() => void rollbackHardening()} />
      </> : null}
    </div>
  );
}

function RecentScans({ jobs }: { jobs?: Job[] }) {
  const { t, tx } = useI18n();
  return (
      <Card>
        <CardHeader className="pb-2"><CardTitle className="text-base">{t("securityHostPanel.recentScans")}</CardTitle></CardHeader>
        <CardContent>
          {!jobs?.length ? <p className="text-sm text-muted-foreground">{t("securityHostPanel.noScansYet")}</p> : (
            <div className="divide-y text-sm">
              {jobs.map((job) => (
                <div key={job.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 py-2">
                  <span className="w-28 font-medium">{jobLabel(job, tx)}</span>
                  <Badge variant={job.status === "done" ? "success" : job.status === "failed" ? "danger" : "secondary"}>{job.status === "running" ? <><Loader2 className="h-3 w-3 animate-spin" />{t("securityHostPanel.running")}</> : job.status === "done" ? t("securityHostPanel.done") : t("securityHostPanel.failed")}</Badge>
                  <span className="text-xs text-muted-foreground">{job.startedBy === "auto" ? t("securityHostPanel.automatic") : job.startedBy} · {formatTimestamp(job.startedAt)}</span>
                  <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground" title={job.error}>{job.error || (job.summary && !job.tool.startsWith("install-") ? job.tool === "lynis" ? t("securityHostPanel.indexWarningsSuggestions", { i: job.summary.hardeningIndex ?? "-", w: job.summary.warnings ?? 0, s: job.summary.suggestions ?? 0 }) : job.tool === "vuln" ? t("securityHostPanel.advisoriesUpdates", { a: job.summary.advisories ?? 0, u: job.summary.updates ?? 0 }) : job.tool === "clamav" ? t("securityHostPanel.threatsFound", { n: job.summary.detections ?? 0 }) : job.tool === "webshell" ? t("securityHostPanel.scriptsSuspicious", { f: job.summary.files ?? 0, n: job.summary.findings ?? 0 }) : job.tool === "rkhunter" ? t("securityHostPanel.warnings", { n: job.summary.warnings ?? 0 }) : job.tool === "container" ? t("securityHostPanel.problems2", { n: job.summary.findings ?? 0 }) : "" : "")}</span>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
  );
}

const TOOL_NAMES: Record<string, string> = { lynis: "Lynis", clamav: "ClamAV", fail2ban: "fail2ban", rkhunter: "Rootkit Hunter" };

function jobLabel(job: Job, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  if (job.tool.startsWith("install-")) {
    const name = TOOL_NAMES[job.tool.slice(8)] || job.tool.slice(8);
    return job.scope === "upgrade" ? tx("升级 {name}", "Upgrade {name}", { name }) : job.scope === "repair" ? tx("修复 {name}", "Repair {name}", { name }) : job.scope === "uninstall" ? tx("卸载 {name}", "Remove {name}", { name }) : tx("安装 {name}", "Install {name}", { name });
  }
  if (job.tool === "clamav") return job.scope === "full" ? tx("全盘查杀", "Full scan") : tx("快速查杀", "Quick scan");
  return ({ lynis: tx("加固检查", "Hardening"), vuln: tx("漏洞检查", "Vulnerabilities"), patch: tx("安全更新", "Security updates"), webshell: tx("Webshell 扫描", "Webshell scan"), rkhunter: tx("Rootkit 检查", "Rootkit check"), container: tx("容器安全", "Containers"), "agent-upgrade": tx("Agent 升级", "Agent upgrade") } as Record<string, string>)[job.tool] || job.tool;
}

function ToolHeader({ title, description, installed, version, onInstall, installing }: { title: string; description: string; installed?: boolean; version?: string; onInstall: () => void; installing: boolean }) {
  const { t } = useI18n();
  return (
    <CardHeader className="pb-3">
      <div className="flex items-start justify-between gap-2">
        <div><CardTitle className="text-base">{title}</CardTitle><CardDescription>{description}</CardDescription></div>
        {installed === undefined ? null : installed ? <Badge variant="success" title={version}>{t("securityHostPanel.installed")}</Badge> : <Button size="sm" onClick={onInstall} disabled={installing}>{installing ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}{installing ? t("securityHostPanel.installing") : t("securityHostPanel.install2")}</Button>}
      </div>
    </CardHeader>
  );
}

function useReport<T>(hostId: string, tool: string, tick: number) {
  return useV8Query((signal) => v8Api.getSecurityReport(hostId, tool, { signal }).then((value) => { const item = record(value); return { report: item.report as T | null, createdAt: String(item.createdAt || "") }; }), [hostId, tool], { passSignal: true, refresh: tick, dedupKey: `security-report:${hostId}:${tool}` });
}

function LynisCard({ hostId, tick, installed, version, running, onScan, onInstall, installing }: { hostId: string; tick: number; installed?: boolean; version?: string; running: boolean; onScan: () => void; onInstall: () => void; installing: boolean }) {
  const { t } = useI18n();
  const report = useReport<LynisReport>(hostId, "lynis", tick);
  const [open, setOpen] = useState(false);
  const data = report.data?.report;
  const index = data?.hardeningIndex ?? 0;
  return (
    <Card>
      <ToolHeader title={t("securityHostPanel.hardeningLynis")} description={t("securityHostPanel.auditsConfigurationAndScores")} installed={installed} version={version} onInstall={onInstall} installing={installing} />
      <CardContent className="space-y-3">
        {data ? <>
          <div className="flex items-end gap-3">
            <span className={cn("text-4xl font-semibold tabular-nums", index >= 75 ? "text-success" : index >= 60 ? "text-warning" : "text-destructive")}>{index}</span>
            <span className="pb-1 text-xs text-muted-foreground">{t("securityHostPanel.hardeningIndexOf100")}<br />{formatTimestamp(report.data?.createdAt)}</span>
          </div>
          <div className="flex gap-2 text-xs"><Badge variant={data.warnings.length ? "danger" : "success"}>{t("securityHostPanel.warnings2", { n: data.warnings.length })}</Badge><Badge variant="secondary">{t("securityHostPanel.suggestions", { n: data.suggestions.length })}</Badge></div>
          {data.warnings.length ? <p className="text-xs text-muted-foreground">{t("securityHostPanel.warningsAreListedUnder")}</p> : null}
          {data.suggestions.length ? <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setOpen((value) => !value)}>{open ? t("securityHostPanel.hideSuggestions") : t("securityHostPanel.showSuggestions")}</PlainButton> : null}
          {open ? <ul className="max-h-72 space-y-2 overflow-y-auto text-xs">{data.suggestions.map((item, index) => <li key={item.test + index} className="rounded-lg border p-2"><span className="font-mono text-muted-foreground">{item.test}</span> {item.text}{item.solution ? <span className="block text-muted-foreground">{item.solution}</span> : null}</li>)}</ul> : null}
        </> : <p className="text-sm text-muted-foreground">{installed ? t("securityHostPanel.noResultsYet") : t("securityHostPanel.installItToStart")}</p>}
        <Button size="sm" variant="outline" onClick={onScan} disabled={!installed || running}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{running ? t("securityHostPanel.checking13Min") : t("securityHostPanel.checkNow")}</Button>
      </CardContent>
    </Card>
  );
}

function ClamCard({ hostId, tick, installed, version, ready, running, onScan, onInstall, installing, onChanged }: { hostId: string; tick: number; installed?: boolean; version?: string; ready?: boolean; running: boolean; onScan: (scope: string) => void; onInstall: () => void; installing: boolean; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const report = useReport<ClamReport>(hostId, "clamav", tick);
  const events = useV8Query((signal) => v8Api.listSecurityEvents({ signal, query: `?hostId=${encodeURIComponent(hostId)}&category=malware&limit=50` }).then((value) => (record(value).events || []) as Array<{ id: string; status: string; evidence?: Record<string, string> }>), [hostId], { passSignal: true, refresh: tick, dedupKey: `security-malware:${hostId}` });
  const data = report.data?.report;
  const act = async (eventId: string, action: string) => {
    const messages: Record<string, string> = {
      quarantine: t("securityHostPanel.moveTheFileInto"),
      restore: t("securityHostPanel.putTheFileBack"),
      purge: t("securityHostPanel.permanentlyDeleteTheQuarantined"),
    };
    if (!await confirm(messages[action], { destructive: action === "purge" })) return;
    try {
      record(await v8Api.securityFileAction(eventId, { action }));
      toast(t("securityHostPanel.done2"), "");
      onChanged();
    } catch (error) {
      toast(t("securityHostPanel.failed2"), errorMessage(error, t));
    }
  };
  const byPath = useMemo(() => new Map((events.data || []).map((event) => [event.evidence?.path || "", event])), [events.data]);
  return (
    <Card>
      {confirmDialog}
      <ToolHeader title={t("securityHostPanel.malwareClamav")} description={t("securityHostPanel.findsTrojansMinersWebshells")} installed={installed} version={version} onInstall={onInstall} installing={installing} />
      <CardContent className="space-y-3">
        {installed && ready === false ? <p className="text-sm text-warning">{t("securityHostPanel.signaturesAreNotReady")}</p> : null}
        {data ? <>
          <p className="text-xs text-muted-foreground">{data.scope === "full" ? t("securityHostPanel.fullScan") : t("securityHostPanel.quickScan")} · {formatTimestamp(report.data?.createdAt)}</p>
          {data.error ? <p className="text-xs text-destructive">{data.error}</p> : null}
          {data.freshclamError ? <p className="text-xs text-warning">{t("securityHostPanel.signatureUpdateFailedThe")}{data.freshclamError}</p> : null}
          {data.detections.length === 0 && (data.error || data.verified !== true) ? <p className="text-sm text-warning">{t("securityHostPanel.scanCompletionIsNot")}</p> : data.detections.length === 0 ? <p className="flex items-center gap-1 text-sm text-success"><ShieldCheck className="h-4 w-4" />{t("securityHostPanel.noMalwareFound")}</p> : (
            <ul className="space-y-2 text-xs">
              {data.detections.map((item) => {
                const event = byPath.get(item.path);
                const state = event?.evidence?.quarantine;
                return (
                  <li key={item.path} className="rounded-lg border p-2">
                    <span className="block font-medium text-destructive">{item.signature}</span>
                    <span className="block break-all font-mono">{item.path}</span>
                    <span className="block text-muted-foreground">SHA-256 {item.sha256.slice(0, 16)}… · {item.size} B</span>
                    {event ? <span className="mt-1 flex flex-wrap gap-1">
                      {state === "quarantine" ? <><Badge variant="success">{t("securityHostPanel.quarantined")}</Badge><Button size="sm" variant="ghost" onClick={() => void act(event.id, "restore")}>{t("securityHostPanel.restore")}</Button><Button size="sm" variant="ghost" onClick={() => void act(event.id, "purge")}>{t("securityHostPanel.delete")}</Button></>
                        : state === "purge" ? <Badge variant="secondary">{t("securityHostPanel.deleted")}</Badge>
                        : <Button size="sm" onClick={() => void act(event.id, "quarantine")}>{t("securityHostPanel.quarantine")}</Button>}
                    </span> : null}
                  </li>
                );
              })}
            </ul>
          )}
        </> : <p className="text-sm text-muted-foreground">{installed ? t("securityHostPanel.noResultsYet2") : t("securityHostPanel.installItToStart2")}</p>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={() => onScan("quick")} disabled={!installed || running}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{running ? t("securityHostPanel.scanning") : t("securityHostPanel.quickScan")}</Button>
          <Button size="sm" variant="ghost" onClick={() => onScan("full")} disabled={!installed || running}>{t("securityHostPanel.fullScan")}</Button>
        </div>
        {installed && <ClamSignatures hostId={hostId} />}
      </CardContent>
    </Card>
  );
}

function BanCard({ hostId, tick, tools, onInstall, installing, onChanged }: { hostId: string; tick: number; tools?: Tools; onInstall: () => void; installing: boolean; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const report = useReport<BanReport>(hostId, "fail2ban", tick);
  const [ip, setIp] = useState("");
  const [busy, setBusy] = useState("");
  const data = report.data?.report;
  const setup = async () => {
    if (!await confirm(t("securityHostPanel.turnOnFail2banFor"), { confirmLabel: t("securityHostPanel.turnOn") })) return;
    setBusy("setup");
    try {
      record(await v8Api.setupSecurityFail2ban(hostId));
      toast(t("securityHostPanel.enabled"), t("securityHostPanel.sshBruteForceProtection"));
      onChanged();
    } catch (error) {
      toast(t("securityHostPanel.failed3"), errorMessage(error, t));
    } finally { setBusy(""); }
  };
  const setBan = async (address: string, ban: boolean, jail = "sshd") => {
    if (ban && !await confirm(t("securityHostPanel.banFromThisHost", { ip: address }), { destructive: true })) return;
    setBusy(address);
    try {
      record(await v8Api.setSecurityBan(hostId, { jail, ip: address, ban }));
      toast(ban ? t("securityHostPanel.banned") : t("securityHostPanel.unbanned"), address);
      if (ban) setIp("");
      onChanged();
    } catch (error) {
      toast(t("securityHostPanel.failed2"), errorMessage(error, t));
    } finally { setBusy(""); }
  };
  return (
    <Card>
      {confirmDialog}
      <ToolHeader title={t("securityHostPanel.bruteForceFail2ban")} description={t("securityHostPanel.bansAddressesThatKeep")} installed={tools?.fail2ban} onInstall={onInstall} installing={installing} />
      <CardContent className="space-y-3">
        {!tools?.fail2ban ? <p className="text-sm text-muted-foreground">{t("securityHostPanel.installItToTurn")}</p> : <>
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <Badge variant={tools.fail2banActive ? "success" : "warning"}>{tools.fail2banActive ? t("securityHostPanel.running2") : t("securityHostPanel.stopped")}</Badge>
            <Badge variant={tools.fail2banPanel ? "success" : "secondary"}>{tools.fail2banPanel ? t("securityHostPanel.sshProtectionOn") : t("securityHostPanel.sshProtectionOff")}</Badge>
          </div>
          <Button size="sm" variant={tools.fail2banPanel ? "outline" : "default"} onClick={() => void setup()} disabled={busy === "setup"}>{busy === "setup" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ShieldCheck className="h-4 w-4" />}{tools.fail2banPanel ? t("securityHostPanel.reApplySettingsAnd") : t("securityHostPanel.turnOnSshProtection")}</Button>
          {data?.jails?.length ? data.jails.map((jail) => (
            <div key={jail.name} className="space-y-1 rounded-lg border p-2 text-xs">
              <p className="font-medium">{jail.name} <span className="font-normal text-muted-foreground">{t("securityHostPanel.failuresBansBannedNow", { f: jail.totalFailed, b: jail.totalBanned, c: jail.currentlyBanned })}</span></p>
              {jail.banned.map((address) => <div key={address} className="flex items-center justify-between font-mono"><span>{address}</span><Button size="sm" variant="ghost" disabled={busy === address} onClick={() => void setBan(address, false, jail.name)}><Unlock className="h-3.5 w-3.5" />{t("securityHostPanel.unban")}</Button></div>)}
            </div>
          )) : tools.fail2banActive ? <p className="text-xs text-muted-foreground">{t("securityHostPanel.nothingIsBannedRight")}</p> : null}
          {tools.fail2banPanel ? <div className="flex gap-2">
            <Input value={ip} onChange={(event) => setIp(event.target.value.trim())} placeholder={t("securityHostPanel.banAnIp")} aria-label={t("securityHostPanel.banAnIp")} className="h-8 min-w-0 flex-1 rounded-lg border bg-background px-2 font-mono text-xs" />
            <Button size="sm" variant="outline" disabled={!isIP(ip) || busy === ip} onClick={() => void setBan(ip, true)}><Ban className="h-3.5 w-3.5" />{t("securityHostPanel.ban")}</Button>
          </div> : null}
          {report.data?.createdAt ? <p className="text-xs text-muted-foreground">{t("securityHostPanel.updatedRefreshedEvery5", { t: formatTimestamp(report.data.createdAt) })}</p> : null}
        </>}
      </CardContent>
    </Card>
  );
}

export interface SecuritySettingsValue { autoScan: boolean; scanHour: number; clamavScope: string; watchBans: boolean; fail2ban: { maxRetry: number; findTime: number; banTime: number }; webAutoBlock?: boolean; webBlockHours?: number; weeklyReport?: boolean }

export function SecuritySettingsPanel() {
  const { t } = useI18n();
  const { toast } = useToast();
  const settings = useV8Query((signal) => v8Api.getSecuritySettings({ signal }).then((value) => record(value).settings as SecuritySettingsValue), [], { passSignal: true, dedupKey: "security-settings" });
  const [form, setForm] = useState<SecuritySettingsValue | null>(null);
  const [saving, setSaving] = useState(false);
  useEffect(() => { if (settings.data && !form) setForm(settings.data); }, [settings.data, form]);
  if (settings.error) return <ErrorNotice error={settings.error} onRetry={settings.reload} compact />;
  if (!form) return <LoadingState />;
  const save = async () => {
    setSaving(true);
    try {
      const saved = record(await v8Api.saveSecuritySettings(form)).settings as SecuritySettingsValue;
      setForm(saved);
      toast(t("securityHostPanel.saved"), t("securityHostPanel.fail2banValuesTakeEffect"));
    } catch (error) {
      toast(t("securityHostPanel.failed4"), errorMessage(error, t));
    } finally { setSaving(false); }
  };
  const input = "h-9 w-28 rounded-lg border bg-background px-2 text-sm";
  const row = "flex flex-wrap items-center justify-between gap-3 py-3";
  return (
    <Card>
      <CardHeader><CardTitle className="text-base">{t("securityHostPanel.automaticProtection")}</CardTitle><CardDescription>{t("securityHostPanel.thePanelChecksHosts")}</CardDescription></CardHeader>
      <CardContent className="divide-y">
        <label className="flex items-center justify-between gap-3 py-3"><span className="min-w-0 flex-1"><span className="block text-sm font-medium">{t("securityHostPanel.dailyCheckAndScan")}</span><span className="text-xs text-muted-foreground">{t("securityHostPanel.onceADayAt")}</span></span><Checkbox checked={form.autoScan} onChange={(event) => setForm({ ...form, autoScan: event.target.checked })} /></label>
        <label className={row}><span className="text-sm">{t("securityHostPanel.hourServerTime")}</span><Select className={`w-auto ${input}`} value={form.scanHour} onChange={(event) => setForm({ ...form, scanHour: Number(event.target.value) })}>{Array.from({ length: 24 }, (_, hour) => <option key={hour} value={hour}>{`${hour}:00`}</option>)}</Select></label>
        <label className={row}><span className="text-sm">{t("securityHostPanel.dailyScanScope")}</span><Select className={`w-auto ${input}`} value={form.clamavScope} onChange={(event) => setForm({ ...form, clamavScope: event.target.value })}><option value="quick">{t("securityHostPanel.quick")}</option><option value="full">{t("securityHostPanel.full")}</option></Select></label>
        <label className={row}><span><span className="block text-sm font-medium">{t("securityHostPanel.watchBans")}</span><span className="text-xs text-muted-foreground">{t("securityHostPanel.readsFail2banEvery5")}</span></span><Checkbox checked={form.watchBans} onChange={(event) => setForm({ ...form, watchBans: event.target.checked })} /></label>
        <div className={row}><span className="text-sm">{t("securityHostPanel.failuresBeforeABan")}</span><Input type="number" min={2} max={50} className={`w-auto ${input}`} value={form.fail2ban.maxRetry} onChange={(event) => setForm({ ...form, fail2ban: { ...form.fail2ban, maxRetry: Number(event.target.value) } })} aria-label={t("securityHostPanel.failuresBeforeABan")} /></div>
        <div className={row}><span className="text-sm">{t("securityHostPanel.windowMinutes")}</span><Input type="number" min={1} max={1440} className={`w-auto ${input}`} value={Math.round(form.fail2ban.findTime / 60)} onChange={(event) => setForm({ ...form, fail2ban: { ...form.fail2ban, findTime: Number(event.target.value) * 60 } })} aria-label={t("securityHostPanel.windowMinutes")} /></div>
        <div className={row}><span className="text-sm">{t("securityHostPanel.banLengthMinutes1")}</span><Input type="number" min={-1} max={43200} className={`w-auto ${input}`} value={form.fail2ban.banTime === -1 ? -1 : Math.round(form.fail2ban.banTime / 60)} onChange={(event) => { const minutes = Number(event.target.value); setForm({ ...form, fail2ban: { ...form.fail2ban, banTime: minutes === -1 ? -1 : minutes * 60 } }); }} aria-label={t("securityHostPanel.banLength")} /></div>
        <label className={row}><span><span className="block text-sm font-medium">{t("securityHostPanel.blockWebAttackersAutomatically")}</span><span className="text-xs text-muted-foreground">{t("securityHostPanel.onHostsWithThe")}</span></span><Checkbox checked={Boolean(form.webAutoBlock)} onChange={(event) => setForm({ ...form, webAutoBlock: event.target.checked })} /></label>
        <label className={row}><span className="text-sm">{t("securityHostPanel.automaticBlockLength")}</span><Select className={`w-auto ${input}`} value={form.webBlockHours ?? 24} onChange={(event) => setForm({ ...form, webBlockHours: Number(event.target.value) })}><option value={1}>{t("securityHostPanel.n1Hour")}</option><option value={24}>{t("securityHostPanel.n24Hours")}</option><option value={168}>{t("securityHostPanel.n7Days")}</option><option value={0}>{t("securityHostPanel.permanent")}</option></Select></label>
        <label className={row}><span><span className="block text-sm font-medium">{t("securityHostPanel.weeklySecurityReport")}</span><span className="text-xs text-muted-foreground">{t("securityHostPanel.everyMondayAt09")}</span></span><Checkbox checked={form.weeklyReport ?? true} onChange={(event) => setForm({ ...form, weeklyReport: event.target.checked })} /></label>
        <div className="pt-4"><Button onClick={() => void save()} disabled={saving}>{saving ? <Loader2 className="h-4 w-4 animate-spin" /> : null}{t("securityHostPanel.save")}</Button></div>
      </CardContent>
    </Card>
  );
}
