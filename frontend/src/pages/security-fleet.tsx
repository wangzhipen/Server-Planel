import "@/i18n/pages/security-polish";
import { DataTable, type DataColumn } from "@/components/data-table";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ErrorNotice } from "@/components/error-notice";
import { useEffect, useMemo, useState } from "react";
import { Ban, CheckCircle2, Loader2, Play, RotateCcw, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/security-fleet";

type JsonRecord = Record<string, unknown>;

export interface HostPosture {
  hostId: string;
  name: string;
  group?: string;
  os: string;
  enabled: boolean;
  state: "unchecked" | "failed" | "unreachable" | "ok" | "warning" | "risk";
  score: number | null;
  open: number;
  severity: Record<string, number>;
  lastChecks: Record<string, string>;
  lastJob?: { tool: string; status: string; startedAt: string; error?: string };
  tools?: { clamavReady?: boolean; trivy?: boolean; lynis: boolean; clamav: boolean; fail2ban: boolean; fail2banActive: boolean; fail2banPanel: boolean; rkhunter?: boolean; error?: string; checkedAt?: string };
  stateReason?: string;
}

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}


// Every host gets the environment "physical" unless someone set another, so
// that default says nothing as a group.
function groupOf(item: { group?: string }) {
  return item.group && item.group !== "physical" ? item.group : "";
}

const osNames: Record<string, string> = { linux: "Linux", windows: "Windows", darwin: "macOS", macos: "macOS", freebsd: "FreeBSD" };
function osName(os: string) {
  return osNames[os.toLowerCase()] || os;
}
export function useStateLabels() {
  const { t, tx } = useI18n();
  return useMemo(() => ({
    label: (state: string) => ({ ok: t("securityFleet.healthy"), risk: t("securityFleet.atRisk"), warning: t("securityFleet.attention"), unchecked: t("securityFleet.notChecked"), failed: t("securityFleet.checkFailed"), unreachable: t("securityFleet.unreachable") } as Record<string, string>)[state] || state,
    variant: (state: string): "success" | "danger" | "warning" | "secondary" | "outline" => ({ ok: "success", risk: "danger", warning: "warning", failed: "danger", unreachable: "outline" } as Record<string, "success" | "danger" | "warning" | "outline">)[state] || "secondary",
  }), [tx]);
}

// Action groups shown in the batch menu; labels come from the server.
const ACTION_GROUPS: Array<{ zh: string; en: string; actions: string[]; risky?: string[] }> = [
  { zh: "检测", en: "Checks", actions: ["fullscan", "tools", "ssh", "firewall", "hardening", "vuln", "integrity", "weblog", "webshell", "rkhunter", "container", "lynis", "clamav-quick", "clamav-full", "fail2ban-refresh"] },
  { zh: "修复", en: "Remediation", actions: ["patch", "integrity-accept", "hardening-rollback"], risky: ["patch", "integrity-accept", "hardening-rollback"] },
  { zh: "防护策略", en: "Protection", actions: ["fail2ban-setup", "start-fail2ban", "restart-fail2ban", "stop-fail2ban", "fw-rollback"], risky: ["stop-fail2ban", "fw-rollback"] },
  { zh: "组件", en: "Components", actions: ["precheck", "install-lynis", "install-clamav", "install-fail2ban", "install-rkhunter", "upgrade-lynis", "upgrade-clamav", "upgrade-fail2ban", "upgrade-rkhunter", "repair-lynis", "repair-clamav", "repair-fail2ban", "repair-rkhunter", "uninstall-lynis", "uninstall-clamav", "uninstall-fail2ban", "uninstall-rkhunter"], risky: ["uninstall-lynis", "uninstall-clamav", "uninstall-fail2ban", "uninstall-rkhunter"] },
];

export function useActionCatalog() {
  return useV8Query((signal) => v8Api.listSecurityComponents({ signal }).then((value) => record(value)), [], { passSignal: true, dedupKey: "security-components", cacheTtlMs: 60000 });
}

