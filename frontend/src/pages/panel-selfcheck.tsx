import { useState } from "react";
import { Download, Loader2, Stethoscope } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8PanelSelfCheck, V8PanelSelfCheckItem, V8PanelSelfCheckReport } from "@/api/generated/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { ErrorNotice } from "@/components/error-notice";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { Checkbox } from "@/components/ui/checkbox";

type Tx = (zh: string, en: string, values?: Record<string, string>) => string;

/** The name of a check, for the list. */
export function selfCheckLabel(name: string, tx: Tx) {
  if (name.startsWith("disk:")) {
    const which = name.slice(5);
    return which === "data" ? tx("磁盘（面板数据）", "Disk (panel data)") : which === "backups" ? tx("磁盘（备份）", "Disk (backups)") : tx("磁盘（{name}）", "Disk ({name})", { name: which });
  }
  return ({ database: tx("数据库", "Database"), prometheus: "Prometheus", memory: tx("内存", "Memory"), agents: tx("Agent 连接", "Agent connections"), certificate: tx("面板证书", "Panel certificate"), process: tx("面板进程", "Panel process") } as Record<string, string>)[name] || name;
}

/** What to do about a check that did not pass. */
export function selfCheckAdvice(item: V8PanelSelfCheckItem, tx: Tx) {
  if (item.status === "healthy") return "";
  const name = item.name.startsWith("disk:") ? "disk" : item.name;
  const advice: Record<string, string> = {
    database: tx("确认 PostgreSQL 正在运行，面板能连上它；响应慢时看面板主机的负载和磁盘。", "Check that PostgreSQL is running and reachable; if it is slow, look at the panel host's load and disk."),
    prometheus: tx("在面板主机上检查 Prometheus 服务；部分目标不在线时，检查对应主机的 Agent。", "Check the Prometheus service on the panel host; if some targets are down, check those hosts' Agents."),
    disk: tx("清理旧备份或日志，或扩容磁盘；空间耗尽后备份和日志都会失败。", "Remove old backups or logs, or grow the disk; backups and logs fail once it is full."),
    memory: tx("面板主机内存紧张，关掉不需要的服务或加内存。", "Memory is tight on the panel host; stop services it does not need or add memory."),
    agents: tx("打开离线主机的「Agent 诊断」查看原因；全部离线时，从主机上检查面板地址和端口。", "Open the offline host's Agent diagnosis; if every Agent is offline, check the panel address and port from a host."),
    certificate: tx("尽快续期或更换面板证书（设置 → 面板 HTTPS）。", "Renew or replace the panel certificate soon (Settings, Panel HTTPS)."),
  };
  return advice[name] || item.suggestion || "";
}

export function selfCheckTally(report: V8PanelSelfCheckReport) {
  return report.checks.reduce((sum, item) => ({ ...sum, [item.status]: (sum[item.status] || 0) + 1 }), {} as Record<string, number>);
}

function statusBadge(status: string, tx: Tx) {
  if (status === "healthy") return <Badge variant="success">{tx("正常", "OK")}</Badge>;
  if (status === "warning") return <Badge variant="warning">{tx("注意", "Warning")}</Badge>;
  return <Badge variant="danger">{tx("异常", "Failed")}</Badge>;
}

async function downloadDiagnostics(mask: boolean) {
  const response = await fetch(`/api/v8/settings/panel-diagnostics?mask=${mask ? "1" : "0"}`, { credentials: "include" });
  if (!response.ok) {
    let message = `HTTP ${response.status}`;
    try { message = (await response.json()).message || message; } catch { /* not JSON */ }
    throw new Error(message);
  }
  const disposition = response.headers.get("Content-Disposition") || "";
  const name = /filename="([^"]+)"/.exec(disposition)?.[1] || "panel-diagnostics.zip";
  const url = URL.createObjectURL(await response.blob());
  const anchor = Object.assign(document.createElement("a"), { href: url, download: name });
  anchor.click();
  URL.revokeObjectURL(url);
}

