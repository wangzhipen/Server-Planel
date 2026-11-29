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
  const { tx } = useI18n();
  const rules = value.rules || [];
  const set = (index: number, patch: Partial<FirewallPolicyRule>) => onChange({ rules: rules.map((rule, at) => at === index ? { ...rule, ...patch } : rule) });
  const input = "h-8 rounded-md border bg-background px-2 text-sm";
  return (
    <div className="space-y-2 py-2">
      {!rules.length ? <p className="text-sm text-muted-foreground">{tx("还没有规则。策略只管理这里列出的端口，主机上的其他规则保持不变。", "No rules yet. A policy only manages the ports listed here; other rules on the host stay as they are.")}</p> : null}
      {rules.map((rule, index) => (
        <div key={index} className={`flex flex-wrap items-center gap-1.5 rounded-lg border p-2 ${rule.enabled ? "" : "opacity-60"}`}>
          <Select className={`w-auto ${input}`} value={rule.action} onChange={(event) => set(index, { action: event.target.value as "allow" | "close" })} aria-label={tx("动作", "Action")}>
            <option value="allow">{tx("放行", "Allow")}</option><option value="close">{tx("关闭", "Close")}</option>
          </Select>
          <Input className={input + " w-28"} value={rule.port} onChange={(event) => set(index, { port: event.target.value.trim() })} placeholder="8080 / 8000-8100" aria-label={tx("端口", "Port")} />
          <Select className={`w-auto ${input}`} value={rule.proto} onChange={(event) => set(index, { proto: event.target.value as "tcp" | "udp" })} aria-label={tx("协议", "Protocol")}>
            <option value="tcp">TCP</option><option value="udp">UDP</option>
          </Select>
          <Input className={input + " w-40"} value={rule.source} onChange={(event) => set(index, { source: event.target.value.trim() })} placeholder={tx("来源（空 = 任意）", "Source (empty = any)")} aria-label={tx("来源", "Source")} />
          <Input className={input + " min-w-0 flex-1"} value={rule.note} maxLength={200} onChange={(event) => set(index, { note: event.target.value })} placeholder={tx("备注", "Note")} aria-label={tx("备注", "Note")} />
          <label className="flex items-center gap-1 text-xs"><Checkbox checked={rule.enabled} onChange={(event) => set(index, { enabled: event.target.checked })} />{tx("启用", "On")}</label>
          <Button size="icon" variant="ghost" onClick={() => onChange({ rules: rules.filter((_, at) => at !== index) })} aria-label={tx("删除规则", "Delete rule")}><Trash2 className="h-4 w-4" /></Button>
        </div>
      ))}
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" variant="outline" onClick={() => onChange({ rules: [...rules, { port: "", proto: "tcp", source: "", action: "allow", enabled: true, note: "" }] })} disabled={rules.length >= 100}><Plus className="h-4 w-4" />{tx("添加规则", "Add rule")}</Button>
        <AIFillButton kind="firewall" accept={(text) => Boolean(parseFirewallLines(text))} onFill={(text) => { const added = parseFirewallLines(text) || []; onChange({ rules: [...rules, ...added.map((rule) => ({ ...rule, enabled: true, note: "AI" }))].slice(0, 100) }); }} />
        <Select className={`w-auto ${input}`} value="" aria-label={tx("从模板添加", "Add from a template")} disabled={rules.length >= 100} onChange={(event) => { const template = FIREWALL_TEMPLATES.find((item) => item.id === event.target.value); if (template) onChange({ rules: addTemplate(rules, template, tx) }); }}>
          <option value="">{tx("从模板添加…", "Add from a template…")}</option>
          {FIREWALL_TEMPLATES.map((item) => <option key={item.id} value={item.id}>{tx(item.zh, item.en)}</option>)}
        </Select>
      </div>
      <p className="text-xs text-muted-foreground">{tx("「关闭」只撤销对应的放行规则，不会添加拒绝规则；停用的规则保留在版本中但不下发。关闭 SSH 端口且没有其他放行时，SSH 直连主机会被阻止下发。", "\"Close\" removes the matching allow rule; it does not add a deny rule. Disabled rules stay in the version but are not applied. Closing the SSH port without another allowance is refused on hosts the panel reaches over SSH.")}</p>
    </div>
  );
}

