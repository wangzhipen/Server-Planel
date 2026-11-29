import { ErrorNotice } from "@/components/error-notice";
import { useEffect, useState } from "react";
import { Loader2, PlayCircle, ShieldCheck } from "lucide-react";

import { v8Api } from "@/api/v8";
import type { V8BackupPanelDrill, V8BackupPanelDrillList, V8BackupPanelDrillRunResult, V8BackupPanelDrillSettingsResult, V8BackupPanelDrillTarget } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Select } from "@/components/ui/select";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-message-lookup";
import { useI18n } from "@/i18n";
import "@/i18n/pages/panel-drill";
import { formatBytes, formatDuration, formatTimestamp } from "@/lib/formatters";

const path = "/api/v8/backups/offsite/panel-drills";
const intervals = [1, 3, 7, 14, 30];

type Tx = (key: string, values?: Record<string, string | number>) => string;

/** Drill errors come from the server in Chinese; English readers get the known English. */
function useServerText() {
  const { language } = useI18n();
  return (text = "") => (language === "en-US" ? englishServerMessage(text) || text : text);
}

function statusBadge(drill: V8BackupPanelDrill | undefined, tr: Tx) {
  if (!drill) return <Badge variant="secondary">{tr("panelDrill.notDrilled")}</Badge>;
  if (drill.status === "passed") return <Badge variant="success">{tr("panelDrill.passed")}</Badge>;
  if (drill.status === "running") return <Badge variant="warning"><Loader2 className="h-3 w-3 animate-spin" />{tr("panelDrill.running")}</Badge>;
  return <Badge variant="danger">{tr("panelDrill.failed")}</Badge>;
}

function checkName(name: string, tr: Tx) {
  return ({ fetch: tr("panelDrill.checkFetch"), bundle: tr("panelDrill.checkBundle"), database: tr("panelDrill.checkDatabase"), interrupted: tr("panelDrill.checkInterrupted") } as Record<string, string>)[name] || name;
}

function DrillTarget({ target, tr }: { target: V8BackupPanelDrillTarget; tr: Tx }) {
  const serverText = useServerText();
  const drill = target.lastDrill;
  return (
    <div className="space-y-2 rounded-xl border p-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{target.name}</span>
        {statusBadge(drill, tr)}
        {!target.hasCopy && <span className="text-muted-foreground">{tr("panelDrill.noCopy")}</span>}
      </div>
      {drill && (
        <div className="space-y-1 text-muted-foreground">
          <p>
            {tr("panelDrill.drillLine", {
              time: formatTimestamp(drill.startedAt),
              trigger: drill.trigger === "manual" ? tr("panelDrill.manual") : tr("panelDrill.scheduled"),
              duration: formatDuration(drill.durationMs / 1000),
            })}
          </p>
          {drill.bundle && <p className="break-all">{tr("panelDrill.bundleLine", { name: drill.bundle, size: formatBytes(drill.fetchedBytes), encrypted: drill.encrypted ? tr("panelDrill.encrypted") : "" })}</p>}
          {drill.status === "passed" && <p>{tr("panelDrill.restoredTables", { tables: drill.tables })}</p>}
          {drill.checks.length > 0 && (
            <ul className="space-y-0.5">
              {drill.checks.map((check) => (
                <li key={check.name} className={check.ok ? "" : "text-destructive"}>
                  {check.ok ? "✓" : "✗"} {checkName(check.name, tr)}{check.detail ? ` — ${serverText(check.detail)}` : ""}
                </li>
              ))}
            </ul>
          )}
          {drill.error && drill.status !== "passed" && <p className="break-all text-destructive">{serverText(drill.error)}</p>}
        </div>
      )}
      <p className="text-muted-foreground">
        {tr("panelDrill.lastNext", { passed: formatTimestamp(target.lastPassedAt), next: formatTimestamp(target.nextDueAt) })}
      </p>
    </div>
  );
}

/**
 * The off-site restore drill of the panel's own recovery bundle: admins see
 * the last drill on each target that keeps panel bundles and can run one now.
 */
export function PanelDrillCard({ refresh }: { refresh: number }) {
  const { t } = useI18n();
  const tr: Tx = t;
  const { toast } = useToast();
  const session = useV8Query(() => v8Api.getCurrentSession(), [], { dedupKey: "current-session" });
  const admin = session.data?.user?.role === "admin";
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);
  const report = useV8Query<V8BackupPanelDrillList>((signal) => v8Api.call("GET", path, undefined, { signal }), [refresh, tick], { passSignal: true, enabled: admin, dedupKey: "backup-panel-drills" });
  const running = Boolean(report.data?.running);

  useEffect(() => {
    if (!running) return;
    const timer = window.setTimeout(() => setTick((value) => value + 1), 5000);
    return () => window.clearTimeout(timer);
  }, [running, report.data]);

  if (!admin) return null;
  const targets = report.data?.targets || [];
  const settings = report.data?.settings;

  async function runNow() {
    setBusy(true);
    try {
      const result = await v8Api.call<V8BackupPanelDrillRunResult>("POST", path, {});
      toast(tr("panelDrill.started"), tr("panelDrill.startedDetail", { n: result.drills.length }));
    } catch (error) {
      toast(tr("panelDrill.startFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
      setTick((value) => value + 1);
    }
  }

  async function saveInterval(days: number) {
    setBusy(true);
    try {
      await v8Api.call<V8BackupPanelDrillSettingsResult>("POST", `${path}/settings`, { intervalDays: days });
      toast(tr("panelDrill.saved"), tr("panelDrill.savedDetail", { n: days }));
    } catch (error) {
      toast(tr("panelDrill.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
      setTick((value) => value + 1);
    }
  }

  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3 space-y-0">
        <div className="min-w-0 space-y-1">
          <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4" />{tr("panelDrill.title")}</CardTitle>
          <CardDescription>{tr("panelDrill.description")}</CardDescription>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {settings && (
            <Select className="h-9 w-auto rounded-md border bg-background px-2 text-sm" aria-label={tr("panelDrill.interval")} value={String(settings.intervalDays)} disabled={busy} onChange={(event) => void saveInterval(Number(event.target.value))}>
              {[...new Set([...intervals, settings.intervalDays])].sort((a, b) => a - b).map((days) => <option key={days} value={days}>{tr("panelDrill.everyDays", { n: days })}</option>)}
            </Select>
          )}
          <Button size="sm" onClick={() => void runNow()} disabled={busy || running || !targets.some((target) => target.hasCopy)}>
            {busy || running ? <Loader2 className="h-4 w-4 animate-spin" /> : <PlayCircle className="h-4 w-4" />}
            {running ? tr("panelDrill.drilling") : tr("panelDrill.runNow")}
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {report.error && !report.data && <ErrorNotice error={report.error} onRetry={report.reload} compact />}
        {report.data && !targets.length && (
          <p className="text-sm text-muted-foreground">{tr("panelDrill.noTarget")}</p>
        )}
        {targets.map((target) => <DrillTarget key={target.id} target={target} tr={tr} />)}
        {settings && targets.length > 0 && (
          <p className="text-xs text-muted-foreground">{tr("panelDrill.alertNote", { n: settings.staleDays })}</p>
        )}
      </CardContent>
    </Card>
  );
}
