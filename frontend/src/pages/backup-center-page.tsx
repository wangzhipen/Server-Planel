import { PageBarActions } from "@/components/page-bar-actions";
import { appPath } from "@/app/routes";
import { DirectoryPicker } from "@/components/directory-picker";
import { useEffect, useMemo, useState } from "react";
import {
  ArchiveRestore,
  CheckCircle2,
  Clock3,
  DatabaseBackup,
  FileArchive,
  FolderOpen,
  Loader2,
  Power,
  RefreshCw,
  ShieldCheck,
  Trash2,
  TriangleAlert,
} from "lucide-react";

import {
  v8Api,
  type V8BackupArtifact,
  type V8BackupArtifactResult,
  type V8BackupCreateRequest,
  type V8BackupJob,
  type V8BackupOverview,
  type V8BackupPolicy,
  type V8BackupRestoreResult,
  type V8BackupRestoreJob,
  type V8BackupSource,
} from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { BackupForecastCard, readForecast } from "@/pages/backup-forecast";
import { BackupProtectionCard } from "@/pages/backup-protection";
import { Progress } from "@/components/ui/progress";
import { normalizeTaskProgress } from "@/lib/task-progress";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatBytes, formatNumber, formatTimestamp } from "@/lib/formatters";
import { createRequestId } from "@/lib/request-id";
import { backupArtifactIDFromPath } from "./backup-artifact-route";
import { useConfirm } from "@/components/confirm-dialog";
import { ArtifactOffsite, OffsiteHint, OffsiteTargets } from "@/pages/backup-offsite";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

const inputClass = "h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring";
type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;
type HostOption = { id: string; name?: string; address?: string; connectionMode?: string; enabled?: boolean };

/** Splits a comma/newline separated rule list into trimmed, non-empty rules. */
export function parseRules(value: string) {
  return value.split(/[\n,]/).map((item) => item.trim()).filter(Boolean);
}

/** Download extension that matches the artifact format. */
export function artifactExtension(format: string) {
  const normalized = format.toLowerCase();
  if (normalized === "sql") return "sql";
  if (normalized === "tar.gz" || normalized === "tgz" || normalized === "tar.dedup") return "tar.gz";
  if (normalized === "dump") return "dump";
  if (normalized === "zip") return "zip";
  return normalized.replace(/[^a-z0-9.]/g, "") || "bin";
}

function sourceLabel(kind: string, tx: Tx) {
  return ({ files: tx("文件/目录", "Files"), panel: tx("面板", "Panel"), database: tx("数据库", "Database"), application: tx("应用实例", "Application") } as Record<string, string>)[kind] || kind;
}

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
      const response = await v8Api.downloadBackupArtifact(item.id);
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
      </>}
      {section === "artifacts" && <Artifacts tx={tx} refresh={refresh} reload={reload} loading={artifacts.loading} failed={Boolean(artifacts.error)} items={items} selected={selected} setSelected={setSelected} acting={acting} verify={verify} download={download} remove={remove} onNavigate={onNavigate} setRestoreTarget={setRestoreTarget} hosts={hostOptions} />}
      {section === "policies" && <Policies tx={tx} policies={policies.data?.policies || []} draft={policyDraft} setDraft={setPolicyDraft} save={savePolicy} toggle={togglePolicy} remove={deletePolicy} acting={acting} hosts={hostOptions} />}
      {section === "storage" && <><Storage tx={tx} overview={overview.data} /><OffsiteTargets refresh={refresh} reload={reload} policies={policies.data?.policies || []} /></>}
      {section === "restore" && <Restore tx={tx} selected={selected} remoteDirectory={remoteDirectory} target={restoreTarget} setTarget={setRestoreTarget} targetDatabase={restoreTargetDatabase} setTargetDatabase={setRestoreTargetDatabase} plan={restorePlan} overwrite={restoreOverwrite} setOverwrite={setRestoreOverwrite} planRestore={createRestorePlan} execute={quickRestore} acting={acting} />}

      {sourceHostId && <DirectoryPicker hostId={sourceHostId} open={pickerOpen} initialPath={sourcePath || "/"} onPick={(value) => { setSourcePath(value); resetPlan(); }} onClose={() => setPickerOpen(false)} />}
    </div>
  );
}

