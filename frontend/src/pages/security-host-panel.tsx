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
  const { tx } = useI18n();
  const [hostId, setHostId] = useState(initialHost);
  useEffect(() => { if (!hostId && hostIds.length) setHostId(hostIds[0]); }, [hostId, hostIds]);
  if (!hostIds.length) return <Card><CardContent className="py-10 text-center text-sm text-muted-foreground">{tx("还没有主机。", "No hosts yet.")}</CardContent></Card>;
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        {onBack ? <Button size="sm" variant="ghost" onClick={onBack}>{tx("← 全部主机", "← All hosts")}</Button> : null}
        <span className="text-sm text-muted-foreground">{tx("主机", "Host")}</span>
        <Select className="w-auto h-9 rounded-lg border bg-background px-2 text-sm" value={hostId} onChange={(event) => setHostId(event.target.value)} aria-label={tx("主机", "Host")}>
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
  if (!hosts.data) return <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />;
  return /windows/i.test(String(host?.os || "")) ? <WindowsProtection hostId={hostId} onChanged={onChanged} /> : <HostProtection hostId={hostId} hostName={String(host?.name || "")} onChanged={onChanged} />;
}

function WindowsProtection({ hostId, onChanged }: { hostId: string; onChanged: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [tick, setTick] = useState(0);
  const [taskId, setTaskId] = useState("");
  const refresh = () => { setTick((value) => value + 1); onChanged(); };
  const check = async () => {
    try {
      const task = record(await v8Api.startSecurityBatch({ action: "windows", hostIds: [hostId] })).task as JsonRecord;
      setTaskId(String(task.id));
    } catch (error) {
      toast(tx("无法开始", "Could not start"), errorMessage(error, t));
    }
  };
  const [confirm, confirmDialog] = useConfirm();
  const fix = async (code: string) => {
    const ok = await confirm(code === "all"
      ? tx("面板会修复可自动处理的项目并复查。防火墙需单独确认，不包含在本次批量修复中。", "Fixes eligible problems and verifies the result. Firewall changes require separate confirmation and are excluded.")
      : tx("面板会在主机上执行这项修复，完成后自动复查。", "The panel applies this fix on the host and checks again."), { title: tx("一键修复", "Fix"), confirmLabel: tx("修复", "Fix") });
    if (!ok) return;
    try {
      const task = record(await v8Api.startSecurityBatch({ action: "windows-fix", hostIds: [hostId], param: code })).task as JsonRecord;
      setTaskId(String(task.id));
    } catch (error) {
      toast(tx("无法开始", "Could not start"), errorMessage(error, t));
    }
  };
  return (
    <div className="space-y-4">
      {confirmDialog}
      <p className="text-sm text-muted-foreground">{tx("Windows 主机没有 Lynis、ClamAV、fail2ban 这类 Linux 组件，面板直接检查 Windows 自身的安全设置。", "Windows hosts have no Lynis, ClamAV or fail2ban; the panel checks Windows' own security settings.")}</p>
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
      toast(tx("无法开始", "Could not start"), errorMessage(error, t));
    }
  };
  const install = async (tool: string, name: string) => {
    let precheck = "";
    try {
      const result = record(await v8Api.getSecurityPrecheck(hostId)).precheck as { os: string; packageManager: string; freeMb: number; problems: string[]; compatible: boolean };
      precheck = `${tx("预检", "Pre-check")}：${result.os} · ${result.packageManager} · /var ${result.freeMb} MB` + (result.problems.length ? `\n${tx("问题", "Problems")}：${result.problems.join("；")}` : "");
      if (!result.compatible) { toast(tx("主机不兼容", "Host not compatible"), result.problems.join("；")); return; }
    } catch (error) {
      toast(tx("预检失败", "Pre-check failed"), errorMessage(error, t));
      return;
    }
    if (!await confirm(`${precheck}\n${tx("影响", "Impact")}：${impactOf("install-" + tool, tx)}`, { title: tx("安装 {name}", "Install {name}", { name }), confirmLabel: tx("安装", "Install") })) return;
    await batch("install-" + tool);
  };
  const rollbackFirewall = async () => {
    if (!await confirm(impactOf("fw-rollback", tx), { title: tx("恢复防火墙规则", "Restore firewall rules"), confirmLabel: tx("恢复", "Restore"), destructive: true })) return;
    await batch("fw-rollback");
  };
  const fullScan = async () => {
    if (!await confirm(impactOf("fullscan", tx), { title: tx("服务器安全扫描", "Server security scan"), confirmLabel: tx("开始", "Start") })) return;
    await batch("fullscan");
  };
  const rollbackHardening = async () => {
    if (!await confirm(impactOf("hardening-rollback", tx), { title: tx("回滚系统加固", "Roll back hardening"), confirmLabel: tx("回滚", "Roll back"), destructive: true })) return;
    await batch("hardening-rollback");
  };
  const acceptBaseline = async () => {
    if (!await confirm(impactOf("integrity-accept", tx), { title: tx("确认当前状态为基线", "Accept as baseline"), confirmLabel: tx("确认", "Accept") })) return;
    await batch("integrity-accept");
  };
  const patch = async () => {
    if (!await confirm(impactOf("patch", tx), { title: tx("安装安全更新", "Install security updates"), confirmLabel: tx("安装", "Install"), destructive: true })) return;
    await batch("patch");
  };
  const scan = async (tool: string, scope = "") => {
    await batch(tool === "clamav" ? `clamav-${scope || "quick"}` : tool);
  };
  const data = tools.data;
  // The checks are split into sections instead of one long column of cards.
  const [section, setSection] = useState<"scan" | "config" | "protect" | "tools">("scan");
  const sections = [["scan", tx("扫描与记录", "Scans")], ["config", tx("漏洞与配置", "Vulnerabilities & settings")], ["protect", tx("入侵防护", "Intrusion protection")], ["tools", tx("安全组件", "Components")]] as const;
  return (
    <div className="space-y-4">
      {confirmDialog}
      <div className="flex items-center justify-between">
        <p className="text-sm text-muted-foreground">{data?.error ? <span className="text-destructive">{tx("无法连接主机：{e}", "Cannot reach the host: {e}", { e: data.error })}</span> : tx("面板自带的检查（SSH、防火墙与端口、漏洞与更新、文件完整性与进程、网站入侵与后门、容器）和主机防护，加上可选安装的开源组件 Lynis、ClamAV、fail2ban、Rootkit Hunter。每项结果都标明检测方式与采集时间。", "The panel's own checks (SSH, firewall and ports, vulnerabilities, file integrity and processes, web intrusion and backdoors, containers) and the host guard, plus the optional open-source components Lynis, ClamAV, fail2ban and Rootkit Hunter. Every result states how and when it was collected.")}</p>
        <Button variant="outline" size="sm" onClick={refresh}>{tools.loading ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{tx("刷新", "Refresh")}</Button>
      </div>
      {tools.error ? <ErrorNotice error={tools.error} onRetry={tools.reload} compact /> : null}
      {taskId ? <TaskProgress taskId={taskId} onFinished={refresh} onStep={refresh} onReplace={setTaskId} /> : null}
      <div className="flex gap-1 overflow-x-auto rounded-xl bg-muted/50 p-1 [scrollbar-width:none]" role="tablist">
        {sections.map(([key, label]) => (
          <PlainButton key={key} type="button" role="tab" aria-selected={section === key} onClick={() => setSection(key)} className={cn("shrink-0 whitespace-nowrap rounded-lg px-3 py-1.5 text-sm transition-colors", section === key ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{label}</PlainButton>
        ))}
      </div>
      {section === "scan" ? <>
      <ScanCard hostId={hostId} tick={tick} onScan={() => void fullScan()} />
      {jobs.error && !jobs.data ? <LoadFailed onRetry={jobs.reload} /> : <RecentScans jobs={jobs.data} />}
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
  const { tx } = useI18n();
  return (
      <Card>
        <CardHeader className="pb-2"><CardTitle className="text-base">{tx("最近扫描", "Recent scans")}</CardTitle></CardHeader>
        <CardContent>
          {!jobs?.length ? <p className="text-sm text-muted-foreground">{tx("还没有扫描记录。", "No scans yet.")}</p> : (
            <div className="divide-y text-sm">
              {jobs.map((job) => (
                <div key={job.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 py-2">
                  <span className="w-28 font-medium">{jobLabel(job, tx)}</span>
                  <Badge variant={job.status === "done" ? "success" : job.status === "failed" ? "danger" : "secondary"}>{job.status === "running" ? <><Loader2 className="h-3 w-3 animate-spin" />{tx("进行中", "Running")}</> : job.status === "done" ? tx("完成", "Done") : tx("失败", "Failed")}</Badge>
                  <span className="text-xs text-muted-foreground">{job.startedBy === "auto" ? tx("自动", "Automatic") : job.startedBy} · {formatTimestamp(job.startedAt)}</span>
                  <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground" title={job.error}>{job.error || (job.summary && !job.tool.startsWith("install-") ? job.tool === "lynis" ? tx("加固指数 {i}，警告 {w}，建议 {s}", "Index {i}, {w} warnings, {s} suggestions", { i: job.summary.hardeningIndex ?? "-", w: job.summary.warnings ?? 0, s: job.summary.suggestions ?? 0 }) : job.tool === "vuln" ? tx("安全公告 {a} · 可用更新 {u}", "{a} advisories · {u} updates", { a: job.summary.advisories ?? 0, u: job.summary.updates ?? 0 }) : job.tool === "clamav" ? tx("发现 {n} 个威胁", "{n} threats found", { n: job.summary.detections ?? 0 }) : job.tool === "webshell" ? tx("{f} 个脚本 · 可疑 {n} 个", "{f} scripts · {n} suspicious", { f: job.summary.files ?? 0, n: job.summary.findings ?? 0 }) : job.tool === "rkhunter" ? tx("告警 {n} 条", "{n} warnings", { n: job.summary.warnings ?? 0 }) : job.tool === "container" ? tx("问题 {n} 个", "{n} problems", { n: job.summary.findings ?? 0 }) : "" : "")}</span>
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
  const { tx } = useI18n();
  return (
    <CardHeader className="pb-3">
      <div className="flex items-start justify-between gap-2">
        <div><CardTitle className="text-base">{title}</CardTitle><CardDescription>{description}</CardDescription></div>
        {installed === undefined ? null : installed ? <Badge variant="success" title={version}>{tx("已安装", "Installed")}</Badge> : <Button size="sm" onClick={onInstall} disabled={installing}>{installing ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}{installing ? tx("安装中…", "Installing…") : tx("安装", "Install")}</Button>}
      </div>
    </CardHeader>
  );
}

function useReport<T>(hostId: string, tool: string, tick: number) {
  return useV8Query((signal) => v8Api.getSecurityReport(hostId, tool, { signal }).then((value) => { const item = record(value); return { report: item.report as T | null, createdAt: String(item.createdAt || "") }; }), [hostId, tool], { passSignal: true, refresh: tick, dedupKey: `security-report:${hostId}:${tool}` });
}

function LynisCard({ hostId, tick, installed, version, running, onScan, onInstall, installing }: { hostId: string; tick: number; installed?: boolean; version?: string; running: boolean; onScan: () => void; onInstall: () => void; installing: boolean }) {
  const { tx } = useI18n();
  const report = useReport<LynisReport>(hostId, "lynis", tick);
  const [open, setOpen] = useState(false);
  const data = report.data?.report;
  const index = data?.hardeningIndex ?? 0;
  return (
    <Card>
      <ToolHeader title={tx("加固检查 · Lynis", "Hardening · Lynis")} description={tx("审计系统配置，给出加固指数与改进建议", "Audits configuration and scores hardening")} installed={installed} version={version} onInstall={onInstall} installing={installing} />
      <CardContent className="space-y-3">
        {data ? <>
          <div className="flex items-end gap-3">
            <span className={cn("text-4xl font-semibold tabular-nums", index >= 75 ? "text-success" : index >= 60 ? "text-warning" : "text-destructive")}>{index}</span>
            <span className="pb-1 text-xs text-muted-foreground">{tx("加固指数（满分 100）", "Hardening index (of 100)")}<br />{formatTimestamp(report.data?.createdAt)}</span>
          </div>
          <div className="flex gap-2 text-xs"><Badge variant={data.warnings.length ? "danger" : "success"}>{tx("警告 {n}", "{n} warnings", { n: data.warnings.length })}</Badge><Badge variant="secondary">{tx("建议 {n}", "{n} suggestions", { n: data.suggestions.length })}</Badge></div>
          {data.warnings.length ? <p className="text-xs text-muted-foreground">{tx("警告已列入「安全事件」，修复后下次检查会自动关闭。", "Warnings are listed under Events and close automatically once fixed.")}</p> : null}
          {data.suggestions.length ? <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setOpen((value) => !value)}>{open ? tx("收起建议", "Hide suggestions") : tx("查看全部建议", "Show suggestions")}</PlainButton> : null}
          {open ? <ul className="max-h-72 space-y-2 overflow-y-auto text-xs">{data.suggestions.map((item, index) => <li key={item.test + index} className="rounded-lg border p-2"><span className="font-mono text-muted-foreground">{item.test}</span> {item.text}{item.solution ? <span className="block text-muted-foreground">{item.solution}</span> : null}</li>)}</ul> : null}
        </> : <p className="text-sm text-muted-foreground">{installed ? tx("还没有检查结果。", "No results yet.") : tx("安装后即可检查。", "Install it to start checking.")}</p>}
        <Button size="sm" variant="outline" onClick={onScan} disabled={!installed || running}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{running ? tx("检查中（约 1–3 分钟）", "Checking (1–3 min)") : tx("立即检查", "Check now")}</Button>
      </CardContent>
    </Card>
  );
}

function ClamCard({ hostId, tick, installed, version, ready, running, onScan, onInstall, installing, onChanged }: { hostId: string; tick: number; installed?: boolean; version?: string; ready?: boolean; running: boolean; onScan: (scope: string) => void; onInstall: () => void; installing: boolean; onChanged: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const report = useReport<ClamReport>(hostId, "clamav", tick);
  const events = useV8Query((signal) => v8Api.listSecurityEvents({ signal, query: `?hostId=${encodeURIComponent(hostId)}&category=malware&limit=50` }).then((value) => (record(value).events || []) as Array<{ id: string; status: string; evidence?: Record<string, string> }>), [hostId], { passSignal: true, refresh: tick, dedupKey: `security-malware:${hostId}` });
  const data = report.data?.report;
  const act = async (eventId: string, action: string) => {
    const messages: Record<string, string> = {
      quarantine: tx("把文件移到隔离区（仅 root 可访问、权限清零），之后可以恢复。确定隔离吗？", "Move the file into the root-only quarantine (it can be restored). Continue?"),
      restore: tx("把文件放回原位置。只有确认是误报时才这样做。确定恢复吗？", "Put the file back. Only do this for a false positive. Continue?"),
      purge: tx("永久删除隔离区里的这个文件，无法恢复。确定删除吗？", "Permanently delete the quarantined file. This cannot be undone. Continue?"),
    };
    if (!await confirm(messages[action], { destructive: action === "purge" })) return;
    try {
      record(await v8Api.securityFileAction(eventId, { action }));
      toast(tx("已完成", "Done"), "");
      onChanged();
    } catch (error) {
      toast(tx("操作失败", "Failed"), errorMessage(error, t));
    }
  };
  const byPath = useMemo(() => new Map((events.data || []).map((event) => [event.evidence?.path || "", event])), [events.data]);
  return (
    <Card>
      {confirmDialog}
      <ToolHeader title={tx("病毒查杀 · ClamAV", "Malware · ClamAV")} description={tx("扫描木马、挖矿程序、Webshell 等恶意文件", "Finds trojans, miners, webshells and other malware")} installed={installed} version={version} onInstall={onInstall} installing={installing} />
      <CardContent className="space-y-3">
        {installed && ready === false ? <p className="text-sm text-warning">{tx("病毒库尚未就绪；扫描时会尝试更新。", "Signatures are not ready; scanning will try to update them.")}</p> : null}
        {data ? <>
          <p className="text-xs text-muted-foreground">{data.scope === "full" ? tx("全盘扫描", "Full scan") : tx("快速扫描", "Quick scan")} · {formatTimestamp(report.data?.createdAt)}</p>
          {data.error ? <p className="text-xs text-destructive">{data.error}</p> : null}
          {data.freshclamError ? <p className="text-xs text-warning">{tx("病毒库更新失败，使用的是已有的病毒库：", "Signature update failed; the existing database was used: ")}{data.freshclamError}</p> : null}
          {data.detections.length === 0 && (data.error || data.verified !== true) ? <p className="text-sm text-warning">{tx("扫描未验证完成，请重新扫描", "Scan completion is not verified; run a new scan")}</p> : data.detections.length === 0 ? <p className="flex items-center gap-1 text-sm text-success"><ShieldCheck className="h-4 w-4" />{tx("未发现恶意文件", "No malware found")}</p> : (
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
                      {state === "quarantine" ? <><Badge variant="success">{tx("已隔离", "Quarantined")}</Badge><Button size="sm" variant="ghost" onClick={() => void act(event.id, "restore")}>{tx("恢复", "Restore")}</Button><Button size="sm" variant="ghost" onClick={() => void act(event.id, "purge")}>{tx("永久删除", "Delete")}</Button></>
                        : state === "purge" ? <Badge variant="secondary">{tx("已删除", "Deleted")}</Badge>
                        : <Button size="sm" onClick={() => void act(event.id, "quarantine")}>{tx("一键隔离", "Quarantine")}</Button>}
                    </span> : null}
                  </li>
                );
              })}
            </ul>
          )}
        </> : <p className="text-sm text-muted-foreground">{installed ? tx("还没有扫描结果。", "No results yet.") : tx("安装后即可扫描。", "Install it to start scanning.")}</p>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={() => onScan("quick")} disabled={!installed || running}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{running ? tx("扫描中…", "Scanning…") : tx("快速扫描", "Quick scan")}</Button>
          <Button size="sm" variant="ghost" onClick={() => onScan("full")} disabled={!installed || running}>{tx("全盘扫描", "Full scan")}</Button>
        </div>
        {installed && <ClamSignatures hostId={hostId} />}
      </CardContent>
    </Card>
  );
}

function BanCard({ hostId, tick, tools, onInstall, installing, onChanged }: { hostId: string; tick: number; tools?: Tools; onInstall: () => void; installing: boolean; onChanged: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const report = useReport<BanReport>(hostId, "fail2ban", tick);
  const [ip, setIp] = useState("");
  const [busy, setBusy] = useState("");
  const data = report.data?.report;
  const setup = async () => {
    if (!await confirm(tx("将为 SSH 开启 fail2ban 防护：短时间内多次登录失败的 IP 会被自动封禁。白名单里的 IP 和面板连接所用的地址不会被封。确定开启吗？", "Turn on fail2ban for SSH: addresses that fail to log in repeatedly are banned automatically. Whitelisted addresses and the panel's own address are never banned. Continue?"), { confirmLabel: tx("开启防护", "Turn on") })) return;
    setBusy("setup");
    try {
      record(await v8Api.setupSecurityFail2ban(hostId));
      toast(tx("已开启", "Enabled"), tx("SSH 暴力破解防护已生效。", "SSH brute-force protection is active."));
      onChanged();
    } catch (error) {
      toast(tx("开启失败", "Failed"), errorMessage(error, t));
    } finally { setBusy(""); }
  };
  const setBan = async (address: string, ban: boolean, jail = "sshd") => {
    if (ban && !await confirm(tx("封禁 {ip} 访问这台主机的 SSH 吗？", "Ban {ip} from this host's SSH?", { ip: address }), { destructive: true })) return;
    setBusy(address);
    try {
      record(await v8Api.setSecurityBan(hostId, { jail, ip: address, ban }));
      toast(ban ? tx("已封禁", "Banned") : tx("已解封", "Unbanned"), address);
      if (ban) setIp("");
      onChanged();
    } catch (error) {
      toast(tx("操作失败", "Failed"), errorMessage(error, t));
    } finally { setBusy(""); }
  };
  return (
    <Card>
      {confirmDialog}
      <ToolHeader title={tx("防暴力破解 · fail2ban", "Brute force · fail2ban")} description={tx("自动封禁反复登录失败的来源 IP", "Bans addresses that keep failing to log in")} installed={tools?.fail2ban} onInstall={onInstall} installing={installing} />
      <CardContent className="space-y-3">
        {!tools?.fail2ban ? <p className="text-sm text-muted-foreground">{tx("安装后即可开启防护。", "Install it to turn protection on.")}</p> : <>
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <Badge variant={tools.fail2banActive ? "success" : "warning"}>{tools.fail2banActive ? tx("运行中", "Running") : tx("未运行", "Stopped")}</Badge>
            <Badge variant={tools.fail2banPanel ? "success" : "secondary"}>{tools.fail2banPanel ? tx("SSH 防护已开启", "SSH protection on") : tx("SSH 防护未开启", "SSH protection off")}</Badge>
          </div>
          <Button size="sm" variant={tools.fail2banPanel ? "outline" : "default"} onClick={() => void setup()} disabled={busy === "setup"}>{busy === "setup" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ShieldCheck className="h-4 w-4" />}{tools.fail2banPanel ? tx("重新应用设置与白名单", "Re-apply settings and whitelist") : tx("一键开启 SSH 防护", "Turn on SSH protection")}</Button>
          {data?.jails?.length ? data.jails.map((jail) => (
            <div key={jail.name} className="space-y-1 rounded-lg border p-2 text-xs">
              <p className="font-medium">{jail.name} <span className="font-normal text-muted-foreground">{tx("累计失败 {f} · 累计封禁 {b} · 当前封禁 {c}", "{f} failures · {b} bans · {c} banned now", { f: jail.totalFailed, b: jail.totalBanned, c: jail.currentlyBanned })}</span></p>
              {jail.banned.map((address) => <div key={address} className="flex items-center justify-between font-mono"><span>{address}</span><Button size="sm" variant="ghost" disabled={busy === address} onClick={() => void setBan(address, false, jail.name)}><Unlock className="h-3.5 w-3.5" />{tx("解封", "Unban")}</Button></div>)}
            </div>
          )) : tools.fail2banActive ? <p className="text-xs text-muted-foreground">{tx("当前没有被封禁的 IP。", "Nothing is banned right now.")}</p> : null}
          {tools.fail2banPanel ? <div className="flex gap-2">
            <Input value={ip} onChange={(event) => setIp(event.target.value.trim())} placeholder={tx("手动封禁 IP", "Ban an IP")} aria-label={tx("手动封禁 IP", "Ban an IP")} className="h-8 min-w-0 flex-1 rounded-lg border bg-background px-2 font-mono text-xs" />
            <Button size="sm" variant="outline" disabled={!isIP(ip) || busy === ip} onClick={() => void setBan(ip, true)}><Ban className="h-3.5 w-3.5" />{tx("封禁", "Ban")}</Button>
          </div> : null}
          {report.data?.createdAt ? <p className="text-xs text-muted-foreground">{tx("状态更新于 {t}，每 5 分钟自动刷新", "Updated {t}; refreshed every 5 minutes", { t: formatTimestamp(report.data.createdAt) })}</p> : null}
        </>}
      </CardContent>
    </Card>
  );
}

export interface SecuritySettingsValue { autoScan: boolean; scanHour: number; clamavScope: string; watchBans: boolean; fail2ban: { maxRetry: number; findTime: number; banTime: number }; webAutoBlock?: boolean; webBlockHours?: number; weeklyReport?: boolean }

export function SecuritySettingsPanel() {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const settings = useV8Query((signal) => v8Api.getSecuritySettings({ signal }).then((value) => record(value).settings as SecuritySettingsValue), [], { passSignal: true, dedupKey: "security-settings" });
  const [form, setForm] = useState<SecuritySettingsValue | null>(null);
  const [saving, setSaving] = useState(false);
  useEffect(() => { if (settings.data && !form) setForm(settings.data); }, [settings.data, form]);
  if (settings.error) return <p role="alert" className="text-sm text-destructive">{errorMessage(settings.error, t)}</p>;
  if (!form) return <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />;
  const save = async () => {
    setSaving(true);
    try {
      const saved = record(await v8Api.saveSecuritySettings(form)).settings as SecuritySettingsValue;
      setForm(saved);
      toast(tx("已保存", "Saved"), tx("fail2ban 参数需要在各主机上点「重新应用设置与白名单」后生效。", "fail2ban values take effect after Re-apply on each host."));
    } catch (error) {
      toast(tx("保存失败", "Failed"), errorMessage(error, t));
    } finally { setSaving(false); }
  };
  const input = "h-9 w-28 rounded-lg border bg-background px-2 text-sm";
  const row = "flex flex-wrap items-center justify-between gap-3 py-3";
  return (
    <Card>
      <CardHeader><CardTitle className="text-base">{tx("自动防护", "Automatic protection")}</CardTitle><CardDescription>{tx("面板按计划在已安装工具的主机上自动检查。", "The panel checks hosts that have the tools on a schedule.")}</CardDescription></CardHeader>
      <CardContent className="divide-y">
        <label className="flex items-center justify-between gap-3 py-3"><span className="min-w-0 flex-1"><span className="block text-sm font-medium">{tx("每日自动检查与查杀", "Daily check and scan")}</span><span className="text-xs text-muted-foreground">{tx("每天在设定时间对所有启用的主机运行一次（只读）：SSH、防火墙与端口、漏洞与安全更新、文件完整性与进程、网站后门（Webshell）、容器安全，以及已安装的 Lynis、ClamAV 与 Rootkit Hunter。", "Once a day at the set hour, on every enabled host (read-only): SSH, firewall and ports, vulnerabilities, file integrity and processes, webshells and containers, plus Lynis, ClamAV and Rootkit Hunter where installed.")}</span></span><Checkbox checked={form.autoScan} onChange={(event) => setForm({ ...form, autoScan: event.target.checked })} /></label>
        <label className={row}><span className="text-sm">{tx("运行时间（服务器时间，整点）", "Hour (server time)")}</span><Select className={`w-auto ${input}`} value={form.scanHour} onChange={(event) => setForm({ ...form, scanHour: Number(event.target.value) })}>{Array.from({ length: 24 }, (_, hour) => <option key={hour} value={hour}>{`${hour}:00`}</option>)}</Select></label>
        <label className={row}><span className="text-sm">{tx("每日查杀范围", "Daily scan scope")}</span><Select className={`w-auto ${input}`} value={form.clamavScope} onChange={(event) => setForm({ ...form, clamavScope: event.target.value })}><option value="quick">{tx("快速", "Quick")}</option><option value="full">{tx("全盘", "Full")}</option></Select></label>
        <label className={row}><span><span className="block text-sm font-medium">{tx("监控封禁情况", "Watch bans")}</span><span className="text-xs text-muted-foreground">{tx("每 5 分钟读取 fail2ban，被封禁的 IP 记为安全事件", "Reads fail2ban every 5 minutes and records banned IPs")}</span></span><Checkbox checked={form.watchBans} onChange={(event) => setForm({ ...form, watchBans: event.target.checked })} /></label>
        <div className={row}><span className="text-sm">{tx("失败几次封禁", "Failures before a ban")}</span><Input type="number" min={2} max={50} className={`w-auto ${input}`} value={form.fail2ban.maxRetry} onChange={(event) => setForm({ ...form, fail2ban: { ...form.fail2ban, maxRetry: Number(event.target.value) } })} aria-label={tx("失败几次封禁", "Failures before a ban")} /></div>
        <div className={row}><span className="text-sm">{tx("统计窗口（分钟）", "Window (minutes)")}</span><Input type="number" min={1} max={1440} className={`w-auto ${input}`} value={Math.round(form.fail2ban.findTime / 60)} onChange={(event) => setForm({ ...form, fail2ban: { ...form.fail2ban, findTime: Number(event.target.value) * 60 } })} aria-label={tx("统计窗口（分钟）", "Window (minutes)")} /></div>
        <div className={row}><span className="text-sm">{tx("封禁时长（分钟，-1 为永久）", "Ban length (minutes, -1 = forever)")}</span><Input type="number" min={-1} max={43200} className={`w-auto ${input}`} value={form.fail2ban.banTime === -1 ? -1 : Math.round(form.fail2ban.banTime / 60)} onChange={(event) => { const minutes = Number(event.target.value); setForm({ ...form, fail2ban: { ...form.fail2ban, banTime: minutes === -1 ? -1 : minutes * 60 } }); }} aria-label={tx("封禁时长", "Ban length")} /></div>
        <label className={row}><span><span className="block text-sm font-medium">{tx("自动封禁 Web 攻击来源", "Block web attackers automatically")}</span><span className="text-xs text-muted-foreground">{tx("在开启了「主机防护」的主机上，每 10 分钟分析一次访问日志，命令执行、Webshell 访问或大量注入的来源会被禁止访问 80/443。白名单地址和面板自己的地址不会被封。", "On hosts with the host guard, access logs are analysed every 10 minutes and sources of command execution, webshell access or mass injection lose access to ports 80/443. Whitelisted addresses and the panel's own are never blocked.")}</span></span><Checkbox checked={Boolean(form.webAutoBlock)} onChange={(event) => setForm({ ...form, webAutoBlock: event.target.checked })} /></label>
        <label className={row}><span className="text-sm">{tx("自动封禁时长", "Automatic block length")}</span><Select className={`w-auto ${input}`} value={form.webBlockHours ?? 24} onChange={(event) => setForm({ ...form, webBlockHours: Number(event.target.value) })}><option value={1}>{tx("1 小时", "1 hour")}</option><option value={24}>{tx("24 小时", "24 hours")}</option><option value={168}>{tx("7 天", "7 days")}</option><option value={0}>{tx("永久", "Permanent")}</option></Select></label>
        <label className={row}><span><span className="block text-sm font-medium">{tx("每周安全报告", "Weekly security report")}</span><span className="text-xs text-muted-foreground">{tx("每周一 9:00 把上周的安全报告（评分、新发现与已处理的事件、需要优先处理的问题）发到订阅了「安全」的通知渠道。完整报告可在「安全报告」中查看和下载。", "Every Monday at 09:00 last week's report (score, new and handled events, what to handle first) goes to the notification channels subscribed to security. The full report can be viewed and downloaded under Reports.")}</span></span><Checkbox checked={form.weeklyReport ?? true} onChange={(event) => setForm({ ...form, weeklyReport: event.target.checked })} /></label>
        <div className="pt-4"><Button onClick={() => void save()} disabled={saving}>{saving ? <Loader2 className="h-4 w-4 animate-spin" /> : null}{tx("保存", "Save")}</Button></div>
      </CardContent>
    </Card>
  );
}
