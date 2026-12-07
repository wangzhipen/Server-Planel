import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { useState } from "react";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { errorMessage } from "@/errors";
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
import "@/i18n/pages/security-hardening";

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
  const { t } = useI18n();
  const selected = new Set(value.items || []);
  const toggle = (id: string) => { const next = new Set(selected); if (next.has(id)) next.delete(id); else next.add(id); onChange({ items: catalog.map((item) => item.id).filter((key) => next.has(key)) }); };
  const groups: Array<[string, string]> = [["sysctl", t("securityHardening.kernelParameters")], ["mode", t("securityHardening.sensitiveFilePermissions")]];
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
      <p className="text-xs text-muted-foreground">{t("securityHardening.onlyItemsThatDo")}</p>
    </div>
  );
}

interface HardeningReport { items: Array<{ id: string; title: string; target: string; current: string; want: string; ok: boolean; missing: boolean; severity: string }>; passed: number; failed: number; lastApply?: string; note: string }

export function HardeningCard({ hostId, tick, onCheck, onRollback }: { hostId: string; tick: number; onCheck: () => void; onRollback: () => void }) {
  const { t } = useI18n();
  const severityLabel = useSeverityLabel();
  const report = useReport<HardeningReport>(hostId, "hardening", tick);
  const data = report.data?.report;
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{t("securityHardening.systemHardening")}</CardTitle><CardDescription>{t("securityHardening.kernelParametersAndSensitive")}</CardDescription></CardHeader>
      <CardContent className="space-y-3 text-sm">
        {report.loading && !data ? <LoadingState className="py-4" /> : data ? <>
          <p className="text-xs text-muted-foreground">{t("securityHardening.checked")} {formatTimestamp(report.data?.createdAt)} · {data.note}</p>
          <div className="flex flex-wrap gap-1.5 text-xs"><Badge variant="success">{t("securityHardening.passed", { n: data.passed })}</Badge><Badge variant={data.failed ? "warning" : "outline"}>{t("securityHardening.toFix", { n: data.failed })}</Badge>{data.lastApply ? <Badge variant="outline">{t("securityHardening.hardenedCanRollBack")}</Badge> : null}</div>
          {data.failed ? <ul className="max-h-60 space-y-1 overflow-y-auto text-xs">{data.items.filter((item) => !item.ok).map((item) => <li key={item.id} className="flex flex-wrap items-baseline gap-2 rounded-lg border p-2"><Badge variant={item.severity === "medium" ? "warning" : "outline"}>{severityLabel(item.severity)}</Badge><span>{item.title}</span><span className="font-mono text-muted-foreground">{item.target}: {item.current || "—"} → {item.want}</span></li>)}</ul> : <p className="text-xs text-success">{t("securityHardening.allItemsAreSatisfied")}</p>}
        </> : <p className="text-muted-foreground">{t("securityHardening.noResultsYet")}</p>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={onCheck}>{t("securityHardening.checkHardening")}</Button>
          {data?.lastApply ? <Button size="sm" variant="ghost" onClick={onRollback}>{t("securityHardening.rollBack")}</Button> : null}
        </div>
      </CardContent>
    </Card>
  );
}

interface ScanReport { startedAt: string; finishedAt: string; steps: Array<{ name: string; status: string; summary?: string; error?: string; seconds: number }>; open: number; severity: Record<string, number>; score: number }

/** The last full security scan of a host. */
export function ScanCard({ hostId, tick, onScan }: { hostId: string; tick: number; onScan: () => void }) {
  const { t } = useI18n();
  const report = useReport<ScanReport>(hostId, "scan", tick);
  const data = report.data?.report;
  const status = (value: string) => value === "done" ? <Badge variant="success">{t("securityHardening.done")}</Badge> : value === "failed" ? <Badge variant="danger">{t("securityHardening.failed")}</Badge> : <Badge variant="outline">{t("securityHardening.skipped")}</Badge>;
  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3 pb-3">
        <div><CardTitle className="text-base">{t("securityHardening.serverSecurityScan")}</CardTitle><CardDescription>{t("securityHardening.runsEveryCheckAt")}</CardDescription></div>
        <Button size="sm" onClick={onScan}>{t("securityHardening.scanNow")}</Button>
      </CardHeader>
      <CardContent className="text-sm">
        {report.loading && !data ? <LoadingState className="py-4" /> : data ? (
          <div className="space-y-2">
            <div className="flex flex-wrap items-baseline gap-3"><span className="text-3xl font-semibold">{data.score}</span><span className="text-xs text-muted-foreground">/ 100 · {t("securityHardening.open", { n: data.open })}{data.severity.critical ? ` · ${t("securityHardening.critical")} ${data.severity.critical}` : ""}{data.severity.high ? ` · ${t("securityHardening.high")} ${data.severity.high}` : ""} · {formatTimestamp(data.finishedAt)}</span></div>
            <div className="divide-y rounded-lg border">{data.steps.map((step) => <div key={step.name} className="flex flex-wrap items-center gap-2 px-3 py-1.5 text-xs">{status(step.status)}<span className="w-36 font-medium">{step.name}</span><span className="min-w-0 flex-1 text-muted-foreground">{step.error || step.summary}</span><span className="text-muted-foreground">{step.seconds}s</span></div>)}</div>
          </div>
        ) : <p className="text-muted-foreground">{t("securityHardening.thisHostHasNot")}</p>}
      </CardContent>
    </Card>
  );
}