function Overview({ tx, overview, artifacts, onNavigate }: { tx: Tx; overview?: V8BackupOverview; artifacts: V8BackupArtifact[]; onNavigate: (path: string) => void }) {
  // Without a fleet overview (inside a host) the tiles count that host's archives.
  const count = (test: (item: V8BackupArtifact) => boolean) => artifacts.filter(test).length;
  const cards = [{ label: tx("归档", "Archives"), value: overview?.artifactCount ?? artifacts.length, icon: FileArchive }, { label: tx("已成功", "Succeeded"), value: overview?.succeededCount ?? count((item) => item.state === "succeeded"), icon: CheckCircle2 }, { label: tx("待完整性校验", "Awaiting verification"), value: overview?.pendingVerificationCount ?? count((item) => item.state === "succeeded" && item.verification !== "verified"), icon: ShieldCheck }, { label: tx("失败", "Failed"), value: overview?.failedCount ?? count((item) => item.state === "failed"), icon: TriangleAlert }];
  return <><OffsiteHint summary={overview?.offsite} onNavigate={onNavigate} /><section className="grid grid-cols-2 gap-3 xl:grid-cols-4">{cards.map((item) => { const Icon = item.icon; return <Card key={item.label}><CardContent className="flex items-center justify-between px-4 py-3"><div><p className="text-xs text-muted-foreground">{item.label}</p><p className="num mt-1 text-xl font-semibold">{formatNumber(item.value)}</p></div><Icon className="h-5 w-5 text-primary" /></CardContent></Card>; })}</section><BackupForecastCard forecast={readForecast(overview?.forecast)} /><Card><CardHeader><CardTitle>{tx("最近归档", "Recent archives")}</CardTitle><CardDescription>{tx("未完成 SHA-256 校验的归档不能用于恢复。", "Archives without SHA-256 verification cannot be restored.")}</CardDescription></CardHeader><CardContent>{artifacts.length ? <div className="space-y-2">{artifacts.slice(0, 5).map((item) => <div key={item.id} className="flex flex-col justify-between gap-2 rounded-lg border p-3 md:flex-row md:items-center"><div><p className="text-sm font-medium">{item.name}</p><p className="text-xs text-muted-foreground">{sourceLabel(item.source.kind, tx)}{item.source.path ? ` · ${item.source.path}` : ""} · {formatBytes(item.size)} · {formatTimestamp(item.createdAt)}</p></div><div className="flex items-center gap-2"><StatusBadge status={item.verification} /><Button size="sm" variant="outline" onClick={() => onNavigate(`/backups/artifacts/${encodeURIComponent(item.id)}`)}>{tx("详情", "Details")}</Button></div></div>)}</div> : <p className="py-8 text-center text-sm text-muted-foreground">{tx("暂无归档", "No archives yet")}</p>}</CardContent></Card></>;
}

