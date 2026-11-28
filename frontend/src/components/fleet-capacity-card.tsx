import { RefreshCw, Sparkles, TrendingUp } from "lucide-react";
import "@/i18n/pages/fleet-capacity";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { askAI } from "@/lib/ask-ai";
import { LoadFailed } from "@/components/load-failed";
import { Skeleton } from "@/components/ui/skeleton";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

type MetricForecast = {
  currentPercent: number;
  slopePerDay: number;
  daysUntilFull: number;
  warning7Days: boolean;
  sampleCount?: number;
};

type HostCapacityItem = {
  hostId: string;
  hostName: string;
  disk: MetricForecast;
  memory: MetricForecast;
  maxCpu: number;
  maxMemory: number;
  idleCandidate: boolean;
  risk: "critical" | "warning" | "idle" | "healthy";
};

type CapacityResponse = {
  success: boolean;
  generatedAt: string;
  hosts: HostCapacityItem[];
  summary: {
    totalHosts: number;
    criticalCount: number;
    warningCount: number;
    idleCount: number;
    healthyCount: number;
  };
};

export function FleetCapacityCard() {
  const { t } = useI18n();
  const query = useV8Query(
    (signal) => v8Api.call<CapacityResponse>("GET", "/api/v8/monitoring/capacity", undefined, { signal }),
    [],
    { passSignal: true, dedupKey: "monitoring-capacity", cacheTtlMs: 30000 },
  );

  const hosts = query.data?.hosts ?? [];
  const summary = query.data?.summary;
  const notable = hosts.filter((h) => h.risk !== "healthy").slice(0, 6);
  // Every host healthy is not "no data": say which it is.
  const noSamples = hosts.filter((h) => !h.disk.sampleCount).length;
  const emptyText =
    hosts.length === 0 || noSamples === hosts.length
      ? t("fleetCapacity.empty")
      : noSamples > 0
        ? t("fleetCapacity.allHealthyPartial", { n: hosts.length - noSamples, m: noSamples })
        : t("fleetCapacity.allHealthy", { n: hosts.length });

  return (
    <Card>
      <CardHeader className="pb-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="space-y-1">
            <CardTitle className="flex items-center gap-2 text-base">
              <TrendingUp className="h-4 w-4 text-primary" />
              {t("fleetCapacity.title")}
            </CardTitle>
            <CardDescription>{t("fleetCapacity.description")}</CardDescription>
          </div>
          <Button type="button" size="sm" variant="outline" onClick={() => query.reload()} disabled={query.loading}>
            <RefreshCw className={`mr-1.5 h-3.5 w-3.5 ${query.loading ? "animate-spin" : ""}`} />
            {t("fleetCapacity.refresh")}
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {summary && (
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <Badge variant={summary.criticalCount > 0 ? "danger" : "secondary"}>
              {t("fleetCapacity.critical")}: {summary.criticalCount}
            </Badge>
            <Badge variant={summary.warningCount > 0 ? "warning" : "secondary"}>
              {t("fleetCapacity.warning")}: {summary.warningCount}
            </Badge>
            <Badge variant="outline">
              {t("fleetCapacity.idle")}: {summary.idleCount}
            </Badge>
            <Badge variant="secondary">
              {t("fleetCapacity.healthy")}: {summary.healthyCount}
            </Badge>
          </div>
        )}

        {!query.data && query.error ? (
          <LoadFailed error={query.error} onRetry={() => query.reload()} />
        ) : !query.data ? (
          <Skeleton className="h-10 w-full" />
        ) : notable.length === 0 ? (
          <p className="text-xs text-muted-foreground">{emptyText}</p>
        ) : (
          <ul className="divide-y rounded-lg border">
            {notable.map((item) => (
              <li key={item.hostId} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
                <div className="min-w-0 space-y-0.5">
                  <div className="flex items-center gap-2">
                    <span className="font-medium">{item.hostName || item.hostId}</span>
                    <Badge
                      variant={
                        item.risk === "critical" ? "danger" : item.risk === "warning" ? "warning" : "outline"
                      }
                    >
                      {t(`fleetCapacity.${item.risk}`)}
                    </Badge>
                  </div>
                  <p className="text-muted-foreground">
                    {item.risk === "idle"
                      ? t("fleetCapacity.idleHint", { cpu: item.maxCpu, mem: item.maxMemory })
                      : `${t("fleetCapacity.disk")} ${item.disk.currentPercent}% (${item.disk.daysUntilFull >= 0 ? t("fleetCapacity.daysLeft", { d: item.disk.daysUntilFull }) : t("fleetCapacity.stable")}) · ${t("fleetCapacity.memory")} ${item.memory.currentPercent}%`}
                  </p>
                </div>
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  className="h-7 gap-1 px-2 text-xs"
                  onClick={() =>
                    askAI({
                      hostId: item.hostId,
                      prompt: t("fleetCapacity.askPrompt", {
                        host: item.hostName || item.hostId,
                        disk: item.disk.currentPercent,
                        mem: item.memory.currentPercent,
                      }),
                    })
                  }
                >
                  <Sparkles className="h-3.5 w-3.5 text-primary" />
                  {t("fleetCapacity.askAI")}
                </Button>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}
