// The backup center: jobs, artifacts, policies, storage and restores.
import { hostChoice } from "@/lib/host-name";
import { ErrorNotice } from "@/components/error-notice";
import { ModuleTabs } from "@/components/ui/module-tabs";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { PageBarActions } from "@/components/page-bar-actions";
import { appPath } from "@/app/routes";
import { DirectoryPicker } from "@/components/directory-picker";
import { useEffect, useMemo, useState } from "react";
import { ArchiveRestore, FileArchive, FolderOpen, Loader2, RefreshCw } from "lucide-react";
import { fetchArchive } from "@/lib/backup-download";
import { v8Api, type V8BackupArtifact, type V8BackupArtifactResult, type V8BackupCreateRequest, type V8BackupJob, type V8BackupOverview, type V8BackupPolicy, type V8BackupRestoreResult, type V8BackupSource } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { BackupProtectionCard } from "@/pages/backup-protection";
import { BackupMissingCard } from "@/pages/backup/missing-card";
import { BackupCoverageCard } from "@/pages/backup-coverage";
import { HostMoveCard } from "@/pages/backup-migrate";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { createRequestId } from "@/lib/request-id";
import { backupArtifactIDFromPath } from "@/pages/backup-artifact-route";
import { useConfirm } from "@/components/confirm-dialog";
import { OffsiteTargets } from "@/pages/backup-offsite";
import { PanelDrillCard } from "@/pages/backup-panel-drill";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { artifactExtension, Artifacts, DedupToggle, type HostOption, inputClass, Overview, parseRules, Policies, ReliabilityPanel, Restore, Storage } from "@/pages/backup/panels";
import "@/i18n/pages/backup-center-page";