function Artifacts({ loading, failed, tx, refresh, reload, items, selected, setSelected, acting, verify, download, remove, onNavigate, setRestoreTarget, hosts }: { loading: boolean; failed: boolean; tx: Tx; refresh: number; reload: () => void; items: V8BackupArtifact[]; selected?: V8BackupArtifact; setSelected: (item?: V8BackupArtifact) => void; acting: boolean; verify: (item: V8BackupArtifact) => Promise<void>; download: (item: V8BackupArtifact) => Promise<void>; remove: (item: V8BackupArtifact) => Promise<void>; onNavigate: (path: string) => void; setRestoreTarget: (value: string) => void; hosts: HostOption[] }) {
  const hostName = (id: string) => { const host = hosts.find((item) => item.id === id); return host ? host.name || host.address || id : id; };
  const metadata = (selected?.metadata || {}) as Record<string, unknown>;
  return <>
    <Card><CardHeader><CardTitle className="flex items-center gap-2"><FileArchive className="h-4 w-4 text-primary" />{tx("归档清单", "Archives")}</CardTitle><CardDescription>{tx("点「恢复」即可还原；未校验的归档会在恢复前自动校验。", "Click Restore; unverified archives are verified automatically first.")}</CardDescription></CardHeader><CardContent><ul className="divide-y rounded-xl border">{items.map((item) => <li key={item.id} className={`flex flex-wrap items-center gap-x-4 gap-y-2 px-3 py-2.5 ${selected?.id === item.id ? "bg-muted/50" : ""}`}>
      <div className="min-w-0 flex-1 basis-60">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1"><span className="truncate font-medium" title={item.name}>{item.name}</span><StatusBadge status={item.state} />{item.state !== "failed" && <StatusBadge status={item.verification} />}</div>
        <p className="mt-0.5 truncate text-xs text-muted-foreground">{sourceLabel(item.source.kind, tx)}{item.source.hostId ? ` · ${hostName(item.source.hostId)}` : ""}{item.source.path || item.source.database ? ` · ${item.source.path || item.source.database}` : ""} · <span className="num">{formatBytes(item.size)}</span> · {formatTimestamp(item.createdAt)}</p>
      </div>
      <div className="flex flex-wrap items-center justify-end gap-1">
        <Button size="sm" variant="ghost" onClick={() => { setSelected(item); setRestoreTarget(""); onNavigate(`/backups/restore?artifactId=${encodeURIComponent(item.id)}`); }} disabled={item.state === "failed"}><ArchiveRestore className="h-3.5 w-3.5" />{tx("恢复", "Restore")}</Button>
        <Button size="sm" variant="ghost" onClick={() => void download(item)} disabled={acting || item.verification !== "verified"}>{tx("下载", "Download")}</Button>
        {item.verification !== "verified" && item.state !== "failed" && <Button size="sm" variant="ghost" onClick={() => void verify(item)} disabled={acting}><ShieldCheck className="h-3.5 w-3.5" />{tx("校验", "Verify")}</Button>}
        <Button size="sm" variant="ghost" onClick={() => { setSelected(item); onNavigate(`/backups/artifacts/${encodeURIComponent(item.id)}`); }}>{tx("详情", "Details")}</Button>
        <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={tx("删除", "Delete")} onClick={() => void remove(item)} disabled={acting || item.locked}><Trash2 className="h-3.5 w-3.5" /></Button>
      </div>
    </li>)}</ul>{!items.length && (loading ? <div className="flex justify-center py-10"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div> : failed ? <p role="alert" className="py-10 text-center text-sm text-destructive">{tx("归档读取失败，请刷新重试", "Archives could not be read; refresh to retry")}</p> : <p className="py-10 text-center text-sm text-muted-foreground">{tx("暂无归档", "No archives yet")}</p>)}</CardContent></Card>
    {selected ? <Card><CardHeader><CardTitle className="text-base">{selected.name}</CardTitle><CardDescription className="break-all font-mono text-xs">SHA-256 {selected.checksum}</CardDescription></CardHeader><CardContent className="grid gap-2 text-sm sm:grid-cols-2 lg:grid-cols-3">
      <Info label={tx("来源", "Source")} value={`${sourceLabel(selected.source.kind, tx)}${selected.source.hostId ? ` · ${hostName(selected.source.hostId)}` : ""}`} />
      <Info label={tx("路径 / 数据库", "Path / database")} value={selected.source.path || selected.source.database || "—"} />
      <Info label={tx("格式 / 大小", "Format / size")} value={`${selected.format === "tar.dedup" ? tx("tar（去重）", "tar (deduplicated)") : selected.format} · ${formatBytes(selected.size)}`} />
      {metadata.dedupChunks ? <Info label={tx("去重", "Deduplication")} value={tx("{chunks} 个数据块，{fresh} 个是新的 · 实际新增 {stored}", "{chunks} chunks, {fresh} new · {stored} actually stored", { chunks: formatNumber(metadata.dedupChunks), fresh: formatNumber(metadata.dedupNewChunks), stored: formatBytes(metadata.dedupStoredBytes) })} /> : null}
      {metadata.dedupError ? <Info label={tx("去重", "Deduplication")} value={tx("未能去重，已按普通归档保存：{error}", "Not deduplicated, kept as a plain archive: {error}", { error: String(metadata.dedupError) })} /> : null}
      {metadata.transport ? <Info label={tx("传输通道", "Transport")} value={String(metadata.transport)} /> : null}
      {metadata.files ? <Info label={tx("文件数 / 原始大小", "Files / content size")} value={`${formatNumber(metadata.files)} · ${formatBytes(metadata.contentBytes)}`} /> : null}
      {metadata.excludes || metadata.includes ? <Info label={tx("包含 / 排除", "Include / exclude")} value={`${String(metadata.includes || "*")} / ${String(metadata.excludes || "—")}`} /> : null}
      <Info label={tx("创建时间", "Created")} value={formatTimestamp(selected.createdAt)} />
      <Info label={tx("过期时间", "Expires")} value={formatTimestamp(selected.expiresAt)} />
      <Info label={tx("锁定", "Locked")} value={selected.locked ? tx("是", "Yes") : tx("否", "No")} />
      {selected.state === "succeeded" && <ArtifactOffsite artifactId={selected.id} refresh={refresh} reload={reload} />}
    </CardContent></Card> : null}
  </>;
}

