import { useState } from "react";
import { ChevronDown, FlaskConical, Loader2, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { localize, useI18n } from "@/i18n";
import "@/i18n/pages/backup-drill";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { DropdownMenu } from "@/components/ui/dropdown-menu";
import { Tooltip } from "@/components/ui/tooltip";
import { useToast } from "@/components/ui/toast";
import { formatDuration, formatTimestamp } from "@/lib/formatters";

/* Restore drills (design V) on the recovery card: the drill button offers
   "restore into a VM" only when a sandbox is ready, the badge says when a
   policy was last really restored, and a report shows every check. */

export type DrillStep = { key?: string; name: string; ok: boolean; pending?: boolean; detail?: string; params?: Record<string, string> };
export type Drill = {
  id?: string; policyId: string; mode?: "archive" | "vm"; status?: "running" | "passed" | "failed" | "cancelled" | "skipped";
  artifactId?: string; artifact?: string; at: string; durationMs: number; ok: boolean; trigger: string; steps: DrillStep[];
  sandbox?: string; sandboxKind?: string; recoveryMs?: number; basic?: boolean; skip?: string; skipDetail?: string; cleanup?: string; cleanupDetail?: string;
};
export type Sandbox = { id: string; kind: "server" | "client"; name: string; ready: boolean; reason?: string; detail?: string; families: string[] };

const API = "/api/v8/backups";

function serverText(value?: string) {
  return value ? localize(value, englishServerMessage(value) || value) : "";
}

/** The sandboxes; an account that may not run drills sees none. */
export function useDrillSandboxes(refresh = 0) {
  const query = useV8Query((signal) => v8Api.call<{ sandboxes: Sandbox[]; running: string }>("GET", `${API}/drill-sandboxes`, undefined, { signal }).catch(() => ({ sandboxes: [], running: "" })), [refresh], { passSignal: true, dedupKey: "backup-drill-sandboxes" });
  const sandboxes = query.data?.sandboxes || [];
  return { ready: sandboxes.filter((item) => item.ready), running: query.data?.running || "" };
}

/** Steps with a key read in the page's language; others keep their text. */
export function useStepText() {
  const { t } = useI18n();
  return (step: DrillStep) => {
    const key = `backupDrill.step_${step.key || ""}`;
    const label = step.key ? t(key, step.params || {}) : "";
    return label && label !== key ? label : serverText(step.name);
  };
}

/** Steps whose label already says everything; others show their detail
 * (an error, a command's output). */
const selfExplaining = new Set(["dbNotEmpty", "filesNotEmpty", "siteHome", "siteStatic", "siteHomeFailed", "timeout", "restart", "tablesMissing", "tablesPresent", "rowsOff", "rowsMatch", "filesCount", "filesCountOff", "hashesOff", "hashesMatch", "restore", "create"]);

export function DrillNowButton({ policyId, busy, onArchive, onStarted }: { policyId: string; busy: boolean; onArchive: () => void; onStarted: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const { ready, running } = useDrillSandboxes();
  const [starting, setStarting] = useState(false);
  const icon = busy || starting ? <Loader2 className="mr-1 h-4 w-4 animate-spin" /> : <FlaskConical className="mr-1 h-4 w-4" />;
  if (!ready.length) {
    return <Button size="sm" variant="outline" disabled={busy} onClick={onArchive}>{icon}{t("backupDrill.drillNow")}</Button>;
  }
  const startVM = async () => {
    setStarting(true);
    try {
      const response = await v8Api.call<{ drill: Drill }>("POST", `${API}/policies/${encodeURIComponent(policyId)}/drills`, { mode: "vm" });
      if (response.drill.status === "skipped") {
        toast(t("backupDrill.vmSkipped"), skipText(t, response.drill));
      } else {
        toast(t("backupDrill.vmStarted"), t("backupDrill.vmStartedHint"));
      }
      onStarted();
    } catch (error) {
      toast(t("backupDrill.startFailed"), errorMessage(error, t));
    } finally {
      setStarting(false);
    }
  };
  return (
    <DropdownMenu
      label={t("backupDrill.drillNow")}
      className="w-[min(22rem,calc(100vw-2rem))]"
      trigger={<span className="inline-flex items-center rounded-md border border-input px-2.5 py-1 text-sm font-medium">{icon}{t("backupDrill.drillNow")}<ChevronDown className="ml-1 h-3.5 w-3.5" /></span>}
      items={[
        { label: <OptionText name={t("backupDrill.archiveOption")} hint={t("backupDrill.archiveHint")} />, onSelect: onArchive, disabled: busy || starting },
        { label: <OptionText name={t("backupDrill.vmOption")} hint={t("backupDrill.vmHint", { name: ready[0].name })} />, onSelect: () => void startVM(), disabled: busy || starting || Boolean(running) },
      ]}
    />
  );
}

/** A menu option with a line under it that wraps (menu labels truncate). */
function OptionText({ name, hint }: { name: string; hint: string }) {
  return <span className="block"><span className="block truncate">{name}</span><span className="block whitespace-normal text-xs text-muted-foreground">{hint}</span></span>;
}

function skipText(t: (key: string, values?: Record<string, string | number>) => string, drill: Drill) {
  const key = `backupDrill.skip_${drill.skip || ""}`;
  const reason = t(key);
  return [reason === key ? drill.skip || "" : reason, serverText(drill.skipDetail)].filter(Boolean).join(" · ");
}

/** "Really restored · N days ago" when the newest restore into a VM passed. */
export function RealRestoreBadge({ drill }: { drill?: Drill }) {
  const { t } = useI18n();
  if (!drill) return null;
  const days = Math.floor((Date.now() - new Date(drill.at).getTime()) / 86_400_000);
  const label = days < 1 ? t("backupDrill.realRestoredToday") : t("backupDrill.realRestored", { days });
  const hint = t("backupDrill.realRestoredHint", { time: formatDuration((drill.recoveryMs || 0) / 1000), sandbox: drill.sandbox || "" });
  return (
    <Tooltip content={hint}>
      <span tabIndex={0} aria-label={`${label} · ${hint}`}><Badge variant="success"><ShieldCheck className="mr-1 h-3 w-3" />{label}</Badge></span>
    </Tooltip>
  );
}

const statusTone: Record<string, "success" | "danger" | "warning" | "secondary"> = { passed: "success", failed: "danger", cancelled: "secondary", skipped: "warning", running: "secondary" };

/** One drill in the history: both kinds, with what can still be done. */
export function DrillReport({ drill, onChanged }: { drill: Drill; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const stepText = useStepText();
  const [acting, setActing] = useState(false);
  const status = drill.status || (drill.ok ? "passed" : "failed");
  const vm = drill.mode === "vm";
  const act = async (path: string, done: string) => {
    setActing(true);
    try {
      await v8Api.call("POST", `${API}/drills/${encodeURIComponent(drill.id || "")}/${path}`, {});
      toast(done);
      onChanged();
    } catch (error) {
      toast(t("backupDrill.actionFailed"), errorMessage(error, t));
    } finally {
      setActing(false);
    }
  };
  return (
    <div className="rounded-lg border p-3">
      <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
        <Badge variant={statusTone[status] || "secondary"}>{status === "running" && <Loader2 className="mr-1 h-3 w-3 animate-spin" />}{t(`backupDrill.status_${status}`)}</Badge>
        {formatTimestamp(drill.at)}
        <span className="text-xs font-normal text-muted-foreground">{vm ? t("backupDrill.modeVm") : t("backupDrill.modeArchive")} · {drill.trigger === "scheduled" ? t("backupDrill.triggerScheduled") : t("backupDrill.triggerManual")}{drill.status === "running" || drill.status === "skipped" ? "" : ` · ${formatDuration(drill.durationMs / 1000)}`}{drill.artifact ? ` · ${drill.artifact}` : ""}</span>
      </p>
      {vm && (drill.sandbox || drill.recoveryMs) && <p className="mt-1 text-xs text-muted-foreground">{drill.sandbox && t("backupDrill.sandbox", { name: drill.sandbox })}{drill.recoveryMs ? ` · ${t("backupDrill.recovery", { time: formatDuration(drill.recoveryMs / 1000) })}` : ""}</p>}
      {status === "skipped" && <p className="mt-1 text-xs text-warning">{skipText(t, drill)}</p>}
      {drill.basic && <p className="mt-1 text-xs text-muted-foreground">{t("backupDrill.basic")}</p>}
      {drill.steps.length > 0 && (
        <ul className="mt-2 space-y-1 text-xs">
          {drill.steps.map((step, index) => (
            <li key={`${step.key || step.name}-${index}`} className={step.pending ? "text-foreground" : step.ok ? "text-muted-foreground" : "text-destructive"}>
              {step.pending ? <Loader2 className="mr-1 inline h-3 w-3 animate-spin" /> : step.ok ? "✓ " : "✗ "}{stepText(step)}
              {step.detail && !(step.key && selfExplaining.has(step.key)) && (!step.ok || !step.key) ? ` — ${serverText(step.detail)}` : ""}
            </li>
          ))}
        </ul>
      )}
      {drill.cleanup === "failed" && <p className="mt-2 text-xs text-destructive">{t("backupDrill.cleanupFailed", { detail: serverText(drill.cleanupDetail) })}</p>}
      {vm && drill.id && (status === "running" || drill.cleanup === "failed") && (
        <div className="mt-2 flex gap-2">
          {status === "running" && <Button size="sm" variant="outline" disabled={acting} onClick={() => void act("cancel", t("backupDrill.cancelling"))}>{t("backupDrill.cancel")}</Button>}
          {status !== "running" && drill.cleanup === "failed" && <Button size="sm" variant="outline" disabled={acting} onClick={() => void act("cleanup", t("backupDrill.cleanupDone"))}>{t("backupDrill.cleanupRetry")}</Button>}
        </div>
      )}
    </div>
  );
}