export function impactOf(action: string, tx: (zh: string, en: string) => string) {
  if (action.startsWith("install-") || action.startsWith("upgrade-") || action.startsWith("repair-")) return tx("通过系统包管理器修改软件包（需要时启用 EPEL）。不影响业务服务。", "Changes packages through the system package manager (enabling EPEL if needed). Business services are not touched.");
  if (action.startsWith("uninstall-")) return tx("卸载该组件；对应的检测与防护会停止。卸载 fail2ban 会同时移除面板写入的规则，已封禁的 IP 会被解封。", "Removes the component and stops its checks or protection. Removing fail2ban also removes the panel's rules and lifts current bans.");
  if (action === "fail2ban-setup") return tx("写入 /etc/fail2ban/jail.d/server-panel.local 并重载 fail2ban。白名单 IP 与面板连接地址不会被封；若 fail2ban 拒绝新配置会自动恢复旧配置。", "Writes the panel's jail file and reloads fail2ban. Whitelisted addresses and the panel's own address are never banned; a rejected configuration is rolled back automatically.");
  if (action === "patch") return tx("通过包管理器只安装发行版标记为安全更新的软件包（dnf/yum --security；apt 仅 -security 仓库），完成后自动复测。会替换软件包，相关服务可能被重启；内核更新需重启主机后生效，面板不会自动重启。如需回退，RPM 系统可在主机上执行 dnf history undo。", "Installs only the packages the distribution marks as security updates (dnf/yum --security; apt -security pockets only), then re-tests. Packages are replaced and related services may restart; kernel updates need a host reboot, which the panel does not do. On RPM systems, dnf history undo can revert it.");
  if (action === "fullscan") return tx("依次运行全部检查（只读）：SSH、防火墙、系统加固、文件完整性与进程（含反弹 Shell）、网站访问日志、漏洞、网站后门（Webshell）、容器安全，以及已安装的 Lynis、ClamAV 快速扫描和 Rootkit 检查。需要几分钟到几十分钟，扫描期间会占用一定 CPU 与磁盘 IO。", "Runs every read-only check in turn: SSH, firewall, hardening, integrity and processes (including reverse shells), web logs, vulnerabilities, webshells and containers, plus Lynis, a ClamAV quick scan and the rootkit check where installed. Takes minutes and uses some CPU and disk IO.");
  if (action === "webshell") return tx("只读：扫描网站目录中的脚本文件内容，大站点可能需要几分钟。", "Read-only: reads script files in the website directories; large sites take a few minutes.");
  if (action === "rkhunter") return tx("只读：运行 Rootkit Hunter 检查，约 1–3 分钟，低优先级。首次运行会记录当前文件属性作为基准。", "Read-only: runs Rootkit Hunter, 1–3 minutes at low priority. The first run records the current file properties.");
  if (action === "container") return tx("只读：读取正在运行的容器配置；装有 Trivy 时扫描镜像漏洞（会下载漏洞库）。", "Read-only: reads running containers' settings; with Trivy installed, scans images (downloads its vulnerability database).");
  if (action === "hardening") return tx("只读：读取内核参数与敏感文件权限。", "Read-only: reads kernel parameters and file permissions.");
  if (action === "weblog") return tx("只读：分析网站访问日志最近 2 万行。", "Read-only: analyses the last 20,000 lines of each access log.");
  if (action === "hardening-rollback") return tx("把内核参数、文件权限和面板写入的 sysctl 配置恢复到上一次加固之前的值。", "Restores kernel parameters, file permissions and the panel's sysctl file to the values before the last hardening.");
  if (action === "policy-hardening") return tx("修改内核参数（立即生效并写入 /etc/sysctl.d/90-server-panel-hardening.conf）和敏感文件权限；不影响业务服务。执行前记录原值，任何一项验证失败会整体恢复。", "Changes kernel parameters (live and in /etc/sysctl.d/90-server-panel-hardening.conf) and file permissions; services are unaffected. Previous values are recorded and everything is restored if any item fails verification.");
  if (action === "integrity") return tx("只读：计算关键文件与系统命令的哈希、读取自启服务、计划任务和进程。第一次检查会把当前状态记为基线。", "Read-only: hashes key files and system commands and reads startup services, scheduled tasks and processes. The first check records the baseline.");
  if (action === "integrity-accept") return tx("把当前的文件、自启服务和计划任务记为新的基线，与旧基线的差异将不再提示。只在确认这些变化是你自己做的之后执行。可疑进程和软件包校验不受影响。", "Records the current files, services and scheduled tasks as the new baseline; differences from the old baseline stop being reported. Only do this once you know the changes were yours. Suspicious processes and package checks are unaffected.");
  if (action === "vuln") return tx("只读：比对发行版安全公告与已安装版本（会刷新包管理器元数据）。", "Read-only: matches distribution advisories against installed versions (refreshes package metadata).");
  if (action === "fw-rollback") return tx("把主机防火墙恢复到面板上一次成功下发防火墙策略之前的备份；之后通过其他方式做的修改会被覆盖。", "Restores the host firewall to the backup taken before the panel's last confirmed firewall change; later changes made by other means are overwritten.");
  if (action === "firewall") return tx("只读：读取防火墙规则与监听端口。首次会在主机写入面板的防火墙辅助脚本（/var/lib/server-panel/security/fw.sh）。", "Read-only: reads firewall rules and listening sockets. The first run places the panel's firewall helper at /var/lib/server-panel/security/fw.sh.");
  if (action === "stop-fail2ban") return tx("停止 SSH 防爆破，已封禁的 IP 会被解封。", "Stops SSH brute-force protection and lifts current bans.");
  if (action.endsWith("-fail2ban")) return tx("控制 fail2ban 服务。", "Controls the fail2ban service.");
  if (action.startsWith("clamav")) return tx("在主机后台以最低优先级扫描文件，期间会占用一定的磁盘 IO。只读，不修改文件。", "Scans files in the background at the lowest priority; uses some disk IO. Read-only.");
  return tx("只读检查，不修改主机。", "Read-only; nothing on the host changes.");
}