export function PanelSelfCheckCard() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [report, setReport] = useState<V8PanelSelfCheckReport>();
  const [running, setRunning] = useState(false);
  const [error, setError] = useState<unknown>();
  const [mask, setMask] = useState(true);
  const [downloading, setDownloading] = useState(false);

  async function run() {
    setRunning(true);
    setError(undefined);
    try {
      const response = await v8Api.call<V8PanelSelfCheck>("GET", "/api/v8/settings/panel-self-check");
      setReport(response.report);
    } catch (cause) {
      setError(cause);
    } finally {
      setRunning(false);
    }
  }

  async function download() {
    setDownloading(true);
    try {
      await downloadDiagnostics(mask);
      toast(tx("诊断包已下载", "Diagnostics bundle downloaded"), mask ? tx("公网 IP 和邮箱名已隐藏", "Public IPs and e-mail names are hidden") : tx("包含完整地址", "Addresses are included"));
    } catch (cause) {
      toast(tx("诊断包下载失败", "Could not download the bundle"), cause instanceof Error ? cause.message : String(cause));
    } finally {
      setDownloading(false);
    }
  }

  const tally = report ? selfCheckTally(report) : {};
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Stethoscope className="h-4 w-4" />{tx("面板自检与诊断包", "Panel self-check and diagnostics")}</CardTitle>
        <CardDescription>{tx("检查面板自身：数据库、Prometheus、磁盘、内存、Agent 连接和证书，只读不改。诊断包含自检结果、面板最近日志、主机与 Agent 状态、版本和最近失败的任务，密码、Token、密钥会被替换成 ***，可以放心发给帮你排查的人。", "Checks the panel itself, read-only: database, Prometheus, disks, memory, Agent connections and certificate. The diagnostics bundle holds the self-check, the panel's recent log, hosts and Agents, releases and recent failed tasks, with passwords, tokens and keys replaced by ***, so it is safe to send to whoever helps you.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" onClick={() => void run()} disabled={running}>{running ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Stethoscope className="h-3.5 w-3.5" />}{report ? tx("重新自检", "Check again") : tx("立即自检", "Run self-check")}</Button>
          <Button size="sm" variant="outline" onClick={() => void download()} disabled={downloading}>{downloading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}{tx("下载诊断包", "Download diagnostics")}</Button>
          <label className="flex items-center gap-1.5 text-xs text-muted-foreground"><Checkbox checked={mask} onChange={(event) => setMask(event.target.checked)} />{tx("隐藏公网 IP 和邮箱名", "Hide public IPs and e-mail names")}</label>
        </div>
        {error ? <ErrorNotice error={error} onRetry={() => void run()} compact /> : null}
        {report ? <>
          <p className={report.overall === "failed" ? "text-destructive" : report.overall === "warning" ? "text-amber-600 dark:text-amber-400" : ""}>
            {report.overall === "healthy" ? tx("全部正常", "All checks passed") : report.overall === "warning" ? tx("有需要注意的项", "Some checks need attention") : tx("有异常项", "Some checks failed")}
            {" · "}{tx("{ok} 正常 / {warn} 注意 / {fail} 异常", "{ok} OK / {warn} warnings / {fail} failed", { ok: String(tally.healthy || 0), warn: String(tally.warning || 0), fail: String(tally.failed || 0) })}
            {" · "}{report.version}{" · "}{formatTimestamp(report.checkedAt)}
          </p>
          <ul className="divide-y rounded-md border">
            {report.checks.map((item) => {
              const advice = selfCheckAdvice(item, tx);
              return <li key={item.name} className="flex flex-col gap-1 px-3 py-2 sm:flex-row sm:items-start sm:gap-3">
                <span className="flex w-44 shrink-0 items-center gap-2">{statusBadge(item.status, tx)}<span className="font-medium">{selfCheckLabel(item.name, tx)}</span></span>
                <span className="min-w-0 flex-1">
                  <span className="break-words text-muted-foreground">{item.detail}</span>
                  {advice ? <span className="mt-0.5 block text-xs">{advice}</span> : null}
                </span>
              </li>;
            })}
          </ul>
        </> : null}
      </CardContent>
    </Card>
  );
}
