import { LoadingState } from "@/components/ui/states";
import { ErrorNotice } from "@/components/error-notice";
import { CheckCircle2, Loader2, Play, ShieldAlert, Wrench } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n, listSep } from "@/i18n";

export interface WindowsFinding { code: string; level: "high" | "medium" | "low"; title: string; fix: string; auto?: boolean }
export interface WindowsReport { os: string; findings: WindowsFinding[]; passed: string[]; unknown?: string[]; checkedAt: string }

const order = { high: 0, medium: 1, low: 2 } as const;

/** Windows check: settings baseline, attacks (failed sign-ins), Defender
 * threats and persistence; the panel fixes what it can with one click. */
export function WindowsSecurityCard({ hostId, tick, running, onCheck, onFix }: { hostId: string; tick: number; running: boolean; onCheck: () => void; onFix?: (code: string) => void }) {
  const { t, tx } = useI18n();
  const report = useV8Query((signal) => v8Api.getSecurityReport(hostId, "windows", { signal }).then((value) => {
    const item = (value || {}) as unknown as { report?: WindowsReport | null; createdAt?: string };
    return { report: item.report || null, createdAt: String(item.createdAt || "") };
  }), [hostId, tick], { passSignal: true, dedupKey: `security-windows:${hostId}:${tick}` });
  const data = report.data?.report;
  const unknown = data?.unknown ?? (data ? [tx("旧报告未包含覆盖信息，请重新检查", "This older report has no coverage details; run a new check")] : []);
  const findings = [...(data?.findings || [])].sort((a, b) => order[a.level] - order[b.level]);
  const high = findings.filter((item) => item.level === "high").length;
  const fixable = findings.filter((item) => item.auto && item.code !== "firewall").length;
  return (
    <Card>
      <CardHeader className="pb-3">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <CardTitle className="text-base">{tx("Windows 安全检查", "Windows security check")}</CardTitle>
            <CardDescription>{tx("检查防火墙、杀毒与病毒记录、登录爆破、远程桌面、账户与密码策略、新建账户、系统更新、可疑自启动 / 计划任务 / 进程、共享目录和对外端口。检查只读取；标有「一键修复」的问题可由面板处理。", "Checks the firewall, antivirus and detections, sign-in brute force, Remote Desktop, accounts and policy, new accounts, updates, suspicious autoruns / tasks / processes, shares and exposed ports. The check only reads; problems marked Fix can be fixed by the panel.")}</CardDescription>
          </div>
          <Button size="sm" onClick={onCheck} disabled={running}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{data ? tx("重新检查", "Check again") : tx("开始检查", "Run check")}</Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {report.error ? <ErrorNotice error={report.error} onRetry={report.reload} compact />
          : report.loading && !data ? <LoadingState className="py-6" />
          : !data ? <p className="rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground">{tx("还没有检查过这台 Windows 主机，点「开始检查」，大约 10～30 秒。", "Not checked yet. Run the check; it takes about 10–30 seconds.")}</p>
          : <>
            <div className="flex flex-wrap items-center gap-2 text-sm">
              {findings.length ? <Badge variant={high ? "danger" : "warning"}><ShieldAlert className="h-3.5 w-3.5" />{tx("{n} 个问题", "{n} problems", { n: findings.length })}{high ? tx("（高危 {h}）", " ({h} high)", { h: high }) : ""}</Badge> : unknown.length ? <Badge variant="warning">{tx("检查不完整", "Incomplete check")}</Badge> : <Badge variant="success"><CheckCircle2 className="h-3.5 w-3.5" />{tx("全部通过", "All passed")}</Badge>}
              <span className="text-xs text-muted-foreground">{data.os} · {tx("检查于 {time}", "checked {time}", { time: formatTimestamp(data.checkedAt || report.data?.createdAt) })}</span>
              {onFix && fixable > 1 && <Button size="sm" variant="outline" className="ml-auto" disabled={running} onClick={() => onFix("all")}><Wrench className="h-3.5 w-3.5" />{tx("全部一键修复（{n} 项）", "Fix all ({n})", { n: fixable })}</Button>}
            </div>
            {unknown.length > 0 && <p className="rounded-lg border p-3 text-sm text-muted-foreground">{tx("未能验证：{items}", "Not verified: {items}", { items: unknown.join(listSep()) })}</p>}
            {findings.length > 0 && <div className="divide-y rounded-lg border">
              {findings.map((item) => (
                <div key={item.code} className="space-y-1 px-3 py-2.5 text-sm">
                  <p className="flex items-start gap-2 font-medium"><Badge variant={item.level === "high" ? "danger" : item.level === "medium" ? "warning" : "secondary"}>{item.level === "high" ? tx("高危", "High") : item.level === "medium" ? tx("中危", "Medium") : tx("提示", "Low")}</Badge><span>{item.title}</span></p>
                  <div className="flex flex-wrap items-start gap-2">
                    <p className="min-w-0 flex-1 text-xs text-muted-foreground">{tx("处理：", "Fix: ")}{item.fix}</p>
                    {onFix && item.auto && <Button size="sm" variant="outline" className="h-7 shrink-0 text-xs" disabled={running} onClick={() => onFix(item.code)}><Wrench className="h-3.5 w-3.5" />{tx("一键修复", "Fix")}</Button>}
                  </div>
                </div>
              ))}
            </div>}
            {data.passed.length > 0 && <details className="text-sm"><summary className="cursor-pointer text-muted-foreground">{tx("已通过 {n} 项", "{n} passed", { n: data.passed.length })}</summary><ul className="mt-2 space-y-1 text-xs text-muted-foreground">{data.passed.map((item) => <li key={item} className="flex items-center gap-1.5"><CheckCircle2 className="h-3.5 w-3.5 text-success" />{item}</li>)}</ul></details>}
          </>}
      </CardContent>
    </Card>
  );
}