function DedupToggle({ tx, checked, onChange }: { tx: Tx; checked: boolean; onChange: (value: boolean) => void }) {
  return <label className="flex items-start gap-2 text-sm">
    <Checkbox className="mt-1" checked={checked} onChange={(event) => onChange(event.target.checked)} />
    <span><span className="font-medium">{tx("去重存储", "Deduplicated storage")}</span><span className="block text-xs text-muted-foreground">{tx("按数据块保存，和之前备份相同的部分不再重复占用空间；恢复、下载和异地副本仍是完整归档。", "Kept as chunks, so parts unchanged since earlier backups take no extra space; restores, downloads and offsite copies are still whole archives.")}</span></span>
  </label>;
}

function Info({ label, value }: { label: string; value: string }) {
  return <div className="rounded-md border p-2"><p className="text-xs text-muted-foreground">{label}</p><p className="mt-0.5 break-all text-sm">{value}</p></div>;
}

function Policies({ tx, policies, draft, setDraft, save, toggle, remove, acting, hosts }: { tx: Tx; policies: Array<Record<string, unknown>>; draft: V8BackupPolicy; setDraft: (value: V8BackupPolicy) => void; save: () => Promise<void>; toggle: (policy: Record<string, unknown>) => Promise<void>; remove: (policy: Record<string, unknown>) => Promise<void>; acting: boolean; hosts: HostOption[] }) {
  const scheduleLabel = (value: unknown) => ({ daily: tx("每日", "Daily"), weekly: tx("每周", "Weekly"), cron: "Cron" } as Record<string, string>)[String(value)] || String(value);
  const source = draft.source;
  return <section className="grid gap-6 xl:grid-cols-[1.2fr_.8fr]">
    <Card><CardHeader><CardTitle className="flex items-center gap-2"><Clock3 className="h-4 w-4 text-primary" />{tx("备份策略", "Backup policies")}</CardTitle><CardDescription>{tx("每日、每周在面板主机时间 02:00 运行（每周为周一），Cron 也按面板主机时间计算；错过的会在面板恢复后补跑，失败最多重试 3 次。保留数量与最大保存天数同时生效。", "Daily and weekly run at 02:00 panel-host time (weekly on Monday); cron also uses panel-host time. Missed runs are made up when the panel is back, and a failure is retried up to 3 times. Retention count and maximum age both apply.")}</CardDescription></CardHeader><CardContent className="space-y-3">{policies.map((policy) => { const policySource = (policy.source || {}) as Record<string, unknown>; return <div key={String(policy.id)} className="flex flex-col gap-2 rounded-lg border p-3 md:flex-row md:items-center md:justify-between"><div className="min-w-0"><p className="text-sm font-medium">{String(policy.name)}</p><p className="truncate text-xs text-muted-foreground">{[`${scheduleLabel(policy.schedule)}${policy.cron ? ` (${String(policy.cron)})` : ""}`, tx("保留 {n} 份", "keep {n}", { n: String(policy.retentionCount) }), policySource.dedup ? tx("去重", "deduplicated") : "", String(policySource.path || policySource.database || "")].filter(Boolean).join(" · ")}</p><p className="text-xs text-muted-foreground">{tx("上次运行", "Last run")}：{formatTimestamp(policy.lastRunAt)}{policy.lastResult ? ` · ${statusText(String(policy.lastResult), tx)}` : ""} · {tx("下次", "Next")}：{formatTimestamp(policy.nextRunAt)}</p></div><div className="flex items-center gap-2"><StatusBadge status={policy.enabled ? "enabled" : "disabled"} /><Button size="sm" variant="outline" onClick={() => void toggle(policy)} disabled={acting}><Power className="h-3.5 w-3.5" />{policy.enabled ? tx("停用", "Disable") : tx("启用", "Enable")}</Button><Button size="sm" variant="ghost" aria-label={tx("删除", "Delete")} onClick={() => void remove(policy)} disabled={acting}><Trash2 className="h-3.5 w-3.5" /></Button></div></div>; })}{!policies.length && <p className="py-8 text-center text-sm text-muted-foreground">{tx("暂无策略", "No policies yet")}</p>}</CardContent></Card>
    <Card><CardHeader><CardTitle>{tx("新建策略", "New policy")}</CardTitle><CardDescription>{tx("保存时后端会再次校验源、存储和保留边界。", "The server validates the source, storage and retention when saving.")}</CardDescription></CardHeader><CardContent className="space-y-3">
      <Input className={`w-auto ${inputClass}`} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} placeholder={tx("策略名称", "Policy name")} />
      <Select className={`w-auto ${inputClass}`} value={source.hostId} onChange={(event) => setDraft({ ...draft, source: { ...source, hostId: event.target.value } })}><option value="">{tx("面板服务器本机", "The panel server")}</option>{hosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address} · {item.connectionMode === "agent" ? "Agent" : "SSH"}</option>)}</Select>
      <Input className={`w-auto ${inputClass}`} value={source.path} onChange={(event) => setDraft({ ...draft, source: { ...source, path: event.target.value } })} placeholder={tx("源路径，例如 /var/www/site", "Source path, e.g. /var/www/site")} />
      {source.hostId ? <Input className={`w-auto ${inputClass}`} value={source.excludes.join(", ")} onChange={(event) => setDraft({ ...draft, source: { ...source, excludes: parseRules(event.target.value) } })} placeholder={tx("排除（可选）：node_modules, *.log", "Exclude (optional): node_modules, *.log")} /> : null}
      {source.hostId ? <DedupToggle tx={tx} checked={Boolean(source.dedup)} onChange={(value) => setDraft({ ...draft, source: { ...source, dedup: value } })} /> : null}
      <div className="grid grid-cols-2 gap-3">
        <Select className={`w-auto ${inputClass}`} value={draft.schedule} onChange={(event) => setDraft({ ...draft, schedule: event.target.value })}><option value="daily">{tx("每日", "Daily")}</option><option value="weekly">{tx("每周", "Weekly")}</option><option value="cron">Cron</option></Select>
        {draft.schedule === "cron" ? <Input className={`w-auto ${inputClass}`} value={draft.cron} onChange={(event) => setDraft({ ...draft, cron: event.target.value })} placeholder="0 3 * * *" /> : <span />}
        <label className="space-y-1 text-xs text-muted-foreground"><span>{tx("保留份数", "Keep copies")}</span><Input className={`w-auto ${inputClass}`} type="number" min={1} max={365} value={draft.retentionCount} onChange={(event) => setDraft({ ...draft, retentionCount: Number(event.target.value) })} /></label>
        <label className="space-y-1 text-xs text-muted-foreground"><span>{tx("最长保存天数", "Max age (days)")}</span><Input className={`w-auto ${inputClass}`} type="number" min={1} max={3650} value={draft.maxAgeDays} onChange={(event) => setDraft({ ...draft, maxAgeDays: Number(event.target.value) })} /></label>
      </div>
      <Button onClick={() => void save()} disabled={acting}>{tx("保存策略", "Save policy")}</Button>
    </CardContent></Card>
  </section>;
}

