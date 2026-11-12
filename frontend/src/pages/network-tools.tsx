import { useState } from "react";
import { Activity, Shield } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";

const inputClass = "h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring";

/** Hostname, IPv4 or IPv6 — the same closed set the server accepts. */
export function validTarget(value: string) {
  return /^[A-Za-z0-9:][A-Za-z0-9.:-]{0,252}$/.test(value.trim());
}

/** "8080", "8080:tcp", "8000-8100:udp". */
export function validPortSpec(value: string) {
  const match = /^(\d{1,5})(?:-(\d{1,5}))?(?::(tcp|udp))?$/i.exec(value.trim());
  if (!match) return false;
  const low = Number(match[1]);
  const high = match[2] ? Number(match[2]) : low;
  return low >= 1 && high <= 65535 && high >= low;
}

function outputOf(result: unknown) {
  const body = (result as { result?: Record<string, unknown> })?.result || {};
  return { output: String(body.output || ""), error: String(body.error || "") };
}

export function NetworkToolsPanel({ hostId, enabled }: { hostId?: string; enabled: boolean }) {
  const { t, tx } = useI18n();
  const [target, setTarget] = useState("");
  const [port, setPort] = useState("443");
  const [scheme, setScheme] = useState("https");
  const [busy, setBusy] = useState("");
  const [output, setOutput] = useState("");

  async function run(action: string) {
    if (!hostId) return;
    if (!validTarget(target)) { setOutput(tx("请输入有效的主机名或 IP 地址", "Enter a valid hostname or IP address")); return; }
    const payload: Record<string, unknown> = { area: "network", action, domain: target.trim() };
    if (action === "tcp_check") {
      const value = Number(port);
      if (!Number.isInteger(value) || value < 1 || value > 65535) { setOutput(tx("端口无效", "Invalid port")); return; }
      payload.port = value;
    }
    if (action === "http_check") { payload.scope = scheme; if (port.trim()) payload.port = Number(port) || 0; }
    setBusy(action);
    setOutput(tx("正在执行…", "Running…"));
    try {
      const result = await v8Api.runHostOperation(hostId, "network", payload as never);
      const { output: text, error } = outputOf(result);
      setOutput(text || error || tx("（无输出）", "(no output)"));
    } catch (failure) {
      setOutput(errorMessage(failure, t));
    } finally {
      setBusy("");
    }
  }

  const tools: Array<[string, string]> = [["ping", "Ping"], ["traceroute", tx("路由追踪", "Traceroute")], ["lookup", tx("DNS 解析", "DNS lookup")], ["tcp_check", tx("TCP 端口测试", "TCP port test")], ["http_check", tx("HTTP 检测", "HTTP check")]];
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Activity className="h-4 w-4 text-primary" />{tx("网络诊断工具", "Network diagnostics")}</CardTitle>
        <CardDescription>{tx("从这台主机出发测试连通性：Ping、路由追踪、DNS 解析、TCP 端口与 HTTP 可达性。", "Test reachability from this host: ping, traceroute, DNS, TCP ports and HTTP.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="grid gap-2 md:grid-cols-[2fr_1fr_1fr]">
          <Input aria-label={tx("目标", "Target")} className={`w-auto ${inputClass}`} value={target} onChange={(event) => setTarget(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") void run("ping"); }} placeholder="example.com / 10.0.0.5" disabled={!enabled} />
          <Input aria-label={tx("端口", "Port")} className={`w-auto ${inputClass}`} value={port} onChange={(event) => setPort(event.target.value)} placeholder="443" disabled={!enabled} />
          <Select aria-label={tx("协议", "Scheme")} className={`w-auto ${inputClass}`} value={scheme} onChange={(event) => setScheme(event.target.value)} disabled={!enabled}><option value="https">HTTPS</option><option value="http">HTTP</option></Select>
        </div>
        <div className="flex flex-wrap gap-2">
          {tools.map(([action, label]) => <Button key={action} size="sm" variant="outline" onClick={() => void run(action)} disabled={!enabled || Boolean(busy)} loading={busy === action}>{label}</Button>)}
        </div>
        <p className="text-xs text-muted-foreground">{tx("TCP 测试使用“端口”；HTTP 检测使用协议与可选端口。", "TCP test uses the port; HTTP check uses the scheme and an optional port.")}</p>
        {output ? <pre className="max-h-80 overflow-auto whitespace-pre-wrap rounded-md bg-muted p-3 font-mono text-xs">{output}</pre> : null}
      </CardContent>
    </Card>
  );
}

export function FirewallPanel({ hostId, enabled }: { hostId?: string; enabled: boolean }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [spec, setSpec] = useState("");
  const [proto, setProto] = useState("tcp");
  const [busy, setBusy] = useState("");
  const [output, setOutput] = useState("");
  const backend = /backend=(\w+)/.exec(output)?.[1];

  async function call(action: "status" | "open" | "close") {
    if (!hostId) return;
    const name = action === "status" ? "" : `${spec.trim()}${spec.includes(":") ? "" : `:${proto}`}`;
    if (action !== "status") {
      if (!validPortSpec(name)) { toast(tx("端口格式无效", "Invalid port"), tx("示例：8080 或 8000-8100", "Example: 8080 or 8000-8100")); return; }
      const message = action === "open"
        ? tx("在主机防火墙中放行 {spec}（自动识别 firewalld / ufw / iptables）。主机不能保存规则时，结果里会说明重启后失效。", "Allow {spec} in the host firewall (firewalld / ufw / iptables is detected). If the host cannot save rules, the result says the rule ends at reboot.", { spec: name })
        : tx("从主机防火墙中移除 {spec} 的放行规则。正在使用该端口的连接可能被中断。", "Remove the allow rule for {spec}. Connections using it may be cut.", { spec: name });
      if (!(await confirm(message, { title: action === "open" ? tx("放行端口", "Open port") : tx("关闭端口", "Close port"), confirmLabel: action === "open" ? tx("放行端口", "Open port") : tx("关闭端口", "Close port"), destructive: action === "close" }))) return;
    }
    setBusy(action);
    try {
      const result = await v8Api.runHostOperation(hostId, "firewall", { area: "firewall", action, name, confirm: action !== "status" } as never);
      const { output: text, error } = outputOf(result);
      setOutput(text || error);
      if (action !== "status") toast(action === "open" ? tx("端口已放行", "Port opened") : tx("端口已关闭", "Port closed"), name);
    } catch (failure) {
      const message = errorMessage(failure, t);
      setOutput(message);
      toast(tx("防火墙操作失败", "Firewall action failed"), message);
    } finally {
      setBusy("");
    }
  }

  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Shield className="h-4 w-4 text-primary" />{tx("防火墙", "Firewall")}{backend ? <Badge variant={backend === "none" ? "warning" : "success"}>{backend}</Badge> : null}</CardTitle>
        <CardDescription>{tx("查看规则并放行/关闭端口。自动识别 firewalld、ufw 或 iptables；变更需管理员确认并写入审计。", "View rules and open or close ports. firewalld, ufw or iptables is detected automatically; changes require admin confirmation and are audited.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="outline" onClick={() => void call("status")} disabled={!enabled || Boolean(busy)} loading={busy === "status"}>{tx("查看规则", "Show rules")}</Button>
          <Input aria-label={tx("端口", "Port")} className={`${inputClass} w-40`} value={spec} onChange={(event) => setSpec(event.target.value)} placeholder="8080 / 8000-8100" disabled={!enabled} />
          <Select aria-label={tx("协议", "Protocol")} className={`${inputClass} w-24`} value={proto} onChange={(event) => setProto(event.target.value)} disabled={!enabled}><option value="tcp">TCP</option><option value="udp">UDP</option></Select>
          <Button size="sm" onClick={() => void call("open")} disabled={!enabled || Boolean(busy) || !spec.trim()} loading={busy === "open"}>{tx("放行", "Open")}</Button>
          <Button size="sm" variant="outline" onClick={() => void call("close")} disabled={!enabled || Boolean(busy) || !spec.trim()} loading={busy === "close"}>{tx("关闭", "Close")}</Button>
        </div>
        {output.includes("not persisted across reboots") ? <p className="text-sm text-warning">{tx("规则已生效，但这台主机没有 iptables-services 或 netfilter-persistent，重启后规则会失效。", "The rule is active, but this host has neither iptables-services nor netfilter-persistent, so it ends at reboot.")}</p> : null}
        {output ? <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded-md bg-muted p-3 font-mono text-xs">{output}</pre> : null}
      </CardContent>
    </Card>
  );
}