/** Host firewall and exposed ports for one host. */
export function FirewallCard({ hostId, tick, onCheck, onRollback }: { hostId: string; tick: number; onCheck: () => void; onRollback: () => void }) {
  const { tx, language } = useI18n();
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
      <CardHeader className="pb-3"><CardTitle className="text-base">{tx("防火墙与端口暴露", "Firewall and exposed ports")}</CardTitle><CardDescription>{tx("主机防火墙规则与正在监听的端口（ss）；不含云安全组", "Host firewall rules and listening sockets (ss); cloud security groups are not included")}</CardDescription></CardHeader>
      <CardContent className="space-y-3 text-sm">
        {report.loading && !data ? <LoadingState className="py-4" /> : data ? <>
          <p className="text-xs text-muted-foreground">{tx("检查时间", "Checked")} {formatTimestamp(report.data?.createdAt)} · {data.note}</p>
          <div className="flex flex-wrap gap-1.5 text-xs">
            <Badge variant={data.managed ? "outline" : "warning"}>{backend}</Badge>
            {data.zone ? <Badge variant="outline">zone {data.zone}</Badge> : null}
            {data.default ? <Badge variant="outline">{tx("其余入站", "Other inbound")} {data.default}</Badge> : null}
            <Badge variant="outline">SSH {data.sshPort || "?"}</Badge>
            <Badge variant={exposed.length ? "secondary" : "outline"}>{tx("对外可达 {n} 个端口", "{n} reachable ports", { n: exposed.length })}</Badge>
          </div>
          {!data.managed && exposed.some((item) => risky.has(item.split("/")[0])) ? <GuardClosePorts hostId={hostId} ports={exposed.filter((item) => risky.has(item.split("/")[0]))} sshPort={data.sshPort} /> : null}
          {data.findings.length ? <ul className="space-y-1 text-xs">{data.findings.map((item) => <li key={item.key} className="rounded-lg border p-2"><Badge variant={item.severity === "critical" || item.severity === "high" ? "danger" : item.severity === "medium" ? "warning" : "outline"}>{severityLabel(item.severity)}</Badge> <Badge variant="outline">{methodLabel("config")}</Badge> {item.title}<span className="block text-muted-foreground">{item.advice}</span></li>)}</ul> : <p className="text-xs text-success">{tx("没有发现高风险的对外端口。", "No risky exposed ports found.")}</p>}
          <details className="text-xs" open={data.listening.length <= 12}>
            <summary className="cursor-pointer text-primary">{tx("监听端口（{n}）", "Listening sockets ({n})", { n: data.listening.length })}</summary>
            <div className="mt-1 max-h-56 overflow-y-auto">
              <Table className="min-w-[520px] font-mono">
                <TableBody>
                  {data.listening.map((item) => (
                    <TableRow key={`${item.proto}${item.address}${item.port}`}>
                      <TableCell>{item.port}/{item.proto}</TableCell>
                      <TableCell className="text-muted-foreground">{item.address}</TableCell>
                      <TableCell>{item.process || "—"}</TableCell>
                      <TableCell className="text-right font-sans">{!item.public ? <Badge variant="outline">{tx("仅本机", "Local only")}</Badge> : item.allowed ? <Badge variant="secondary">{tx("对外可达", "Reachable")}</Badge> : item.limited ? <Badge variant="outline">{tx("仅指定来源", "Listed sources")}</Badge> : <Badge variant="success">{tx("防火墙拦截", "Blocked")}</Badge>}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          </details>
          {data.rules.length ? <details className="text-xs"><summary className="cursor-pointer text-primary">{tx("放行规则（{n}）", "Allow rules ({n})", { n: data.rules.length })}</summary><div className="mt-1 space-y-0.5 font-mono">{data.rules.map((rule, index) => <div key={index}>{rule.port}/{rule.proto} ← {rule.source || tx("任意", "any")}{rule.service ? ` (${rule.service})` : ""}</div>)}</div></details> : null}
        </> : <p className="text-muted-foreground">{tx("还没有检查结果。", "No results yet.")}</p>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={onCheck}>{tx("检查防火墙与端口", "Check firewall and ports")}</Button>
          {data?.managed ? <Button size="sm" variant="ghost" onClick={onRollback}>{tx("恢复到上次变更前", "Restore previous rules")}</Button> : null}
        </div>
      </CardContent>
    </Card>
  );
}

/** Without a managed firewall, exposed ports can still be closed through the host guard. */
function GuardClosePorts({ hostId, ports, sshPort }: { hostId: string; ports: string[]; sshPort: number }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const [closed, setClosed] = useState<string[]>([]);
  const candidates = ports.filter((item) => item !== `${sshPort || 22}/tcp` && !closed.includes(item));
  if (!candidates.length) return null;
  const close = async (item: string) => {
    const [port, proto] = item.split("/");
    if (!await confirm(tx("关闭 {p}：除本机外的所有来源都将无法访问（Docker 发布的端口不受影响）。可在「主机防护」里重新开放。", "Close {p}: every source except this host loses access (Docker-published ports are not affected). It can be reopened under Host guard.", { p: item }), { title: tx("关闭端口", "Close port"), confirmLabel: tx("关闭", "Close"), destructive: true })) return;
    setBusy(item);
    try {
      await guardAction(hostId, { action: "close", port: Number(port), proto, note: tx("从端口暴露检查关闭", "Closed from the exposure check") });
      setClosed((value) => [...value, item]);
      toast(tx("端口已关闭", "Port closed"), item);
    } catch (error) {
      toast(tx("关闭失败", "Could not close"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  return (
    <div className="rounded-lg border border-dashed p-2 text-xs">
      {confirmDialog}
      <p className="mb-1.5 text-muted-foreground">{tx("这台主机没有启用防火墙。以下是检查发现的高风险对外端口，可以用「主机防护」直接关闭（其他端口可在「主机防护」中按端口号关闭）：", "No firewall here. These exposed ports were flagged as risky and can be closed through the host guard (other ports can be closed by number under Host guard):")}</p>
      <div className="flex flex-wrap gap-1.5">
        {candidates.map((item) => <Button key={item} size="sm" variant="outline" className="h-7 px-2 text-xs" disabled={Boolean(busy)} onClick={() => void close(item)}>{busy === item ? "…" : tx("关闭 {p}", "Close {p}", { p: item })}</Button>)}
      </div>
    </div>
  );
}
