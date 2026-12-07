import { HostLink } from "@/components/host-link";
import { ErrorNotice } from "@/components/error-notice";
import { EmptyState } from "@/components/ui/states";
import { hostChoice, hostDisplayName } from "@/lib/host-name";
import { useEffect, useState } from "react";
import { History, Loader2, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { localize, useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { formatDuration, formatTimestamp } from "@/lib/formatters";
import { DrillNowButton, DrillReport, RealRestoreBadge, useStepText, type Drill } from "@/pages/backup/backup-drill";
import "@/i18n/pages/backup-protection";

/* Recovery points: how old the newest good backup of every policy is
   against its schedule, the result of the last restore drill, and the
   hosts no policy covers. */

export type { Drill, DrillStep } from "@/pages/backup/backup-drill";
export type Protection = { policyId: string; name: string; source: { id?: string; hostId?: string; kind?: string; path?: string }; schedule: string; enabled: boolean; intervalSeconds: number; state: string; lastSuccessAt?: string; lastArtifactId?: string; ageSeconds: number; lastFailed: boolean; verification?: string; lastDrill?: Drill; lastRealRestore?: Drill };
type HostOption = { id: string; name?: string; address?: string };

const API = "/api/v8/backups";

/** Hosts that no enabled backup policy points at. Policies without a host
 * back up the panel server itself. */
export function uncoveredHosts(hosts: HostOption[], items: Protection[]): HostOption[] {
  const covered = new Set(items.filter((item) => item.enabled).map((item) => item.source?.hostId || ""));
  return hosts.filter((host) => !covered.has(host.id));
}

/** Hosts whose configuration backup was asked for when they were added and
 * starts once the host reports in (see backup-defaults.ts). */
export function waitingHosts(items: Protection[]): Set<string> {
  return new Set(items.filter((item) => !item.enabled && item.source?.hostId && item.source.id === `host-config-${item.source.hostId}`).map((item) => item.source.hostId as string));
}

export const stateTone: Record<string, "success" | "warning" | "danger" | "secondary"> = { ok: "success", pending: "secondary", unscheduled: "secondary", overdue: "danger", never: "danger" };

function text(value?: string) {
  return value ? localize(value, englishServerMessage(value) || value) : "";
}

export function BackupProtectionCard({ hosts, refresh }: { hosts: HostOption[]; refresh?: number }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const stepText = useStepText();
  const [tick, setTick] = useState(0);
  const [running, setRunning] = useState("");
  const [history, setHistory] = useState<Protection | null>(null);
  const query = useV8Query((signal) => v8Api.call<{ protection: Protection[] }>("GET", `${API}/protection`, undefined, { signal }).then((response) => response.protection ?? []), [refresh, tick], { passSignal: true, dedupKey: "backup-protection" });
  const items = query.data || [];
  const missing = uncoveredHosts(hosts, items);
  const stateLabel: Record<string, string> = { ok: t("backupProtection.withinTarget"), pending: t("backupProtection.waitingForTheFirst"), unscheduled: t("backupProtection.manualDisabled"), overdue: t("backupProtection.overdue"), never: t("backupProtection.neverSucceeded") };
  const hostName = (id?: string) => {
    if (!id) return t("backupProtection.panelServer");
    return hostDisplayName(id, hosts.length ? hosts : undefined, t);
  };
  const drill = async (item: Protection) => {
    setRunning(item.policyId);
    try {
      const response = await v8Api.call<{ drill: Drill }>("POST", `${API}/policies/${encodeURIComponent(item.policyId)}/drill`, {});
      const failed = response.drill.steps.find((step) => !step.ok);
      toast(response.drill.ok ? t("backupProtection.restoreDrillPassed") : t("backupProtection.restoreDrillFailed"), failed ? `${text(failed.name)}：${text(failed.detail)}` : item.name);
      setTick((value) => value + 1);
    } catch (error) {
      toast(t("backupProtection.couldNotRunThe"), errorMessage(error, t));
    } finally {
      setRunning("");
    }
  };
  // The duty feed links here with ?drills=<policy> to open its drills.
  useEffect(() => {
    const wanted = new URLSearchParams(window.location.search).get("drills");
    const found = wanted ? items.find((item) => item.policyId === wanted) : undefined;
    if (found) setHistory((current) => current || found);
  }, [items]);
  if (!query.loading && !items.length && !missing.length) return null;
  const bad = items.filter((item) => item.state === "overdue" || item.state === "never" || (item.lastDrill && !item.lastDrill.ok)).length;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4 text-primary" />{t("backupProtection.recoveryPointsAndRestore")}{bad > 0 && <Badge variant="danger">{t("backupProtection.needAttention", { n: bad })}</Badge>}</CardTitle>
        <CardDescription>{t("backupProtection.howOldTheNewest")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-2">
        {query.error && <ErrorNotice error={query.error} onRetry={query.reload} compact />}
        {query.loading && !items.length && <p className="text-sm text-muted-foreground"><Loader2 className="mr-1 inline h-3 w-3 animate-spin" />{t("backupProtection.loading")}</p>}
        {items.map((item) => (
          <div key={item.policyId} className="flex flex-col gap-2 rounded-lg border p-3 md:flex-row md:items-center md:justify-between">
            <div className="min-w-0 space-y-1">
              <p className="flex flex-wrap items-center gap-2 text-sm font-medium">{item.name}<Badge variant={stateTone[item.state] || "secondary"}>{stateLabel[item.state] || item.state}</Badge>{item.lastFailed && item.state !== "never" && <Badge variant="warning">{t("backupProtection.lastRunFailed")}</Badge>}<RealRestoreBadge drill={item.lastRealRestore} /></p>
              <p className="text-xs text-muted-foreground">
                <HostLink hostId={item.source?.hostId || ""} name={hostName(item.source?.hostId)} />
                {" · "}{item.lastSuccessAt ? t("backupProtection.recoveryPointAgo", { age: formatDuration(item.ageSeconds), at: formatTimestamp(item.lastSuccessAt) }) : t("backupProtection.noSuccessfulBackupYet")}
                {item.intervalSeconds > 0 && <>{" · "}{t("backupProtection.every", { n: formatDuration(item.intervalSeconds) })}</>}
              </p>
              <p className="text-xs">
                {item.lastDrill ? <span className={item.lastDrill.ok ? "text-success" : "text-destructive"}>{item.lastDrill.ok ? t("backupProtection.lastDrillPassed") : t("backupProtection.lastDrillFailed")} · {formatTimestamp(item.lastDrill.at)}{!item.lastDrill.ok && (() => { const step = item.lastDrill.steps.find((entry) => !entry.ok); return step ? ` · ${stepText(step)}${step.detail && !step.key ? `：${text(step.detail)}` : ""}` : ""; })()}</span> : <span className="text-muted-foreground">{t("backupProtection.notDrilledYet")}</span>}
              </p>
            </div>
            <div className="flex shrink-0 gap-2">
              <DrillNowButton policyId={item.policyId} busy={running === item.policyId} onArchive={() => { if (!running) void drill(item); }} onStarted={() => { setTick((value) => value + 1); setHistory(item); }} />
              <Button size="sm" variant="ghost" onClick={() => setHistory(item)}><History className="mr-1 h-4 w-4" />{t("backupProtection.history")}</Button>
            </div>
          </div>
        ))}
        {missing.length > 0 && (() => { const waiting = waitingHosts(items); return <div className="rounded-lg border border-dashed p-3 text-sm"><p className="font-medium text-warning">{t("backupProtection.hostsWithoutABackup")}</p><p className="mt-1 text-xs text-muted-foreground">{missing.map((host) => hostChoice(host, missing) + (waiting.has(host.id) ? t("backupProtection.configurationBackupStartsOnce") : "")).join(listSep())}</p><p className="mt-1 text-xs text-muted-foreground">{t("backupProtection.newSitesDatabasesAnd")}</p></div>; })()}
      </CardContent>
      {history && <DrillHistory item={history} onClose={() => setHistory(null)} refresh={tick} />}
    </Card>
  );
}

function DrillHistory({ item, onClose, refresh }: { item: Protection; onClose: () => void; refresh: number }) {
  const { t } = useI18n();
  const [again, setAgain] = useState(0);
  const query = useV8Query((signal) => v8Api.call<{ drills: Drill[] }>("GET", `${API}/drills?policyId=${encodeURIComponent(item.policyId)}`, undefined, { signal }).then((response) => response.drills ?? []), [item.policyId, refresh, again], { passSignal: true, dedupKey: `backup-drills-${item.policyId}-${again}` });
  // A drill into a virtual machine takes minutes: follow it while it runs.
  const live = (query.data || []).some((drill) => drill.status === "running");
  useEffect(() => {
    if (!live) return;
    const timer = window.setTimeout(() => setAgain((value) => value + 1), 5000);
    return () => window.clearTimeout(timer);
  }, [live, query.data]);
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("backupProtection.restoreDrills", { name: item.name })}</DialogTitle>
          <DialogDescription>{t("backupDrill.keptYear")}</DialogDescription>
        </DialogHeader>
        <div className="max-h-[60vh] space-y-3 overflow-y-auto">
          {query.error && <ErrorNotice error={query.error} onRetry={query.reload} compact />}
          {query.data && !query.data.length && <EmptyState title={t("backupProtection.notDrilledYet")} className="py-6" />}
          {(query.data || []).map((drill) => <DrillReport key={drill.id || drill.at} drill={drill} onChanged={() => setAgain((value) => value + 1)} />)}
        </div>
      </DialogContent>
    </Dialog>
  );
}
