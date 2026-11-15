// The backup center's move-to-a-new-host wizard: the newest backup of every
// resource on the old host, checked against the new host and restored there
// one after another through the usual restore (internal/backupcenter/migrate.go).
import { hostDisplayName } from "@/lib/host-name";
import "@/i18n/pages/backup-migrate";
import { useState } from "react";
import { CheckCircle2, CircleAlert, Loader2, Server, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Select } from "@/components/ui/select";
import { formatBytes, formatTimestamp } from "@/lib/formatters";

type HostOption = { id: string; name?: string; address?: string };
export type MoveCheck = { name: string; ok: boolean; block: boolean; detail?: string };
export type MoveItem = { step: number; kind: "application" | "config" | "database" | "files"; artifactId: string; name: string; size: number; createdAt: string; verified: boolean; action: "restore" | "stage" | "manual"; targetPath?: string; database?: string; problems: string[]; ready: boolean; migrated?: { id: string } };
export type MovePlan = { sourceHostId: string; targetHostId: string; checks: MoveCheck[]; items: MoveItem[]; totalBytes: number; stageDir: string; canStart: boolean; followUp: string[] };
type RunState = { state: "waiting" | "verifying" | "preparing" | "restoring" | "done" | "failed" | "skipped"; detail?: string };

const terminal = new Set(["succeeded", "failed", "rolled_back", "cancelled", "interrupted", "partial_failed", "manual_intervention_required"]);

/** Items the wizard restores by default: ready ones that are not manual. */
export function defaultSelection(items: MoveItem[]): Set<string> {
  return new Set(items.filter((item) => item.ready && item.action !== "manual").map((item) => item.artifactId));
}

function serverText(value: string, english: boolean) {
  return english ? englishServerMessage(value) || value : value;
}

function sleep(ms: number) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export function HostMoveCard({ hosts }: { hosts: HostOption[] }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  if (hosts.length < 2) return null;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Server className="h-4 w-4 text-primary" />{t("backupMigrate.title")}</CardTitle>
        <CardDescription>{t("backupMigrate.description")}</CardDescription>
      </CardHeader>
      <CardContent><Button variant="outline" onClick={() => setOpen(true)}>{t("backupMigrate.open")}</Button></CardContent>
      {open && <HostMoveDialog hosts={hosts} onClose={() => setOpen(false)} />}
    </Card>
  );
}