export function BackupCenterPage({
  pathname = "/backups",
  onNavigate,
}: {
  pathname?: string;
  onNavigate: (path: string) => void;
}) {
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const { t, tx } = useI18n();
  const [refresh, setRefresh] = useState(0);
  const hostId = useMemo(() => {
    const query = pathname.split("?", 2)[1] || "";
    return new URLSearchParams(query).get("hostId") || "";
  }, [pathname]);
  const overview = useV8Query<V8BackupOverview>((signal) => v8Api.getBackupOverview({ signal }), [refresh], { passSignal: true, dedupKey: "v88-backup-overview" });
  const artifacts = useV8Query((signal) => v8Api.listBackupArtifacts({ signal, query: hostId ? `?hostId=${encodeURIComponent(hostId)}` : undefined }), [refresh, hostId], { passSignal: true, dedupKey: `v88-backup-artifacts-${hostId || "all"}` });
  const policies = useV8Query((signal) => v8Api.listBackupPolicies({ signal }), [refresh], { passSignal: true, dedupKey: "v88-backup-policies" });
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const credentials = useV8Query((signal) => v8Api.listCredentials({ signal }), [], { passSignal: true, dedupKey: "v88-backup-credentials" });
  const artifactIdFromPath = useMemo(() => backupArtifactIDFromPath(pathname), [pathname]);
  const applicationInstanceId = useMemo(() => {
    const query = pathname.split("?", 2)[1] || "";
    return new URLSearchParams(query).get("applicationInstanceId") || "";
  }, [pathname]);
  const artifactDetail = useV8Query<V8BackupArtifact | undefined>(
    (signal) => artifactIdFromPath
      ? v8Api.getBackupArtifact(artifactIdFromPath, { signal }).then((response) => response.artifact)
      : Promise.resolve(undefined),
    [artifactIdFromPath, refresh],
    { passSignal: true, dedupKey: `v88-backup-artifact-${artifactIdFromPath || "none"}` },
  );
  const [activeTaskId, setActiveTaskId] = useState("");
  const [activeRestoreJobId, setActiveRestoreJobId] = useState("");
  const [backupJob, setBackupJob] = useState<V8BackupJob>();
  const backupJobDetail = useV8Query<V8BackupArtifactResult | undefined>(
    (signal) => backupJob?.artifactId
      ? v8Api.getBackupArtifact(backupJob.artifactId, { signal })
      : Promise.resolve(undefined),
    [backupJob?.artifactId, refresh],
    { passSignal: true, dedupKey: `v88-backup-job-${backupJob?.artifactId || "none"}` },
  );
  const taskDetail = useV8Query<Record<string, unknown> | undefined>(
    (signal) => activeTaskId
      ? v8Api.getTask(activeTaskId, { signal }).then((response) => response.task)
      : Promise.resolve(undefined),
    [activeTaskId],
    { passSignal: true, dedupKey: `v88-backup-task-${activeTaskId || "none"}` },
  );
  const backupTasks = useV8Query<{ tasks?: Array<Record<string, unknown>> }>(
    (signal) => v8Api.listTasks({ signal, query: { source: "backup", limit: 100, offset: 0 } }),
    [refresh],
    { passSignal: true, dedupKey: "v88-backup-task-list" },
  );
  const restoreDetail = useV8Query<V8BackupRestoreResult | undefined>(
    (signal) => activeRestoreJobId
      ? v8Api.getBackupRestore(activeRestoreJobId, { signal })
      : Promise.resolve(undefined),
    [activeRestoreJobId],
    { passSignal: true, dedupKey: `v88-restore-job-${activeRestoreJobId || "none"}` },
  );
  const [selected, setSelected] = useState<V8BackupArtifact>();
  // ?source=panel (from the first-run wizard) starts a Panel data backup.
  const [sourceKind, setSourceKind] = useState(() => applicationInstanceId ? "application" : new URLSearchParams(pathname.split("?", 2)[1] || "").get("source") === "panel" ? "panel" : "files");
  const [sourceName, setSourceName] = useState(() => t("backupCenterPage.directoryBackup"));
  const [sourcePath, setSourcePath] = useState("");
  const [sourceHostId, setSourceHostId] = useState(hostId);
  const [includes, setIncludes] = useState("");
  const [backupMode, setBackupMode] = useState<"all" | "pattern">("all");
  const [pickerOpen, setPickerOpen] = useState(false);
  const [nameTouched, setNameTouched] = useState(false);
  const [excludes, setExcludes] = useState("");
  const [dedup, setDedup] = useState(false);
  const [databaseEngine, setDatabaseEngine] = useState("mysql");
  const [databasePort, setDatabasePort] = useState(3306);
  const [databaseName, setDatabaseName] = useState("");
  const [databaseCredentialId, setDatabaseCredentialId] = useState("");
  const [acting, setActing] = useState(false);
  const [preflight, setPreflight] = useState<{ status?: string; checks?: Array<Record<string, string>> }>({});
  const [backupPlan, setBackupPlan] = useState<Record<string, unknown>>();
  const [restoreTarget, setRestoreTarget] = useState("");
  const [restoreTargetDatabase, setRestoreTargetDatabase] = useState("");
  const [restorePlan, setRestorePlan] = useState<Record<string, unknown>>();
  const [restoreOverwrite, setRestoreOverwrite] = useState(false);
  const [policyDraft, setPolicyDraft] = useState<V8BackupPolicy>(() => ({
    id: "",
    name: t("backupCenterPage.dailyDirectoryBackup"),
    source: { id: "policy-files", kind: "files", name: t("backupCenterPage.directory"), path: "", engine: "", port: 0, database: "", credentialId: "", hostId: "", applicationInstanceId: "", includes: [], excludes: [] },
    storageId: "local",
    schedule: "daily",
    cron: "",
    retentionCount: 7,
    maxAgeDays: 30,
    enabled: true,
  }));
  const hostOptions = useMemo(() => ((hosts.data?.hosts || []) as HostOption[]).filter((item) => item.enabled !== false), [hosts.data]);

  const section = useMemo(() => {
    if (pathname.includes("/policies")) return "policies";
    if (pathname.includes("/storage")) return "storage";
    if (pathname.includes("/restore")) return "restore";
    if (pathname.includes("/artifacts")) return "artifacts";
    return "overview";
  }, [pathname]);

  useEffect(() => {
    // A deleted archive drops out of the selection; the one named in the URL
    // stays even when a cached list does not include it yet.
    if (selected && selected.id !== artifactIdFromPath && artifacts.data && !artifacts.data.artifacts.some((item) => item.id === selected.id)) setSelected(undefined);
  }, [artifacts.data, selected, artifactIdFromPath]);

  useEffect(() => {
    if (hostId) setSourceHostId(hostId);
  }, [hostId]);

  useEffect(() => {
    if (nameTouched) return;
    const host = ((hosts.data?.hosts || []) as HostOption[]).find((item) => item.id === sourceHostId);
    const base = sourceKind === "files" ? sourcePath.split("/").filter(Boolean).pop() || "" : sourceKind === "database" ? databaseName : "panel";
    const prefix = sourceKind === "files" && host ? `${host.name || host.address}-` : "";
    setSourceName(base ? `${prefix}${base}` : t("backupCenterPage.directoryBackup"));
  }, [nameTouched, sourceKind, sourcePath, sourceHostId, databaseName, hosts.data, tx]);

  useEffect(() => {
    if (artifactDetail.data) setSelected(artifactDetail.data);
  }, [artifactDetail.data]);

  useEffect(() => { setRestorePlan(undefined); setRestoreOverwrite(false); }, [selected?.id]);

  useEffect(() => {
    if (activeTaskId || !backupTasks.data) return;
    const tasks = Array.isArray(backupTasks.data.tasks) ? backupTasks.data.tasks : [];
    const active = tasks.find((item) => ["queued", "running", "paused", "cancelling"].includes(String(item.status || "").toLowerCase()));
    const candidate = active;
    if (!candidate?.id) return;
    const taskId = String(candidate.id);
    setActiveTaskId(taskId);
    try {
      const source = JSON.parse(String(candidate.sourceId || "")) as { operation?: string; restoreJobId?: string };
      if (source.operation === "restore" || source.operation === "rollback") setActiveRestoreJobId(String(source.restoreJobId || ""));
      else setActiveRestoreJobId("");
    } catch {
      setActiveRestoreJobId("");
    }
  }, [activeTaskId, backupTasks.data]);

  const activeTask = taskDetail.data;
  const restoreJob = restoreDetail.data?.restore;
  const activeStatus = String(activeTask?.status || "").toLowerCase();
  useTaskPolling({
    enabled: Boolean(activeTaskId && !["success", "failed", "cancelled", "interrupted"].includes(activeStatus)),
    intervalMs: 2500,
    onPoll: () => {
      taskDetail.reload();
      backupJobDetail.reload();
      restoreDetail.reload();
      reload();
    },
  });

  useEffect(() => {
    setSourceKind(applicationInstanceId ? "application" : "files");
    setSourcePath("");
    setPreflight({});
    setBackupPlan(undefined);
  }, [applicationInstanceId]);

  function reload() { setRefresh((value) => value + 1); }
  function resetPlan() { setPreflight({}); setBackupPlan(undefined); }

  function missingApplication() {
    if (sourceKind === "application" && !applicationInstanceId) {
      toast(t("backupCenterPage.noApplicationInstance"), t("backupCenterPage.openTheBackupCenter"));
      return true;
    }
    return false;
  }

  async function runPreflight() {
    if (missingApplication()) return;
    setActing(true);
    try {
      const response = await v8Api.preflightBackup({ source: sourceFromForm(), storageId: "local" });
      setPreflight({ status: response.status, checks: response.checks as Array<Record<string, string>> });
      setBackupPlan(undefined);
      toast(response.status === "BLOCKED" ? t("backupCenterPage.preflightBlocked") : t("backupCenterPage.preflightComplete"), response.status);
    } catch (error) { toast(t("backupCenterPage.preflightFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function runPlan() {
    if (missingApplication()) return;
    setActing(true);
    try {
      const response = await v8Api.planBackup({ source: sourceFromForm(), storageId: "local" });
      setBackupPlan(response.plan);
      toast(response.plan.canExecute ? t("backupCenterPage.planReady") : t("backupCenterPage.planBlocked"), String(response.plan.status || ""));
    } catch (error) { toast(t("backupCenterPage.planningFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function createBackup() {
    if (missingApplication()) return;
    if (sourceKind === "database" && (!sourceHostId || !databaseName.trim() || !databaseCredentialId)) { toast(t("backupCenterPage.databaseDetailsMissing"), t("backupCenterPage.chooseAHostAnd")); return; }
    if (sourceKind !== "database" && sourceKind !== "application" && !sourcePath.trim()) { toast(t("backupCenterPage.enterASourcePath"), t("backupCenterPage.theBackupSourceCannot")); return; }
    if (preflight.status === "BLOCKED") { toast(t("backupCenterPage.cannotBackUp"), t("backupCenterPage.fixTheBlockedPreflight")); return; }
    if (!backupPlan || backupPlan.canExecute !== true) { toast(t("backupCenterPage.cannotBackUp"), t("backupCenterPage.runThePreflightAnd")); return; }
    if (!(await confirm(t("backupCenterPage.aNewBackupArchive"), { title: t("backupCenterPage.createBackup"), confirmLabel: t("backupCenterPage.createBackup2") }))) return;
    setActing(true);
    try {
      const payload: V8BackupCreateRequest = { source: sourceFromForm(), planId: String(backupPlan.id || ""), storageId: "local", policyId: "", confirm: true, idempotencyKey: createRequestId() };
      const response = await v8Api.createBackupArtifact(payload);
      setActiveTaskId(String(response.task?.id || ""));
      setActiveRestoreJobId("");
      setRestorePlan(undefined);
      setBackupJob(response.backupJob);
      toast(t("backupCenterPage.backupStarted"), t("backupCenterPage.verifyTheArchiveIn"));
      reload();
      onNavigate("/backups/artifacts");
    } catch (error) { toast(t("backupCenterPage.backupFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function quickBackup() {
    if (missingApplication()) return;
    if (sourceKind === "files" && !sourcePath.trim()) { toast(t("backupCenterPage.chooseADirectory"), t("backupCenterPage.enterOrBrowseTo")); return; }
    if (sourceKind === "files" && sourceHostId && backupMode === "pattern" && !parseRules(includes).length) { toast(t("backupCenterPage.addAPattern"), t("backupCenterPage.eGConf")); return; }
    if (sourceKind === "database" && (!sourceHostId || !databaseName.trim() || !databaseCredentialId)) { toast(t("backupCenterPage.databaseDetailsMissing"), t("backupCenterPage.chooseAHostAnd2")); return; }
    setActing(true);
    try {
      const source = sourceFromForm();
      const check = await v8Api.preflightBackup({ source, storageId: "local" });
      setPreflight({ status: check.status, checks: check.checks as Array<Record<string, string>> });
      if (check.status === "BLOCKED") return;
      const planned = await v8Api.planBackup({ source, storageId: "local" });
      setBackupPlan(planned.plan);
      if (planned.plan.canExecute !== true) {
        toast(t("backupCenterPage.cannotBackUpYet"), (Array.isArray(planned.plan.warnings) ? planned.plan.warnings.map(String).join("；") : "") || String(planned.plan.status || ""));
        return;
      }
      const what = sourceKind === "files" ? `${selectedHost ? selectedHost.name || selectedHost.address : t("backupCenterPage.panelServer")}:${sourcePath}${backupMode === "pattern" && sourceHostId ? `（${parseRules(includes).join(", ")}）` : ""}` : sourceKind === "database" ? databaseName : t("backupCenterPage.panelData");
      if (!(await confirm(t("backupCenterPage.backUpItWill", { what }), { title: t("backupCenterPage.startBackup"), confirmLabel: t("backupCenterPage.start") }))) return;
      const response = await v8Api.createBackupArtifact({ source, planId: String(planned.plan.id || ""), storageId: "local", policyId: "", confirm: true, idempotencyKey: createRequestId() });
      setActiveTaskId(String(response.task?.id || ""));
      setActiveRestoreJobId("");
      setRestorePlan(undefined);
      setBackupJob(response.backupJob);
      toast(t("backupCenterPage.backupStarted2"), t("backupCenterPage.progressIsShownAt"));
      reload();
    } catch (error) { toast(t("backupCenterPage.backupFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  function sourceFromForm(): V8BackupSource {
    const files = sourceKind === "files";
    return { id: `${sourceKind}-${sourceName}`, kind: sourceKind, name: sourceName, path: sourceKind === "database" ? "" : sourcePath, engine: sourceKind === "database" ? databaseEngine : "", port: sourceKind === "database" ? databasePort : 0, database: sourceKind === "database" ? databaseName : "", credentialId: sourceKind === "database" ? databaseCredentialId : "", hostId: sourceKind === "database" || files ? sourceHostId : "", applicationInstanceId, includes: files && sourceHostId && backupMode === "pattern" ? parseRules(includes) : [], excludes: files && sourceHostId ? parseRules(excludes) : [], dedup: Boolean(files && sourceHostId && dedup) };
  }

  async function verify(item: V8BackupArtifact) {
    setActing(true);
    try { await v8Api.verifyBackupArtifact(item.id); toast(t("backupCenterPage.verified"), t("backupCenterPage.verified2", { name: item.name })); reload(); }
    catch (error) { toast(t("backupCenterPage.verificationFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function download(item: V8BackupArtifact) {
    setActing(true);
    try {
      const response = await fetchArchive(item, v8Api);
      if (item.verification !== "verified") reload();
      const url = URL.createObjectURL(await response.blob());
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = `${item.name || item.id}.${artifactExtension(item.format)}`.replace(/[\\/:*?"<>|]+/g, "_");
      anchor.click();
      URL.revokeObjectURL(url);
      toast(t("backupCenterPage.downloadStarted"), item.name);
    } catch (error) { toast(t("backupCenterPage.downloadFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function remove(item: V8BackupArtifact) {
    if (!(await confirm(t("backupCenterPage.deletingCannotBeUndone", { name: item.name }), { title: t("backupCenterPage.deleteArchive"), confirmLabel: t("backupCenterPage.delete"), destructive: true }))) return;
    setActing(true);
    try { await v8Api.deleteBackupArtifact(item.id, { confirm: true }); toast(t("backupCenterPage.archiveDeleted"), item.name); setSelected(undefined); reload(); }
    catch (error) { toast(t("backupCenterPage.deleteBlocked"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  const remoteDirectory = Boolean(selected && selected.source.kind === "files" && selected.source.hostId);

  async function createRestorePlan() {
    if (!selected) { toast(t("backupCenterPage.nothingToRestore"), t("backupCenterPage.selectAVerifiedArchive")); return; }
    if (selected.source.kind === "database" && !restoreTargetDatabase.trim()) { toast(t("backupCenterPage.targetMissing"), t("backupCenterPage.enterTheTargetDatabase")); return; }
    if (selected.source.kind !== "database" && selected.source.kind !== "application" && !remoteDirectory && !restoreTarget.trim()) { toast(t("backupCenterPage.targetMissing"), t("backupCenterPage.enterTheTargetPath")); return; }
    setActing(true);
    try { const response = await v8Api.planBackupRestore({ artifactId: selected.id, targetPath: restoreTarget, targetDatabase: restoreTargetDatabase }); setRestorePlan(response.plan); setRestoreOverwrite(false); onNavigate("/backups/restore"); }
    catch (error) { toast(t("backupCenterPage.restorePlanFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function quickRestore() {
    if (!selected) { toast(t("backupCenterPage.chooseAnArchive"), t("backupCenterPage.clickRestoreInThe")); return; }
    if (selected.source.kind === "database" && !restoreTargetDatabase.trim()) { toast(t("backupCenterPage.enterTheTargetDatabase2")); return; }
    if (selected.source.kind !== "database" && selected.source.kind !== "application" && !remoteDirectory && !restoreTarget.trim()) { toast(t("backupCenterPage.enterTheRestoreDirectory")); return; }
    setActing(true);
    try {
      if (selected.verification !== "verified") await v8Api.verifyBackupArtifact(selected.id);
      const planned = await v8Api.planBackupRestore({ artifactId: selected.id, targetPath: restoreTarget, targetDatabase: restoreTargetDatabase });
      const plan = planned.plan;
      setRestorePlan(plan);
      if (plan.canExecute !== true) { toast(t("backupCenterPage.cannotRestoreYet"), (Array.isArray(plan.warnings) ? plan.warnings.map(String).join("；") : "") || String(plan.status || "")); return; }
      const conflicts = Array.isArray(plan.conflicts) ? plan.conflicts.length : 0;
      const where = String(plan.targetPath || plan.targetDatabase || restoreTarget || "—");
      const message = conflicts > 0
        ? t("backupCenterPage.alreadyExistsFilesIn", { where, safety: plan.requiresSafetyBackup ? t("backupCenterPage.aSafetyBackupIs") : "" })
        : t("backupCenterPage.restoreTo", { name: selected.name, where });
      if (!(await confirm(message, { title: t("backupCenterPage.startRestore"), confirmLabel: t("backupCenterPage.restore"), destructive: conflicts > 0 }))) return;
      const response = await v8Api.executeBackupRestore(selected.id, { targetPath: restoreTarget, targetDatabase: restoreTargetDatabase, confirm: true, force: conflicts > 0, safetyBackupReady: false, idempotencyKey: createRequestId() });
      setBackupJob(undefined);
      setActiveTaskId(String(response.task?.id || ""));
      setActiveRestoreJobId(String(response.restore?.id || ""));
      toast(t("backupCenterPage.restoreStarted"), t("backupCenterPage.progressIsShownAt2"));
      reload();
    } catch (error) { toast(t("backupCenterPage.restoreFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function executeRestore() {
    if (!selected || !restorePlan) return;
    const conflicts = Array.isArray(restorePlan.conflicts) ? restorePlan.conflicts.length : 0;
    if (conflicts > 0 && !restoreOverwrite) { toast(t("backupCenterPage.targetConflict"), t("backupCenterPage.tickAllowOverwriteOr")); return; }
    const message = conflicts > 0
      ? t("backupCenterPage.theTargetExistsFiles", { safety: restorePlan.requiresSafetyBackup ? t("backupCenterPage.aSafetyBackupIs2") : "" })
      : t("backupCenterPage.theArchiveWillBe", { target: String(restorePlan.targetPath || restorePlan.targetDatabase || restoreTarget || "—") });
    if (!(await confirm(message, { title: t("backupCenterPage.runRestore"), confirmLabel: t("backupCenterPage.restore2"), destructive: true }))) return;
    setActing(true);
    try {
      const response = await v8Api.executeBackupRestore(selected.id, { targetPath: restoreTarget, targetDatabase: restoreTargetDatabase, confirm: true, force: conflicts > 0 && restoreOverwrite, safetyBackupReady: false, idempotencyKey: createRequestId() });
      setBackupJob(undefined);
      setActiveTaskId(String(response.task?.id || ""));
      setActiveRestoreJobId(String(response.restore?.id || ""));
      toast(t("backupCenterPage.restoreStarted2"), t("backupCenterPage.trackPhasesCancelOr"));
      reload();
    }
    catch (error) { toast(t("backupCenterPage.restoreBlocked"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function cancelActive() {
    if (!activeTaskId) return;
    setActing(true);
    try {
      if (activeRestoreJobId) await v8Api.cancelBackupRestore(activeRestoreJobId);
      else await v8Api.cancelBackupTask(activeTaskId);
      toast(t("backupCenterPage.cancellationRequested"), t("backupCenterPage.theTaskStopsAt"));
      taskDetail.reload();
      restoreDetail.reload();
    } catch (error) { toast(t("backupCenterPage.cancelFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function retryActive() {
    if (!activeTaskId) return;
    setActing(true);
    try {
      if (activeRestoreJobId) {
        const response = await v8Api.retryBackupRestore(activeRestoreJobId);
        setActiveTaskId(String(response.task?.id || activeTaskId));
        setActiveRestoreJobId(String(response.restore?.id || activeRestoreJobId));
      } else {
        const response = await v8Api.retryBackupTask(activeTaskId);
        setActiveTaskId(String(response.task?.id || activeTaskId));
      }
      toast(t("backupCenterPage.retryCreated"), t("backupCenterPage.theFailedAttemptStays"));
      reload();
    } catch (error) { toast(t("backupCenterPage.retryFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function rollbackActive() {
    if (!activeRestoreJobId) return;
    setActing(true);
    try {
      const response = await v8Api.rollbackBackupRestore(activeRestoreJobId);
      setActiveTaskId(String(response.task?.id || activeTaskId));
      toast(t("backupCenterPage.rollbackStarted"), t("backupCenterPage.restoringThePreRestore"));
      reload();
    } catch (error) { toast(t("backupCenterPage.rollbackFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function savePolicy() {
    if (!policyDraft.source.path.trim()) { toast(t("backupCenterPage.policyPathIsRequired"), t("backupCenterPage.enterAnAbsolutePath")); return; }
    if (policyDraft.schedule === "cron" && !policyDraft.cron.trim()) { toast(t("backupCenterPage.enterACronExpression"), "0 3 * * *"); return; }
    setActing(true);
    try { await v8Api.createBackupPolicy(policyDraft); toast(t("backupCenterPage.policySaved"), policyDraft.name); reload(); }
    catch (error) { toast(t("backupCenterPage.savingThePolicyFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function togglePolicy(policy: Record<string, unknown>) {
    const id = String(policy.id || "");
    if (!id) return;
    setActing(true);
    try {
      if (policy.enabled) await v8Api.disableBackupPolicy(id);
      else await v8Api.enableBackupPolicy(id);
      toast(policy.enabled ? t("backupCenterPage.policyDisabled") : t("backupCenterPage.policyEnabled"), String(policy.name || id));
      reload();
    } catch (error) { toast(t("backupCenterPage.actionFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function deletePolicy(policy: Record<string, unknown>) {
    const id = String(policy.id || "");
    if (!id || !(await confirm(t("backupCenterPage.deletePolicyExistingArchives", { name: String(policy.name || id) }), { title: t("backupCenterPage.deletePolicy"), confirmLabel: t("backupCenterPage.delete"), destructive: true }))) return;
    setActing(true);
    try { await v8Api.deleteBackupPolicy(id, { confirm: true }); toast(t("backupCenterPage.policyDeleted"), String(policy.name || id)); reload(); }
    catch (error) { toast(t("backupCenterPage.deleteFailed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  const items = artifacts.data?.artifacts || [];
  const selectedHost = hostOptions.find((item) => item.id === sourceHostId);
  return (
    <div className="space-y-6">
      {confirmDialog}
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">{t("backupCenterPage.backupRestore")}</p>
          <p className="mt-1 text-sm text-muted-foreground">{t("backupCenterPage.backupSourcesArchivesIntegrity")}</p>
        </div>
        <PageBarActions><Button variant="outline" onClick={reload} disabled={acting}><RefreshCw className="h-4 w-4" />{t("backupCenterPage.refresh")}</Button></PageBarActions>
      </div>
      <ModuleTabs label={t("moduleTabs.backup")} value={section} onValueChange={(next) => onNavigate(next === "overview" ? "/backups" : `/backups/${next}`)}
        items={[{ value: "overview", label: t("backupCenterPage.overview") }, { value: "artifacts", label: t("backupCenterPage.archives") }, { value: "restore", label: t("backupCenterPage.restore") }, { value: "policies", label: t("backupCenterPage.policies") }, { value: "storage", label: t("backupCenterPage.storage") }]} />

      {(overview.error || artifacts.error || policies.error || artifactDetail.error) && <ErrorNotice compact error={overview.error || artifacts.error || policies.error || artifactDetail.error} onRetry={reload} />}
      {(activeTaskId || backupJob || restoreJob) && <ReliabilityPanel tx={tx} task={activeTask} backupJob={backupJobDetail.data?.backupJob || backupJob} restoreJob={restoreJob} acting={acting} onCancel={() => void cancelActive()} onRetry={() => void retryActive()} onRollback={() => void rollbackActive()} />}
      {applicationInstanceId && <Card className="border-primary/30 bg-primary/5"><CardContent className="pt-5 text-sm">{t("backupCenterPage.backingUpThisApp")}</CardContent></Card>}

      {section === "overview" && <>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><FileArchive className="h-4 w-4 text-primary" />{t("backupCenterPage.manualBackup")}</CardTitle>
          <CardDescription>{t("backupCenterPage.pickAHostAnd")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {!applicationInstanceId && (
            <TabBar>
              {([["files", t("backupCenterPage.directoryFiles")], ["database", t("backupCenterPage.database")], ["panel", t("backupCenterPage.panelData2")]] as const).map(([value, label]) => (
                <TabBarItem key={value} active={sourceKind === value} onClick={() => { setSourceKind(value); resetPlan(); }}>{label}</TabBarItem>
              ))}
            </TabBar>
          )}
          {sourceKind === "files" && (
            <>
              <div className="grid items-end gap-3 md:grid-cols-[minmax(0,240px)_minmax(0,1fr)]">
                <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{t("backupCenterPage.host")}</span><Select className={`w-auto ${inputClass}`} value={sourceHostId} onChange={(event) => { setSourceHostId(event.target.value); setSourcePath(""); resetPlan(); }}><option value="">{t("backupCenterPage.thePanelServer")}</option>{hostOptions.map((item) => <option key={item.id} value={item.id}>{hostChoice(item, hostOptions)}</option>)}</Select></label>
                <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{t("backupCenterPage.directoryToBackUp")}</span>
                  <span className="flex gap-2">
                    <Input className={`w-auto ${inputClass} font-mono`} value={sourcePath} placeholder={/windows/i.test(String(selectedHost?.os || "")) ? "C:/www/site" : "/var/www/site"} onChange={(event) => { setSourcePath(event.target.value); resetPlan(); }} />
                    {sourceHostId && <Button type="button" variant="outline" className="h-10 shrink-0" onClick={() => setPickerOpen(true)}><FolderOpen className="h-4 w-4" />{t("backupCenterPage.browse")}</Button>}
                  </span>
                </label>
              </div>
              {sourceHostId && (
                <div className="grid gap-2 sm:grid-cols-2">
                  {([["all", t("backupCenterPage.packTheWholeDirectory"), t("backupCenterPage.everyFileAndSubdirectory")], ["pattern", t("backupCenterPage.pickFilesByPattern"), t("backupCenterPage.onlyMatchingFilesE")]] as const).map(([value, title, hint]) => (
                    <PlainButton key={value} type="button" onClick={() => { setBackupMode(value); resetPlan(); }} className={`rounded-xl border p-3 text-left text-sm transition-colors ${backupMode === value ? "border-primary bg-primary/5" : "hover:bg-muted/50"}`}>
                      <p className="font-medium">{title}</p>
                      <p className="mt-0.5 text-xs text-muted-foreground">{hint}</p>
                    </PlainButton>
                  ))}
                </div>
              )}
              {sourceHostId && backupMode === "pattern" && (
                <div className="space-y-2">
                  <Input className={`w-auto ${inputClass} font-mono`} value={includes} placeholder="*.conf, *.sql" onChange={(event) => { setIncludes(event.target.value); resetPlan(); }} />
                  <div className="flex flex-wrap gap-1.5">
                    {["*.conf", "*.sql", "*.log", "*.php", "*.html", "*.json", "*.yml"].map((pattern) => (
                      <PlainButton key={pattern} type="button" onClick={() => { const current = parseRules(includes); if (!current.includes(pattern)) setIncludes([...current, pattern].join(", ")); resetPlan(); }} className="rounded-full border border-border/80 px-2.5 py-0.5 font-mono text-xs text-muted-foreground hover:border-primary/50 hover:text-primary">+ {pattern}</PlainButton>
                    ))}
                  </div>
                  <p className="text-xs text-muted-foreground">{t("backupCenterPage.separateRulesWithCommas")}</p>
                </div>
              )}
              {sourceHostId && (
                <details className="text-sm">
                  <summary className="cursor-pointer text-muted-foreground">{t("backupCenterPage.exclusionsOptional")}</summary>
                  <Input className={`w-auto ${inputClass} mt-2 font-mono`} value={excludes} placeholder="node_modules, *.log, cache" onChange={(event) => { setExcludes(event.target.value); resetPlan(); }} />
                </details>
              )}
              {sourceHostId && <DedupToggle tx={tx} checked={dedup} onChange={(value) => { setDedup(value); resetPlan(); }} />}
            </>
          )}
          {sourceKind === "database" && (
            <div className="grid items-end gap-3 md:grid-cols-2 xl:grid-cols-4">
              <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{t("backupCenterPage.host")}</span><Select className={`w-auto ${inputClass}`} value={sourceHostId} onChange={(event) => { setSourceHostId(event.target.value); resetPlan(); }}><option value="">{t("backupCenterPage.chooseAHost")}</option>{hostOptions.map((item) => <option key={item.id} value={item.id}>{hostChoice(item, hostOptions)}</option>)}</Select></label>
              <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{t("backupCenterPage.enginePort")}</span><span className="flex gap-2"><Select className={`w-auto ${inputClass}`} value={databaseEngine} onChange={(event) => { const value = event.target.value; setDatabaseEngine(value); setDatabasePort(value === "postgresql" ? 5432 : 3306); resetPlan(); }}><option value="mysql">MySQL</option><option value="mariadb">MariaDB</option><option value="postgresql">PostgreSQL</option></Select><Input className={`${inputClass} w-24`} type="number" min={1} max={65535} value={databasePort} onChange={(event) => setDatabasePort(Number(event.target.value))} /></span></label>
              <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{t("backupCenterPage.database2")}</span><Input className={`w-auto ${inputClass}`} value={databaseName} placeholder="app" onChange={(event) => { setDatabaseName(event.target.value); resetPlan(); }} /></label>
              <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{t("backupCenterPage.account")}</span><Select className={`w-auto ${inputClass}`} value={databaseCredentialId} onChange={(event) => { setDatabaseCredentialId(event.target.value); resetPlan(); }}><option value="">{t("backupCenterPage.chooseASavedAccount")}</option>{credentials.data?.credentials.map((item) => <option key={item.id} value={item.id}>{item.displayName || item.id}</option>)}</Select></label>
              <p className="text-xs text-muted-foreground md:col-span-2 xl:col-span-4">{t("backupCenterPage.accountsConnectedOnThe")}</p>
            </div>
          )}
          {sourceKind === "panel" && <p className="text-sm text-muted-foreground">{t("backupCenterPage.thePanelAlreadyBacks")}<a className="text-primary hover:underline" href={appPath("/settings/system")}>{t("backupCenterPage.settingsSystemPanelData")}</a>{t("backupCenterPage.useThisToKeep")}</p>}
          <div className="flex flex-wrap items-center gap-3 border-t pt-4">
            <label className="flex min-w-0 flex-1 items-center gap-2 text-sm"><span className="shrink-0 text-muted-foreground">{t("backupCenterPage.name")}</span><Input className={`${inputClass} max-w-sm`} value={sourceName} onChange={(event) => { setSourceName(event.target.value); setNameTouched(true); }} /></label>
            <Button onClick={() => void quickBackup()} disabled={acting}>{acting ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArchiveRestore className="h-4 w-4" />}{t("backupCenterPage.startBackup")}</Button>
          </div>
          {preflight.status === "BLOCKED" && (
            <div className="rounded-xl border border-destructive/30 bg-destructive/5 p-3 text-sm">
              <p className="font-medium text-destructive">{t("backupCenterPage.cannotBackUpYet2")}</p>
              <ul className="mt-1 list-disc pl-5 text-muted-foreground">{preflight.checks?.filter((check) => String(check.status || "").toUpperCase() !== "PASS" && String(check.status || "").toUpperCase() !== "OK").map((check) => <li key={check.key}>{check.detail || check.key}</li>)}</ul>
            </div>
          )}
        </CardContent>
      </Card>
      <Overview tx={tx} overview={hostId ? undefined : overview.data} artifacts={items} onNavigate={onNavigate} />
      {!hostId && <BackupProtectionCard hosts={hostOptions} refresh={refresh} />}
      {!hostId && policies.data && <BackupMissingCard hosts={hostOptions} policies={(policies.data.policies || []) as unknown as V8BackupPolicy[]} onAdded={reload} onNavigate={onNavigate} />}
      {!hostId && <BackupCoverageCard refresh={refresh} onStorage={() => onNavigate("/backups/storage")} />}
      </>}
      {section === "artifacts" && <Artifacts tx={tx} refresh={refresh} reload={reload} loading={artifacts.loading} failed={Boolean(artifacts.error)} items={items} selected={selected} setSelected={setSelected} acting={acting} verify={verify} download={download} remove={remove} onNavigate={onNavigate} setRestoreTarget={setRestoreTarget} hosts={hostOptions} />}
      {section === "policies" && <Policies tx={tx} policies={policies.data?.policies || []} draft={policyDraft} setDraft={setPolicyDraft} save={savePolicy} toggle={togglePolicy} remove={deletePolicy} acting={acting} hosts={hostOptions} />}
      {section === "storage" && <><Storage tx={tx} overview={overview.data} /><OffsiteTargets refresh={refresh} reload={reload} policies={policies.data?.policies || []} /><PanelDrillCard refresh={refresh} /></>}
      {section === "restore" && <><Restore tx={tx} selected={selected} remoteDirectory={remoteDirectory} target={restoreTarget} setTarget={setRestoreTarget} targetDatabase={restoreTargetDatabase} setTargetDatabase={setRestoreTargetDatabase} plan={restorePlan} overwrite={restoreOverwrite} setOverwrite={setRestoreOverwrite} planRestore={createRestorePlan} execute={quickRestore} acting={acting} /><HostMoveCard hosts={hostOptions} /></>}

      {sourceHostId && <DirectoryPicker hostId={sourceHostId} open={pickerOpen} initialPath={sourcePath || "/"} onPick={(value) => { setSourcePath(value); resetPlan(); }} onClose={() => setPickerOpen(false)} />}
    </div>
  );
}
