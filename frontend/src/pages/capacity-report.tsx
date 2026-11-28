import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ErrorNotice } from "@/components/error-notice";
import { useMemo } from "react";
import { Download, Gauge, Loader2 } from "lucide-react";

import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { AskAIButton } from "@/components/ask-ai-button";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { clip } from "@/lib/ask-ai";
import { useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";

type Capacity = { needDays?: number; readFailed?: boolean; hostId: string; name: string; cpuAvg: number; cpuPeak: number; memoryAvg: number; memoryPeak: number; disk: number; diskPerMonth: number; diskFullDays?: number; days: number; verdict: "grow" | "spare" | "ok" | "nodata"; reasons: string[] };

/** CapacityReport: the last 30 days of every host — which ones need more room and which have plenty to spare. */
export function CapacityReport({ refresh, onNavigate }: { refresh: number; onNavigate: (path: string) => void }) {
  const { tx, t } = useI18n();
  const result = useV8Query<{ items?: Capacity[] }>((signal) => v8Api.call("GET", "/api/v8/alert-center/capacity", undefined, { signal }), [refresh], { passSignal: true, staleWhileRevalidate: true, dedupKey: "alert-center-capacity" });
  const all = useMemo(() => result.data?.items || [], [result.data]);
  const items = useMemo(() => all.filter((item) => item.verdict !== "nodata"), [all]);
  const noData = useMemo(() => all.filter((item) => item.verdict === "nodata"), [all]);
  const longest = Math.max(0, ...items.map((item) => item.days));
  const grow = items.filter((item) => item.verdict === "grow").length;
  const spare = items.filter((item) => item.verdict === "spare").length;
  const reasonText = (reason: string) => ({ disk: tx("磁盘", "disk"), memory: tx("内存", "memory"), cpu: "CPU", idle: tx("长期空闲", "mostly idle") } as Record<string, string>)[reason] || reason;
  const verdictBadge = (item: Capacity) => item.verdict === "grow"
    ? <Badge variant="warning">{tx("建议扩容：{r}", "Needs more: {r}", { r: item.reasons.map(reasonText).join(listSep()) })}</Badge>
    : item.verdict === "spare" ? <Badge variant="secondary">{tx("资源富余", "Plenty to spare")}</Badge>
    : <Badge variant="success">{tx("合适", "About right")}</Badge>;
  const diskText = (item: Capacity) => item.diskFullDays ? tx("约 {d} 天写满", "full in ~{d} days", { d: Math.round(item.diskFullDays) }) : item.diskPerMonth > 0 ? tx("每月 +{p}", "+{p} a month", { p: item.diskPerMonth.toFixed(1) }) : tx("未增长", "not growing");
  const prompt = () => clip(tx("这是所有主机过去 30 天的容量数据（CPU/内存为百分比的平均与峰值，磁盘为当前使用率与每月增长）。请写一份简短的容量月报：哪些主机需要扩容、扩什么、多急；哪些主机资源富余可以缩容或合并；整体趋势和下个月要注意什么。\n\n{rows}", "Here are 30 days of capacity data for every host (CPU and memory: average and peak percent; disk: usage now and growth a month). Write a short monthly capacity report: which hosts need more, of what and how urgently; which have plenty to spare and could be downsized or merged; the overall trend and what to watch next month.\n\n{rows}", {
    rows: items.map((item) => `${item.name}: CPU avg ${item.cpuAvg}% peak ${item.cpuPeak}%, memory avg ${item.memoryAvg}% peak ${item.memoryPeak}%, disk ${item.disk}% (+${item.diskPerMonth}/month${item.diskFullDays ? `, full in ${Math.round(item.diskFullDays)} days` : ""}), ${item.days} days of data, verdict ${item.verdict}`).join("\n"),
  }), 6000);
  function download() {
    const header = ["host", "cpu_avg", "cpu_peak", "memory_avg", "memory_peak", "disk", "disk_per_month", "disk_full_days", "days", "verdict", "reasons"];
    const lines = [header.join(","), ...items.map((item) => [item.name, item.cpuAvg, item.cpuPeak, item.memoryAvg, item.memoryPeak, item.disk, item.diskPerMonth, item.diskFullDays || "", item.days, item.verdict, item.reasons.join(" ")].map((value) => `"${String(value).replace(/"/g, '""')}"`).join(","))];
    const url = URL.createObjectURL(new Blob(["﻿" + lines.join("\n")], { type: "text/csv;charset=utf-8" }));
    const link = document.createElement("a");
    link.href = url;
    link.download = `capacity-${new Date().toISOString().slice(0, 7)}.csv`;
    link.click();
    URL.revokeObjectURL(url);
  }
  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-start gap-2">
          <div className="min-w-0 flex-1">
            <CardTitle className="flex items-center gap-2"><Gauge className="h-4 w-4 text-primary" />{tx("容量月报", "Monthly capacity")}{grow > 0 && <Badge variant="warning">{tx("{n} 台建议扩容", "{n} need more", { n: grow })}</Badge>}{spare > 0 && <Badge variant="secondary">{tx("{n} 台富余", "{n} spare", { n: spare })}</Badge>}</CardTitle>
            <CardDescription>{tx("按最多过去 30 天的监控历史（目前最长 {d} 天，每台的天数见主机名下方），每 6 小时更新。每月 1 日的简报会附上结论。", "From up to the last 30 days of monitoring (currently {d} days at most; each host shows its own), updated every 6 hours. The brief on the 1st of each month carries the verdict.", { d: Math.round(longest) })}</CardDescription>
          </div>
          {items.length > 0 && <div className="flex gap-2">
            <Button size="sm" variant="ghost" onClick={download}><Download className="h-4 w-4" />CSV</Button>
            <AskAIButton label={tx("让 AI 写月报", "Ask AI for a report")} prompt={prompt} />
          </div>}
        </div>
      </CardHeader>
      <CardContent>
        {result.loading && !result.data ? <div className="flex justify-center py-6"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div>
          : result.error ? <ErrorNotice error={result.error} onRetry={result.reload} compact />
          : all.length === 0 ? <p className="py-6 text-center text-sm text-muted-foreground">{tx("还没有主机。", "No hosts yet.")}</p>
          : items.length === 0 ? null
          : (
            <div className="overflow-x-auto">
              <Table className="min-w-[640px]">
                <TableHeader>
                  <TableRow><TableHead>{tx("主机", "Host")}</TableHead><TableHead>{tx("CPU 平均 / 峰值", "CPU avg / peak")}</TableHead><TableHead>{tx("内存 平均 / 峰值", "Memory avg / peak")}</TableHead><TableHead>{tx("磁盘", "Disk")}</TableHead><TableHead>{tx("结论", "Verdict")}</TableHead></TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((item) => (
                    <TableRow key={item.hostId}>
                      <TableCell><PlainButton type="button" className="text-left hover:text-primary hover:underline" onClick={() => onNavigate(`/hosts/${encodeURIComponent(item.hostId)}`)}>{item.name}</PlainButton><p className="text-micro text-muted-foreground">{tx("{n} 天数据", "{n} days of data", { n: Math.round(item.days) })}</p></TableCell>
                      <TableCell><Usage avg={item.cpuAvg} peak={item.cpuPeak} /></TableCell>
                      <TableCell><Usage avg={item.memoryAvg} peak={item.memoryPeak} /></TableCell>
                      <TableCell className="num text-xs"><span className={cn(item.disk >= 90 && "text-destructive")}>{item.disk.toFixed(0)}%</span> <span className="text-muted-foreground">· {diskText(item)}</span></TableCell>
                      <TableCell>{verdictBadge(item)}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        {noData.length > 0 && <ul className={cn("space-y-1 text-xs text-muted-foreground", items.length > 0 && "mt-3 border-t pt-3")}>
          {noData.map((item) => <li key={item.hostId}><span className="font-medium text-foreground">{item.name}</span>{"："}{item.readFailed ? tx("监控历史读取失败，暂时无法评估", "its monitoring history could not be read") : tx("数据不足，还需约 {n} 天", "not enough data yet, about {n} more days", { n: Math.ceil(item.needDays || 1) })}</li>)}
        </ul>}
      </CardContent>
    </Card>
  );
}

function Usage({ avg, peak }: { avg: number; peak: number }) {
  return (
    <span className="flex items-center gap-2 text-xs">
      <span className="relative h-1.5 w-20 overflow-hidden rounded-full bg-muted">
        <span className="absolute inset-y-0 left-0 rounded-full bg-primary/25" style={{ width: `${Math.min(100, peak)}%` }} />
        <span className={cn("absolute inset-y-0 left-0 rounded-full", avg >= 70 ? "bg-warning" : "bg-primary/70")} style={{ width: `${Math.min(100, avg)}%` }} />
      </span>
      <span className="num text-muted-foreground">{avg.toFixed(0)} / {peak.toFixed(0)}%</span>
    </span>
  );
}