function HostMoveDialog({ hosts, onClose }: { hosts: HostOption[]; onClose: () => void }) {
  const { t, language } = useI18n();
  const english = language === "en-US";
  const [confirm, confirmDialog] = useConfirm();
  const [source, setSource] = useState("");
  const [target, setTarget] = useState("");
  const [plan, setPlan] = useState<MovePlan>();
  const [error, setError] = useState("");
  const [checking, setChecking] = useState(false);
  const [chosen, setChosen] = useState<Set<string>>(new Set());
  const [overwrite, setOverwrite] = useState(false);
  const [running, setRunning] = useState(false);
  const [runs, setRuns] = useState<Record<string, RunState>>({});
  const [finished, setFinished] = useState(false);
  const name = (id: string) => hostDisplayName(id, hosts.length ? hosts : undefined, t);

  const check = async () => {
    setChecking(true);
    setError("");
    setPlan(undefined);
    setRuns({});
    setFinished(false);
    try {
      const response = await v8Api.call<{ plan: MovePlan }>("POST", "/api/v8/backups/migrate/plan", { sourceHostId: source, targetHostId: target });
      setPlan(response.plan);
      setChosen(defaultSelection(response.plan.items));
    } catch (failure) {
      setError(errorMessage(failure, t));
    } finally {
      setChecking(false);
    }
  };

  const mark = (id: string, state: RunState) => setRuns((value) => ({ ...value, [id]: state }));

  const restoreOne = async (item: MoveItem) => {
    mark(item.artifactId, { state: "preparing" });
    const moved = await v8Api.call<{ artifact: { id: string; verification?: string } }>("POST", `/api/v8/backups/artifacts/${encodeURIComponent(item.artifactId)}/migrate`, { targetHostId: target });
    // The moved record shares the archive; check it once if it is not yet.
    if (moved.artifact.verification !== "verified") {
      mark(item.artifactId, { state: "verifying" });
      await v8Api.call("POST", `/api/v8/backups/artifacts/${encodeURIComponent(moved.artifact.id)}/verify`, {});
    }
    const planned = await v8Api.planBackupRestore({ artifactId: moved.artifact.id, targetPath: item.targetPath || "", targetDatabase: item.database || "" });
    const restorePlan = planned.plan as { canExecute?: boolean; conflicts?: unknown[]; warnings?: unknown[] };
    if (restorePlan.canExecute !== true) {
      mark(item.artifactId, { state: "failed", detail: t("backupMigrate.blocked", { reason: (restorePlan.warnings || []).map((value) => serverText(String(value), english)).join("; ") || "—" }) });
      return false;
    }
    const conflicts = Array.isArray(restorePlan.conflicts) ? restorePlan.conflicts.length : 0;
    if (conflicts > 0 && !overwrite) {
      mark(item.artifactId, { state: "skipped", detail: t("backupMigrate.skippedExists") });
      return false;
    }
    mark(item.artifactId, { state: "restoring" });
    const started = await v8Api.executeBackupRestore(moved.artifact.id, { targetPath: item.targetPath || "", targetDatabase: item.database || "", confirm: true, force: conflicts > 0, safetyBackupReady: false, idempotencyKey: `move-${moved.artifact.id}` });
    const restoreId = String(started.restore?.id || "");
    let state = String(started.restore?.state || "");
    let detail = "";
    // Poll for up to six hours; each restore has its own time limits.
    for (let i = 0; restoreId && !terminal.has(state) && i < 7200; i++) {
      await sleep(3000);
      const current = await v8Api.getBackupRestore(restoreId);
      state = String(current.restore?.state || "");
      detail = String((current.restore as { error?: string } | undefined)?.error || "");
    }
    if (state === "succeeded") {
      mark(item.artifactId, { state: "done" });
      return true;
    }
    mark(item.artifactId, { state: "failed", detail: detail ? serverText(detail, english) : state });
    return false;
  };

  const start = async () => {
    if (!plan) return;
    const items = plan.items.filter((item) => chosen.has(item.artifactId));
    if (!items.length) return;
    if (!(await confirm(t("backupMigrate.confirm", { n: items.length, host: name(target) }), { title: t("backupMigrate.start"), confirmLabel: t("backupMigrate.start"), destructive: overwrite }))) return;
    setRunning(true);
    setFinished(false);
    setRuns(Object.fromEntries(items.map((item) => [item.artifactId, { state: "waiting" } as RunState])));
    for (const item of items) {
      try {
        await restoreOne(item);
      } catch (failure) {
        mark(item.artifactId, { state: "failed", detail: errorMessage(failure, t) });
      }
    }
    setRunning(false);
    setFinished(true);
  };

  const doneCount = Object.values(runs).filter((run) => run.state === "done").length;
  const badCount = Object.values(runs).filter((run) => run.state === "failed" || run.state === "skipped").length;
  const position = Object.values(runs).filter((run) => run.state !== "waiting").length;
  const chosenBytes = plan ? plan.items.filter((item) => chosen.has(item.artifactId)).reduce((sum, item) => sum + item.size, 0) : 0;

  return (
    <Dialog open onOpenChange={(value) => { if (!value && !running) onClose(); }}>
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("backupMigrate.dialogTitle")}</DialogTitle>
          <DialogDescription>{t("backupMigrate.description")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="max-h-[65vh] space-y-4 overflow-y-auto">
          <div className="grid gap-3 md:grid-cols-[1fr_1fr_auto] md:items-end">
            <Field label={t("backupMigrate.oldHost")}>
              <Select value={source} disabled={running} onChange={(event) => { setSource(event.target.value); setPlan(undefined); }}>
                <option value="">{t("backupMigrate.pick")}</option>
                {hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address || host.id}</option>)}
              </Select>
            </Field>
            <Field label={t("backupMigrate.newHost")}>
              <Select value={target} disabled={running} onChange={(event) => { setTarget(event.target.value); setPlan(undefined); }}>
                <option value="">{t("backupMigrate.pick")}</option>
                {hosts.filter((host) => host.id !== source).map((host) => <option key={host.id} value={host.id}>{host.name || host.address || host.id}</option>)}
              </Select>
            </Field>
            <Button variant="outline" disabled={!source || !target || checking || running} onClick={() => void check()}>{checking && <Loader2 className="mr-1 h-4 w-4 animate-spin" />}{checking ? t("backupMigrate.checking") : t("backupMigrate.check")}</Button>
          </div>
          {error && <p role="alert" className="text-sm text-destructive">{t("backupMigrate.failed")}: {error}</p>}
          {plan && (
            <>
              <ul className="space-y-1 text-sm">
                {plan.checks.map((item) => (
                  <li key={item.name} className="flex items-start gap-2">
                    {item.ok ? <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-success" /> : item.block ? <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" /> : <CircleAlert className="mt-0.5 h-4 w-4 shrink-0 text-warning" />}
                    <span>
                      {t(`backupMigrate.checks.${item.name}`)}
                      {!item.ok && !item.block && <span className="text-xs text-muted-foreground"> · {t("backupMigrate.warnOnly")}</span>}
                      {!item.ok && item.detail && item.name !== "disk_space" && <span className="text-xs text-muted-foreground"> · {item.detail === "probe_unavailable" ? t("backupMigrate.probeUnavailable") : serverText(item.detail, english)}</span>}
                    </span>
                  </li>
                ))}
              </ul>
              <div className="space-y-2">
                {plan.items.map((item) => {
                  const run = runs[item.artifactId];
                  const selectable = item.ready && item.action !== "manual";
                  return (
                    <label key={item.artifactId} className="flex gap-3 rounded-lg border p-3">
                      <Checkbox className="mt-1" disabled={!selectable || running} checked={chosen.has(item.artifactId)} onChange={(event) => setChosen((value) => { const next = new Set(value); if (event.target.checked) next.add(item.artifactId); else next.delete(item.artifactId); return next; })} />
                      <span className="min-w-0 flex-1 space-y-1">
                        <span className="flex flex-wrap items-center gap-2 text-sm font-medium">
                          <Badge variant="secondary">{t(`backupMigrate.steps.${item.kind}`)}</Badge>
                          {item.name}
                          {run && <Badge variant={run.state === "done" ? "success" : run.state === "failed" ? "danger" : run.state === "skipped" ? "warning" : "secondary"}>{["verifying", "preparing", "restoring"].includes(run.state) && <Loader2 className="mr-1 h-3 w-3 animate-spin" />}{t(`backupMigrate.states.${run.state}`)}</Badge>}
                        </span>
                        <span className="block text-xs text-muted-foreground">
                          {t("backupMigrate.backupOf", { at: formatTimestamp(item.createdAt), size: formatBytes(item.size) })}
                          {" · "}{item.kind === "database" ? t("backupMigrate.database", { name: item.database || "" }) : t(`backupMigrate.actions.${item.action}`, { path: item.targetPath || "" })}
                        </span>
                        {item.problems.map((problem) => <span key={problem} className={`block text-xs ${problem === "unverified" ? "text-muted-foreground" : "text-warning"}`}>{t(`backupMigrate.problems.${problem}`)}</span>)}
                        {run?.detail && <span className={`block text-xs ${run.state === "failed" ? "text-destructive" : "text-muted-foreground"}`}>{run.detail}</span>}
                      </span>
                    </label>
                  );
                })}
              </div>
              <label className="flex items-start gap-2 text-sm"><Checkbox className="mt-0.5" checked={overwrite} disabled={running} onChange={(event) => setOverwrite(event.target.checked)} />{t("backupMigrate.overwrite")}</label>
              {finished && (
                <div className="space-y-2 rounded-lg border p-3 text-sm">
                  <p className="font-medium">{t("backupMigrate.finished", { ok: doneCount, bad: badCount })}</p>
                  <p className="text-xs font-medium text-muted-foreground">{t("backupMigrate.followTitle")}</p>
                  <ul className="list-disc space-y-1 pl-5 text-xs text-muted-foreground">
                    {plan.followUp.map((code) => <li key={code}>{t(`backupMigrate.follow.${code}`, { path: plan.stageDir })}</li>)}
                  </ul>
                </div>
              )}
            </>
          )}
        </DialogBody>
        <DialogFooter>
          {plan && <span className="mr-auto text-xs text-muted-foreground">{running ? t("backupMigrate.running", { n: position, total: Object.keys(runs).length }) : t("backupMigrate.total", { n: chosen.size, size: formatBytes(chosenBytes) })}</span>}
          <Button variant="outline" disabled={running} onClick={onClose}>{t("backupMigrate.close")}</Button>
          {plan && <Button disabled={!plan.canStart || !chosen.size || running} onClick={() => void start()}>{running && <Loader2 className="mr-1 h-4 w-4 animate-spin" />}{t("backupMigrate.start")}</Button>}
        </DialogFooter>
      </DialogContent>
      {confirmDialog}
    </Dialog>
  );
}