interface WebLogReport { logs: string[]; requests: number; note: string; attackers: Array<{ ip: string; log: string; total: number; categories: Record<string, number>; statuses: Record<string, number>; lastSeen: string; samples: string[] }> }

const CATEGORY: Record<string, [string, string]> = { rce: ["命令执行", "Command execution"], webshell: ["Webshell", "Webshell"], sqli: ["SQL 注入", "SQL injection"], xss: ["XSS", "XSS"], traversal: ["目录穿越", "Path traversal"], sensitive: ["敏感文件探测", "Sensitive files"], scanner: ["扫描器", "Scanner"] };

/** Web intrusion attempts found in the host's access logs. */
export function WebLogCard({ hostId, tick, onCheck }: { hostId: string; tick: number; onCheck: () => void }) {
  const { t, language } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const report = useReport<WebLogReport>(hostId, "weblog", tick);
  const data = report.data?.report;
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3"><CardTitle className="text-base">{t("securityHardening.webIntrusionDetection")}</CardTitle><CardDescription>{t("securityHardening.findsInjectionTraversalWebshell")}</CardDescription></CardHeader>
      <CardContent className="space-y-3 text-sm">
        {report.loading && !data ? <LoadingState className="py-4" /> : data ? <>
          <p className="text-xs text-muted-foreground">{t("securityHardening.checked")} {formatTimestamp(report.data?.createdAt)} · {data.note}</p>
          <div className="flex flex-wrap gap-1.5 text-xs"><Badge variant="outline">{t("securityHardening.logs", { n: data.logs.length })}</Badge><Badge variant={data.requests ? "warning" : "outline"}>{t("securityHardening.suspiciousRequests", { n: data.requests })}</Badge><Badge variant="outline">{t("securityHardening.sources", { n: data.attackers.length })}</Badge></div>
          {!data.logs.length ? <p className="text-xs text-muted-foreground">{t("securityHardening.noNginxOrApache")}</p> : data.attackers.length ? (
            <div className="max-h-64 overflow-auto"><Table dense className="min-w-[420px]"><TableBody>{data.attackers.slice(0, 50).map((item) => <TableRow key={item.log + item.ip} className="align-top"><TableCell className="font-mono">{item.ip}</TableCell><TableCell>{Object.entries(item.categories).map(([key, count]) => `${(CATEGORY[key] || [key, key])[language === "en-US" ? 1 : 0]} ${count}`).join(listSep())}</TableCell><TableCell className="text-muted-foreground">{Object.entries(item.statuses).map(([code, count]) => `${code} ${count}`).join(" ")}</TableCell><TableCell className="max-w-[16rem] truncate text-muted-foreground" title={item.samples.join("\n")}>{item.samples[0]}</TableCell><TableCell className="text-right"><BlockButton hostId={hostId} ip={item.ip} confirm={confirm} /></TableCell></TableRow>)}</TableBody></Table></div>
          ) : <p className="text-xs text-success">{t("securityHardening.noAttackPatternsIn")}</p>}
        </> : <p className="text-muted-foreground">{t("securityHardening.noResultsYet")}</p>}
        <Button size="sm" variant="outline" onClick={onCheck}>{t("securityHardening.analyseAccessLogs")}</Button>
      </CardContent>
    </Card>
  );
}

/** Blocks a web attacker from ports 80/443 for 24 hours through the host guard. */
function BlockButton({ hostId, ip, confirm }: { hostId: string; ip: string; confirm: (message: string, options?: { title?: string; confirmLabel?: string; destructive?: boolean }) => Promise<boolean> }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [state, setState] = useState<"" | "busy" | "done">("");
  if (state === "done") return <span className="text-muted-foreground">{t("securityHardening.blocked")}</span>;
  return (
    <Button size="sm" variant="outline" className="h-6 px-2 text-xs" disabled={state === "busy"} onClick={async () => {
      if (!await confirm(t("securityHardening.blockFromThisHost", { ip }), { title: t("securityHardening.blockAddress"), confirmLabel: t("securityHardening.block"), destructive: true })) return;
      setState("busy");
      try {
        await guardAction(hostId, { action: "block", ip, ports: "web", hours: 24, note: t("securityHardening.webAttackAccessLog") });
        setState("done");
        toast(t("securityHardening.blocked"), ip);
      } catch (error) {
        setState("");
        toast(t("securityHardening.couldNotBlock"), errorMessage(error, t));
      }
    }}>{t("securityHardening.block")}</Button>
  );
}
