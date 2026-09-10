import {
  ArrowUpRight,
  Cpu,
  HardDrive,
  MemoryStick,
  RefreshCw,
  ShieldAlert,
  Sparkles,
} from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { AIRecommendationCard } from "@/components/ai-recommendation-card";
import { HealthScoreCard } from "@/components/health-score-card";
import { RiskCard } from "@/components/risk-card";
import { cn } from "@/lib/utils";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatNumber, formatPercent, formatTimestamp } from "@/lib/formatters";

function valueFrom(
  record: Record<string, unknown> | undefined,
  keys: string[],
) {
  for (const key of keys) {
    if (record && record[key] !== undefined && record[key] !== null)
      return String(record[key]);
  }
  return "—";
}

export function DashboardPage({
  onNavigate,
}: {
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const result = useV8Query(
    (signal) =>
      v8Api.getDashboardOperations({ signal }).then((response) => {
        if (response.success !== true)
          throw new Error(t("dashboard.dataUnavailable"));
        return response;
      }),
    [],
    { passSignal: true, dedupKey: "dashboard-operations" },
  );
  const health = result.data?.health;
  const score = health?.score ?? 0;
  const healthy = score >= 80;
  const risks = result.data?.risks || [];
  const dashboard = result.data?.dashboard as
    Record<string, unknown> | undefined;
  const apps = useV8Query((signal) => v8Api.listAppInstances({ signal }), [], {
    passSignal: true,
    dedupKey: "dashboard-app-instances",
  });
  const appInstances = apps.data?.instances || [];
  const runningApps = appInstances.filter((item) => item.status === "running").length;
  const failedApps = appInstances.filter((item) => item.status === "failed").length;
  const backups = useV8Query((signal) => v8Api.getBackupOverview({ signal }), [], {
    passSignal: true,
    dedupKey: "dashboard-backup-overview",
  });

  return (
    <div className="space-y-6">
      <section className="relative overflow-hidden rounded-2xl bg-slate-950 p-6 text-white shadow-2xl shadow-slate-950/10 md:p-8">
        <div className="absolute -right-16 -top-24 h-64 w-64 rounded-full bg-blue-500/30 blur-3xl" />
        <div className="absolute bottom-0 right-1/4 h-32 w-32 rounded-full bg-cyan-400/20 blur-3xl" />
        <div className="relative flex flex-col justify-between gap-8 md:flex-row md:items-end">
          <div className="max-w-2xl">
            <Badge
              className="border-white/20 bg-white/10 text-blue-100"
              variant="outline"
            >
              <Sparkles className="mr-1 h-3.5 w-3.5" />
              {t("dashboard.badge")}
            </Badge>
            <h2 className="mt-5 text-3xl font-semibold tracking-tight md:text-4xl">
              {t("dashboard.titleStart")}
              <span className="text-blue-300">
                {t("dashboard.titleEmphasis")}
              </span>
            </h2>
            <p className="mt-3 max-w-xl text-sm leading-6 text-slate-300">
              {t("dashboard.intro")}
            </p>
          </div>
          <Button variant="secondary" onClick={() => onNavigate("/ai")}>
            <Sparkles className="h-4 w-4" />
            {t("dashboard.openAssistant")}
            <ArrowUpRight className="h-4 w-4" />
          </Button>
        </div>
      </section>

      {result.error && (
        <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30">
          <CardContent className="flex items-center justify-between gap-4 pt-5 text-sm text-amber-800 dark:text-amber-200">
            <span>
              {t("dashboard.dataUnavailable", {
                message: errorMessage(result.error, t),
              })}
            </span>
            <Button size="sm" variant="ghost" onClick={result.reload}>
              <RefreshCw className="h-4 w-4" />
              {t("common.retry")}
            </Button>
          </CardContent>
        </Card>
      )}

      <section className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        {[
          {
            label: t("dashboard.healthScore"),
            value: result.loading ? "…" : String(score || "—"),
            suffix: score ? "/ 100" : "",
            icon: ShieldAlert,
            tone: healthy ? "text-emerald-600" : "text-amber-600",
          },
          {
            label: t("dashboard.cpu"),
            value: formatPercent(
              dashboard?.monitoring && typeof dashboard.monitoring === "object"
                ? ((dashboard.monitoring as Record<string, unknown>).cpuUsage ??
                    (dashboard.monitoring as Record<string, unknown>).cpu ??
                    (dashboard.monitoring as Record<string, unknown>).usage)
                : undefined,
            ),
            suffix: "",
            icon: Cpu,
            tone: "text-blue-600",
          },
          {
            label: t("dashboard.memory"),
            value: formatPercent(
              dashboard?.monitoring && typeof dashboard.monitoring === "object"
                ? ((dashboard.monitoring as Record<string, unknown>)
                    .memoryUsage ??
                    (dashboard.monitoring as Record<string, unknown>).memory)
                : undefined,
            ),
            suffix: "",
            icon: MemoryStick,
            tone: "text-violet-600",
          },
          {
            label: t("dashboard.disk"),
            value: formatPercent(
              dashboard?.monitoring && typeof dashboard.monitoring === "object"
                ? ((dashboard.monitoring as Record<string, unknown>)
                    .diskUsage ??
                    (dashboard.monitoring as Record<string, unknown>).disk)
                : undefined,
            ),
            suffix: "",
            icon: HardDrive,
            tone: "text-orange-600",
          },
        ].map((item) => {
          const Icon = item.icon;
          return (
            <Card key={item.label}>
              <CardContent className="flex items-start justify-between pt-5">
                <div>
                  <p className="text-sm text-muted-foreground">{item.label}</p>
                  <p className="mt-3 text-2xl font-semibold tracking-tight">
                    {item.value}
                    <span className="ml-1 text-sm font-normal text-muted-foreground">
                      {item.suffix}
                    </span>
                  </p>
                </div>
                <div className={cn("rounded-lg bg-muted p-2.5", item.tone)}>
                  <Icon className="h-5 w-5" />
                </div>
              </CardContent>
            </Card>
          );
        })}
      </section>

      <section className="grid gap-4 sm:grid-cols-2 xl:grid-cols-5">
        {[
          [
            t("dashboard.hostTotal"),
            formatNumber(
              (dashboard?.hosts as Record<string, unknown> | undefined)?.total,
            ),
          ],
          [
            t("dashboard.hostOnline"),
            formatNumber(
              (dashboard?.hosts as Record<string, unknown> | undefined)?.online,
            ),
          ],
          [
            t("dashboard.hostOffline"),
            formatNumber(
              (dashboard?.hosts as Record<string, unknown> | undefined)
                ?.offline,
            ),
          ],
          [
            t("dashboard.agentReady"),
            formatNumber(
              (dashboard?.agentStatus as Record<string, unknown> | undefined)
                ?.ready,
            ),
          ],
          [
            t("dashboard.activeTransfers"),
            formatNumber(
              (dashboard?.transfers as Record<string, unknown> | undefined)
                ?.active,
            ),
          ],
        ].map(([label, value]) => (
          <Metric key={label} label={label} value={value} />
        ))}
      </section>

      <section className="grid gap-6 xl:grid-cols-[1.3fr_.7fr]">
        <HealthScoreCard health={health} loading={result.loading} />
        <RiskCard risks={risks} />
      </section>
      <Card>
        <CardContent className="flex flex-col gap-4 pt-5 md:flex-row md:items-center md:justify-between">
          <div>
            <p className="text-sm font-semibold">{t("dashboard.appsTitle")}</p>
            <p className="mt-1 text-sm text-muted-foreground">{t("dashboard.appsDescription")}</p>
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <Metric label={t("dashboard.installedApps")} value={String(appInstances.length)} />
            <Metric label={t("dashboard.runningApps")} value={String(runningApps)} />
            <Metric label={t("dashboard.failedApps")} value={String(failedApps)} />
            <Button variant="outline" size="sm" onClick={() => onNavigate("/apps/installed")}>{t("apps.installed")}<ArrowUpRight className="h-4 w-4" /></Button>
          </div>
        </CardContent>
      </Card>
      <Card>
        <CardContent className="flex flex-col gap-4 pt-5 md:flex-row md:items-center md:justify-between">
          <div>
            <p className="text-sm font-semibold">{t("nav.backups.label")}</p>
            <p className="mt-1 text-sm text-muted-foreground">Artifact、完整性校验与恢复安全状态。</p>
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <Metric label="Artifacts" value={formatNumber(backups.data?.artifactCount)} />
            <Metric label="待校验" value={formatNumber(backups.data?.pendingVerificationCount)} />
            <Metric label="失败" value={formatNumber(backups.data?.failedCount)} />
            <Button variant="outline" size="sm" onClick={() => onNavigate("/backups")}>进入备份中心<ArrowUpRight className="h-4 w-4" /></Button>
          </div>
        </CardContent>
      </Card>
      <AIRecommendationCard
        suggestion={result.data?.aiSuggestion}
        onNavigate={onNavigate}
      />
      {dashboard?.updatedAt ? (
        <p className="text-xs text-muted-foreground">
          {formatTimestamp(dashboard.updatedAt)}
        </p>
      ) : null}
    </div>
  );
}

function Metric({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg border bg-muted/30 p-3">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className="mt-1 text-sm font-medium">{value}</p>
    </div>
  );
}
