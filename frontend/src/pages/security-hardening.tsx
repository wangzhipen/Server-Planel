import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { useState } from "react";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { errorMessage } from "@/errors";
import { Loader2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n, listSep } from "@/i18n";
import { guardAction } from "@/pages/security-guard";
import { useSeverityLabel } from "@/pages/security-vuln";
import { Checkbox } from "@/components/ui/checkbox";

type JsonRecord = Record<string, unknown>;

export interface HardeningCatalogItem { id: string; kind: string; target: string; want: string; title: string; why: string; severity: string }
export interface HardeningPolicy { items: string[] }

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

function useReport<T>(hostId: string, tool: string, tick: number) {
  return useV8Query((signal) => v8Api.getSecurityReport(hostId, tool, { signal }).then((value) => { const item = record(value); return { report: item.report as T | null, createdAt: String(item.createdAt || "") }; }), [hostId, tool], { passSignal: true, refresh: tick, dedupKey: `security-${tool}:${hostId}` });
}

/** Checkbox list of hardening items for a policy version. */
export function HardeningEditor({ value, onChange, catalog }: { value: HardeningPolicy; onChange: (next: HardeningPolicy) => void; catalog: HardeningCatalogItem[] }) {
  const { tx } = useI18n();
  const selected = new Set(value.items || []);
  const toggle = (id: string) => { const next = new Set(selected); if (next.has(id)) next.delete(id); else next.add(id); onChange({ items: catalog.map((item) => item.id).filter((key) => next.has(key)) }); };
  const groups: Array<[string, string]> = [["sysctl", tx("内核网络与内存参数", "Kernel parameters")], ["mode", tx("敏感文件权限", "Sensitive file permissions")]];
  return (
    <div className="space-y-3 py-2">
      {groups.map(([kind, label]) => (
        <div key={kind}>
          <p className="mb-1 text-xs font-medium text-muted-foreground">{label}</p>
          <div className="space-y-1">
            {catalog.filter((item) => item.kind === kind).map((item) => (
              <label key={item.id} className="flex items-start gap-2 rounded-md px-1 py-1 text-sm hover:bg-muted/40">
                <Checkbox className="mt-1" checked={selected.has(item.id)} onChange={() => toggle(item.id)} />
                <span className="min-w-0"><span className="block">{item.title} <span className="font-mono text-xs text-muted-foreground">{item.target} → {item.want}</span></span><span className="block text-xs text-muted-foreground">{item.why}</span></span>
              </label>
            ))}
          </div>
        </div>
      ))}
      <p className="text-xs text-muted-foreground">{tx("只包含不会改变业务行为的项目（不涉及 IP 转发、反向路径过滤、密码过期或停用服务）。下发前记录原值，可在主机卡片上一键回滚。SSH、防火墙与防暴力破解在各自的策略中管理。", "Only items that do not change how services behave (no IP forwarding, reverse-path filtering, password ageing or service changes). Previous values are recorded and can be restored from the host card. SSH, firewall and brute-force protection have their own policies.")}</p>
    </div>
  );
}

interface HardeningReport { items: Array<{ id: string; title: string; target: string; current: string; want: string; ok: boolean; missing: boolean; severity: string }>; passed: number; failed: number; lastApply?: string; note: string }

export function HardeningCard({ hostId, tick, onCheck, onRollback }: { hostId: string; tick: number; onCheck: () => void; onRollback: () => void }) {
  const { tx } = useI18n();
  const severityLabel = useSeverityLabel();
  const report = useReport<HardeningReport>(hostId, "hardening", tick);
  const data = report.data?.report;
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{tx("系统加固", "System hardening")}</CardTitle><CardDescription>{tx("内核网络参数与敏感文件权限；在「策略管理 → 系统加固」中预览并下发", "Kernel parameters and sensitive file permissions; preview and apply under Policies → Hardening")}</CardDescription></CardHeader>
      <CardContent className="space-y-3 text-sm">
        {report.loading && !data ? <Loader2 className="h-4 w-4 animate-spin" /> : data ? <>
          <p className="text-xs text-muted-foreground">{tx("检查时间", "Checked")} {formatTimestamp(report.data?.createdAt)} · {data.note}</p>
          <div className="flex flex-wrap gap-1.5 text-xs"><Badge variant="success">{tx("通过 {n}", "{n} passed", { n: data.passed })}</Badge><Badge variant={data.failed ? "warning" : "outline"}>{tx("未满足 {n}", "{n} to fix", { n: data.failed })}</Badge>{data.lastApply ? <Badge variant="outline">{tx("已加固，可回滚", "Hardened; can roll back")}</Badge> : null}</div>
          {data.failed ? <ul className="max-h-60 space-y-1 overflow-y-auto text-xs">{data.items.filter((item) => !item.ok).map((item) => <li key={item.id} className="flex flex-wrap items-baseline gap-2 rounded-lg border p-2"><Badge variant={item.severity === "medium" ? "warning" : "outline"}>{severityLabel(item.severity)}</Badge><span>{item.title}</span><span className="font-mono text-muted-foreground">{item.target}: {item.current || "—"} → {item.want}</span></li>)}</ul> : <p className="text-xs text-success">{tx("所有加固项均已满足。", "All items are satisfied.")}</p>}
        </> : <p className="text-muted-foreground">{tx("还没有检查结果。", "No results yet.")}</p>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={onCheck}>{tx("检查加固项", "Check hardening")}</Button>
          {data?.lastApply ? <Button size="sm" variant="ghost" onClick={onRollback}>{tx("回滚加固", "Roll back")}</Button> : null}
        </div>
      </CardContent>
    </Card>
  );
}

