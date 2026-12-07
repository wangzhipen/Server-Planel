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

export function FirewallPanel({ hostId, enabled }: { hostId?: string; enabled: boolean }) {
  const { t } = useI18n();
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
      if (!validPortSpec(name)) { toast(t("networkTools.invalidPort2"), t("networkTools.example8080Or8000")); return; }
      const message = action === "open"
        ? t("networkTools.allowInTheHost", { spec: name })
        : t("networkTools.removeTheAllowRule", { spec: name });
      if (!(await confirm(message, { title: action === "open" ? t("networkTools.openPort") : t("networkTools.closePort"), confirmLabel: action === "open" ? t("networkTools.openPort") : t("networkTools.closePort"), destructive: action === "close" }))) return;
    }
    setBusy(action);
    try {
      const result = await v8Api.runHostOperation(hostId, "firewall", { area: "firewall", action, name, confirm: action !== "status" } as never);
      const { output: text, error } = outputOf(result);
      setOutput(text || error);
      if (action !== "status") toast(action === "open" ? t("networkTools.portOpened") : t("networkTools.portClosed"), name);
    } catch (failure) {
      const message = errorMessage(failure, t);
      setOutput(message);
      toast(t("networkTools.firewallActionFailed"), message);
    } finally {
      setBusy("");
    }
  }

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
          <Input aria-label={t("networkTools.port")} className={`${inputClass} w-40`} value={spec} onChange={(event) => setSpec(event.target.value)} placeholder="8080 / 8000-8100" disabled={!enabled} />
          <Select aria-label={t("networkTools.protocol")} className={`${inputClass} w-24`} value={proto} onChange={(event) => setProto(event.target.value)} disabled={!enabled}><option value="tcp">TCP</option><option value="udp">UDP</option></Select>
          <Button size="sm" onClick={() => void call("open")} disabled={!enabled || Boolean(busy) || !spec.trim()} loading={busy === "open"}>{t("networkTools.open")}</Button>
          <Button size="sm" variant="outline" onClick={() => void call("close")} disabled={!enabled || Boolean(busy) || !spec.trim()} loading={busy === "close"}>{t("networkTools.close")}</Button>
        </div>
        {output.includes("not persisted across reboots") ? <p className="text-sm text-warning">{t("networkTools.theRuleIsActive")}</p> : null}
        {output ? <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded-md bg-muted p-3 font-mono text-xs">{output}</pre> : null}
      </CardContent>
    </Card>
  );
}
