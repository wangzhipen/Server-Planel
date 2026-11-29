import { LoadingState } from "@/components/ui/states";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";

type JsonRecord = Record<string, unknown>;

interface VulnReport {
  os: string; packageManager: string; kernel: string; latestKernel?: string; rebootRequired: boolean; securityData: boolean; note: string;
  advisories: Array<{ id: string; severity: string; package: string }>;
  updates: Array<{ name: string; current?: string; available: string; repo?: string; security: boolean }>;
  findings: Array<{ key: string; severity: string; method: string; title: string; detail: string }>;
  warnings: string[];
}

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

/** How a finding was detected; nothing here is exploit verification. */
export function useMethodLabel() {
  const { tx } = useI18n();
  return (method: string) => ({
    advisory: tx("安全公告匹配", "Advisory match"), repo: tx("安全仓库匹配", "Security repository"), version: tx("版本匹配", "Version match"),
    config: tx("配置检查", "Configuration check"), signature: tx("特征码匹配", "Signature match"), log: tx("日志分析", "Log analysis"),
    process: tx("进程检查", "Process check"), baseline: tx("基线比对", "Baseline comparison"), package: tx("软件包校验", "Package verification"), watch: tx("实时监控", "Real-time watch"),
  } as Record<string, string>)[method] || method;
}

/** Localised severity, including distribution advisory levels. */
export function useSeverityLabel() {
  const { tx } = useI18n();
  return (value: string) => ({
    critical: tx("严重", "Critical"), high: tx("高危", "High"), medium: tx("中危", "Medium"), low: tx("低危", "Low"), info: tx("提示", "Info"),
    important: tx("重要", "Important"), moderate: tx("中等", "Moderate"), unknown: tx("未分级", "Unrated"),
  } as Record<string, string>)[value] || value;
}

const severityVariant = (value: string): "danger" | "warning" | "outline" => value === "critical" || value === "important" || value === "high" ? "danger" : value === "moderate" || value === "medium" ? "warning" : "outline";

/** Vulnerabilities and security updates for one host. */
export function VulnCard({ hostId, tick, onCheck, onPatch }: { hostId: string; tick: number; onCheck: () => void; onPatch: () => void }) {
  const { tx } = useI18n();
  const methodLabel = useMethodLabel();
  const severityLabel = useSeverityLabel();
  const report = useV8Query((signal) => v8Api.getSecurityReport(hostId, "vuln", { signal }).then((value) => { const item = record(value); return { report: item.report as VulnReport | null, createdAt: String(item.createdAt || "") }; }), [hostId], { passSignal: true, refresh: tick, dedupKey: `security-vuln:${hostId}` });
  const data = report.data?.report;
  const advisories = new Map<string, { severity: string; packages: string[] }>();
  for (const item of data?.advisories || []) {
    const entry = advisories.get(item.id) || { severity: item.severity, packages: [] };
    entry.packages.push(item.package);
    advisories.set(item.id, entry);
  }
  const securityUpdates = data?.updates.filter((item) => item.security).length || 0;
  const canPatch = data && (advisories.size > 0 || securityUpdates > 0) && data.packageManager !== "apk";
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{tx("漏洞与安全更新", "Vulnerabilities and security updates")}</CardTitle><CardDescription>{tx("发行版安全公告与已安装软件包版本比对；不做漏洞利用验证", "Distribution security advisories matched against installed package versions; no exploit verification")}</CardDescription></CardHeader>
      <CardContent className="space-y-3 text-sm">
        {report.loading && !data ? <LoadingState className="py-4" /> : data ? <>
          <p className="text-xs text-muted-foreground">{tx("检查时间", "Checked")} {formatTimestamp(report.data?.createdAt)} · {data.note}</p>
          <div className="flex flex-wrap gap-1.5 text-xs">
            <Badge variant="outline">{data.os || "?"}</Badge>
            <Badge variant="outline">{data.packageManager}</Badge>
            <Badge variant="outline">{tx("内核", "Kernel")} {data.kernel}</Badge>
            <Badge variant={advisories.size ? "danger" : "outline"}>{tx("安全公告 {n} 条", "{n} advisories", { n: advisories.size })}</Badge>
            <Badge variant="outline">{tx("可用更新 {n} 个", "{n} updates", { n: data.updates.length })}{securityUpdates ? ` · ${tx("安全 {n}", "security {n}", { n: securityUpdates })}` : ""}</Badge>
            {!data.securityData ? <Badge variant="warning">{tx("软件源无安全公告数据", "No advisory data from the repositories")}</Badge> : null}
          </div>
          {data.warnings.map((warning) => <p key={warning} className="text-xs text-warning">{warning}</p>)}
          {data.findings.length ? <ul className="space-y-1 text-xs">{data.findings.map((item) => <li key={item.key} className="rounded-lg border p-2"><Badge variant={severityVariant(item.severity)}>{severityLabel(item.severity)}</Badge> <Badge variant="outline">{methodLabel(item.method)}</Badge> {item.title}<span className="block text-muted-foreground">{item.detail}</span></li>)}</ul> : null}
          {advisories.size ? (
            <details className="text-xs" open={advisories.size <= 8}>
              <summary className="cursor-pointer text-primary">{tx("安全公告（{n}）· 检测方式：{m}", "Advisories ({n}) · detected by: {m}", { n: advisories.size, m: methodLabel("advisory") })}</summary>
              <div className="mt-1 max-h-56 space-y-1 overflow-y-auto">
                {[...advisories.entries()].map(([id, item]) => <div key={id} className="flex flex-wrap items-baseline gap-2"><Badge variant={severityVariant(item.severity)}>{severityLabel(item.severity)}</Badge><span className="font-mono">{id}</span><span className="min-w-0 flex-1 break-all text-muted-foreground">{item.packages.join(", ")}</span></div>)}
              </div>
            </details>
          ) : data.securityData && !securityUpdates ? <p className="text-xs text-success">{tx("没有适用于本机的安全公告。", "No advisories apply to this host.")}</p> : null}
          {data.updates.length ? <details className="text-xs"><summary className="cursor-pointer text-primary">{tx("可用更新（{n}）", "Available updates ({n})", { n: data.updates.length })}</summary><div className="mt-1 max-h-48 overflow-y-auto font-mono">{data.updates.slice(0, 300).map((item) => <div key={item.name}>{item.security ? "★ " : ""}{item.name} {item.current ? `${item.current} → ` : ""}{item.available}</div>)}</div></details> : null}
        </> : report.error ? <p role="alert" className="text-destructive">{tx("结果读取失败，请刷新重试", "The result could not be read; refresh to retry")}</p> : <p className="text-muted-foreground">{tx("还没有检查结果。", "No results yet.")}</p>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={onCheck}>{tx("检查漏洞与更新", "Check vulnerabilities")}</Button>
          {canPatch ? <Button size="sm" onClick={onPatch}>{tx("安装安全更新", "Install security updates")}</Button> : null}
        </div>
      </CardContent>
    </Card>
  );
}
