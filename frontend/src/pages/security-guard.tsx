import { LoadingState } from "@/components/ui/states";
import { ErrorNotice } from "@/components/error-notice";
import { useState } from "react";
import { statusText } from "@/i18n/status";
import { Ban, Bug, Container, Eye, EyeOff, FileWarning, Loader2, Lock, Play, ShieldCheck, Unlock } from "lucide-react";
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
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";

type JsonRecord = Record<string, unknown>;

export interface GuardBlock { ip: string; ports: string; expiresAt?: string; note?: string }
export interface GuardPort { port: number; proto: string; note?: string }
export interface GuardStatus { installed: boolean; iptables: boolean; sshPort: number; timer: string; watch: string; active: boolean; loginAlerts: boolean; blocks: GuardBlock[]; closed: GuardPort[] }

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

/** Sends one host guard action and returns the new state. */
export async function guardAction(hostId: string, body: JsonRecord): Promise<GuardStatus> {
  return record(await v8Api.call("POST", `/api/v8/security/hosts/${encodeURIComponent(hostId)}/guard`, body)).guard as GuardStatus;
}

const portsLabel = (ports: string, tx: (zh: string, en: string) => string) => (ports === "all" ? tx("全部端口", "All ports") : ports === "web" ? tx("网站 80/443", "Web 80/443") : ports);