function Storage({ tx, overview }: { tx: Tx; overview?: V8BackupOverview }) { return <><Card><CardHeader><CardTitle className="flex items-center gap-2"><DatabaseBackup className="h-4 w-4 text-primary" />{tx("存储健康", "Storage health")}</CardTitle><CardDescription>{tx("存储不可写或空间不足时预检会阻断执行。", "Preflight blocks backups when storage is not writable or is out of space.")}</CardDescription></CardHeader><CardContent className="grid gap-3 md:grid-cols-2">{overview?.storage?.map((item) => <div key={item.id} className="rounded-lg border p-4"><div className="flex justify-between"><p className="font-medium">{item.id === "local" ? tx("本地存储", "Local storage") : item.name}</p><StatusBadge status={item.writable ? "writable" : "blocked"} /></div><p className="mt-2 text-sm text-muted-foreground">{tx("已用 {used} · {free} · {count} 个归档", "{used} used · {free} · {count} archives", { used: formatBytes(item.usedBytes), free: item.freeBytes < 0 ? tx("可用空间未知", "free space unknown") : tx("可用 {n}", "{n} free", { n: formatBytes(item.freeBytes) }), count: formatNumber(item.artifactCount) })}</p>{item.dedupLogicalBytes ? <p className="mt-1 text-sm text-muted-foreground">{tx("去重数据块占用 {stored}，相当于 {logical} 的独立归档", "Deduplicated chunks take {stored}, standing in for {logical} of separate archives", { stored: formatBytes(item.dedupBytes || 0), logical: formatBytes(item.dedupLogicalBytes) })}</p> : null}<p className="mt-1 text-xs text-muted-foreground">{item.root}</p></div>) || <p className="text-sm text-muted-foreground">{tx("暂无存储信息", "No storage information")}</p>}</CardContent></Card><BackupForecastCard forecast={readForecast(overview?.forecast)} /></>; }

