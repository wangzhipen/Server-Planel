// The backup center: jobs, artifacts, policies, storage and restores.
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
  const [sourceName, setSourceName] = useState(() => tx("目录备份", "Directory backup"));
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
    name: tx("每日目录备份", "Daily directory backup"),
    source: { id: "policy-files", kind: "files", name: tx("目录", "Directory"), path: "", engine: "", port: 0, database: "", credentialId: "", hostId: "", applicationInstanceId: "", includes: [], excludes: [] },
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
    setSourceName(base ? `${prefix}${base}` : tx("目录备份", "Directory backup"));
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
      toast(tx("缺少应用实例", "No application instance"), tx("请从应用实例详情进入备份中心", "Open the backup center from an application instance"));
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
      toast(response.status === "BLOCKED" ? tx("预检被阻止", "Preflight blocked") : tx("预检完成", "Preflight complete"), response.status);
    } catch (error) { toast(tx("预检失败", "Preflight failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function runPlan() {
    if (missingApplication()) return;
    setActing(true);
    try {
      const response = await v8Api.planBackup({ source: sourceFromForm(), storageId: "local" });
      setBackupPlan(response.plan);
      toast(response.plan.canExecute ? tx("计划已生成", "Plan ready") : tx("计划被阻止", "Plan blocked"), String(response.plan.status || ""));
    } catch (error) { toast(tx("计划生成失败", "Planning failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function createBackup() {
    if (missingApplication()) return;
    if (sourceKind === "database" && (!sourceHostId || !databaseName.trim() || !databaseCredentialId)) { toast(tx("数据库参数不完整", "Database details missing"), tx("请选择主机、凭据并填写数据库名", "Choose a host and credential and enter the database name")); return; }
    if (sourceKind !== "database" && sourceKind !== "application" && !sourcePath.trim()) { toast(tx("请输入源路径", "Enter a source path"), tx("备份源不能为空", "The backup source cannot be empty")); return; }
    if (preflight.status === "BLOCKED") { toast(tx("不能执行备份", "Cannot back up"), tx("请先修复 BLOCKED 预检项", "Fix the BLOCKED preflight checks first")); return; }
    if (!backupPlan || backupPlan.canExecute !== true) { toast(tx("不能执行备份", "Cannot back up"), tx("请先完成预检并生成可执行计划", "Run the preflight and create an executable plan first")); return; }
    if (!(await confirm(tx("系统将生成新的备份归档并写入本地存储。", "A new backup archive will be written to local storage."), { title: tx("确认创建备份", "Create backup"), confirmLabel: tx("创建备份", "Create backup") }))) return;
    setActing(true);
    try {
      const payload: V8BackupCreateRequest = { source: sourceFromForm(), planId: String(backupPlan.id || ""), storageId: "local", policyId: "", confirm: true, idempotencyKey: createRequestId() };
      const response = await v8Api.createBackupArtifact(payload);
      setActiveTaskId(String(response.task?.id || ""));
      setActiveRestoreJobId("");
      setRestorePlan(undefined);
      setBackupJob(response.backupJob);
      toast(tx("备份已创建", "Backup started"), tx("完成后可在归档详情中执行完整性校验", "Verify the archive in its details once it completes"));
      reload();
      onNavigate("/backups/artifacts");
    } catch (error) { toast(tx("备份失败", "Backup failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function quickBackup() {
    if (missingApplication()) return;
    if (sourceKind === "files" && !sourcePath.trim()) { toast(tx("请选择目录", "Choose a directory"), tx("填写或浏览选择要备份的目录", "Enter or browse to the directory to back up")); return; }
    if (sourceKind === "files" && sourceHostId && backupMode === "pattern" && !parseRules(includes).length) { toast(tx("请填写通配符", "Add a pattern"), tx("例如 *.conf", "e.g. *.conf")); return; }
    if (sourceKind === "database" && (!sourceHostId || !databaseName.trim() || !databaseCredentialId)) { toast(tx("数据库参数不完整", "Database details missing"), tx("请选择主机、账号并填写数据库名", "Choose a host and account and enter the database name")); return; }
    setActing(true);
    try {
      const source = sourceFromForm();
      const check = await v8Api.preflightBackup({ source, storageId: "local" });
      setPreflight({ status: check.status, checks: check.checks as Array<Record<string, string>> });
      if (check.status === "BLOCKED") return;
      const planned = await v8Api.planBackup({ source, storageId: "local" });
      setBackupPlan(planned.plan);
      if (planned.plan.canExecute !== true) {
        toast(tx("暂时不能备份", "Cannot back up yet"), (Array.isArray(planned.plan.warnings) ? planned.plan.warnings.map(String).join("；") : "") || String(planned.plan.status || ""));
        return;
      }
      const what = sourceKind === "files" ? `${selectedHost ? selectedHost.name || selectedHost.address : tx("面板服务器", "panel server")}:${sourcePath}${backupMode === "pattern" && sourceHostId ? `（${parseRules(includes).join(", ")}）` : ""}` : sourceKind === "database" ? databaseName : tx("面板数据", "panel data");
      if (!(await confirm(tx("将备份 {what}，完成后可在「归档」中下载或恢复。", "Back up {what}? It will appear under Archives when done.", { what }), { title: tx("开始备份", "Start backup"), confirmLabel: tx("开始", "Start") }))) return;
      const response = await v8Api.createBackupArtifact({ source, planId: String(planned.plan.id || ""), storageId: "local", policyId: "", confirm: true, idempotencyKey: createRequestId() });
      setActiveTaskId(String(response.task?.id || ""));
      setActiveRestoreJobId("");
      setRestorePlan(undefined);
      setBackupJob(response.backupJob);
      toast(tx("备份已开始", "Backup started"), tx("进度显示在页面上方", "Progress is shown at the top"));
      reload();
    } catch (error) { toast(tx("备份失败", "Backup failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  function sourceFromForm(): V8BackupSource {
    const files = sourceKind === "files";
    return { id: `${sourceKind}-${sourceName}`, kind: sourceKind, name: sourceName, path: sourceKind === "database" ? "" : sourcePath, engine: sourceKind === "database" ? databaseEngine : "", port: sourceKind === "database" ? databasePort : 0, database: sourceKind === "database" ? databaseName : "", credentialId: sourceKind === "database" ? databaseCredentialId : "", hostId: sourceKind === "database" || files ? sourceHostId : "", applicationInstanceId, includes: files && sourceHostId && backupMode === "pattern" ? parseRules(includes) : [], excludes: files && sourceHostId ? parseRules(excludes) : [], dedup: Boolean(files && sourceHostId && dedup) };
  }

  async function verify(item: V8BackupArtifact) {
    setActing(true);
    try { await v8Api.verifyBackupArtifact(item.id); toast(tx("校验通过", "Verified"), tx("{name} 已验证", "{name} verified", { name: item.name })); reload(); }
    catch (error) { toast(tx("校验失败", "Verification failed"), errorMessage(error, t)); }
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
      toast(tx("下载已开始", "Download started"), item.name);
    } catch (error) { toast(tx("下载失败", "Download failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function remove(item: V8BackupArtifact) {
    if (!(await confirm(tx("删除归档「{name}」后不可恢复。", "Deleting “{name}” cannot be undone.", { name: item.name }), { title: tx("确认删除", "Delete archive"), confirmLabel: tx("删除", "Delete"), destructive: true }))) return;
    setActing(true);
    try { await v8Api.deleteBackupArtifact(item.id, { confirm: true }); toast(tx("归档已删除", "Archive deleted"), item.name); setSelected(undefined); reload(); }
    catch (error) { toast(tx("删除被阻止", "Delete blocked"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  const remoteDirectory = Boolean(selected && selected.source.kind === "files" && selected.source.hostId);

  async function createRestorePlan() {
    if (!selected) { toast(tx("缺少恢复目标", "Nothing to restore"), tx("请先选择已校验的归档", "Select a verified archive first")); return; }
    if (selected.source.kind === "database" && !restoreTargetDatabase.trim()) { toast(tx("缺少恢复目标", "Target missing"), tx("请填写目标数据库名", "Enter the target database name")); return; }
    if (selected.source.kind !== "database" && selected.source.kind !== "application" && !remoteDirectory && !restoreTarget.trim()) { toast(tx("缺少恢复目标", "Target missing"), tx("请填写目标路径", "Enter the target path")); return; }
    setActing(true);
    try { const response = await v8Api.planBackupRestore({ artifactId: selected.id, targetPath: restoreTarget, targetDatabase: restoreTargetDatabase }); setRestorePlan(response.plan); setRestoreOverwrite(false); onNavigate("/backups/restore"); }
    catch (error) { toast(tx("恢复计划失败", "Restore plan failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function quickRestore() {
    if (!selected) { toast(tx("请先选择归档", "Choose an archive"), tx("在「归档」列表中点「恢复」", "Click Restore in the archive list")); return; }
    if (selected.source.kind === "database" && !restoreTargetDatabase.trim()) { toast(tx("请填写目标数据库名", "Enter the target database")); return; }
    if (selected.source.kind !== "database" && selected.source.kind !== "application" && !remoteDirectory && !restoreTarget.trim()) { toast(tx("请填写恢复目录", "Enter the restore directory")); return; }
    setActing(true);
    try {
      if (selected.verification !== "verified") await v8Api.verifyBackupArtifact(selected.id);
      const planned = await v8Api.planBackupRestore({ artifactId: selected.id, targetPath: restoreTarget, targetDatabase: restoreTargetDatabase });
      const plan = planned.plan;
      setRestorePlan(plan);
      if (plan.canExecute !== true) { toast(tx("暂时不能恢复", "Cannot restore yet"), (Array.isArray(plan.warnings) ? plan.warnings.map(String).join("；") : "") || String(plan.status || "")); return; }
      const conflicts = Array.isArray(plan.conflicts) ? plan.conflicts.length : 0;
      const where = String(plan.targetPath || plan.targetDatabase || restoreTarget || "—");
      const message = conflicts > 0
        ? tx("{where} 已存在，归档中的同名文件会覆盖现有文件。{safety}", "{where} already exists; files in the archive replace their counterparts. {safety}", { where, safety: plan.requiresSafetyBackup ? tx("覆盖前会自动做一次安全备份，出问题可一键回滚。", "A safety backup is taken first and can be rolled back.") : "" })
        : tx("将把「{name}」恢复到 {where}。", "Restore “{name}” to {where}?", { name: selected.name, where });
      if (!(await confirm(message, { title: tx("开始恢复", "Start restore"), confirmLabel: tx("恢复", "Restore"), destructive: conflicts > 0 }))) return;
      const response = await v8Api.executeBackupRestore(selected.id, { targetPath: restoreTarget, targetDatabase: restoreTargetDatabase, confirm: true, force: conflicts > 0, safetyBackupReady: false, idempotencyKey: createRequestId() });
      setBackupJob(undefined);
      setActiveTaskId(String(response.task?.id || ""));
      setActiveRestoreJobId(String(response.restore?.id || ""));
      toast(tx("恢复已开始", "Restore started"), tx("进度显示在页面上方，可取消或回滚", "Progress is shown at the top; you can cancel or roll back"));
      reload();
    } catch (error) { toast(tx("恢复失败", "Restore failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function executeRestore() {
    if (!selected || !restorePlan) return;
    const conflicts = Array.isArray(restorePlan.conflicts) ? restorePlan.conflicts.length : 0;
    if (conflicts > 0 && !restoreOverwrite) { toast(tx("目标存在冲突", "Target conflict"), tx("请勾选“允许覆盖”后再执行，或换一个恢复目录", "Tick “Allow overwrite” or choose another restore directory")); return; }
    const message = conflicts > 0
      ? tx("目标位置已存在：归档中的同名文件会被覆盖。{safety}", "The target exists: files in the archive overwrite their counterparts. {safety}", { safety: restorePlan.requiresSafetyBackup ? tx("执行前会自动创建安全备份，可一键回滚。", "A safety backup is taken first and can be rolled back.") : "" })
      : tx("将把归档恢复到 {target}。", "The archive will be restored to {target}.", { target: String(restorePlan.targetPath || restorePlan.targetDatabase || restoreTarget || "—") });
    if (!(await confirm(message, { title: tx("确认执行恢复", "Run restore"), confirmLabel: tx("开始恢复", "Restore"), destructive: true }))) return;
    setActing(true);
    try {
      const response = await v8Api.executeBackupRestore(selected.id, { targetPath: restoreTarget, targetDatabase: restoreTargetDatabase, confirm: true, force: conflicts > 0 && restoreOverwrite, safetyBackupReady: false, idempotencyKey: createRequestId() });
      setBackupJob(undefined);
      setActiveTaskId(String(response.task?.id || ""));
      setActiveRestoreJobId(String(response.restore?.id || ""));
      toast(tx("恢复任务已提交", "Restore started"), tx("可在上方查看阶段、取消与回滚", "Track phases, cancel or roll back above"));
      reload();
    }
    catch (error) { toast(tx("恢复被阻止", "Restore blocked"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function cancelActive() {
    if (!activeTaskId) return;
    setActing(true);
    try {
      if (activeRestoreJobId) await v8Api.cancelBackupRestore(activeRestoreJobId);
      else await v8Api.cancelBackupTask(activeTaskId);
      toast(tx("已请求取消", "Cancellation requested"), tx("系统将在安全边界完成清理后确认取消", "The task stops at the next safe point"));
      taskDetail.reload();
      restoreDetail.reload();
    } catch (error) { toast(tx("取消未完成", "Cancel failed"), errorMessage(error, t)); }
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
      toast(tx("已创建新的重试", "Retry created"), tx("原失败任务保持只读", "The failed attempt stays read-only"));
      reload();
    } catch (error) { toast(tx("重试未完成", "Retry failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function rollbackActive() {
    if (!activeRestoreJobId) return;
    setActing(true);
    try {
      const response = await v8Api.rollbackBackupRestore(activeRestoreJobId);
      setActiveTaskId(String(response.task?.id || activeTaskId));
      toast(tx("回滚任务已提交", "Rollback started"), tx("正在用恢复前的安全备份还原", "Restoring the pre-restore safety backup"));
      reload();
    } catch (error) { toast(tx("回滚未完成", "Rollback failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function savePolicy() {
    if (!policyDraft.source.path.trim()) { toast(tx("策略源路径不能为空", "Policy path is required"), tx("请填写允许目录下的绝对路径", "Enter an absolute path inside the allowed directories")); return; }
    if (policyDraft.schedule === "cron" && !policyDraft.cron.trim()) { toast(tx("请填写 Cron 表达式", "Enter a cron expression"), "0 3 * * *"); return; }
    setActing(true);
    try { await v8Api.createBackupPolicy(policyDraft); toast(tx("策略已保存", "Policy saved"), policyDraft.name); reload(); }
    catch (error) { toast(tx("策略保存失败", "Saving the policy failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function togglePolicy(policy: Record<string, unknown>) {
    const id = String(policy.id || "");
    if (!id) return;
    setActing(true);
    try {
      if (policy.enabled) await v8Api.disableBackupPolicy(id);
      else await v8Api.enableBackupPolicy(id);
      toast(policy.enabled ? tx("策略已停用", "Policy disabled") : tx("策略已启用", "Policy enabled"), String(policy.name || id));
      reload();
    } catch (error) { toast(tx("操作失败", "Action failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function deletePolicy(policy: Record<string, unknown>) {
    const id = String(policy.id || "");
    if (!id || !(await confirm(tx("删除策略「{name}」？已生成的归档不会被删除。", "Delete policy “{name}”? Existing archives are kept.", { name: String(policy.name || id) }), { title: tx("删除策略", "Delete policy"), confirmLabel: tx("删除", "Delete"), destructive: true }))) return;
    setActing(true);
    try { await v8Api.deleteBackupPolicy(id, { confirm: true }); toast(tx("策略已删除", "Policy deleted"), String(policy.name || id)); reload(); }
    catch (error) { toast(tx("删除失败", "Delete failed"), errorMessage(error, t)); }
    finally { setActing(false); }
  }

  const items = artifacts.data?.artifacts || [];
  const selectedHost = hostOptions.find((item) => item.id === sourceHostId);
  return (
    <div className="space-y-6">
      {confirmDialog}
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">{tx("备份与恢复中心", "Backup & restore")}</p>
          <p className="mt-1 text-sm text-muted-foreground">{tx("统一管理备份源、归档、完整性校验与安全恢复。", "Backup sources, archives, integrity checks and safe restores in one place.")}</p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button variant={section === "overview" ? "default" : "outline"} onClick={() => onNavigate("/backups")}>{tx("总览", "Overview")}</Button>
          <Button variant={section === "artifacts" ? "default" : "outline"} onClick={() => onNavigate("/backups/artifacts")}>{tx("归档", "Archives")}</Button>
          <Button variant={section === "restore" ? "default" : "outline"} onClick={() => onNavigate("/backups/restore")}>{tx("恢复", "Restore")}</Button>
          <Button variant={section === "policies" ? "default" : "outline"} onClick={() => onNavigate("/backups/policies")}>{tx("策略", "Policies")}</Button>
          <Button variant={section === "storage" ? "default" : "outline"} onClick={() => onNavigate("/backups/storage")}>{tx("存储", "Storage")}</Button>
          <PageBarActions className="contents"><Button variant="outline" onClick={reload} disabled={acting}><RefreshCw className="h-4 w-4" />{tx("刷新", "Refresh")}</Button></PageBarActions>
        </div>
      </div>

      {(overview.error || artifacts.error || policies.error || artifactDetail.error) && <div role="alert" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{errorMessage(overview.error || artifacts.error || policies.error || artifactDetail.error, t)}</div>}
      {(activeTaskId || backupJob || restoreJob) && <ReliabilityPanel tx={tx} task={activeTask} backupJob={backupJobDetail.data?.backupJob || backupJob} restoreJob={restoreJob} acting={acting} onCancel={() => void cancelActive()} onRetry={() => void retryActive()} onRollback={() => void rollbackActive()} />}
      {applicationInstanceId && <Card className="border-primary/30 bg-primary/5"><CardContent className="pt-5 text-sm">{tx("正在备份这个应用的数据和配置。这台主机不支持时会说明原因。", "Backing up this app's data and configuration. If the host cannot do it, the reason is shown.")}</CardContent></Card>}

      {section === "overview" && <>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><FileArchive className="h-4 w-4 text-primary" />{tx("手动备份", "Manual backup")}</CardTitle>
          <CardDescription>{tx("选好主机和目录，点「开始备份」即可；归档保存在面板服务器上。", "Pick a host and a directory, then start; archives are stored on the panel server.")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {!applicationInstanceId && (
            <div role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">
              {([["files", tx("目录 / 文件", "Directory / files")], ["database", tx("数据库", "Database")], ["panel", tx("面板数据", "Panel data")]] as const).map(([value, label]) => (
                <PlainButton key={value} type="button" role="tab" aria-selected={sourceKind === value} onClick={() => { setSourceKind(value); resetPlan(); }} className={`h-8 rounded-md px-4 text-sm ${sourceKind === value ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}>{label}</PlainButton>
              ))}
            </div>
          )}
          {sourceKind === "files" && (
            <>
              <div className="grid items-end gap-3 md:grid-cols-[minmax(0,240px)_minmax(0,1fr)]">
                <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("主机", "Host")}</span><Select className={`w-auto ${inputClass}`} value={sourceHostId} onChange={(event) => { setSourceHostId(event.target.value); setSourcePath(""); resetPlan(); }}><option value="">{tx("面板服务器本机", "The panel server")}</option>{hostOptions.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}</Select></label>
                <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("要备份的目录", "Directory to back up")}</span>
                  <span className="flex gap-2">
                    <Input className={`w-auto ${inputClass} font-mono`} value={sourcePath} placeholder="/var/www/site · Windows: C:/www/site" onChange={(event) => { setSourcePath(event.target.value); resetPlan(); }} />
                    {sourceHostId && <Button type="button" variant="outline" className="h-10 shrink-0" onClick={() => setPickerOpen(true)}><FolderOpen className="h-4 w-4" />{tx("浏览", "Browse")}</Button>}
                  </span>
                </label>
              </div>
              {sourceHostId && (
                <div className="grid gap-2 sm:grid-cols-2">
                  {([["all", tx("整个目录打包", "Pack the whole directory"), tx("目录里所有文件和子目录打成一个压缩包", "Every file and subdirectory in one archive")], ["pattern", tx("按通配符挑选文件", "Pick files by pattern"), tx("只备份匹配的文件，例如 *.conf、*.sql、logs/*", "Only matching files, e.g. *.conf, *.sql, logs/*")]] as const).map(([value, title, hint]) => (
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
                  <p className="text-xs text-muted-foreground">{tx("多个规则用逗号分隔；* 可匹配任意层级，例如 *.conf 会包含所有子目录中的 .conf 文件。", "Separate rules with commas; * matches across folders, so *.conf includes .conf files in every subfolder.")}</p>
                </div>
              )}
              {sourceHostId && (
                <details className="text-sm">
                  <summary className="cursor-pointer text-muted-foreground">{tx("排除规则（可选）", "Exclusions (optional)")}</summary>
                  <Input className={`w-auto ${inputClass} mt-2 font-mono`} value={excludes} placeholder="node_modules, *.log, cache" onChange={(event) => { setExcludes(event.target.value); resetPlan(); }} />
                </details>
              )}
              {sourceHostId && <DedupToggle tx={tx} checked={dedup} onChange={(value) => { setDedup(value); resetPlan(); }} />}
            </>
          )}
          {sourceKind === "database" && (
            <div className="grid items-end gap-3 md:grid-cols-2 xl:grid-cols-4">
              <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("主机", "Host")}</span><Select className={`w-auto ${inputClass}`} value={sourceHostId} onChange={(event) => { setSourceHostId(event.target.value); resetPlan(); }}><option value="">{tx("请选择主机", "Choose a host")}</option>{hostOptions.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}</Select></label>
              <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("引擎 / 端口", "Engine / port")}</span><span className="flex gap-2"><Select className={`w-auto ${inputClass}`} value={databaseEngine} onChange={(event) => { const value = event.target.value; setDatabaseEngine(value); setDatabasePort(value === "postgresql" ? 5432 : 3306); resetPlan(); }}><option value="mysql">MySQL</option><option value="mariadb">MariaDB</option><option value="postgresql">PostgreSQL</option></Select><Input className={`${inputClass} w-24`} type="number" min={1} max={65535} value={databasePort} onChange={(event) => setDatabasePort(Number(event.target.value))} /></span></label>
              <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("数据库名", "Database")}</span><Input className={`w-auto ${inputClass}`} value={databaseName} placeholder="app" onChange={(event) => { setDatabaseName(event.target.value); resetPlan(); }} /></label>
              <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("数据库账号", "Account")}</span><Select className={`w-auto ${inputClass}`} value={databaseCredentialId} onChange={(event) => { setDatabaseCredentialId(event.target.value); resetPlan(); }}><option value="">{tx("选择已保存的账号", "Choose a saved account")}</option>{credentials.data?.credentials.map((item) => <option key={item.id} value={item.id}>{item.displayName || item.id}</option>)}</Select></label>
              <p className="text-xs text-muted-foreground md:col-span-2 xl:col-span-4">{tx("在「数据库」页面连接过的账号会出现在这里。", "Accounts connected on the Database page appear here.")}</p>
            </div>
          )}
          {sourceKind === "panel" && <p className="text-sm text-muted-foreground">{tx("面板每天已在本机自动备份（见", "The panel already backs itself up locally every night (see ")}<a className="text-primary hover:underline" href={appPath("/settings/system")}>{tx("设置 › 系统 › 面板数据备份", "Settings › System › Panel data backup")}</a>{tx("）。这里用于把面板数据另存一份到其他服务器或存储，防止本机整体损坏。", "). Use this to keep another copy on a different server or storage in case this machine is lost.")}</p>}
          <div className="flex flex-wrap items-center gap-3 border-t pt-4">
            <label className="flex min-w-0 flex-1 items-center gap-2 text-sm"><span className="shrink-0 text-muted-foreground">{tx("名称", "Name")}</span><Input className={`${inputClass} max-w-sm`} value={sourceName} onChange={(event) => { setSourceName(event.target.value); setNameTouched(true); }} /></label>
            <Button onClick={() => void quickBackup()} disabled={acting}>{acting ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArchiveRestore className="h-4 w-4" />}{tx("开始备份", "Start backup")}</Button>
          </div>
          {preflight.status === "BLOCKED" && (
            <div className="rounded-xl border border-destructive/30 bg-destructive/5 p-3 text-sm">
              <p className="font-medium text-destructive">{tx("无法备份，请先处理以下问题：", "Cannot back up yet:")}</p>
              <ul className="mt-1 list-disc pl-5 text-muted-foreground">{preflight.checks?.filter((check) => String(check.status || "").toUpperCase() !== "PASS" && String(check.status || "").toUpperCase() !== "OK").map((check) => <li key={check.key}>{check.detail || check.key}</li>)}</ul>
            </div>
          )}
        </CardContent>
      </Card>
      <Overview tx={tx} overview={hostId ? undefined : overview.data} artifacts={items} onNavigate={onNavigate} />
      {!hostId && <BackupProtectionCard hosts={hostOptions} refresh={refresh} />}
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