interface ScanReport { startedAt: string; finishedAt: string; steps: Array<{ name: string; status: string; summary?: string; error?: string; seconds: number }>; open: number; severity: Record<string, number>; score: number }

/** The last full security scan of a host. */
export function ScanCard({ hostId, tick, onScan }: { hostId: string; tick: number; onScan: () => void }) {
  const { tx } = useI18n();
  const report = useReport<ScanReport>(hostId, "scan", tick);
  const data = report.data?.report;
  const status = (value: string) => value === "done" ? <Badge variant="success">{tx("完成", "Done")}</Badge> : value === "failed" ? <Badge variant="danger">{tx("失败", "Failed")}</Badge> : <Badge variant="outline">{tx("跳过", "Skipped")}</Badge>;
  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3 pb-3">
        <div><CardTitle className="text-base">{tx("服务器安全扫描", "Server security scan")}</CardTitle><CardDescription>{tx("一次运行全部检查：SSH、防火墙、系统加固、文件完整性与进程、网站入侵与后门、漏洞、容器，以及已安装的 Lynis、ClamAV 与 Rootkit Hunter", "Runs every check at once: SSH, firewall, hardening, integrity and processes, web intrusion and backdoors, vulnerabilities, containers, plus Lynis, ClamAV and Rootkit Hunter where installed")}</CardDescription></div>
        <Button size="sm" onClick={onScan}>{tx("开始扫描", "Scan now")}</Button>
      </CardHeader>
      <CardContent className="text-sm">
        {report.loading && !data ? <Loader2 className="h-4 w-4 animate-spin" /> : data ? (
          <div className="space-y-2">
            <div className="flex flex-wrap items-baseline gap-3"><span className="text-3xl font-semibold">{data.score}</span><span className="text-xs text-muted-foreground">/ 100 · {tx("待处理 {n}", "{n} open", { n: data.open })}{data.severity.critical ? ` · ${tx("严重", "critical")} ${data.severity.critical}` : ""}{data.severity.high ? ` · ${tx("高危", "high")} ${data.severity.high}` : ""} · {formatTimestamp(data.finishedAt)}</span></div>
            <div className="divide-y rounded-lg border">{data.steps.map((step) => <div key={step.name} className="flex flex-wrap items-center gap-2 px-3 py-1.5 text-xs">{status(step.status)}<span className="w-36 font-medium">{step.name}</span><span className="min-w-0 flex-1 text-muted-foreground">{step.error || step.summary}</span><span className="text-muted-foreground">{step.seconds}s</span></div>)}</div>
          </div>
        ) : <p className="text-muted-foreground">{tx("还没有扫描过这台主机。", "This host has not been scanned yet.")}</p>}
      </CardContent>
    </Card>
  );
}

interface WebLogReport { logs: string[]; requests: number; note: string; attackers: Array<{ ip: string; log: string; total: number; categories: Record<string, number>; statuses: Record<string, number>; lastSeen: string; samples: string[] }> }

const CATEGORY: Record<string, [string, string]> = { rce: ["命令执行", "Command execution"], webshell: ["Webshell", "Webshell"], sqli: ["SQL 注入", "SQL injection"], xss: ["XSS", "XSS"], traversal: ["目录穿越", "Path traversal"], sensitive: ["敏感文件探测", "Sensitive files"], scanner: ["扫描器", "Scanner"] };