function ReliabilityPanel({
  tx,
  task,
  backupJob,
  restoreJob,
  acting,
  onCancel,
  onRetry,
  onRollback,
}: {
  tx: Tx;
  task?: Record<string, unknown>;
  backupJob?: V8BackupJob;
  restoreJob?: V8BackupRestoreJob;
  acting: boolean;
  onCancel: () => void;
  onRetry: () => void;
  onRollback: () => void;
}) {
  const job = (restoreJob || backupJob) as unknown as Record<string, unknown> | undefined;
  const status = String(task?.status || job?.state || "pending");
  const phase = String(job?.phase || task?.phase || status);
  const progress = normalizeTaskProgress(job?.progress ?? task?.progress);
  const active = ["queued", "pending", "preparing", "running", "uploading", "verifying", "backing_up_current", "restoring", "cancelling", "rolling_back"].includes(status.toLowerCase());
  const cancellable = job?.cancellable === true && active && status.toLowerCase() !== "cancelling";
  const retryable = job?.retryable === true;
  const rollbackAvailable = restoreJob?.rollbackAvailable === true;
  const manual = restoreJob?.manualInterventionRequired === true;
  const attempt = Number(job?.attempt || task?.attempt || 1);
  const completedSteps = Array.isArray(restoreJob?.completedSteps) ? restoreJob.completedSteps.map(String).join(" → ") : "";
  return <Card className={manual ? "border-destructive/40 bg-destructive/5" : "border-primary/25 bg-primary/5"}>
    <CardHeader className="pb-3"><CardTitle className="flex items-center justify-between gap-3 text-base"><span>{restoreJob ? tx("恢复任务", "Restore task") : tx("备份任务", "Backup task")}</span><StatusBadge status={status} /></CardTitle><CardDescription>{tx("在后台执行，可以离开此页面。", "Runs in the background; you can leave this page.")}</CardDescription></CardHeader>
    <CardContent className="space-y-3 text-sm"><div className="flex items-center justify-between gap-3"><span>{tx("当前阶段", "Phase")}：{statusText(String(phase), tx)}</span><span className="font-medium">{tx("第 {n} 次", "Attempt {n}", { n: attempt })} · {progress === undefined ? tx("等待进度", "Waiting for progress") : `${progress}%`}</span></div><Progress value={progress} />
      {Boolean(job?.currentStep) && <p className="text-muted-foreground">{tx("当前步骤", "Step")}：{String(job?.currentStep)}</p>}
      {completedSteps && <p className="text-muted-foreground">{tx("已完成", "Completed")}：{completedSteps}</p>}
      {Boolean(job?.safeMessage) && <p>{String(job?.safeMessage)}</p>}
      {Boolean(job?.failureCategory || job?.failureCode) && <p className="text-warning">{tx("失败分类", "Failure")}：{String(job?.failureCategory || "UNKNOWN")}{job?.failureCode ? ` · ${String(job?.failureCode)}` : ""}{job?.failureStage ? ` · ${tx("阶段", "stage")}：${String(job?.failureStage)}` : ""}</p>}
      {Boolean(job?.retryOf) && <p className="text-muted-foreground">{tx("重试自", "Retry of")}：{String(job?.retryOf)}</p>}
      {Boolean(restoreJob?.rollbackTaskId) && <p className="text-muted-foreground">{tx("回滚任务", "Rollback task")}：{String(restoreJob?.rollbackTaskId)}</p>}
      {manual && <p className="font-medium text-destructive">{tx("恢复未自动重试或覆盖目标：请人工确认目标状态后处理。", "The restore was not retried or overwritten automatically; check the target before acting.")}</p>}
      <div className="flex flex-wrap gap-2">{cancellable && <Button size="sm" variant="outline" onClick={onCancel} disabled={acting}>{tx("取消任务", "Cancel")}</Button>}{retryable && !manual && <Button size="sm" onClick={onRetry} disabled={acting}>{tx("创建重试", "Retry")}</Button>}{rollbackAvailable && <Button size="sm" variant="outline" onClick={onRollback} disabled={acting}>{tx("执行安全回滚", "Roll back")}</Button>}</div>
    </CardContent>
  </Card>;
}

