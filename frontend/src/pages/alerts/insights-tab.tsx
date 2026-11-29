// Insights: unusual hosts and their outlook.
import { EmptyState } from "@/components/ui/states";
import { useState } from "react";
import { Sparkles } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { askAI } from "@/lib/ask-ai";
import { HostLink } from "@/components/host-link";
import { ErrorNotice } from "@/components/error-notice";
import { type Tx } from "@/pages/alerts/shared";
import { LogClusters } from "@/pages/alerts/events-tab";

type HostInsight = {
  hostId: string;
  disk?: { usage: number; perDay: number; daysLeft: number; basedOnDays: number };
  anomalies: Array<{ metric: string; value: number; baseline: number; spread: number; hourBaseline?: number }>;
  checkedAt: string;
};

// InsightsTab: the last disk forecast (a line fitted to three days of usage)
// and the metrics far above each host's own normal over the past week.
export function InsightsTab({ tx, refresh, hostName }: { tx: Tx; refresh: number; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const result = useV8Query<{ items: HostInsight[] }>((signal) => v8Api.call("GET", "/api/v8/alert-center/insights", undefined, { signal }), [refresh], { passSignal: true, dedupKey: "alert-center-insights" });
  const items = [...(result.data?.items || [])].sort((a, b) => outlook(a) - outlook(b));
  const [logsFor, setLogsFor] = useState("");
  const metricName = (metric: string) => metric === "cpu" ? "CPU" : metric === "memory" ? tx("内存", "Memory") : tx("负载", "Load");
  return (
    <Card>
      <CardHeader>
        <CardTitle>{tx("趋势与异常", "Trends & anomalies")}</CardTitle>
        <CardDescription>{tx("每 30 分钟按监控历史分析一次：磁盘按最近 3 天的增长速度预测写满时间（7 天内告警，2 天内严重）；CPU、内存、负载与该主机过去 7 天的平常水平比较，也和每天同一时段比较（夜间备份这类定时高峰不算异常），明显偏高时告警。数据不足一天的主机暂不预测。", "Analysed from the monitoring history every 30 minutes: the disk is projected from the last 3 days of growth (warning within 7 days, critical within 2); CPU, memory and load are compared with the host's own normal over the past 7 days and at the same hour of the day (so a nightly backup's peak is not an anomaly). Hosts with less than a day of history are not projected yet.")}</CardDescription>
      </CardHeader>
      <CardContent>
        {result.error && <div className="mb-3"><ErrorNotice error={result.error} onRetry={result.reload} compact /></div>}
        {!result.loading && !result.error && items.length === 0 && <EmptyState title={tx("还没有分析结果：面板启动约 2 分钟后第一次分析，需要已开启监控历史。", "No results yet: the first analysis runs about 2 minutes after the panel starts and needs monitoring history.")} className="py-6" />}
        <div className="divide-y">
          {items.map((item) => (
            <div key={item.hostId} className="flex flex-col gap-1.5 py-3 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
              <div className="min-w-0">
                <p className="truncate font-medium"><HostLink hostId={item.hostId} name={hostName(item.hostId)} /></p>
                <p className="text-xs text-muted-foreground">
                  {item.disk
                    ? tx("磁盘 {u}%，每天 {d} 个百分点（{n} 天数据）", "Disk {u}%, {d} points a day ({n} days of data)", { u: item.disk.usage.toFixed(1), d: (item.disk.perDay >= 0 ? "+" : "") + item.disk.perDay.toFixed(2), n: item.disk.basedOnDays.toFixed(1) })
                    : tx("磁盘历史不足，暂不预测", "Not enough disk history yet")}
                  {" · "}{tx("分析于", "checked")} {formatTimestamp(item.checkedAt)}
                </p>
                {item.anomalies.map((anomaly) => (
                  <p key={anomaly.metric} className="text-xs text-amber-600 dark:text-amber-400">{tx("{m} 最近一小时 {v}，平常约 {b}（±{s}）", "{m} last hour {v}, normally about {b} (±{s})", { m: metricName(anomaly.metric), v: anomaly.value.toFixed(1), b: anomaly.baseline.toFixed(1), s: anomaly.spread.toFixed(1) })}{anomaly.hourBaseline !== undefined ? tx("，每天这个时段平常约 {h}", "; about {h} at this hour of the day", { h: anomaly.hourBaseline.toFixed(1) }) : ""}</p>
                ))}
              </div>
              <div className="flex shrink-0 flex-wrap gap-1.5">
                {item.disk && item.disk.daysLeft > 0
                  ? <Badge variant={item.disk.daysLeft <= 2 ? "danger" : item.disk.daysLeft <= 7 ? "warning" : "secondary"}>{tx("约 {d} 天写满", "Full in ~{d} days", { d: item.disk.daysLeft >= 100 ? Math.round(item.disk.daysLeft) : item.disk.daysLeft.toFixed(1) })}</Badge>
                  : item.disk && <Badge variant="success">{tx("磁盘未增长", "Disk not growing")}</Badge>}
                {item.anomalies.length > 0 ? <Badge variant="warning">{tx("{n} 项异常", "{n} anomalies", { n: item.anomalies.length })}</Badge> : <Badge variant="secondary">{tx("指标正常", "Metrics normal")}</Badge>}
                {(item.anomalies.length > 0 || (item.disk && item.disk.daysLeft > 0 && item.disk.daysLeft <= 30)) && <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={() => askAI({ hostId: item.hostId, prompt: tx("请解释主机 {h} 的这些趋势和异常：是什么造成的、有没有风险、要不要处理、怎么处理。先用只读工具查证据。", "Explain these trends and anomalies on {h}: what causes them, whether they are a risk, and whether and how to deal with them. Gather evidence with read-only tools first.", { h: hostName(item.hostId) }) + "\n```\n" + [item.disk ? `disk ${item.disk.usage.toFixed(1)}% ${item.disk.perDay.toFixed(2)}/day, full in ${item.disk.daysLeft.toFixed(1)} days` : "", ...item.anomalies.map((anomaly) => `${anomaly.metric} last hour ${anomaly.value.toFixed(1)}, normally ${anomaly.baseline.toFixed(1)} ±${anomaly.spread.toFixed(1)}`)].filter(Boolean).join("\n") + "\n```" })}><Sparkles className="h-3 w-3" />{tx("解释", "Explain")}</Button>}
                <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={() => setLogsFor(logsFor === item.hostId ? "" : item.hostId)}>{tx("错误日志聚类", "Error log groups")}</Button>
              </div>
              {logsFor === item.hostId && <div className="sm:basis-full"><LogClusters hostId={item.hostId} tx={tx} hostName={hostName} /></div>}
            </div>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}

// outlook orders the hosts most urgent first.
function outlook(item: HostInsight) {
  const days = item.disk && item.disk.daysLeft > 0 ? item.disk.daysLeft : 10000;
  return days - item.anomalies.length * 5000;
}
