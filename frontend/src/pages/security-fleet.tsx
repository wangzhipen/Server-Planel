import { ErrorNotice } from "@/components/error-notice";
import { useEffect, useMemo, useState } from "react";
import { useRemembered } from "@/lib/remembered";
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
import { Checkbox } from "@/components/ui/checkbox";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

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

export function useStateLabels() {
  const { tx } = useI18n();
  return useMemo(() => ({
    label: (state: string) => ({ ok: tx("正常", "Healthy"), risk: tx("有风险", "At risk"), warning: tx("需关注", "Attention"), unchecked: tx("未检测", "Not checked"), failed: tx("检测失败", "Check failed"), unreachable: tx("无法连接", "Unreachable") } as Record<string, string>)[state] || state,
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
  const { tx, t } = useI18n();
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
    try { record(await v8Api.cancelTask(taskId)); setTick((value) => value + 1); } catch (error) { toast(tx("无法取消", "Could not cancel"), errorMessage(error, t)); }
  };
  const retry = async () => {
    try {
      const next = record(await v8Api.retryTask(taskId)).task as JsonRecord;
      if (next?.id) onReplace(String(next.id));
    } catch (error) { toast(tx("无法重试", "Could not retry"), errorMessage(error, t)); }
  };
  const statusLabel = ({ queued: tx("排队中", "Queued"), running: tx("执行中", "Running"), cancelling: tx("正在取消", "Cancelling"), success: tx("全部成功", "Succeeded"), failed: tx("部分或全部失败", "Failed"), cancelled: tx("已取消", "Cancelled"), interrupted: tx("已中断", "Interrupted") } as Record<string, string>)[status] || status;
  return (
    <Card className="border-primary/30">
      <CardContent className="space-y-3 pt-5">
        {task.error ? <ErrorNotice error={task.error} onRetry={task.reload} compact /> : null}
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{String(item.name || tx("加载中…", "Loading…"))}</span>
          <Badge variant={status === "success" ? "success" : status === "failed" || status === "interrupted" ? "danger" : "secondary"}>{!terminal && status ? <Loader2 className="h-3 w-3 animate-spin" /> : null}{statusLabel}</Badge>
          <span className="text-sm text-muted-foreground">{String(item.message || "")}</span>
          <span className="ml-auto flex gap-2">
            {!terminal && status ? <Button size="sm" variant="outline" onClick={() => void cancel()}><XCircle className="h-4 w-4" />{tx("取消", "Cancel")}</Button> : null}
            {(status === "failed" || status === "cancelled" || status === "interrupted") ? <Button size="sm" variant="outline" onClick={() => void retry()}><RotateCcw className="h-4 w-4" />{tx("重试未成功的主机", "Retry unsuccessful hosts")}</Button> : null}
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
                <span className={cn("min-w-0 flex-1 break-all text-xs", state === "failed" ? "text-destructive" : "text-muted-foreground")}>{state === "queued" ? tx("等待中", "Waiting") : state === "running" ? tx("执行中…", "Running…") : String(stage.message || "")}</span>
              </div>
            );
          })}
        </div>
        <p className="text-xs text-muted-foreground">{tx("任务同时记录在「任务中心」，可随时查看日志。", "The task is also in Tasks, with its log.")}</p>
      </CardContent>
    </Card>
  );
}