function Restore({ tx, selected, remoteDirectory, target, setTarget, targetDatabase, setTargetDatabase, plan, overwrite, setOverwrite, planRestore, execute, acting }: { tx: Tx; selected?: V8BackupArtifact; remoteDirectory: boolean; target: string; setTarget: (value: string) => void; targetDatabase: string; setTargetDatabase: (value: string) => void; plan?: Record<string, unknown>; overwrite: boolean; setOverwrite: (value: boolean) => void; planRestore: () => Promise<void>; execute: () => Promise<void>; acting: boolean }) {
  const database = selected?.source.kind === "database";
  const application = selected?.source.kind === "application";
  const conflicts = Array.isArray(plan?.conflicts) ? plan.conflicts.map(String) : [];
  const warnings = Array.isArray(plan?.warnings) ? plan.warnings.map(String) : [];
  const parent = selected?.source.path ? selected.source.path.replace(/\\/g, "/").replace(/\/+$/, "").replace(/\/[^/]*$/, "").replace(/^([A-Za-z]:)$/, "$1/") || "/" : "";
  return <Card><CardHeader><CardTitle className="flex items-center gap-2"><ArchiveRestore className="h-4 w-4 text-primary" />{tx("恢复", "Restore")}</CardTitle><CardDescription>{tx("默认恢复到原位置；也可以填写其他目录。", "Restores to the original location by default, or to another directory.")}</CardDescription></CardHeader><CardContent className="space-y-4">{selected ? <>
    <div className="rounded-lg border p-3 text-sm"><p className="font-medium">{selected.name}</p><p className="mt-1 break-all text-xs text-muted-foreground">{sourceLabel(selected.source.kind, tx)}{selected.source.path ? ` · ${selected.source.path}` : ""} · {selected.checksum}</p></div>
    {database ? <Input className={`w-auto ${inputClass}`} value={targetDatabase} onChange={(event) => setTargetDatabase(event.target.value)} placeholder={tx("目标数据库名，例如 app_restore", "Target database, e.g. app_restore")} />
      : application ? <p className="text-sm text-muted-foreground">{tx("应用实例归档会恢复到原实例。", "Application archives restore into their instance.")}</p>
      : <div className="space-y-1"><Input className={`w-auto ${inputClass}`} value={target} onChange={(event) => setTarget(event.target.value)} placeholder={remoteDirectory ? tx("恢复到的目录（留空=原位置 {parent}）", "Restore into directory (empty = original location {parent})", { parent }) : tx("允许根目录内的绝对恢复目标", "Absolute target inside the allowed roots")} />{remoteDirectory ? <p className="text-xs text-muted-foreground">{tx("归档内的顶层目录会在该目录下重建；留空即原位恢复，覆盖前会自动做安全备份。", "The archived top-level directory is recreated inside this directory. Leave empty to restore in place; a safety backup is taken before overwriting.")}</p> : null}</div>}
    <div className="flex flex-wrap items-center gap-2"><Button onClick={() => void execute()} disabled={acting}>{acting ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArchiveRestore className="h-4 w-4" />}{tx("开始恢复", "Start restore")}</Button><span className="text-xs text-muted-foreground">{tx("未校验的归档会先自动校验；覆盖前自动做安全备份。", "Unverified archives are verified first; a safety backup is taken before overwriting.")}</span></div>
    {plan && <div className="space-y-2 rounded-lg bg-muted/50 p-4 text-sm"><p className="font-medium">{tx("计划预览", "Plan")}{plan.targetPath ? ` · ${String(plan.targetPath)}` : ""}</p><p>{Array.isArray(plan.steps) ? plan.steps.map(String).join(" → ") : ""}</p>
      {conflicts.length > 0 && <div className="rounded-md border border-warning/40 p-2 text-warning"><p>{tx("冲突", "Conflicts")}：{conflicts.join("；")}</p><label className="mt-2 flex items-center gap-2"><Checkbox checked={overwrite} onChange={(event) => setOverwrite(event.target.checked)} />{tx("允许覆盖", "Allow overwrite")}{plan.requiresSafetyBackup ? ` · ${tx("会先创建安全备份", "a safety backup is taken first")}` : ""}</label></div>}
      {warnings.length > 0 && <p className="text-warning">{warnings.join("；")}</p>}
    </div>}
  </> : <p className="py-8 text-center text-sm text-muted-foreground">{tx("请先在「归档」列表中点「恢复」选择要恢复的归档。", "Click Restore on an archive in the Archives list first.")}</p>}</CardContent></Card>;
}

