import { CheckCircle2, Loader2, Play, ShieldAlert } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";

export interface WindowsFinding { code: string; level: "high" | "medium" | "low"; title: string; fix: string }
export interface WindowsReport { os: string; findings: WindowsFinding[]; passed: string[]; checkedAt: string }

const order = { high: 0, medium: 1, low: 2 } as const;

/** Windows baseline check: firewall, Defender, RDP, accounts, policy, updates. */
export function WindowsSecurityCard({ hostId, tick, running, onCheck }: { hostId: string; tick: number; running: boolean; onCheck: () => void }) {
  const { t, tx } = useI18n();
  const report = useV8Query((signal) => v8Api.getSecurityReport(hostId, "windows", { signal }).then((value) => {
    const item = (value || {}) as unknown as { report?: WindowsReport | null; createdAt?: string };
    return { report: item.report || null, createdAt: String(item.createdAt || "") };
  }), [hostId, tick], { passSignal: true, dedupKey: `security-windows:${hostId}:${tick}` });
  const data = report.data?.report;
  const findings = [...(data?.findings || [])].sort((a, b) => order[a.level] - order[b.level]);
  const high = findings.filter((item) => item.level === "high").length;
  return (
    <Card>
      <CardHeader className="pb-3">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <CardTitle className="text-base">{tx("Windows 安全检查", "Windows security check")}</CardTitle>
            <CardDescription>{tx("检查防火墙、杀毒防护、远程桌面、账户与密码策略、系统更新、SMBv1、UAC 和对外开放的端口。只读取，不改动系统。", "Checks the firewall, antivirus, Remote Desktop, accounts and password policy, updates, SMBv1, UAC and exposed ports. Read-only.")}</CardDescription>
          </div>
          <Button size="sm" onClick={onCheck} disabled={running}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{data ? tx("重新检查", "Check again") : tx("开始检查", "Run check")}</Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {report.error ? <p className="text-sm text-destructive">{errorMessage(report.error, t)}</p>
          : report.loading && !data ? <Loader2 className="mx-auto my-6 h-5 w-5 animate-spin" />
          : !data ? <p className="rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground">{tx("还没有检查过这台 Windows 主机，点「开始检查」，大约 10～30 秒。", "Not checked yet. Run the check; it takes about 10–30 seconds.")}</p>
          : <>
            <div className="flex flex-wrap items-center gap-2 text-sm">
              {findings.length ? <Badge variant={high ? "danger" : "warning"}><ShieldAlert className="h-3.5 w-3.5" />{tx("{n} 个问题", "{n} problems", { n: findings.length })}{high ? tx("（高危 {h}）", " ({h} high)", { h: high }) : ""}</Badge> : <Badge variant="success"><CheckCircle2 className="h-3.5 w-3.5" />{tx("全部通过", "All passed")}</Badge>}
              <span className="text-xs text-muted-foreground">{data.os} · {tx("检查于 {time}", "checked {time}", { time: formatTimestamp(data.checkedAt || report.data?.createdAt) })}</span>
            </div>
            {findings.length > 0 && <div className="divide-y rounded-lg border">
              {findings.map((item) => (
                <div key={item.code} className="space-y-1 px-3 py-2.5 text-sm">
                  <p className="flex items-start gap-2 font-medium"><Badge variant={item.level === "high" ? "danger" : item.level === "medium" ? "warning" : "secondary"}>{item.level === "high" ? tx("高危", "High") : item.level === "medium" ? tx("中危", "Medium") : tx("提示", "Low")}</Badge><span>{item.title}</span></p>
                  <p className="text-xs text-muted-foreground">{tx("处理：", "Fix: ")}{item.fix}</p>
                </div>
              ))}
            </div>}
            {data.passed.length > 0 && <details className="text-sm"><summary className="cursor-pointer text-muted-foreground">{tx("已通过 {n} 项", "{n} passed", { n: data.passed.length })}</summary><ul className="mt-2 space-y-1 text-xs text-muted-foreground">{data.passed.map((item) => <li key={item} className="flex items-center gap-1.5"><CheckCircle2 className="h-3.5 w-3.5 text-success" />{item}</li>)}</ul></details>}
          </>}
      </CardContent>
    </Card>
  );
}
