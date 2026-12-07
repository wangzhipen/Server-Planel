import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { useState } from "react";
import { AIFillButton } from "@/components/ai-entry/lazy";
import { parseFirewallLines } from "@/lib/ai-fill";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { errorMessage } from "@/errors";
import { Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import { guardAction } from "@/pages/security-guard";
import { useMethodLabel, useSeverityLabel } from "@/pages/security-vuln";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/security-firewall";

type JsonRecord = Record<string, unknown>;

export interface FirewallPolicyRule { port: string; proto: "tcp" | "udp"; source: string; action: "allow" | "close"; enabled: boolean; note: string }
export interface FirewallPolicy { rules: FirewallPolicyRule[] }

interface FirewallReport {
  backend: string; zone?: string; default?: string; sshPort: number; managed: boolean; note: string;
  rules: Array<{ port: string; proto: string; source?: string; service?: string }>;
  listening: Array<{ proto: string; address: string; port: number; process: string; public: boolean; allowed: boolean; limited: boolean }>;
  findings: Array<{ key: string; severity: string; title: string; advice: string }>;
}

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

const BACKENDS: Record<string, [string, string]> = {
  firewalld: ["firewalld", "firewalld"], ufw: ["ufw", "ufw"], iptables: ["iptables", "iptables"],
  nftables: ["nftables（面板暂不管理）", "nftables (not managed by the panel)"], none: ["未启用主机防火墙", "No host firewall"],
};

type FirewallTemplate = { id: string; zh: string; en: string; rules: Array<{ port: string; proto?: "tcp" | "udp"; internal?: boolean }> };

/** Common rule sets; database ports are limited to private networks. */
export const FIREWALL_TEMPLATES: FirewallTemplate[] = [
  { id: "web", zh: "网站（80、443）", en: "Website (80, 443)", rules: [{ port: "80" }, { port: "443" }, { port: "443", proto: "udp" }] },
  { id: "ssh", zh: "SSH（22）", en: "SSH (22)", rules: [{ port: "22" }] },
  { id: "mysql", zh: "MySQL（3306，仅内网）", en: "MySQL (3306, private networks)", rules: [{ port: "3306", internal: true }] },
  { id: "postgres", zh: "PostgreSQL（5432，仅内网）", en: "PostgreSQL (5432, private networks)", rules: [{ port: "5432", internal: true }] },
  { id: "redis", zh: "Redis（6379，仅内网）", en: "Redis (6379, private networks)", rules: [{ port: "6379", internal: true }] },
  { id: "mail", zh: "邮件（25、465、587、993）", en: "Mail (25, 465, 587, 993)", rules: [{ port: "25" }, { port: "465" }, { port: "587" }, { port: "993" }] },
  { id: "k8s", zh: "Kubernetes 节点（6443、10250，仅内网）", en: "Kubernetes node (6443, 10250, private networks)", rules: [{ port: "6443", internal: true }, { port: "10250", internal: true }] },
  { id: "dns", zh: "DNS 服务（53）", en: "DNS server (53)", rules: [{ port: "53" }, { port: "53", proto: "udp" }] },
];

const PRIVATE_NETWORKS = ["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"];

/** Adds a template's rules, skipping ones the policy already has. */
export function addTemplate(rules: FirewallPolicyRule[], template: FirewallTemplate, tx: (zh: string, en: string) => string): FirewallPolicyRule[] {
  const next = [...rules];
  const note = tx(template.zh, template.en);
  for (const rule of template.rules) {
    for (const source of rule.internal ? PRIVATE_NETWORKS : [""]) {
      const item: FirewallPolicyRule = { port: rule.port, proto: rule.proto || "tcp", source, action: "allow", enabled: true, note };
      if (next.length < 100 && !next.some((existing) => existing.port === item.port && existing.proto === item.proto && existing.source === item.source && existing.action === item.action)) next.push(item);
    }
  }
  return next;
}

/** Rule list editor for a firewall policy version. */
export function FirewallRulesEditor({ value, onChange }: { value: FirewallPolicy; onChange: (next: FirewallPolicy) => void }) {
  const { t, tx } = useI18n();
  const rules = value.rules || [];
  const set = (index: number, patch: Partial<FirewallPolicyRule>) => onChange({ rules: rules.map((rule, at) => at === index ? { ...rule, ...patch } : rule) });
  const input = "h-8 rounded-md border bg-background px-2 text-sm";
  return (
    <div className="space-y-2 py-2">
      {!rules.length ? <p className="text-sm text-muted-foreground">{t("securityFirewall.noRulesYetA")}</p> : null}
      {rules.map((rule, index) => (
        <div key={index} className={`flex flex-wrap items-center gap-1.5 rounded-lg border p-2 ${rule.enabled ? "" : "opacity-60"}`}>
          <Select className={`w-auto ${input}`} value={rule.action} onChange={(event) => set(index, { action: event.target.value as "allow" | "close" })} aria-label={t("securityFirewall.action")}>
            <option value="allow">{t("securityFirewall.allow")}</option><option value="close">{t("securityFirewall.close")}</option>
          </Select>
          <Input className={input + " w-28"} value={rule.port} onChange={(event) => set(index, { port: event.target.value.trim() })} placeholder="8080 / 8000-8100" aria-label={t("securityFirewall.port")} />
          <Select className={`w-auto ${input}`} value={rule.proto} onChange={(event) => set(index, { proto: event.target.value as "tcp" | "udp" })} aria-label={t("securityFirewall.protocol")}>
            <option value="tcp">TCP</option><option value="udp">UDP</option>
          </Select>
          <Input className={input + " w-40"} value={rule.source} onChange={(event) => set(index, { source: event.target.value.trim() })} placeholder={t("securityFirewall.sourceEmptyAny")} aria-label={t("securityFirewall.source")} />
          <Input className={input + " min-w-0 flex-1"} value={rule.note} maxLength={200} onChange={(event) => set(index, { note: event.target.value })} placeholder={t("securityFirewall.note")} aria-label={t("securityFirewall.note")} />
          <label className="flex items-center gap-1 text-xs"><Checkbox checked={rule.enabled} onChange={(event) => set(index, { enabled: event.target.checked })} />{t("securityFirewall.on")}</label>
          <Button size="icon" variant="ghost" onClick={() => onChange({ rules: rules.filter((_, at) => at !== index) })} aria-label={t("securityFirewall.deleteRule")}><Trash2 className="h-4 w-4" /></Button>
        </div>
      ))}
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" variant="outline" onClick={() => onChange({ rules: [...rules, { port: "", proto: "tcp", source: "", action: "allow", enabled: true, note: "" }] })} disabled={rules.length >= 100}><Plus className="h-4 w-4" />{t("securityFirewall.addRule")}</Button>
        <AIFillButton kind="firewall" accept={(text) => Boolean(parseFirewallLines(text))} onFill={(text) => { const added = parseFirewallLines(text) || []; onChange({ rules: [...rules, ...added.map((rule) => ({ ...rule, enabled: true, note: "AI" }))].slice(0, 100) }); }} />
        <Select className={`w-auto ${input}`} value="" aria-label={t("securityFirewall.addFromATemplate")} disabled={rules.length >= 100} onChange={(event) => { const template = FIREWALL_TEMPLATES.find((item) => item.id === event.target.value); if (template) onChange({ rules: addTemplate(rules, template, tx) }); }}>
          <option value="">{t("securityFirewall.addFromATemplate2")}</option>
          {FIREWALL_TEMPLATES.map((item) => <option key={item.id} value={item.id}>{tx(item.zh, item.en)}</option>)}
        </Select>
      </div>
      <p className="text-xs text-muted-foreground">{t("securityFirewall.closeRemovesTheMatching")}</p>
    </div>
  );
}

/** Host firewall and exposed ports for one host. */
export function FirewallCard({ hostId, tick, onCheck, onRollback }: { hostId: string; tick: number; onCheck: () => void; onRollback: () => void }) {
  const { t, language } = useI18n();
  const severityLabel = useSeverityLabel();
  const methodLabel = useMethodLabel();
  const report = useV8Query((signal) => v8Api.getSecurityReport(hostId, "firewall", { signal }).then((value) => { const item = record(value); return { report: item.report as FirewallReport | null, createdAt: String(item.createdAt || "") }; }), [hostId], { passSignal: true, refresh: tick, dedupKey: `security-firewall:${hostId}` });
  const data = report.data?.report;
  const exposed = [...new Set((data?.listening || []).filter((item) => item.public && item.allowed).map((item) => `${item.port}/${item.proto}`))];
  // Only ports the check flags as risky get a one-click close; web, DNS and
  // the like stay out of reach of a stray click (they can still be closed
  // by number under Host guard).
  const risky = new Set((data?.findings || []).filter((item) => item.key.startsWith("fw.exposed.")).map((item) => item.key.slice("fw.exposed.".length)));
  const backend = data ? (BACKENDS[data.backend] || [data.backend, data.backend])[language === "en-US" ? 1 : 0] : "";
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{t("securityFirewall.firewallAndExposedPorts")}</CardTitle><CardDescription>{t("securityFirewall.hostFirewallRulesAnd")}</CardDescription></CardHeader>
      <CardContent className="space-y-3 text-sm">
        {report.loading && !data ? <LoadingState className="py-4" /> : data ? <>
          <p className="text-xs text-muted-foreground">{t("securityFirewall.checked")} {formatTimestamp(report.data?.createdAt)} · {data.note}</p>
          <div className="flex flex-wrap gap-1.5 text-xs">
            <Badge variant={data.managed ? "outline" : "warning"}>{backend}</Badge>
            {data.zone ? <Badge variant="outline">zone {data.zone}</Badge> : null}
            {data.default ? <Badge variant="outline">{t("securityFirewall.otherInbound")} {data.default}</Badge> : null}
            <Badge variant="outline">SSH {data.sshPort || "?"}</Badge>
            <Badge variant={exposed.length ? "secondary" : "outline"}>{t("securityFirewall.reachablePorts", { n: exposed.length })}</Badge>
          </div>
          {!data.managed && exposed.some((item) => risky.has(item.split("/")[0])) ? <GuardClosePorts hostId={hostId} ports={exposed.filter((item) => risky.has(item.split("/")[0]))} sshPort={data.sshPort} /> : null}
          {data.findings.length ? <ul className="space-y-1 text-xs">{data.findings.map((item) => <li key={item.key} className="rounded-lg border p-2"><Badge variant={item.severity === "critical" || item.severity === "high" ? "danger" : item.severity === "medium" ? "warning" : "outline"}>{severityLabel(item.severity)}</Badge> <Badge variant="outline">{methodLabel("config")}</Badge> {item.title}<span className="block text-muted-foreground">{item.advice}</span></li>)}</ul> : <p className="text-xs text-success">{t("securityFirewall.noRiskyExposedPorts")}</p>}
          <details className="text-xs" open={data.listening.length <= 12}>
            <summary className="cursor-pointer text-primary">{t("securityFirewall.listeningSockets", { n: data.listening.length })}</summary>
            <div className="mt-1 max-h-56 overflow-y-auto">
              <Table className="min-w-[520px] font-mono">
                <TableBody>
                  {data.listening.map((item) => (
                    <TableRow key={`${item.proto}${item.address}${item.port}`}>
                      <TableCell>{item.port}/{item.proto}</TableCell>
                      <TableCell className="text-muted-foreground">{item.address}</TableCell>
                      <TableCell>{item.process || "—"}</TableCell>
                      <TableCell className="text-right font-sans">{!item.public ? <Badge variant="outline">{t("securityFirewall.localOnly")}</Badge> : item.allowed ? <Badge variant="secondary">{t("securityFirewall.reachable")}</Badge> : item.limited ? <Badge variant="outline">{t("securityFirewall.listedSources")}</Badge> : <Badge variant="success">{t("securityFirewall.blocked")}</Badge>}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          </details>
          {data.rules.length ? <details className="text-xs"><summary className="cursor-pointer text-primary">{t("securityFirewall.allowRules", { n: data.rules.length })}</summary><div className="mt-1 space-y-0.5 font-mono">{data.rules.map((rule, index) => <div key={index}>{rule.port}/{rule.proto} ← {rule.source || t("securityFirewall.any")}{rule.service ? ` (${rule.service})` : ""}</div>)}</div></details> : null}
        </> : <p className="text-muted-foreground">{t("securityFirewall.noResultsYet")}</p>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={onCheck}>{t("securityFirewall.checkFirewallAndPorts")}</Button>
          {data?.managed ? <Button size="sm" variant="ghost" onClick={onRollback}>{t("securityFirewall.restorePreviousRules")}</Button> : null}
        </div>
      </CardContent>
    </Card>
  );
}

/** Without a managed firewall, exposed ports can still be closed through the host guard. */
function GuardClosePorts({ hostId, ports, sshPort }: { hostId: string; ports: string[]; sshPort: number }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const [closed, setClosed] = useState<string[]>([]);
  const candidates = ports.filter((item) => item !== `${sshPort || 22}/tcp` && !closed.includes(item));
  if (!candidates.length) return null;
  const close = async (item: string) => {
    const [port, proto] = item.split("/");
    if (!await confirm(t("securityFirewall.closeEverySourceExcept", { p: item }), { title: t("securityFirewall.closePort"), confirmLabel: t("securityFirewall.close"), destructive: true })) return;
    setBusy(item);
    try {
      await guardAction(hostId, { action: "close", port: Number(port), proto, note: t("securityFirewall.closedFromTheExposure") });
      setClosed((value) => [...value, item]);
      toast(t("securityFirewall.portClosed"), item);
    } catch (error) {
      toast(t("securityFirewall.couldNotClose"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  return (
    <div className="rounded-lg border border-dashed p-2 text-xs">
      {confirmDialog}
      <p className="mb-1.5 text-muted-foreground">{t("securityFirewall.noFirewallHereThese")}</p>
      <div className="flex flex-wrap gap-1.5">
        {candidates.map((item) => <Button key={item} size="sm" variant="outline" className="h-7 px-2 text-xs" disabled={Boolean(busy)} onClick={() => void close(item)}>{busy === item ? "…" : t("securityFirewall.close2", { p: item })}</Button>)}
      </div>
    </div>
  );
}
