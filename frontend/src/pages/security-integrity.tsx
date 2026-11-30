import { LoadingState } from "@/components/ui/states";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import { useMethodLabel, useSeverityLabel } from "@/pages/security-vuln";

type JsonRecord = Record<string, unknown>;

interface IntegrityReport { reinstalled?: boolean;
  snapshot: { files: Record<string, string>; modified: string[]; services: string[]; cron: Array<{ source: string; line: string }>; rcLocal: Array<{ source: string; line: string }>; preload: string[]; processes: Array<{ pid: string; user?: string; exe: string; command?: string; reason: string }> };
  baselineAt?: string; baselineCreated: boolean; note: string;
  changes: Array<{ kind: string; change: string; item: string }>;
  packageUpdated: string[];
  findings: Array<{ key: string; severity: string; method: string; title: string; detail: string }>;
}

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

const severityVariant = (value: string): "danger" | "warning" | "outline" => value === "critical" || value === "high" ? "danger" : value === "medium" ? "warning" : "outline";

/** File integrity, startup items, scheduled tasks and suspicious processes for one host. */
export function IntegrityCard({ hostId, tick, onCheck, onAccept }: { hostId: string; tick: number; onCheck: () => void; onAccept: () => void }) {
  const { tx } = useI18n();
  const methodLabel = useMethodLabel();
  const severityLabel = useSeverityLabel();
  const report = useV8Query((signal) => v8Api.getSecurityReport(hostId, "integrity", { signal }).then((value) => { const item = record(value); return { report: item.report as IntegrityReport | null, createdAt: String(item.createdAt || "") }; }), [hostId], { passSignal: true, refresh: tick, dedupKey: `security-integrity:${hostId}` });
  const data = report.data?.report;
  const changeLabel = (change: string) => ({ added: tx("新增", "Added"), removed: tx("移除", "Removed"), changed: tx("变化", "Changed") } as Record<string, string>)[change] || change;
  const kindLabel = (kind: string) => ({ file: tx("文件", "File"), service: tx("自启服务", "Service"), cron: tx("定时任务", "Cron"), rc: "rc.local" } as Record<string, string>)[kind] || kind;
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{tx("文件完整性与进程", "File integrity and processes")}</CardTitle><CardDescription>{tx("关键文件、系统命令、自启服务、计划任务与可疑进程，和已确认的基线比对", "Key files, system commands, startup services, scheduled tasks and suspicious processes compared with an accepted baseline")}</CardDescription></CardHeader>
      <CardContent className="space-y-3 text-sm">
        {report.loading && !data ? <LoadingState className="py-4" /> : data ? <>
          <p className="text-xs text-muted-foreground">{tx("采集时间", "Collected")} {formatTimestamp(report.data?.createdAt)} · {tx("基线", "Baseline")} {formatTimestamp(data.baselineAt)} · {data.note}</p>
          <div className="flex flex-wrap gap-1.5 text-xs">
            <Badge variant="outline">{tx("文件 {n}", "{n} files", { n: Object.keys(data.snapshot.files).length })}</Badge>
            <Badge variant="outline">{tx("自启服务 {n}", "{n} services", { n: data.snapshot.services.length })}</Badge>
            <Badge variant="outline">{tx("定时任务 {n}", "{n} cron entries", { n: data.snapshot.cron.length })}</Badge>
            <Badge variant={data.changes.length ? "warning" : "outline"}>{data.baselineCreated ? tx("本次建立基线", "Baseline created now") : tx("与基线相比变化 {n}", "{n} changes since baseline", { n: data.changes.length })}</Badge>
            {data.packageUpdated.length ? <Badge variant="outline">{tx("软件包更新 {n}", "{n} updated by packages", { n: data.packageUpdated.length })}</Badge> : null}
          </div>
          {data.findings.length ? <ul className="max-h-72 space-y-1 overflow-y-auto text-xs">{data.findings.map((item) => <li key={item.key} className="rounded-lg border p-2"><Badge variant={severityVariant(item.severity)}>{severityLabel(item.severity)}</Badge> <Badge variant="outline">{methodLabel(item.method)}</Badge> {item.title}<span className="block break-all text-muted-foreground">{item.detail}</span></li>)}</ul> : <p className="text-xs text-success">{tx("与基线一致，未发现可疑进程。", "Matches the baseline; no suspicious processes.")}</p>}
          {data.changes.length ? <details className="text-xs"><summary className="cursor-pointer text-primary">{tx("全部变化（{n}）", "All changes ({n})", { n: data.changes.length })}</summary><div className="mt-1 max-h-48 space-y-0.5 overflow-y-auto font-mono">{data.changes.map((item, index) => <div key={index} className="break-all">[{kindLabel(item.kind)} · {changeLabel(item.change)}] {item.item}</div>)}</div></details> : null}
          {data.snapshot.cron.length ? <details className="text-xs"><summary className="cursor-pointer text-primary">{tx("定时任务（{n}）", "Scheduled tasks ({n})", { n: data.snapshot.cron.length })}</summary><div className="mt-1 max-h-48 space-y-0.5 overflow-y-auto font-mono">{data.snapshot.cron.map((item, index) => <div key={index} className="break-all"><span className="text-muted-foreground">{item.source}</span> {item.line}</div>)}</div></details> : null}
          <details className="text-xs"><summary className="cursor-pointer text-primary">{tx("开机自启服务（{n}）", "Startup services ({n})", { n: data.snapshot.services.length })}</summary><div className="mt-1 max-h-48 overflow-y-auto font-mono">{data.snapshot.services.join("  ")}</div></details>
        </> : report.error ? <p role="alert" className="text-destructive">{tx("结果读取失败，请刷新重试", "The result could not be read; refresh to retry")}</p> : <p className="text-muted-foreground">{tx("还没有检查结果。第一次检查会把当前状态作为基线。", "No results yet. The first check records the current state as the baseline.")}</p>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={onCheck}>{tx("检查完整性与进程", "Check integrity")}</Button>
          {data && (data.changes.length || data.reinstalled) ? <Button size="sm" variant="ghost" onClick={onAccept}>{tx("确认当前状态为基线", "Accept current state as baseline")}</Button> : null}
        </div>
      </CardContent>
    </Card>
  );
}