/** All managed hosts with their real security state and batch actions. */
export function FleetPanel({ postures, onOpenHost, onChanged }: { postures: HostPosture[]; onOpenHost: (hostId: string) => void; onChanged: () => void }) {
  const { tx, t, language } = useI18n();
  const { toast } = useToast();
  const states = useStateLabels();
  const [confirm, confirmDialog] = useConfirm();
  const catalog = useActionCatalog();
  const labels = (catalog.data?.actions || {}) as Record<string, string>;
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [stateFilter, setStateFilter] = useRemembered("fleet.state", "");
  const [osFilter, setOsFilter] = useRemembered("fleet.os", "");
  const [groupFilter, setGroupFilter] = useState("");
  const [action, setAction] = useState("lynis");
  const [taskId, setTaskId] = useState("");
  const [busy, setBusy] = useState(false);
  const systems = useMemo(() => [...new Set(postures.map((item) => item.os || "unknown"))], [postures]);
  const groups = useMemo(() => [...new Set(postures.map((item) => item.group || ""))].filter(Boolean).sort(), [postures]);
  const visible = postures.filter((item) => (!stateFilter || item.state === stateFilter) && (!osFilter || (item.os || "unknown") === osFilter) && (!groupFilter || (item.group || "") === groupFilter));
  const toggle = (id: string) => setSelected((current) => { const next = new Set(current); if (next.has(id)) next.delete(id); else next.add(id); return next; });
  const allSelected = visible.length > 0 && visible.every((item) => selected.has(item.hostId));
  const actionLabel = (key: string) => language === "en-US" ? key : labels[key] || key;
  const run = async () => {
    const hostIds = postures.filter((item) => selected.has(item.hostId)).map((item) => item.hostId);
    if (!hostIds.length) return;
    const names = postures.filter((item) => selected.has(item.hostId)).map((item) => item.name || item.hostId).join(listSep());
    const risky = ACTION_GROUPS.some((group) => group.risky?.includes(action));
    const ok = await confirm(`${tx("操作", "Action")}：${actionLabel(action)}\n${tx("范围", "Hosts")}（${hostIds.length}）：${names}\n${tx("影响", "Impact")}：${impactOf(action, tx)}\n${tx("最多同时执行 3 台，单台失败不影响其他主机，可随时取消，失败的主机可重试。", "Up to 3 hosts run at once; one failing never stops the others. You can cancel at any time and retry failed hosts.")}`, { title: tx("确认批量执行", "Confirm batch"), confirmLabel: tx("开始执行", "Run"), destructive: risky });
    if (!ok) return;
    setBusy(true);
    try {
      const task = record(await v8Api.startSecurityBatch({ action, hostIds })).task as JsonRecord;
      setTaskId(String(task.id));
    } catch (error) {
      toast(tx("无法开始", "Could not start"), errorMessage(error, t));
    } finally { setBusy(false); }
  };
  const select = "h-9 rounded-lg border bg-background px-2 text-sm";
  return (
    <div className="space-y-4">
      {confirmDialog}
      {taskId ? <TaskProgress taskId={taskId} onFinished={onChanged} onStep={onChanged} onReplace={setTaskId} /> : null}
      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="text-base">{tx("全部主机", "All hosts")}</CardTitle>
          <CardDescription>{tx("状态来自真实检测结果：没有检测过的主机显示为「未检测」，不会算作安全。", "States come from real results: a host that was never checked shows as Not checked, never as safe.")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Select className={`w-auto ${select}`} value={stateFilter} onChange={(event) => setStateFilter(event.target.value)} aria-label={tx("状态", "State")}>
              <option value="">{tx("全部状态", "All states")}</option>{["risk", "warning", "failed", "unreachable", "unchecked", "ok"].map((key) => <option key={key} value={key}>{states.label(key)}</option>)}
            </Select>
            <Select className={`w-auto ${select}`} value={osFilter} onChange={(event) => setOsFilter(event.target.value)} aria-label={tx("系统", "System")}>
              <option value="">{tx("全部系统", "All systems")}</option>{systems.map((os) => <option key={os} value={os}>{os}</option>)}
            </Select>
            {groups.length ? <Select className={`w-auto ${select}`} value={groupFilter} onChange={(event) => setGroupFilter(event.target.value)} aria-label={tx("分组", "Group")}>
              <option value="">{tx("全部分组", "All groups")}</option>{groups.map((group) => <option key={group} value={group}>{group}</option>)}
            </Select> : null}
            <span className="ml-auto flex flex-wrap items-center gap-2">
              <span className="text-sm text-muted-foreground">{tx("已选 {n} 台", "{n} selected", { n: selected.size })}</span>
              <Select className={`w-auto ${select}`} value={action} onChange={(event) => setAction(event.target.value)} aria-label={tx("批量操作", "Batch action")}>
                {ACTION_GROUPS.map((group) => <optgroup key={group.zh} label={language === "en-US" ? group.en : group.zh}>{group.actions.map((key) => <option key={key} value={key}>{actionLabel(key)}</option>)}</optgroup>)}
              </Select>
              <Button size="sm" onClick={() => void run()} disabled={!selected.size || busy}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{tx("执行", "Run")}</Button>
            </span>
          </div>
          <div className="overflow-x-auto rounded-xl border">
            <table className="w-full min-w-[46rem] text-sm">
              <thead className="whitespace-nowrap bg-muted/40 text-left text-xs text-muted-foreground">
                <tr>
                  <th className="w-10 px-3 py-2"><Checkbox aria-label={tx("全选", "Select all")} checked={allSelected} onChange={() => setSelected(allSelected ? new Set() : new Set(visible.map((item) => item.hostId)))} /></th>
                  <th className="px-3 py-2">{tx("主机", "Host")}</th>
                  <th className="px-3 py-2">{tx("状态", "State")}</th>
                  <th className="px-3 py-2">{tx("评分", "Score")}</th>
                  <th className="px-3 py-2">{tx("待处理", "Open")}</th>
                  <th className="px-3 py-2">{tx("组件", "Components")}</th>
                  <th className="px-3 py-2">{tx("最近检测", "Last checked")}</th>
                </tr>
              </thead>
              <tbody className="divide-y">
                {visible.map((item) => {
                  const last = Object.values(item.lastChecks || {}).sort().pop();
                  return (
                    <tr key={item.hostId} className="hover:bg-muted/30">
                      <td className="px-3 py-2"><Checkbox aria-label={item.name} checked={selected.has(item.hostId)} onChange={() => toggle(item.hostId)} /></td>
                      <td className="px-3 py-2"><PlainButton type="button" className="font-medium text-primary hover:underline" onClick={() => onOpenHost(item.hostId)}>{item.name || item.hostId}</PlainButton><span className="block text-xs text-muted-foreground">{item.os && item.os !== "unknown" ? item.os : tx("系统未知（运行漏洞检查后识别）", "Unknown OS (identified by the vulnerability check)")}{item.group ? ` · ${item.group}` : ""}</span></td>
                      <td className="px-3 py-2"><Badge variant={states.variant(item.state)}>{states.label(item.state)}</Badge>{item.stateReason ? <span className="block max-w-[14rem] truncate text-xs text-muted-foreground" title={item.stateReason}>{item.stateReason}</span> : null}</td>
                      <td className="px-3 py-2 tabular-nums">{item.score === null || item.score === undefined ? <span className="text-muted-foreground">—</span> : item.score}</td>
                      <td className="px-3 py-2">{item.open ? <span className="text-destructive">{item.open}</span> : 0}</td>
                      <td className="px-3 py-2 text-xs">{item.tools ? <span className="grid w-max grid-cols-2 gap-1">{(["lynis", "clamav", "fail2ban", "rkhunter"] as const).map((tool) => <Badge key={tool} variant={item.tools?.[tool] ? "success" : "outline"}>{tool}</Badge>)}</span> : <span className="text-muted-foreground">{tx("未检测", "Unknown")}</span>}</td>
                      <td className="whitespace-nowrap px-3 py-2 text-xs text-muted-foreground">{last ? formatTimestamp(last) : tx("从未", "Never")}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          {!visible.length ? <p className="text-center text-sm text-muted-foreground">{tx("没有符合条件的主机。", "No matching hosts.")}</p> : null}
        </CardContent>
      </Card>
    </div>
  );
}

/** The open-source engines the panel manages, with license and data scope. */
export function ComponentsPanel({ postures }: { postures: HostPosture[] }) {
  const { tx } = useI18n();
  const catalog = useActionCatalog();
  const components = (catalog.data?.components || []) as Array<{ id: string; name: string; license: string; site: string; purpose: string; dataScope: string; impact: string; resident: boolean }>;
  return (
    <div className="space-y-4">
      <p className="text-sm text-muted-foreground">{tx("安全中心使用以下经过审查的开源组件作为底层引擎。安装、升级、修复、卸载、启停都在「全部主机」里选择主机后批量执行；组件没有独立的管理界面。", "The Security Center uses these reviewed open-source engines. Install, upgrade, repair, remove and start/stop them from All hosts; they have no separate console.")}</p>
      <div className="grid gap-4 lg:grid-cols-3">
        {components.map((item) => (
          <Card key={item.id}>
            <CardHeader className="pb-2"><CardTitle className="text-base">{item.name}</CardTitle><CardDescription>{item.purpose} · {item.license} · {item.resident ? tx("常驻服务", "Resident service") : tx("按需运行", "Runs on demand")}</CardDescription></CardHeader>
            <CardContent className="space-y-2 text-xs">
              <p><span className="text-muted-foreground">{tx("数据范围：", "Data: ")}</span>{item.dataScope}</p>
              <p><span className="text-muted-foreground">{tx("影响：", "Impact: ")}</span>{item.impact}</p>
              <a className="text-primary hover:underline" href={item.site} target="_blank" rel="noreferrer">{item.site}</a>
            </CardContent>
          </Card>
        ))}
      </div>
      <Card>
        <CardHeader className="pb-2"><CardTitle className="text-base">{tx("各主机组件状态", "Components per host")}</CardTitle><CardDescription>{tx("状态来自最近一次组件检测；显示「未检测」时请先对主机执行「检测组件状态」。", "From the latest component check; run Check components on hosts showing Unknown.")}</CardDescription></CardHeader>
        <CardContent>
          <div className="overflow-x-auto">
            <table className="w-full min-w-[36rem] text-sm">
              <thead className="text-left text-xs text-muted-foreground"><tr><th className="py-2">{tx("主机", "Host")}</th><th>Lynis</th><th>ClamAV</th><th>fail2ban</th><th>Rootkit Hunter</th><th>Trivy</th><th>{tx("检测时间", "Checked")}</th></tr></thead>
              <tbody className="divide-y">
                {postures.map((item) => (
                  <tr key={item.hostId}>
                    <td className="py-2 font-medium">{item.name || item.hostId}</td>
                    {/windows/i.test(item.os) ? <td colSpan={5} className="text-xs text-muted-foreground">{tx("使用 Windows 内置安全检查", "Uses built-in Windows checks")}</td> : item.tools?.error ? <td colSpan={5} className="text-xs text-destructive">{tx("无法连接：{e}", "Unreachable: {e}", { e: item.tools.error })}</td> : !item.tools ? <td colSpan={5} className="text-xs text-muted-foreground">{tx("未检测", "Unknown")}</td> : <>
                      <td>{item.tools.lynis ? <Badge variant="success">{tx("已安装", "Installed")}</Badge> : <Badge variant="outline">{tx("未安装", "Missing")}</Badge>}</td>
                      <td>{item.tools.clamav ? <Badge variant={item.tools.clamavReady === false ? "warning" : "success"}>{item.tools.clamavReady === false ? tx("已安装 · 病毒库未就绪", "Installed · signatures not ready") : tx("已安装", "Installed")}</Badge> : <Badge variant="outline">{tx("未安装", "Missing")}</Badge>}</td>
                      <td>{!item.tools.fail2ban ? <Badge variant="outline">{tx("未安装", "Missing")}</Badge> : item.tools.fail2banActive ? <Badge variant="success">{item.tools.fail2banPanel ? tx("运行中 · 已应用策略", "Running · policy applied") : tx("运行中 · 未应用策略", "Running · no policy")}</Badge> : <Badge variant="warning">{tx("已安装 · 未运行", "Installed · stopped")}</Badge>}</td>
                      <td>{item.tools.rkhunter ? <Badge variant="success">{tx("已安装", "Installed")}</Badge> : <Badge variant="outline">{tx("未安装", "Missing")}</Badge>}</td>
                      <td>{item.tools.trivy ? <Badge variant="success">{tx("已安装", "Installed")}</Badge> : <Badge variant="outline">{tx("未安装 · 镜像漏洞未检测", "Missing · image vulnerabilities unchecked")}</Badge>}</td>
                    </>}
                    <td className="text-xs text-muted-foreground">{item.tools?.checkedAt ? formatTimestamp(item.tools.checkedAt) : "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