/** Web intrusion attempts found in the host's access logs. */
export function WebLogCard({ hostId, tick, onCheck }: { hostId: string; tick: number; onCheck: () => void }) {
  const { tx, language } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const report = useReport<WebLogReport>(hostId, "weblog", tick);
  const data = report.data?.report;
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3"><CardTitle className="text-base">{tx("网站入侵检测", "Web intrusion detection")}</CardTitle><CardDescription>{tx("从网站访问日志中识别注入、穿越、Webshell、扫描器等攻击尝试；可在安全事件中封禁来源", "Finds injection, traversal, webshell and scanner attempts in access logs; ban sources from Events")}</CardDescription></CardHeader>
      <CardContent className="space-y-3 text-sm">
        {report.loading && !data ? <Loader2 className="h-4 w-4 animate-spin" /> : data ? <>
          <p className="text-xs text-muted-foreground">{tx("检查时间", "Checked")} {formatTimestamp(report.data?.createdAt)} · {data.note}</p>
          <div className="flex flex-wrap gap-1.5 text-xs"><Badge variant="outline">{tx("日志 {n} 个", "{n} logs", { n: data.logs.length })}</Badge><Badge variant={data.requests ? "warning" : "outline"}>{tx("可疑请求 {n}", "{n} suspicious requests", { n: data.requests })}</Badge><Badge variant="outline">{tx("来源 {n} 个", "{n} sources", { n: data.attackers.length })}</Badge></div>
          {!data.logs.length ? <p className="text-xs text-muted-foreground">{tx("主机上没有找到 nginx / Apache 访问日志。", "No nginx or Apache access logs on this host.")}</p> : data.attackers.length ? (
            <div className="max-h-64 overflow-auto"><Table dense className="min-w-[420px]"><TableBody>{data.attackers.slice(0, 50).map((item) => <TableRow key={item.log + item.ip} className="align-top"><TableCell className="font-mono">{item.ip}</TableCell><TableCell>{Object.entries(item.categories).map(([key, count]) => `${(CATEGORY[key] || [key, key])[language === "en-US" ? 1 : 0]} ${count}`).join(listSep())}</TableCell><TableCell className="text-muted-foreground">{Object.entries(item.statuses).map(([code, count]) => `${code} ${count}`).join(" ")}</TableCell><TableCell className="max-w-[16rem] truncate text-muted-foreground" title={item.samples.join("\n")}>{item.samples[0]}</TableCell><TableCell className="text-right"><BlockButton hostId={hostId} ip={item.ip} confirm={confirm} /></TableCell></TableRow>)}</TableBody></Table></div>
          ) : <p className="text-xs text-success">{tx("最近的访问日志中没有发现攻击特征。", "No attack patterns in recent access logs.")}</p>}
        </> : <p className="text-muted-foreground">{tx("还没有检查结果。", "No results yet.")}</p>}
        <Button size="sm" variant="outline" onClick={onCheck}>{tx("分析访问日志", "Analyse access logs")}</Button>
      </CardContent>
    </Card>
  );
}

/** Blocks a web attacker from ports 80/443 for 24 hours through the host guard. */
function BlockButton({ hostId, ip, confirm }: { hostId: string; ip: string; confirm: (message: string, options?: { title?: string; confirmLabel?: string; destructive?: boolean }) => Promise<boolean> }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [state, setState] = useState<"" | "busy" | "done">("");
  if (state === "done") return <span className="text-muted-foreground">{tx("已封禁", "Blocked")}</span>;
  return (
    <Button size="sm" variant="outline" className="h-6 px-2 text-xs" disabled={state === "busy"} onClick={async () => {
      if (!await confirm(tx("禁止 {ip} 访问这台主机的网站端口（80/443）24 小时？", "Block {ip} from this host's web ports (80/443) for 24 hours?", { ip }), { title: tx("封禁地址", "Block address"), confirmLabel: tx("封禁", "Block"), destructive: true })) return;
      setState("busy");
      try {
        await guardAction(hostId, { action: "block", ip, ports: "web", hours: 24, note: tx("Web 攻击（访问日志）", "Web attack (access log)") });
        setState("done");
        toast(tx("已封禁", "Blocked"), ip);
      } catch (error) {
        setState("");
        toast(tx("封禁失败", "Could not block"), errorMessage(error, t));
      }
    }}>{tx("封禁", "Block")}</Button>
  );
}