const statusNames: Record<string, [string, string]> = {
  success: ["成功", "Succeeded"], succeeded: ["成功", "Succeeded"], completed: ["已完成", "Completed"], failed: ["失败", "Failed"], running: ["进行中", "Running"], queued: ["排队中", "Queued"],
  cancelled: ["已取消", "Cancelled"], cancelling: ["取消中", "Cancelling"], interrupted: ["已中断", "Interrupted"], paused: ["已暂停", "Paused"], pending: ["待处理", "Pending"],
  verified: ["已校验", "Verified"], unverified: ["未校验", "Unverified"], not_verified: ["未校验", "Unverified"], ready: ["就绪", "Ready"], available: ["可用", "Available"], creating: ["创建中", "Creating"],
  enabled: ["已启用", "Enabled"], disabled: ["已停用", "Disabled"], writable: ["可写", "Writable"], blocked: ["已阻止", "Blocked"], warn: ["有提醒", "Warnings"], warning: ["有提醒", "Warnings"], pass: ["通过", "Passed"], ok: ["正常", "OK"],
  preparing: ["准备中", "Preparing"], archiving: ["打包中", "Archiving"], uploading: ["上传中", "Uploading"], downloading: ["传输中", "Transferring"], verifying: ["校验中", "Verifying"], restoring: ["恢复中", "Restoring"], extracting: ["解压中", "Extracting"],
};

function statusText(status: string, tx: Tx) {
  const name = statusNames[status.toLowerCase()];
  return name ? tx(name[0], name[1]) : status || "—";
}

function StatusBadge({ status }: { status: string }) { const { tx } = useI18n(); const normalized = status.toLowerCase(); const variant = normalized.includes("fail") || normalized.includes("block") || normalized.includes("cancel") ? "danger" : normalized.includes("warn") || normalized.includes("pending") || normalized.includes("not_") ? "warning" : normalized.includes("success") || normalized.includes("verified") || normalized === "enabled" || normalized === "writable" ? "success" : "secondary"; return <Badge variant={variant}>{statusText(status, tx)}</Badge>; }
