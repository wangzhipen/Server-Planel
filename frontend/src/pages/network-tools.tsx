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
import "@/i18n/pages/network-tools";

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
  const { t } = useI18n();
  const [target, setTarget] = useState("");
  const [port, setPort] = useState("443");
  const [scheme, setScheme] = useState("https");
  const [busy, setBusy] = useState("");
  const [output, setOutput] = useState("");

  async function run(action: string) {
    if (!hostId) return;
    if (!validTarget(target)) { setOutput(t("networkTools.enterAValidHostname")); return; }
    const payload: Record<string, unknown> = { area: "network", action, domain: target.trim() };
    if (action === "tcp_check") {
      const value = Number(port);
      if (!Number.isInteger(value) || value < 1 || value > 65535) { setOutput(t("networkTools.invalidPort")); return; }
      payload.port = value;
    }
    if (action === "http_check") { payload.scope = scheme; if (port.trim()) payload.port = Number(port) || 0; }
    setBusy(action);
    setOutput(t("networkTools.running"));
    try {
      const result = await v8Api.runHostOperation(hostId, "network", payload as never);
      const { output: text, error } = outputOf(result);
      setOutput(text || error || t("networkTools.noOutput"));
    } catch (failure) {
      setOutput(errorMessage(failure, t));
    } finally {
      setBusy("");
    }
  }

  const tools: Array<[string, string]> = [["ping", "Ping"], ["traceroute", t("networkTools.traceroute")], ["lookup", t("networkTools.dnsLookup")], ["tcp_check", t("networkTools.tcpPortTest")], ["http_check", t("networkTools.httpCheck")]];
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Activity className="h-4 w-4 text-primary" />{t("networkTools.networkDiagnostics")}</CardTitle>
        <CardDescription>{t("networkTools.testReachabilityFromThis")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="grid gap-2 md:grid-cols-[2fr_1fr_1fr]">
          <Input aria-label={t("networkTools.target")} className={`w-auto ${inputClass}`} value={target} onChange={(event) => setTarget(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") void run("ping"); }} placeholder="example.com / 10.0.0.5" disabled={!enabled} />
          <Input aria-label={t("networkTools.port")} className={`w-auto ${inputClass}`} value={port} onChange={(event) => setPort(event.target.value)} placeholder="443" disabled={!enabled} />
          <Select aria-label={t("networkTools.scheme")} className={`w-auto ${inputClass}`} value={scheme} onChange={(event) => setScheme(event.target.value)} disabled={!enabled}><option value="https">HTTPS</option><option value="http">HTTP</option></Select>
        </div>
        <div className="flex flex-wrap gap-2">
          {tools.map(([action, label]) => <Button key={action} size="sm" variant="outline" onClick={() => void run(action)} disabled={!enabled || Boolean(busy)} loading={busy === action}>{label}</Button>)}
        </div>
        <p className="text-xs text-muted-foreground">{t("networkTools.tcpTestUsesThe")}</p>
        {output ? <pre className="max-h-80 overflow-auto whitespace-pre-wrap rounded-md bg-muted p-3 font-mono text-xs">{output}</pre> : null}
      </CardContent>
    </Card>
  );
}

type WinFwRule = {
  name: string;
  displayName: string;
  direction: string;
  action: string;
  protocol: string;
  localPort: string;
  remoteAddress: string;
  enabled: boolean;
  origin: "panel" | "system";
};

function parseWindowsFirewallOutput(output: string): {
  profiles: Array<{ name: string; enabled: boolean; inbound: string; outbound: string }>;
  rules: WinFwRule[];
} {
  const profiles: Array<{ name: string; enabled: boolean; inbound: string; outbound: string }> = [];
  const rules: WinFwRule[] = [];
  for (const raw of output.replace(/\r/g, "").split("\n")) {
    const line = raw.trim();
    if (!line) continue;
    if (line.startsWith("RULE|")) {
      const parts = line.split("|");
      if (parts.length >= 10) {
        rules.push({
          name: parts[1],
          displayName: parts[2],
          direction: parts[3],
          action: parts[4],
          protocol: parts[5],
          localPort: parts[6],
          remoteAddress: parts[7],
          enabled: /^true$/i.test(parts[8]),
          origin: parts[9] === "panel" ? "panel" : "system",
        });
      }
      continue;
    }
    const prof = /^(Domain|Private|Public)\s+(True|False)\s+(\S+)(?:\s+(\S+))?$/i.exec(line);
    if (prof) {
      profiles.push({ name: prof[1], enabled: /^true$/i.test(prof[2]), inbound: prof[3], outbound: prof[4] || "" });
    }
  }
  return { profiles, rules };
}

export function FirewallPanel({ hostId, enabled, windowsHost = false }: { hostId?: string; enabled: boolean; windowsHost?: boolean }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [spec, setSpec] = useState("");
  const [proto, setProto] = useState("tcp");
  const [direction, setDirection] = useState<"inbound" | "outbound">("inbound");
  const [remoteIp, setRemoteIp] = useState("");
  const [ruleSearch, setRuleSearch] = useState("");
  const [busy, setBusy] = useState("");
  const [output, setOutput] = useState("");
  const backend = /backend=([\w-]+)/.exec(output)?.[1];
  const isWindowsFw = windowsHost || backend === "windows-firewall";
  const parsedWin = isWindowsFw ? parseWindowsFirewallOutput(output) : null;

  async function call(action: "status" | "open" | "close" | "block") {
    if (!hostId) return;
    const name = action === "status" ? "" : `${spec.trim()}${spec.includes(":") ? "" : `:${proto}`}`;
    const remote = remoteIp.trim();
    if (action !== "status") {
      if (!validPortSpec(name)) { toast(t("networkTools.invalidPort2"), t("networkTools.example8080Or8000")); return; }
      if (remote && !/^[0-9a-fA-F.:/-]{1,64}$/.test(remote)) {
        toast(tx("来源 IP/网段格式无效", "Invalid remote IP/CIDR"), tx("例如 10.0.0.0/8 或 192.168.1.50", "e.g. 10.0.0.0/8 or 192.168.1.50"));
        return;
      }
      const dirLabel = direction === "outbound" ? tx("出站", "outbound") : tx("入站", "inbound");
      const remoteHint = remote ? ` (${remote})` : "";
      const message = action === "open"
        ? t("networkTools.allowInTheHost", { spec: name })
        : action === "block"
          ? tx("在防火墙中拦截 {dir} 端口 {spec}{remote}？", "Block {dir} port {spec}{remote} in the host firewall?", { dir: dirLabel, spec: name, remote: remoteHint })
          : t("networkTools.removeTheAllowRule", { spec: name });
      const title = action === "open" ? t("networkTools.openPort") : action === "block" ? tx("拦截端口", "Block port") : t("networkTools.closePort");
      if (!(await confirm(message, { title, confirmLabel: title, destructive: action !== "open" }))) return;
    }
    setBusy(action);
    try {
      const payload: Record<string, unknown> = { area: "firewall", action, name, confirm: action !== "status" };
      if (isWindowsFw && action !== "status") {
        payload.scope = direction;
        if (remote) payload.domain = remote;
      }
      const result = await v8Api.runHostOperation(hostId, "firewall", payload as never);
      const { output: text, error } = outputOf(result);
      setOutput(text || error);
      if (action !== "status") {
        toast(action === "open" ? t("networkTools.portOpened") : action === "block" ? tx("已添加拦截规则", "Block rule added") : t("networkTools.portClosed"), name);
        if (isWindowsFw) {
          const refreshed = await v8Api.runHostOperation(hostId, "firewall", { area: "firewall", action: "status" } as never);
          const { output: nextText } = outputOf(refreshed);
          if (nextText) setOutput(nextText);
        }
      }
    } catch (failure) {
      const message = errorMessage(failure, t);
      setOutput(message);
      toast(t("networkTools.firewallActionFailed"), message);
    } finally {
      setBusy("");
    }
  }

  async function toggleRule(rule: WinFwRule) {
    if (!hostId) return;
    const nextScope = rule.enabled ? "disable" : "enable";
    const ok = await confirm(
      tx(`确定${rule.enabled ? "禁用" : "启用"}防火墙规则「${rule.displayName}」？`, `${rule.enabled ? "Disable" : "Enable"} firewall rule "${rule.displayName}"?`),
      { title: rule.enabled ? tx("禁用规则", "Disable rule") : tx("启用规则", "Enable rule"), destructive: rule.enabled },
    );
    if (!ok) return;
    setBusy(`toggle:${rule.name}`);
    try {
      await v8Api.runHostOperation(hostId, "firewall", { area: "firewall", action: "toggle", name: rule.name, scope: nextScope, confirm: true } as never);
      toast(rule.enabled ? tx("规则已禁用", "Rule disabled") : tx("规则已启用", "Rule enabled"), rule.displayName);
      const refreshed = await v8Api.runHostOperation(hostId, "firewall", { area: "firewall", action: "status" } as never);
      const { output: nextText } = outputOf(refreshed);
      if (nextText) setOutput(nextText);
    } catch (failure) {
      toast(t("networkTools.firewallActionFailed"), errorMessage(failure, t));
    } finally {
      setBusy("");
    }
  }

  const filteredWinRules = (parsedWin?.rules || []).filter((rule) => {
    const q = ruleSearch.trim().toLowerCase();
    if (!q) return true;
    return `${rule.displayName} ${rule.localPort} ${rule.protocol} ${rule.remoteAddress} ${rule.origin}`.toLowerCase().includes(q);
  });

  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Shield className="h-4 w-4 text-primary" />{t("networkTools.firewall")}{backend ? <Badge variant={backend === "none" ? "warning" : "success"}>{backend}</Badge> : null}</CardTitle>
        <CardDescription>{t("networkTools.viewRulesAndOpen")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="outline" onClick={() => void call("status")} disabled={!enabled || Boolean(busy)} loading={busy === "status"}>{t("networkTools.showRules")}</Button>
          <Input aria-label={t("networkTools.port")} className={`${inputClass} w-36`} value={spec} onChange={(event) => setSpec(event.target.value)} placeholder="8080 / 8000-8100" disabled={!enabled} />
          <Select aria-label={t("networkTools.protocol")} className={`${inputClass} w-24`} value={proto} onChange={(event) => setProto(event.target.value)} disabled={!enabled}><option value="tcp">TCP</option><option value="udp">UDP</option></Select>
          {isWindowsFw && (
            <>
              <Select aria-label={tx("方向", "Direction")} className={`${inputClass} w-28`} value={direction} onChange={(event) => setDirection(event.target.value as "inbound" | "outbound")} disabled={!enabled}>
                <option value="inbound">{tx("入站", "Inbound")}</option>
                <option value="outbound">{tx("出站", "Outbound")}</option>
              </Select>
              <Input aria-label={tx("来源 IP", "Remote IP")} className={`${inputClass} w-40`} value={remoteIp} onChange={(event) => setRemoteIp(event.target.value)} placeholder={tx("来源 IP/CIDR (可选)", "Remote IP/CIDR (opt)")} disabled={!enabled} />
            </>
          )}
          <Button size="sm" onClick={() => void call("open")} disabled={!enabled || Boolean(busy) || !spec.trim()} loading={busy === "open"}>{t("networkTools.open")}</Button>
          {isWindowsFw && <Button size="sm" variant="destructive" onClick={() => void call("block")} disabled={!enabled || Boolean(busy) || !spec.trim()} loading={busy === "block"}>{tx("拦截", "Block")}</Button>}
          <Button size="sm" variant="outline" onClick={() => void call("close")} disabled={!enabled || Boolean(busy) || !spec.trim()} loading={busy === "close"}>{t("networkTools.close")}</Button>
        </div>
        {output.includes("not persisted across reboots") ? <p className="text-sm text-warning">{t("networkTools.theRuleIsActive")}</p> : null}
        {parsedWin && (parsedWin.profiles.length > 0 || parsedWin.rules.length > 0) ? (
          <div className="space-y-3">
            {parsedWin.profiles.length > 0 && (
              <div className="flex flex-wrap gap-2">
                {parsedWin.profiles.map((p) => (
                  <div key={p.name} className="flex items-center gap-2 rounded-lg border border-border/70 bg-muted/30 px-3 py-1.5 text-xs">
                    <span className="font-medium">{p.name}</span>
                    <Badge variant={p.enabled ? "success" : "warning"}>{p.enabled ? tx("已启用", "Enabled") : tx("已关闭", "Off")}</Badge>
                    <span className="text-muted-foreground">{tx("默认入站", "Inbound")}: {p.inbound}</span>
                  </div>
                ))}
              </div>
            )}
            {parsedWin.rules.length > 0 && (
              <div className="space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <Input className="h-8 max-w-xs text-xs" value={ruleSearch} onChange={(e) => setRuleSearch(e.target.value)} placeholder={tx("筛选规则名、端口、IP...", "Filter rule name, port, IP...")} />
                  <span className="text-xs text-muted-foreground">{tx(`共 ${filteredWinRules.length} 条规则`, `${filteredWinRules.length} rules`)}</span>
                </div>
                <div className="max-h-96 overflow-auto rounded-lg border">
                  <table className="w-full text-left text-xs">
                    <thead className="sticky top-0 bg-muted text-muted-foreground">
                      <tr>
                        <th className="px-2.5 py-2 font-medium">{tx("规则名称", "Rule")}</th>
                        <th className="px-2.5 py-2 font-medium">{tx("方向 / 动作", "Dir / Action")}</th>
                        <th className="px-2.5 py-2 font-medium">{tx("协议 / 端口", "Proto / Port")}</th>
                        <th className="px-2.5 py-2 font-medium">{tx("来源 IP", "Remote")}</th>
                        <th className="px-2.5 py-2 font-medium">{tx("状态", "State")}</th>
                        <th className="px-2.5 py-2 text-right font-medium">{tx("操作", "Action")}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border/60">
                      {filteredWinRules.map((rule) => (
                        <tr key={rule.name} className="hover:bg-muted/30">
                          <td className="max-w-xs truncate px-2.5 py-1.5 font-medium" title={rule.displayName}>
                            {rule.displayName}
                            {rule.origin === "panel" && <Badge variant="secondary" className="ml-1.5 text-[10px]">Panel</Badge>}
                          </td>
                          <td className="whitespace-nowrap px-2.5 py-1.5">
                            <span className="text-muted-foreground">{rule.direction}</span> · <Badge variant={rule.action === "Allow" ? "success" : "danger"}>{rule.action}</Badge>
                          </td>
                          <td className="whitespace-nowrap px-2.5 py-1.5 font-mono">{rule.protocol} {rule.localPort}</td>
                          <td className="max-w-[140px] truncate px-2.5 py-1.5 font-mono text-muted-foreground" title={rule.remoteAddress}>{rule.remoteAddress}</td>
                          <td className="whitespace-nowrap px-2.5 py-1.5">
                            <Badge variant={rule.enabled ? "success" : "outline"}>{rule.enabled ? tx("启用", "On") : tx("禁用", "Off")}</Badge>
                          </td>
                          <td className="whitespace-nowrap px-2.5 py-1.5 text-right">
                            <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" disabled={!enabled || Boolean(busy)} loading={busy === `toggle:${rule.name}`} onClick={() => void toggleRule(rule)}>
                              {rule.enabled ? tx("禁用", "Disable") : tx("启用", "Enable")}
                            </Button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )}
            <details className="rounded-lg border border-border/70 p-2 text-xs">
              <summary className="cursor-pointer text-muted-foreground">{tx("查看原始输出", "Raw output")}</summary>
              <pre className="mt-2 max-h-60 overflow-auto whitespace-pre-wrap rounded bg-muted p-2 font-mono">{output}</pre>
            </details>
          </div>
        ) : output ? (
          <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded-md bg-muted p-3 font-mono text-xs">{output}</pre>
        ) : null}
      </CardContent>
    </Card>
  );
}