/** The panel's own block list, closed ports and real-time monitoring for one host. */
export function GuardCard({ hostId, tick, onChanged }: { hostId: string; tick: number; onChanged: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [local, setLocal] = useState(0);
  const status = useV8Query((signal) => v8Api.call<JsonRecord>("GET", `/api/v8/security/hosts/${encodeURIComponent(hostId)}/guard`, undefined, { signal }).then((value) => record(value).guard as GuardStatus), [hostId, local], { passSignal: true, refresh: tick, dedupKey: `security-guard:${hostId}:${local}` });
  const [busy, setBusy] = useState("");
  const [ip, setIp] = useState("");
  const [ports, setPorts] = useState("all");
  const [hours, setHours] = useState("24");
  const [port, setPort] = useState("");
  const [proto, setProto] = useState("tcp");
  const data = status.data;
  const run = async (key: string, body: JsonRecord, done: string) => {
    setBusy(key);
    try {
      await guardAction(hostId, body);
      toast(done);
      setLocal((value) => value + 1);
      onChanged();
      return true;
    } catch (error) {
      toast(tx("操作失败", "Action failed"), errorMessage(error, t));
      return false;
    } finally {
      setBusy("");
    }
  };
  const block = async () => {
    const address = ip.trim();
    if (!address) return;
    if (!await confirm(tx("封禁 {ip} 访问这台主机的{ports}？面板自己的连接地址、本机和白名单地址不会被封。", "Block {ip} from {ports} on this host? The panel's own address, this host and whitelisted addresses are never blocked.", { ip: address, ports: portsLabel(ports, tx) }), { title: tx("封禁地址", "Block address"), confirmLabel: tx("封禁", "Block"), destructive: true })) return;
    if (await run("block", { action: "block", ip: address, ports, hours: Number(hours) }, tx("已封禁", "Blocked"))) setIp("");
  };
  const close = async () => {
    const value = Number(port);
    if (!value) return;
    if (!await confirm(tx("关闭 {port}/{proto}：除本机外的所有来源都无法再访问这个端口（Docker 发布的端口不受影响）。SSH 端口不能关闭。", "Close {port}/{proto}: every source except this host loses access (ports published by Docker are not affected). The SSH port cannot be closed.", { port: value, proto }), { title: tx("关闭端口", "Close port"), confirmLabel: tx("关闭", "Close"), destructive: true })) return;
    if (await run("close", { action: "close", port: value, proto }, tx("端口已关闭", "Port closed"))) setPort("");
  };
  const watching = data?.watch === "active";
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2 text-base"><ShieldCheck className="h-4 w-4 text-primary" />{tx("主机防护", "Host guard")}</CardTitle>
        <CardDescription>{tx("面板自己的拦截名单（不依赖 firewalld / ufw，没开防火墙也能用）、关键文件实时监控、反弹 Shell 检测和 SSH 新地址登录提醒。规则每 2 分钟和开机时自动重新生效。", "The panel's own block list (works with or without firewalld / ufw), real-time watching of key files, reverse shell detection and alerts for SSH logins from new addresses. Rules are re-applied every 2 minutes and at boot.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {status.loading && !data ? <LoadingState className="py-4" /> : status.error ? <ErrorNotice error={status.error} onRetry={status.reload} compact /> : data ? (
          <>
            <div className="flex flex-wrap items-center gap-2 text-xs">
              {!data.iptables ? <Badge variant="danger">{tx("主机没有 iptables，无法拦截", "No iptables on this host")}</Badge> : <Badge variant={data.active ? "success" : "outline"}>{data.active ? tx("拦截规则生效中", "Rules active") : tx("暂无拦截规则", "No rules yet")}</Badge>}
              <Badge variant={watching ? "success" : "outline"}>{watching ? tx("实时监控已开启", "Watching") : tx("实时监控未开启", "Not watching")}</Badge>
              {data.loginAlerts ? <Badge variant="success">{tx("SSH 新地址提醒已开启", "New-address login alerts on")}</Badge> : null}
              <Button size="sm" variant={watching ? "outline" : "default"} className="ml-auto" disabled={Boolean(busy)} onClick={() => void run("monitor", { action: "monitor", on: !watching }, watching ? tx("已关闭实时监控", "Watching off") : tx("已开启实时监控", "Watching on"))}>
                {busy === "monitor" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : watching ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                {watching ? tx("关闭监控", "Stop watching") : tx("开启实时监控", "Start watching")}
              </Button>
            </div>
            {!watching ? <p className="text-xs text-muted-foreground">{tx("开启后：passwd、shadow、sudoers、SSH 配置与登录密钥、计划任务、systemd 服务、ld.so.preload 等一被修改就产生安全事件（通过 systemd 路径监听，几乎不占资源）；每 2 分钟检查一次反弹 Shell（输入输出接在网络连接上的 shell 进程）和 SSH 登录，从没见过的地址登录成功会告警（第一次只学习已有地址）。", "When on: changes to passwd, shadow, sudoers, SSH config and keys, cron, systemd units, ld.so.preload and similar raise an event at once (a systemd path unit, nearly free); every 2 minutes the host is checked for reverse shells (shells wired to a network connection) and SSH logins, and a login from a never-seen address raises an alert (the first run only learns existing addresses).")}</p> : null}

            <div className="space-y-2">
              <p className="text-sm font-medium">{tx("封禁的地址", "Blocked addresses")}</p>
              {data.blocks.length ? (
                <div className="divide-y rounded-lg border text-xs">
                  {data.blocks.map((item) => (
                    <div key={item.ip} className="flex flex-wrap items-center gap-2 px-3 py-2">
                      <span className="font-mono">{item.ip}</span>
                      <Badge variant="outline">{portsLabel(item.ports, tx)}</Badge>
                      <span className="text-muted-foreground">{item.expiresAt ? tx("{t} 自动解封", "until {t}", { t: formatTimestamp(item.expiresAt) }) : tx("永久", "Permanent")}</span>
                      {item.note ? <span className="min-w-0 flex-1 truncate text-muted-foreground" title={item.note}>{item.note}</span> : <span className="flex-1" />}
                      <Button size="sm" variant="ghost" className="h-7" disabled={Boolean(busy)} onClick={() => void run("unblock:" + item.ip, { action: "unblock", ip: item.ip }, tx("已解封", "Unblocked"))}><Unlock className="h-3.5 w-3.5" />{tx("解封", "Unblock")}</Button>
                    </div>
                  ))}
                </div>
              ) : <p className="text-xs text-muted-foreground">{tx("没有封禁的地址。Web 攻击事件和 SSH 新地址登录事件里也可以一键封禁。", "Nothing blocked. Web attack and new-address login events also offer a one-click block.")}</p>}
              <div className="flex flex-wrap gap-2">
                <Input value={ip} onChange={(event) => setIp(event.target.value)} placeholder={tx("IP 或网段，如 203.0.113.7", "IP or range, e.g. 203.0.113.7")} className="h-9 min-w-0 flex-1 rounded-lg border bg-background px-3 font-mono text-sm" aria-label={tx("要封禁的地址", "Address to block")} />
                <Select value={ports} onChange={(event) => setPorts(event.target.value)} className="w-auto h-9 rounded-lg border bg-background px-2 text-sm" aria-label={tx("范围", "Scope")}>
                  <option value="all">{tx("全部端口", "All ports")}</option>
                  <option value="web">{tx("仅网站 80/443", "Web 80/443 only")}</option>
                </Select>
                <Select value={hours} onChange={(event) => setHours(event.target.value)} className="w-auto h-9 rounded-lg border bg-background px-2 text-sm" aria-label={tx("时长", "Duration")}>
                  <option value="1">{tx("1 小时", "1 hour")}</option>
                  <option value="24">{tx("24 小时", "24 hours")}</option>
                  <option value="168">{tx("7 天", "7 days")}</option>
                  <option value="0">{tx("永久", "Permanent")}</option>
                </Select>
                <Button size="sm" className="h-9" disabled={!ip.trim() || Boolean(busy) || !data.iptables} onClick={() => void block()}>{busy === "block" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Ban className="h-3.5 w-3.5" />}{tx("封禁", "Block")}</Button>
              </div>
            </div>

            <div className="space-y-2">
              <p className="text-sm font-medium">{tx("关闭的端口", "Closed ports")}</p>
              {data.closed.length ? (
                <div className="divide-y rounded-lg border text-xs">
                  {data.closed.map((item) => (
                    <div key={`${item.port}/${item.proto}`} className="flex items-center gap-2 px-3 py-2">
                      <span className="font-mono">{item.port}/{item.proto}</span>
                      <span className="min-w-0 flex-1 truncate text-muted-foreground">{item.note || tx("只允许本机访问", "Local access only")}</span>
                      <Button size="sm" variant="ghost" className="h-7" disabled={Boolean(busy)} onClick={() => void run(`open:${item.port}`, { action: "open", port: item.port, proto: item.proto }, tx("端口已重新开放", "Port reopened"))}><Unlock className="h-3.5 w-3.5" />{tx("重新开放", "Reopen")}</Button>
                    </div>
                  ))}
                </div>
              ) : <p className="text-xs text-muted-foreground">{tx("没有被面板关闭的端口。没开防火墙的主机也可以在这里关闭不该对外的端口（如 Redis、Memcached、MySQL）。", "No ports closed by the panel. Hosts without a firewall can close ports that should not be public here (Redis, Memcached, MySQL …).")}</p>}
              <div className="flex flex-wrap gap-2">
                <Input value={port} onChange={(event) => setPort(event.target.value.replace(/\D/g, "").slice(0, 5))} placeholder={tx("端口", "Port")} inputMode="numeric" className="h-9 w-28 rounded-lg border bg-background px-3 font-mono text-sm" aria-label={tx("端口", "Port")} />
                <Select value={proto} onChange={(event) => setProto(event.target.value)} className="w-auto h-9 rounded-lg border bg-background px-2 text-sm" aria-label={tx("协议", "Protocol")}>
                  <option value="tcp">TCP</option>
                  <option value="udp">UDP</option>
                </Select>
                <Button size="sm" variant="outline" className="h-9" disabled={!port || Boolean(busy) || !data.iptables} onClick={() => void close()}>{busy === "close" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Lock className="h-3.5 w-3.5" />}{tx("关闭端口", "Close port")}</Button>
              </div>
            </div>
          </>
        ) : null}
      </CardContent>
    </Card>
  );
}

interface WebshellReport { incomplete?: boolean; coverageKnown?: boolean; note?: string; skippedLarge?: number; fileLimit?: boolean; matchLimit?: boolean; readErrors?: boolean; roots: string[]; files: number; findings: Array<{ path: string; rules: string[]; severity: string }> }
interface RkReport { warnings: Array<{ text: string; severity: string }>; ignored: number }
interface ContainerReport { incomplete?: boolean; trivyComplete?: boolean; docker: boolean; trivy: boolean; containers: Array<{ name: string; image: string; problems: string[] }>; images: Array<{ image: string; critical: number; high: number; fixable: number }>; findings: unknown[] }

function useReport<T>(hostId: string, tool: string, tick: number) {
  return useV8Query((signal) => v8Api.getSecurityReport(hostId, tool, { signal }).then((value) => ({ report: (record(value).report || null) as T | null, at: String(record(value).createdAt || "") })), [hostId, tool], { passSignal: true, refresh: tick, dedupKey: `security-report:${hostId}:${tool}` });
}

const severityVariant = (severity: string) => (severity === "critical" || severity === "high" ? "danger" : severity === "medium" ? "warning" : "outline");

/** Webshell files, rootkits and container risks: three deeper checks. */
export function DeepChecksCard({ hostId, tick, rkhunter, onRun, onInstallRkhunter, installing, running }: { hostId: string; tick: number; rkhunter?: boolean; onRun: (action: string) => void; onInstallRkhunter: () => void; installing: boolean; running: string[] }) {
  const { t, tx } = useI18n();
  const webshell = useReport<WebshellReport>(hostId, "webshell", tick);
  const rk = useReport<RkReport>(hostId, "rkhunter", tick);
  const containers = useReport<ContainerReport>(hostId, "container", tick);
  const row = (icon: React.ReactNode, title: string, description: string, action: string, result: React.ReactNode, extra?: React.ReactNode) => (
    <div className="space-y-1.5 rounded-xl border p-3">
      <div className="flex flex-wrap items-center gap-2">
        {icon}
        <span className="text-sm font-medium">{title}</span>
        <span className="ml-auto flex gap-2">
          {extra}
          <Button size="sm" variant="outline" disabled={running.includes(action)} onClick={() => onRun(action)}>{running.includes(action) ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}{tx("检查", "Check")}</Button>
        </span>
      </div>
      <p className="text-xs text-muted-foreground">{description}</p>
      <div className="text-xs">{result}</div>
    </div>
  );
  const ws = webshell.data?.report;
  const rkr = rk.data?.report;
  const ct = containers.data?.report;
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{tx("深度检查", "Deep checks")}</CardTitle><CardDescription>{tx("网站后门文件、Rootkit 和容器风险。每天随自动扫描运行一次，也可以随时手动检查；发现的问题进入安全事件。", "Website backdoors, rootkits and container risks. They run with the daily scan and on demand; findings become security events.")}</CardDescription></CardHeader>
      <CardContent className="space-y-3">
        {row(<FileWarning className="h-4 w-4 text-primary" />, tx("Webshell 扫描", "Webshell scan"), tx("扫描网站目录（自动从 nginx / Apache 配置和常见目录找到）中的 PHP、JSP、ASP 文件，找一句话木马、命令执行、编码隐藏的代码，以及上传目录里的可执行脚本。只读。", "Scans PHP, JSP and ASP files in the website directories (found from nginx / Apache config and common paths) for one-line backdoors, command execution, encoded code and scripts in upload directories. Read-only."), "webshell",
          ws ? <span>{tx("扫描目录 {d} 个、脚本 {f} 个 · ", "{d} directories, {f} scripts · ", { d: ws.roots.length, f: ws.files })}{ws.findings.length ? <span className="text-destructive">{tx("发现 {n} 个可疑文件（在安全事件中可隔离）", "{n} suspicious files (quarantine them from the events)", { n: ws.findings.length })}</span> : ws.incomplete || !ws.coverageKnown ? <span className="text-amber-600">{tx("扫描覆盖不完整", "Incomplete scan coverage")}</span> : <span className="text-success">{tx("未发现可疑文件", "Nothing suspicious")}</span>}{webshell.data?.at ? <span className="text-muted-foreground"> · {formatTimestamp(webshell.data.at)}</span> : null}{ws.note ? <span className="mt-1 block text-xs text-muted-foreground">{ws.note}{ws.skippedLarge ? tx(" 跳过大文件 {n} 个。", " Skipped {n} large files.", { n: ws.skippedLarge }) : ""}</span> : null}{ws.findings.slice(0, 5).map((item) => <span key={item.path} className="mt-1 flex items-start gap-1.5"><Badge variant={severityVariant(item.severity)}>{statusText(item.severity, t)}</Badge><span className="min-w-0 break-all font-mono">{item.path}</span></span>)}</span> : <span className="text-muted-foreground">{tx("还没有检查过。", "Not checked yet.")}</span>)}
        {row(<Bug className="h-4 w-4 text-primary" />, tx("Rootkit 检查 · Rootkit Hunter", "Rootkits · Rootkit Hunter"), tx("检查已知 rootkit、被替换的系统命令、隐藏文件和可疑内核模块。首次运行把当前文件属性记为基准。", "Looks for known rootkits, replaced system commands, hidden files and suspicious kernel modules. The first run records the current file properties as the reference."), "rkhunter",
          !rkhunter ? <span className="text-muted-foreground">{tx("主机上还没有安装 Rootkit Hunter。", "Rootkit Hunter is not installed on this host.")}</span> : rkr ? <span>{rkr.warnings.length ? <span className="text-destructive">{tx("{n} 条告警", "{n} warnings", { n: rkr.warnings.length })}</span> : <span className="text-success">{tx("没有告警", "No warnings")}</span>}<span className="text-muted-foreground">{tx("（已忽略 {n} 条常见误报）", " ({n} common false positives ignored)", { n: rkr.ignored })}{rk.data?.at ? ` · ${formatTimestamp(rk.data.at)}` : ""}</span>{rkr.warnings.slice(0, 4).map((item, index) => <span key={index} className="mt-1 block text-muted-foreground">{item.text}</span>)}</span> : <span className="text-muted-foreground">{tx("还没有检查过。", "Not checked yet.")}</span>,
          !rkhunter ? <Button size="sm" disabled={installing} onClick={onInstallRkhunter}>{installing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}{tx("安装", "Install")}</Button> : undefined)}
        {row(<Container className="h-4 w-4 text-primary" />, tx("容器安全", "Containers"), tx("检查正在运行的 Docker 容器：特权模式、挂载 Docker 套接字或主机目录、主机网络/进程空间、对外发布的数据库端口（会绕过主机防火墙）、未加密的 Docker 远程 API；主机装有 Trivy 时还会扫描镜像的高危漏洞。", "Checks running Docker containers: privileged mode, the Docker socket or host directories mounted, host network or PID namespace, database ports published to everyone (they bypass the host firewall), an open Docker API; with Trivy installed, also high and critical image vulnerabilities."), "container",
          ct ? (!ct.docker ? <span className="text-muted-foreground">{tx("这台主机没有运行 Docker。", "Docker is not running on this host.")}</span> : <span>{ct.findings.length ? <span className="text-destructive">{tx("{n} 个问题", "{n} problems", { n: ct.findings.length })}</span> : <span className="text-success">{tx("容器配置没有发现问题", "No container problems")}</span>}<span className="text-muted-foreground"> · {ct.trivyComplete ? tx("已扫描镜像漏洞", "images scanned") : ct.trivy ? tx("镜像扫描未完整完成", "Image scan not fully verified") : tx("未安装 Trivy，未扫描镜像漏洞", "Trivy not installed; images not scanned")}{containers.data?.at ? ` · ${formatTimestamp(containers.data.at)}` : ""}</span>{ct.containers.slice(0, 4).map((item) => <span key={item.name} className="mt-1 block"><span className="font-mono">{item.name}</span><span className="text-muted-foreground">：{item.problems.join(listSep())}</span></span>)}</span>) : <span className="text-muted-foreground">{tx("还没有检查过。", "Not checked yet.")}</span>)}
      </CardContent>
    </Card>
  );
}