/** Live view of one Security Center task from the shared Task Center. */
export function TaskProgress({ taskId, onFinished, onStep, onReplace }: { taskId: string; onFinished?: () => void; onStep?: () => void; onReplace: (taskId: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [tick, setTick] = useState(0);
  const task = useV8Query((signal) => v8Api.getTask(taskId, { signal }).then((value) => record(value)), [taskId], { passSignal: true, refresh: tick, dedupKey: `security-task:${taskId}` });
  const item = (task.data?.task || {}) as JsonRecord;
  const stages = (task.data?.stages || []) as Array<JsonRecord>;
  const status = String(item.status || "");
  const terminal = ["success", "failed", "cancelled", "interrupted"].includes(status);
  // Each host that finishes changes the scores, so refresh them right away
  // instead of only when the whole batch is done.
  const settled = stages.filter((stage) => ["success", "failed", "cancelled"].includes(String(stage.status))).length;
  useEffect(() => {
    if (settled > 0 && !terminal) onStep?.();
  }, [settled]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (terminal) { onFinished?.(); return; }
    const timer = window.setTimeout(() => setTick((value) => value + 1), 3000);
    return () => window.clearTimeout(timer);
  }, [terminal, tick]); // eslint-disable-line react-hooks/exhaustive-deps
  const cancel = async () => {
    try { record(await v8Api.cancelTask(taskId)); setTick((value) => value + 1); } catch (error) { toast(t("securityFleet.couldNotCancel"), errorMessage(error, t)); }
  };
  const retry = async () => {
    try {
      const next = record(await v8Api.retryTask(taskId)).task as JsonRecord;
      if (next?.id) onReplace(String(next.id));
    } catch (error) { toast(t("securityFleet.couldNotRetry"), errorMessage(error, t)); }
  };
  const statusLabel = ({ queued: t("securityFleet.queued"), running: t("securityFleet.running"), cancelling: t("securityFleet.cancelling"), success: t("securityFleet.succeeded"), failed: t("securityFleet.failed"), cancelled: t("securityFleet.cancelled"), interrupted: t("securityFleet.interrupted") } as Record<string, string>)[status] || status;
  return (
    <Card className="border-primary/30">
      <CardContent className="space-y-3 pt-5">
        {task.error ? <ErrorNotice error={task.error} onRetry={task.reload} compact /> : null}
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{String(item.name || t("securityFleet.loading"))}</span>
          <Badge variant={status === "success" ? "success" : status === "failed" || status === "interrupted" ? "danger" : "secondary"}>{!terminal && status ? <Loader2 className="h-3 w-3 animate-spin" /> : null}{statusLabel}</Badge>
          <span className="text-sm text-muted-foreground">{String(item.message || "")}</span>
          <span className="ml-auto flex gap-2">
            {!terminal && status ? <Button size="sm" variant="outline" onClick={() => void cancel()}><XCircle className="h-4 w-4" />{t("securityFleet.cancel")}</Button> : null}
            {(status === "failed" || status === "cancelled" || status === "interrupted") ? <Button size="sm" variant="outline" onClick={() => void retry()}><RotateCcw className="h-4 w-4" />{t("securityFleet.retryUnsuccessfulHosts")}</Button> : null}
          </span>
        </div>
        <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className="h-full bg-primary transition-all" style={{ width: `${Number(item.progress || 0)}%` }} /></div>
        <div className="divide-y rounded-lg border text-sm">
          {stages.map((stage) => {
            const state = String(stage.status || "queued");
            return (
              <div key={String(stage.sequence)} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                {state === "success" ? <CheckCircle2 className="h-4 w-4 text-success" /> : state === "failed" ? <XCircle className="h-4 w-4 text-destructive" /> : state === "running" ? <Loader2 className="h-4 w-4 animate-spin text-primary" /> : state === "cancelled" ? <Ban className="h-4 w-4 text-muted-foreground" /> : <span className="h-4 w-4 rounded-full border" />}
                <span className="w-36 truncate font-medium">{String(stage.name)}</span>
                <span className={cn("min-w-0 flex-1 break-all text-xs", state === "failed" ? "text-destructive" : "text-muted-foreground")}>{state === "queued" ? t("securityFleet.waiting") : state === "running" ? t("securityFleet.running2") : String(stage.message || "")}</span>
              </div>
            );
          })}
        </div>
        <p className="text-xs text-muted-foreground">{t("securityFleet.theTaskIsAlso")}</p>
      </CardContent>
    </Card>
  );
}

const lastCheck = (item: HostPosture) => Object.values(item.lastChecks || {}).sort().pop() || "";

/** All managed hosts with their real security state and batch actions. */
export function FleetPanel({ postures, onOpenHost, onChanged }: { postures: HostPosture[]; onOpenHost: (hostId: string) => void; onChanged: () => void }) {
  const { tx, t, language } = useI18n();
  const { toast } = useToast();
  const states = useStateLabels();
  const [confirm, confirmDialog] = useConfirm();
  const catalog = useActionCatalog();
  const labels = (catalog.data?.actions || {}) as Record<string, string>;
  const [action, setAction] = useState("lynis");
  const [taskId, setTaskId] = useState("");
  const [busy, setBusy] = useState(false);
  const actionLabel = (key: string) => language === "en-US" ? key : labels[key] || key;
  const run = async (chosen: HostPosture[]) => {
    const hostIds = chosen.map((item) => item.hostId);
    if (!hostIds.length) return;
    const names = chosen.map((item) => item.name || item.hostId).join(listSep());
    const risky = ACTION_GROUPS.some((group) => group.risky?.includes(action));
    const ok = await confirm(`${t("securityFleet.action")}：${actionLabel(action)}\n${t("securityFleet.hosts")}（${hostIds.length}）：${names}\n${t("securityFleet.impact")}：${impactOf(action, tx)}\n${t("securityFleet.upTo3Hosts")}`, { title: t("securityFleet.confirmBatch"), confirmLabel: t("securityFleet.run"), destructive: risky });
    if (!ok) return;
    setBusy(true);
    try {
      const task = record(await v8Api.startSecurityBatch({ action, hostIds })).task as JsonRecord;
      setTaskId(String(task.id));
    } catch (error) {
      toast(t("securityFleet.couldNotStart"), errorMessage(error, t));
    } finally { setBusy(false); }
  };
  const columns: DataColumn<HostPosture>[] = [
    { key: "host", header: t("securityFleet.host"), value: (item) => item.name || item.hostId, required: true, cell: (item) => <><PlainButton type="button" className="font-medium text-primary hover:underline" onClick={() => onOpenHost(item.hostId)}>{item.name || item.hostId}</PlainButton><span className="block text-xs text-muted-foreground">{item.os && item.os !== "unknown" ? osName(item.os) : t("securityFleet.unknownOsIdentifiedBy")}{groupOf(item) ? ` · ${groupOf(item)}` : ""}</span></> },
    { key: "state", header: t("securityFleet.state"), value: (item) => states.label(item.state), cell: (item) => <><Badge variant={states.variant(item.state)}>{states.label(item.state)}</Badge>{item.stateReason ? <span className="block max-w-[14rem] truncate text-xs text-muted-foreground" title={item.stateReason}>{item.stateReason}</span> : null}</> },
    { key: "score", header: t("securityFleet.score"), value: (item) => item.score ?? null, className: "tabular-nums", cell: (item) => <>{item.score === null || item.score === undefined ? <span className="text-muted-foreground">—</span> : item.score}</> },
    { key: "open", header: t("securityFleet.open"), value: (item) => item.open, cell: (item) => <>{item.open ? <span className="text-destructive">{item.open}</span> : 0}</> },
    { key: "components", header: t("securityFleet.components"), className: "text-xs", cell: (item) => <>{item.tools ? <span className="grid w-max grid-cols-2 gap-1">{(["lynis", "clamav", "fail2ban", "rkhunter"] as const).map((tool) => <Badge key={tool} variant={item.tools?.[tool] ? "success" : "outline"}>{tool}</Badge>)}</span> : <span className="text-muted-foreground">{t("securityFleet.unknown")}</span>}</> },
    { key: "checked", header: t("securityFleet.lastChecked"), value: (item) => lastCheck(item), className: "whitespace-nowrap text-xs text-muted-foreground", cell: (item) => <>{lastCheck(item) ? formatTimestamp(lastCheck(item)) : t("securityFleet.never")}</> },
  ];
  return (
    <div className="space-y-4">
      {confirmDialog}
      {taskId ? <TaskProgress taskId={taskId} onFinished={onChanged} onStep={onChanged} onReplace={setTaskId} /> : null}
      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="text-base">{t("securityFleet.allHosts")}</CardTitle>
          <CardDescription>{t("securityFleet.statesComeFromReal")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <DataTable
            id="security-fleet"
            columns={columns}
            rows={postures}
            rowKey={(item) => item.hostId}
            exportName="security-hosts"
            filters={[
              { key: "state", label: t("securityFleet.state"), value: (item) => item.state, options: ["risk", "warning", "failed", "unreachable", "unchecked", "ok"].map((key) => ({ value: key, label: states.label(key) })) },
              { key: "os", label: t("securityFleet.system"), value: (item) => item.os && item.os !== "unknown" ? osName(item.os) : t("securityPolish.osUnknown") },
              ...(postures.some((item) => groupOf(item)) ? [{ key: "group", label: t("securityFleet.group"), value: (item: HostPosture) => groupOf(item) }] : []),
            ]}
            bulkActions={(chosen) => <>
              <Select className="h-8 w-auto bg-card text-sm" value={action} onChange={(event) => setAction(event.target.value)} aria-label={t("securityFleet.batchAction")}>
                {ACTION_GROUPS.map((group) => <optgroup key={group.zh} label={language === "en-US" ? group.en : group.zh}>{group.actions.map((key) => <option key={key} value={key}>{actionLabel(key)}</option>)}</optgroup>)}
              </Select>
              <Button size="sm" onClick={() => void run(chosen)} disabled={busy}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{t("securityFleet.run2")}</Button>
            </>}
          />
        </CardContent>
      </Card>
    </div>
  );
}

/** The open-source engines the panel manages, with license and data scope. */
export function ComponentsPanel({ postures }: { postures: HostPosture[] }) {
  const { t } = useI18n();
  const catalog = useActionCatalog();
  const components = (catalog.data?.components || []) as Array<{ id: string; name: string; license: string; site: string; purpose: string; dataScope: string; impact: string; resident: boolean }>;
  return (
    <div className="space-y-4">
      <p className="text-sm text-muted-foreground">{t("securityFleet.theSecurityCenterUses")}</p>
      <div className="grid gap-4 lg:grid-cols-3">
        {components.map((item) => (
          <Card key={item.id}>
            <CardHeader className="pb-2"><CardTitle className="text-base">{item.name}</CardTitle><CardDescription>{item.purpose} · {item.license} · {item.resident ? t("securityFleet.residentService") : t("securityFleet.runsOnDemand")}</CardDescription></CardHeader>
            <CardContent className="space-y-2 text-xs">
              <p><span className="text-muted-foreground">{t("securityFleet.data")}</span>{item.dataScope}</p>
              <p><span className="text-muted-foreground">{t("securityFleet.impact2")}</span>{item.impact}</p>
              <a className="text-primary hover:underline" href={item.site} target="_blank" rel="noreferrer">{item.site}</a>
            </CardContent>
          </Card>
        ))}
      </div>
      <Card>
        <CardHeader className="pb-2"><CardTitle className="text-base">{t("securityFleet.componentsPerHost")}</CardTitle><CardDescription>{t("securityFleet.fromTheLatestComponent")}</CardDescription></CardHeader>
        <CardContent>
          <div className="overflow-x-auto">
            <Table className="min-w-[36rem]">
              <TableHeader><TableRow><TableHead>{t("securityFleet.host")}</TableHead><TableHead>Lynis</TableHead><TableHead>ClamAV</TableHead><TableHead>fail2ban</TableHead><TableHead>Rootkit Hunter</TableHead><TableHead>Trivy</TableHead><TableHead>{t("securityFleet.checked")}</TableHead></TableRow></TableHeader>
              <TableBody>
                {postures.map((item) => (
                  <TableRow key={item.hostId}>
                    <TableCell className="font-medium">{item.name || item.hostId}</TableCell>
                    {/windows/i.test(item.os) ? <TableCell colSpan={5} className="text-xs text-muted-foreground">{t("securityFleet.usesBuiltInWindows")}</TableCell> : item.tools?.error ? <TableCell colSpan={5} className="text-xs text-destructive">{t("securityFleet.unreachable2", { e: item.tools.error })}</TableCell> : !item.tools ? <TableCell colSpan={5} className="text-xs text-muted-foreground">{t("securityFleet.unknown")}</TableCell> : <>
                      <TableCell>{item.tools.lynis ? <Badge variant="success">{t("securityFleet.installed")}</Badge> : <Badge variant="outline">{t("securityFleet.missing")}</Badge>}</TableCell>
                      <TableCell>{item.tools.clamav ? <Badge variant={item.tools.clamavReady === false ? "warning" : "success"}>{item.tools.clamavReady === false ? t("securityFleet.installedSignaturesNotReady") : t("securityFleet.installed")}</Badge> : <Badge variant="outline">{t("securityFleet.missing")}</Badge>}</TableCell>
                      <TableCell>{!item.tools.fail2ban ? <Badge variant="outline">{t("securityFleet.missing")}</Badge> : item.tools.fail2banActive ? <Badge variant="success">{item.tools.fail2banPanel ? t("securityFleet.runningPolicyApplied") : t("securityFleet.runningNoPolicy")}</Badge> : <Badge variant="warning">{t("securityFleet.installedStopped")}</Badge>}</TableCell>
                      <TableCell>{item.tools.rkhunter ? <Badge variant="success">{t("securityFleet.installed")}</Badge> : <Badge variant="outline">{t("securityFleet.missing")}</Badge>}</TableCell>
                      <TableCell>{item.tools.trivy ? <Badge variant="success">{t("securityFleet.installed")}</Badge> : <Badge variant="outline">{t("securityFleet.missingImageVulnerabilitiesUnchecked")}</Badge>}</TableCell>
                    </>}
                    <TableCell className="text-xs text-muted-foreground">{item.tools?.checkedAt ? formatTimestamp(item.tools.checkedAt) : "—"}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
