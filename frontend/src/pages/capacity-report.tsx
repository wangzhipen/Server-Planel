import { DataTable } from "@/components/data-table";
import { useMemo } from "react";
import { Download, Gauge } from "lucide-react";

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
import "@/i18n/pages/capacity-report";

type Capacity = { needDays?: number; readFailed?: boolean; hostId: string; name: string; cpuAvg: number; cpuPeak: number; memoryAvg: number; memoryPeak: number; disk: number; diskPerMonth: number; diskFullDays?: number; days: number; verdict: "grow" | "spare" | "ok" | "nodata"; reasons: string[] };

/** CapacityReport: the last 30 days of every host — which ones need more room and which have plenty to spare. */
export function CapacityReport({ refresh, onNavigate }: { refresh: number; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const result = useV8Query<{ items?: Capacity[] }>((signal) => v8Api.call("GET", "/api/v8/alert-center/capacity", undefined, { signal }), [refresh], { passSignal: true, staleWhileRevalidate: true, dedupKey: "alert-center-capacity" });
  const all = useMemo(() => result.data?.items || [], [result.data]);
  const items = useMemo(() => all.filter((item) => item.verdict !== "nodata"), [all]);
  const noData = useMemo(() => all.filter((item) => item.verdict === "nodata"), [all]);
  const longest = Math.max(0, ...items.map((item) => item.days));
  const grow = items.filter((item) => item.verdict === "grow").length;
  const spare = items.filter((item) => item.verdict === "spare").length;
  const reasonText = (reason: string) => ({ disk: t("capacityReport.disk"), memory: t("capacityReport.memory"), cpu: "CPU", idle: t("capacityReport.mostlyIdle") } as Record<string, string>)[reason] || reason;
  const verdictBadge = (item: Capacity) => item.verdict === "grow"
    ? <Badge variant="warning">{t("capacityReport.needsMore", { r: item.reasons.map(reasonText).join(listSep()) })}</Badge>
    : item.verdict === "spare" ? <Badge variant="secondary">{t("capacityReport.plentyToSpare")}</Badge>
    : <Badge variant="success">{t("capacityReport.aboutRight")}</Badge>;
  const diskText = (item: Capacity) => item.diskFullDays ? t("capacityReport.fullInDays", { d: Math.round(item.diskFullDays) }) : item.diskPerMonth > 0 ? t("capacityReport.aMonth", { p: item.diskPerMonth.toFixed(1) }) : t("capacityReport.notGrowing");
  const prompt = () => clip(t("capacityReport.hereAre30Days", {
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
            <CardTitle className="flex items-center gap-2"><Gauge className="h-4 w-4 text-primary" />{t("capacityReport.monthlyCapacity")}{grow > 0 && <Badge variant="warning">{t("capacityReport.needMore", { n: grow })}</Badge>}{spare > 0 && <Badge variant="secondary">{t("capacityReport.spare", { n: spare })}</Badge>}</CardTitle>
            <CardDescription>{t("capacityReport.fromUpToThe", { d: Math.round(longest) })}</CardDescription>
          </div>
          {items.length > 0 && <div className="flex gap-2">
            <Button size="sm" variant="ghost" onClick={download}><Download className="h-4 w-4" />CSV</Button>
            <AskAIButton label={t("capacityReport.askAiForA")} prompt={prompt} />
          </div>}
        </div>
      </CardHeader>
      <CardContent>
        {items.length > 0 || all.length === 0 || result.error ? <DataTable
          id="capacity-report"
          rows={items}
          rowKey={(item) => item.hostId}
          loading={result.loading && !result.data}
          error={result.error}
          onRetry={result.reload}
          searchable={items.length > 8}
          emptyTitle={t("capacityReport.noHostsYet")}
          columns={[
            { key: "host", header: t("capacityReport.host"), required: true, width: 200, value: (item) => item.name, cell: (item) => <><PlainButton type="button" className="text-left hover:text-primary hover:underline" onClick={() => onNavigate(`/hosts/${encodeURIComponent(item.hostId)}`)}>{item.name}</PlainButton><p className="text-micro text-muted-foreground">{t("capacityReport.daysOfData", { n: Math.round(item.days) })}</p></> },
            { key: "cpu", header: t("capacityReport.cpuAvgPeak"), width: 180, value: (item) => item.cpuAvg, cell: (item) => <Usage avg={item.cpuAvg} peak={item.cpuPeak} /> },
            { key: "memory", header: t("capacityReport.memoryAvgPeak"), width: 180, value: (item) => item.memoryAvg, cell: (item) => <Usage avg={item.memoryAvg} peak={item.memoryPeak} /> },
            { key: "disk", header: t("capacityReport.disk2"), width: 180, value: (item) => item.disk, cell: (item) => <span className="num text-xs"><span className={cn(item.disk >= 90 && "text-destructive")}>{item.disk.toFixed(0)}%</span> <span className="text-muted-foreground">· {diskText(item)}</span></span> },
            { key: "verdict", header: t("capacityReport.verdict"), width: 180, value: (item) => item.verdict, cell: (item) => verdictBadge(item) },
          ]}
        /> : null}
        {noData.length > 0 && <ul className={cn("space-y-1 text-xs text-muted-foreground", items.length > 0 && "mt-3 border-t pt-3")}>
          {noData.map((item) => <li key={item.hostId}><span className="font-medium text-foreground">{item.name}</span>{"："}{item.readFailed ? t("capacityReport.itsMonitoringHistoryCould") : t("capacityReport.notEnoughDataYet", { n: Math.ceil(item.needDays || 1) })}</li>)}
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
