import { useEffect, useMemo, useState } from "react";
import {
  ArchiveRestore,
  CheckCircle2,
  Clock3,
  DatabaseBackup,
  FileArchive,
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
import { Progress } from "@/components/ui/progress";
import { normalizeTaskProgress } from "@/lib/task-progress";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatBytes, formatNumber, formatTimestamp } from "@/lib/formatters";
import { createRequestId } from "@/lib/request-id";
import { backupArtifactIDFromPath } from "./backup-artifact-route";
import { useConfirm } from "@/components/confirm-dialog";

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
  if (normalized === "tar.gz" || normalized === "tgz") return "tar.gz";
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
  const [sourceKind, setSourceKind] = useState(applicationInstanceId ? "application" : "files");
  const [sourceName, setSourceName] = useState(() => tx("目录备份", "Directory backup"));
  const [sourcePath, setSourcePath] = useState("");
  const [sourceHostId, setSourceHostId] = useState(hostId);
  const [includes, setIncludes] = useState("");
  const [excludes, setExcludes] = useState("");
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
    if (selected && artifacts.data && !artifacts.data.artifacts.some((item) => item.id === selected.id)) setSelected(undefined);
  }, [artifacts.data, selected]);

  useEffect(() => {
    if (hostId) setSourceHostId(hostId);
  }, [hostId]);

  useEffect(() => {
    if (artifactDetail.data) setSelected(artifactDetail.data);
  }, [artifactDetail.data]);

  useEffect(() => { setRestorePlan(undefined); setRestoreOverwrite(false); }, [selected?.id]);

  useEffect(() => {
    if (activeTaskId || !backupTasks.data) return;
    const tasks = Array.isArray(backupTasks.data.tasks) ? backupTasks.data.tasks : [];
    const active = tasks.find((item) => ["queued", "running", "paused", "cancelling"].includes(String(item.status || "").toLowerCase()));
    const candidate = active || tasks[0];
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

  function sourceFromForm(): V8BackupSource {
    const files = sourceKind === "files";
    return { id: `${sourceKind}-${sourceName}`, kind: sourceKind, name: sourceName, path: sourceKind === "database" ? "" : sourcePath, engine: sourceKind === "database" ? databaseEngine : "", port: sourceKind === "database" ? databasePort : 0, database: sourceKind === "database" ? databaseName : "", credentialId: sourceKind === "database" ? databaseCredentialId : "", hostId: sourceKind === "database" || files ? sourceHostId : "", applicationInstanceId, includes: files && sourceHostId ? parseRules(includes) : [], excludes: files && sourceHostId ? parseRules(excludes) : [] };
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
          <Button variant="outline" onClick={reload} disabled={acting}><RefreshCw className="h-4 w-4" />{tx("刷新", "Refresh")}</Button>
        </div>
      </div>

      {(overview.error || artifacts.error || policies.error || artifactDetail.error || backupJobDetail.error || backupTasks.error || restoreDetail.error || taskDetail.error) && <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-500/10"><CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">{errorMessage(overview.error || artifacts.error || policies.error || artifactDetail.error || backupJobDetail.error || backupTasks.error || restoreDetail.error || taskDetail.error, t)}</CardContent></Card>}
      {(activeTaskId || backupJob || restoreJob) && <ReliabilityPanel tx={tx} task={activeTask} backupJob={backupJobDetail.data?.backupJob || backupJob} restoreJob={restoreJob} acting={acting} onCancel={() => void cancelActive()} onRetry={() => void retryActive()} onRollback={() => void rollbackActive()} />}
      {applicationInstanceId && <Card className="border-blue-200 bg-blue-50 dark:border-blue-900 dark:bg-blue-500/10"><CardContent className="pt-5 text-sm text-blue-900 dark:text-blue-200">{tx("已从应用实例进入备份中心：{id}。预检与计划由后端按当前 Agent 能力决定；能力不可用时会返回明确的阻断原因。", "Opened from application instance {id}. Preflight and planning follow the Agent's current capabilities and report a clear reason when blocked.", { id: applicationInstanceId })}</CardContent></Card>}

      {section === "overview" && <Overview tx={tx} overview={overview.data} artifacts={items} onNavigate={onNavigate} />}
      {section === "artifacts" && <Artifacts tx={tx} items={items} selected={selected} setSelected={setSelected} acting={acting} verify={verify} download={download} remove={remove} onNavigate={onNavigate} setRestoreTarget={setRestoreTarget} hosts={hostOptions} />}
      {section === "policies" && <Policies tx={tx} policies={policies.data?.policies || []} draft={policyDraft} setDraft={setPolicyDraft} save={savePolicy} toggle={togglePolicy} remove={deletePolicy} acting={acting} hosts={hostOptions} />}
      {section === "storage" && <Storage tx={tx} overview={overview.data} />}
      {section === "restore" && <Restore tx={tx} selected={selected} remoteDirectory={remoteDirectory} target={restoreTarget} setTarget={setRestoreTarget} targetDatabase={restoreTargetDatabase} setTargetDatabase={setRestoreTargetDatabase} plan={restorePlan} overwrite={restoreOverwrite} setOverwrite={setRestoreOverwrite} planRestore={createRestorePlan} execute={executeRestore} acting={acting} />}

      <Card>
        <CardHeader><CardTitle className="flex items-center gap-2"><FileArchive className="h-4 w-4 text-primary" />{tx("手动备份", "Manual backup")}</CardTitle><CardDescription>{tx("流程：选择源 → 预检 → 生成计划 → 确认 → 任务中心执行。数据库备份只保存凭据 ID，密码始终由服务端解析。", "Choose a source → preflight → plan → confirm → runs in the task center. Database backups store only a credential ID; passwords are resolved on the server.")}</CardDescription></CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2 xl:grid-cols-4 xl:items-end">
          <label className="space-y-2 text-sm"><span className="text-muted-foreground">{tx("源类型", "Source type")}</span><select className={inputClass} disabled={Boolean(applicationInstanceId)} value={sourceKind} onChange={(event) => { setSourceKind(event.target.value); resetPlan(); }}><option value="files">{tx("文件/目录（面板本机或受管主机）", "Files / directory (panel or managed host)")}</option><option value="panel">{tx("面板数据包", "Panel bundle")}</option><option value="database">{tx("数据库（MySQL/MariaDB/PostgreSQL）", "Database (MySQL/MariaDB/PostgreSQL)")}</option><option value="application">{tx("应用实例（从实例进入）", "Application instance (open from the instance)")}</option></select></label>
          <label className="space-y-2 text-sm"><span className="text-muted-foreground">{tx("备份名称", "Backup name")}</span><input className={inputClass} value={sourceName} onChange={(event) => setSourceName(event.target.value)} /></label>
          {sourceKind === "database" ? <>
            <label className="space-y-2 text-sm"><span className="text-muted-foreground">{tx("目标主机", "Host")}</span><select className={inputClass} value={sourceHostId} onChange={(event) => { setSourceHostId(event.target.value); resetPlan(); }}><option value="">{tx("请选择已授权主机", "Choose an authorized host")}</option>{hostOptions.map((item) => <option key={item.id} value={item.id}>{item.name || item.address} · {item.connectionMode === "agent" ? "Agent" : "SSH"}</option>)}</select></label>
            <label className="space-y-2 text-sm"><span className="text-muted-foreground">{tx("数据库引擎 / 端口", "Engine / port")}</span><span className="flex gap-2"><select className={inputClass} value={databaseEngine} onChange={(event) => { const value = event.target.value; setDatabaseEngine(value); setDatabasePort(value === "postgresql" ? 5432 : 3306); resetPlan(); }}><option value="mysql">MySQL</option><option value="mariadb">MariaDB</option><option value="postgresql">PostgreSQL</option></select><input className={inputClass} type="number" min={1} max={65535} value={databasePort} onChange={(event) => setDatabasePort(Number(event.target.value))} /></span></label>
            <label className="space-y-2 text-sm"><span className="text-muted-foreground">{tx("数据库名", "Database name")}</span><input className={inputClass} value={databaseName} placeholder={tx("例如 app", "e.g. app")} onChange={(event) => { setDatabaseName(event.target.value); resetPlan(); }} /></label>
            <label className="space-y-2 text-sm"><span className="text-muted-foreground">{tx("数据库凭据", "Credential")}</span><select className={inputClass} value={databaseCredentialId} onChange={(event) => { setDatabaseCredentialId(event.target.value); resetPlan(); }}><option value="">{tx("请选择服务端凭据", "Choose a server-side credential")}</option>{credentials.data?.credentials.map((item) => <option key={item.id} value={item.id}>{item.displayName || item.id}</option>)}</select></label>
          </> : <>
            {sourceKind === "files" && <label className="space-y-2 text-sm"><span className="text-muted-foreground">{tx("所在主机", "Host")}</span><select className={inputClass} value={sourceHostId} onChange={(event) => { setSourceHostId(event.target.value); resetPlan(); }}><option value="">{tx("面板服务器本机", "The panel server")}</option>{hostOptions.map((item) => <option key={item.id} value={item.id}>{item.name || item.address} · {item.connectionMode === "agent" ? "Agent" : "SSH"}</option>)}</select></label>}
            <label className={`space-y-2 text-sm ${sourceKind === "files" ? "" : "xl:col-span-2"}`}><span className="text-muted-foreground">{tx("源路径", "Source path")}</span><input className={inputClass} value={sourcePath} placeholder={sourceKind === "files" && sourceHostId ? tx("主机上的绝对路径，例如 /var/www/site", "Absolute path on the host, e.g. /var/www/site") : tx("允许根目录内的绝对路径", "Absolute path inside the allowed roots")} onChange={(event) => { setSourcePath(event.target.value); resetPlan(); }} /></label>
          </>}
          {sourceKind === "files" && sourceHostId ? <>
            <label className="space-y-2 text-sm xl:col-span-2"><span className="text-muted-foreground">{tx("仅包含（可选，相对源路径，逗号或换行分隔）", "Include only (optional, relative to the source, comma or newline separated)")}</span><input className={inputClass} value={includes} placeholder="public, uploads" onChange={(event) => { setIncludes(event.target.value); resetPlan(); }} /></label>
            <label className="space-y-2 text-sm xl:col-span-2"><span className="text-muted-foreground">{tx("排除（可选，tar 模式）", "Exclude (optional, tar patterns)")}</span><input className={inputClass} value={excludes} placeholder="node_modules, *.log, cache" onChange={(event) => { setExcludes(event.target.value); resetPlan(); }} /></label>
            <p className="text-xs text-muted-foreground md:col-span-2 xl:col-span-4">{selectedHost?.connectionMode === "agent"
              ? tx("Agent 主机：在主机上打包后经 Agent 文件通道回传；以 Agent 账户权限读取，预检会列出无权读取的文件，避免备份不完整。", "Agent host: the archive is built on the host and pulled over the Agent file channel. Files are read with the Agent account's permissions; the preflight reports unreadable entries so a backup is never silently incomplete.")
              : tx("SSH 主机：tar 经 SSH 流式回传，路径受主机允许目录约束；备份中被修改的文件不会导致失败。", "SSH host: tar streams over SSH within the host's allowed directories; files changing during the backup do not fail it.")}</p>
          </> : null}
          <div className="flex flex-wrap gap-2"><Button variant="outline" onClick={() => void runPreflight()} disabled={acting}><ShieldCheck className="h-4 w-4" />{tx("预检", "Preflight")}</Button><Button variant="outline" onClick={() => void runPlan()} disabled={acting}><FileArchive className="h-4 w-4" />{tx("生成计划", "Plan")}</Button><Button onClick={() => void createBackup()} disabled={acting}>{acting ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArchiveRestore className="h-4 w-4" />}{tx("创建", "Create")}</Button></div>
        </CardContent>
        {preflight.status && <CardContent className="border-t pt-4"><div className="flex items-center gap-2 text-sm"><StatusBadge status={preflight.status} />{preflight.status === "BLOCKED" ? tx("预检阻止执行", "Blocked by preflight") : tx("可以继续，请阅读提示", "You can continue; review the notes")}</div><div className="mt-3 grid gap-2 md:grid-cols-2">{preflight.checks?.map((check) => <div key={check.key} className="rounded-md border p-2 text-xs"><span className="font-medium">{check.key}</span><span className="ml-2 text-muted-foreground">{check.detail}</span></div>)}</div></CardContent>}
      </Card>
      {backupPlan && <Card className={backupPlan.canExecute === true ? "border-emerald-200 bg-emerald-50 dark:border-emerald-900 dark:bg-emerald-500/10" : "border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-500/10"}><CardContent className="pt-5 text-sm"><div className="flex items-center gap-2"><StatusBadge status={String(backupPlan.status || "BLOCKED")} />{backupPlan.canExecute === true ? tx("计划允许执行，确认后才会创建归档", "The plan can run; nothing is written until you confirm") : tx("计划阻止执行，请处理检查项", "The plan is blocked; resolve the checks")}</div>{Array.isArray(backupPlan.warnings) && backupPlan.warnings.length > 0 && <ul className="mt-2 list-disc pl-5 text-muted-foreground">{backupPlan.warnings.map((warning) => <li key={String(warning)}>{String(warning)}</li>)}</ul>}</CardContent></Card>}
    </div>
  );
}

function Overview({ tx, overview, artifacts, onNavigate }: { tx: Tx; overview?: V8BackupOverview; artifacts: V8BackupArtifact[]; onNavigate: (path: string) => void }) {
  const cards = [{ label: tx("归档", "Archives"), value: overview?.artifactCount ?? artifacts.length, icon: FileArchive }, { label: tx("已成功", "Succeeded"), value: overview?.succeededCount ?? 0, icon: CheckCircle2 }, { label: tx("待完整性校验", "Awaiting verification"), value: overview?.pendingVerificationCount ?? 0, icon: ShieldCheck }, { label: tx("失败", "Failed"), value: overview?.failedCount ?? 0, icon: TriangleAlert }];
  return <><section className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">{cards.map((item) => { const Icon = item.icon; return <Card key={item.label}><CardContent className="flex items-center justify-between pt-5"><div><p className="text-sm text-muted-foreground">{item.label}</p><p className="mt-2 text-2xl font-semibold">{formatNumber(item.value)}</p></div><Icon className="h-5 w-5 text-primary" /></CardContent></Card>; })}</section><Card><CardHeader><CardTitle>{tx("最近归档", "Recent archives")}</CardTitle><CardDescription>{tx("未完成 SHA-256 校验的归档不能用于恢复。", "Archives without SHA-256 verification cannot be restored.")}</CardDescription></CardHeader><CardContent>{artifacts.length ? <div className="space-y-2">{artifacts.slice(0, 5).map((item) => <div key={item.id} className="flex flex-col justify-between gap-2 rounded-lg border p-3 md:flex-row md:items-center"><div><p className="text-sm font-medium">{item.name}</p><p className="text-xs text-muted-foreground">{sourceLabel(item.source.kind, tx)}{item.source.path ? ` · ${item.source.path}` : ""} · {formatBytes(item.size)} · {formatTimestamp(item.createdAt)}</p></div><div className="flex items-center gap-2"><StatusBadge status={item.verification} /><Button size="sm" variant="outline" onClick={() => onNavigate(`/backups/artifacts/${encodeURIComponent(item.id)}`)}>{tx("详情", "Details")}</Button></div></div>)}</div> : <p className="py-8 text-center text-sm text-muted-foreground">{tx("暂无归档", "No archives yet")}</p>}</CardContent></Card></>;
}

function Artifacts({ tx, items, selected, setSelected, acting, verify, download, remove, onNavigate, setRestoreTarget, hosts }: { tx: Tx; items: V8BackupArtifact[]; selected?: V8BackupArtifact; setSelected: (item?: V8BackupArtifact) => void; acting: boolean; verify: (item: V8BackupArtifact) => Promise<void>; download: (item: V8BackupArtifact) => Promise<void>; remove: (item: V8BackupArtifact) => Promise<void>; onNavigate: (path: string) => void; setRestoreTarget: (value: string) => void; hosts: HostOption[] }) {
  const hostName = (id: string) => { const host = hosts.find((item) => item.id === id); return host ? host.name || host.address || id : id; };
  const metadata = (selected?.metadata || {}) as Record<string, unknown>;
  return <>
    <Card><CardHeader><CardTitle className="flex items-center gap-2"><FileArchive className="h-4 w-4 text-primary" />{tx("归档清单", "Archives")}</CardTitle><CardDescription>{tx("删除会检查锁与引用；恢复前必须先完成完整性校验。", "Deletion checks locks and references; verify an archive before restoring it.")}</CardDescription></CardHeader><CardContent><div className="overflow-x-auto"><table className="w-full text-left text-sm"><thead className="border-b text-xs text-muted-foreground"><tr><th className="p-3">{tx("名称", "Name")}</th><th className="p-3">{tx("来源", "Source")}</th><th className="p-3">{tx("大小", "Size")}</th><th className="p-3">{tx("校验", "Verification")}</th><th className="p-3">{tx("状态", "State")}</th><th className="p-3">{tx("操作", "Actions")}</th></tr></thead><tbody>{items.map((item) => <tr key={item.id} className={`border-b last:border-0 ${selected?.id === item.id ? "bg-muted/50" : ""}`}><td className="p-3 font-medium">{item.name}<div className="text-xs text-muted-foreground">{formatTimestamp(item.createdAt)}</div></td><td className="p-3">{sourceLabel(item.source.kind, tx)}<div className="max-w-[240px] truncate text-xs text-muted-foreground">{item.source.hostId ? `${hostName(item.source.hostId)} · ` : ""}{item.source.path || item.source.database || ""}</div></td><td className="p-3 tabular-nums">{formatBytes(item.size)}</td><td className="p-3"><StatusBadge status={item.verification} /></td><td className="p-3"><StatusBadge status={item.state} /></td><td className="p-3"><div className="flex flex-wrap gap-2"><Button size="sm" variant="outline" onClick={() => { setSelected(item); onNavigate(`/backups/artifacts/${encodeURIComponent(item.id)}`); }}>{tx("详情", "Details")}</Button><Button size="sm" variant="outline" onClick={() => void verify(item)} disabled={acting || item.verification === "verified"}><ShieldCheck className="h-3.5 w-3.5" />{tx("校验", "Verify")}</Button><Button size="sm" variant="outline" onClick={() => void download(item)} disabled={acting || item.verification !== "verified"}>{tx("下载", "Download")}</Button><Button size="sm" variant="outline" onClick={() => { setSelected(item); setRestoreTarget(""); onNavigate(`/backups/restore?artifactId=${encodeURIComponent(item.id)}`); }} disabled={item.verification !== "verified"}>{tx("恢复", "Restore")}</Button><Button size="sm" variant="ghost" aria-label={tx("删除", "Delete")} onClick={() => void remove(item)} disabled={acting || item.locked}><Trash2 className="h-3.5 w-3.5" /></Button></div></td></tr>)}</tbody></table></div>{!items.length && <p className="py-10 text-center text-sm text-muted-foreground">{tx("暂无归档", "No archives yet")}</p>}</CardContent></Card>
    {selected ? <Card><CardHeader><CardTitle className="text-base">{selected.name}</CardTitle><CardDescription className="break-all font-mono text-xs">SHA-256 {selected.checksum}</CardDescription></CardHeader><CardContent className="grid gap-2 text-sm sm:grid-cols-2 lg:grid-cols-3">
      <Info label={tx("来源", "Source")} value={`${sourceLabel(selected.source.kind, tx)}${selected.source.hostId ? ` · ${hostName(selected.source.hostId)}` : ""}`} />
      <Info label={tx("路径 / 数据库", "Path / database")} value={selected.source.path || selected.source.database || "—"} />
      <Info label={tx("格式 / 大小", "Format / size")} value={`${selected.format} · ${formatBytes(selected.size)}`} />
      {metadata.transport ? <Info label={tx("传输通道", "Transport")} value={String(metadata.transport)} /> : null}
      {metadata.files ? <Info label={tx("文件数 / 原始大小", "Files / content size")} value={`${formatNumber(metadata.files)} · ${formatBytes(metadata.contentBytes)}`} /> : null}
      {metadata.excludes || metadata.includes ? <Info label={tx("包含 / 排除", "Include / exclude")} value={`${String(metadata.includes || "*")} / ${String(metadata.excludes || "—")}`} /> : null}
      <Info label={tx("创建时间", "Created")} value={formatTimestamp(selected.createdAt)} />
      <Info label={tx("过期时间", "Expires")} value={formatTimestamp(selected.expiresAt)} />
      <Info label={tx("锁定", "Locked")} value={selected.locked ? tx("是", "Yes") : tx("否", "No")} />
    </CardContent></Card> : null}
  </>;
}

function Info({ label, value }: { label: string; value: string }) {
  return <div className="rounded-md border p-2"><p className="text-xs text-muted-foreground">{label}</p><p className="mt-0.5 break-all text-sm">{value}</p></div>;
}

function Policies({ tx, policies, draft, setDraft, save, toggle, remove, acting, hosts }: { tx: Tx; policies: Array<Record<string, unknown>>; draft: V8BackupPolicy; setDraft: (value: V8BackupPolicy) => void; save: () => Promise<void>; toggle: (policy: Record<string, unknown>) => Promise<void>; remove: (policy: Record<string, unknown>) => Promise<void>; acting: boolean; hosts: HostOption[] }) {
  const scheduleLabel = (value: unknown) => ({ daily: tx("每日", "Daily"), weekly: tx("每周", "Weekly"), cron: "Cron" } as Record<string, string>)[String(value)] || String(value);
  const source = draft.source;
  return <section className="grid gap-6 xl:grid-cols-[1.2fr_.8fr]">
    <Card><CardHeader><CardTitle className="flex items-center gap-2"><Clock3 className="h-4 w-4 text-primary" />{tx("备份策略", "Backup policies")}</CardTitle><CardDescription>{tx("每日/每周/Cron 调度；保留数量与最大保存天数同时生效。", "Daily, weekly or cron schedules; retention count and maximum age both apply.")}</CardDescription></CardHeader><CardContent className="space-y-3">{policies.map((policy) => { const policySource = (policy.source || {}) as Record<string, unknown>; return <div key={String(policy.id)} className="flex flex-col gap-2 rounded-lg border p-3 md:flex-row md:items-center md:justify-between"><div className="min-w-0"><p className="text-sm font-medium">{String(policy.name)}</p><p className="truncate text-xs text-muted-foreground">{scheduleLabel(policy.schedule)}{policy.cron ? ` (${String(policy.cron)})` : ""} · {tx("保留 {n} 份", "keep {n}", { n: String(policy.retentionCount) })} · {String(policySource.path || policySource.database || "")}</p><p className="text-xs text-muted-foreground">{tx("上次运行", "Last run")}：{formatTimestamp(policy.lastRunAt)}{policy.lastResult ? ` · ${String(policy.lastResult)}` : ""} · {tx("下次", "Next")}：{formatTimestamp(policy.nextRunAt)}</p></div><div className="flex items-center gap-2"><StatusBadge status={policy.enabled ? "enabled" : "disabled"} /><Button size="sm" variant="outline" onClick={() => void toggle(policy)} disabled={acting}><Power className="h-3.5 w-3.5" />{policy.enabled ? tx("停用", "Disable") : tx("启用", "Enable")}</Button><Button size="sm" variant="ghost" aria-label={tx("删除", "Delete")} onClick={() => void remove(policy)} disabled={acting}><Trash2 className="h-3.5 w-3.5" /></Button></div></div>; })}{!policies.length && <p className="py-8 text-center text-sm text-muted-foreground">{tx("暂无策略", "No policies yet")}</p>}</CardContent></Card>
    <Card><CardHeader><CardTitle>{tx("新建策略", "New policy")}</CardTitle><CardDescription>{tx("保存时后端会再次校验源、存储和保留边界。", "The server validates the source, storage and retention when saving.")}</CardDescription></CardHeader><CardContent className="space-y-3">
      <input className={inputClass} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} placeholder={tx("策略名称", "Policy name")} />
      <select className={inputClass} value={source.hostId} onChange={(event) => setDraft({ ...draft, source: { ...source, hostId: event.target.value } })}><option value="">{tx("面板服务器本机", "The panel server")}</option>{hosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address} · {item.connectionMode === "agent" ? "Agent" : "SSH"}</option>)}</select>
      <input className={inputClass} value={source.path} onChange={(event) => setDraft({ ...draft, source: { ...source, path: event.target.value } })} placeholder={tx("源路径，例如 /var/www/site", "Source path, e.g. /var/www/site")} />
      {source.hostId ? <input className={inputClass} value={source.excludes.join(", ")} onChange={(event) => setDraft({ ...draft, source: { ...source, excludes: parseRules(event.target.value) } })} placeholder={tx("排除（可选）：node_modules, *.log", "Exclude (optional): node_modules, *.log")} /> : null}
      <div className="grid grid-cols-2 gap-3">
        <select className={inputClass} value={draft.schedule} onChange={(event) => setDraft({ ...draft, schedule: event.target.value })}><option value="daily">{tx("每日", "Daily")}</option><option value="weekly">{tx("每周", "Weekly")}</option><option value="cron">Cron</option></select>
        {draft.schedule === "cron" ? <input className={inputClass} value={draft.cron} onChange={(event) => setDraft({ ...draft, cron: event.target.value })} placeholder="0 3 * * *" /> : <span />}
        <label className="space-y-1 text-xs text-muted-foreground"><span>{tx("保留份数", "Keep copies")}</span><input className={inputClass} type="number" min={1} max={365} value={draft.retentionCount} onChange={(event) => setDraft({ ...draft, retentionCount: Number(event.target.value) })} /></label>
        <label className="space-y-1 text-xs text-muted-foreground"><span>{tx("最长保存天数", "Max age (days)")}</span><input className={inputClass} type="number" min={1} max={3650} value={draft.maxAgeDays} onChange={(event) => setDraft({ ...draft, maxAgeDays: Number(event.target.value) })} /></label>
      </div>
      <Button onClick={() => void save()} disabled={acting}>{tx("保存策略", "Save policy")}</Button>
    </CardContent></Card>
  </section>;
}

function Storage({ tx, overview }: { tx: Tx; overview?: V8BackupOverview }) { return <Card><CardHeader><CardTitle className="flex items-center gap-2"><DatabaseBackup className="h-4 w-4 text-primary" />{tx("存储健康", "Storage health")}</CardTitle><CardDescription>{tx("存储不可写或空间不足时预检会阻断执行。", "Preflight blocks backups when storage is not writable or is out of space.")}</CardDescription></CardHeader><CardContent className="grid gap-3 md:grid-cols-2">{overview?.storage?.map((item) => <div key={item.id} className="rounded-lg border p-4"><div className="flex justify-between"><p className="font-medium">{item.name}</p><StatusBadge status={item.writable ? "writable" : "blocked"} /></div><p className="mt-2 text-sm text-muted-foreground">{tx("已用 {used} · {free} · {count} 个归档", "{used} used · {free} · {count} archives", { used: formatBytes(item.usedBytes), free: item.freeBytes < 0 ? tx("可用空间未知", "free space unknown") : tx("可用 {n}", "{n} free", { n: formatBytes(item.freeBytes) }), count: formatNumber(item.artifactCount) })}</p><p className="mt-1 text-xs text-muted-foreground">{item.root}</p></div>) || <p className="text-sm text-muted-foreground">{tx("暂无存储信息", "No storage information")}</p>}</CardContent></Card>; }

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
  return <Card className={manual ? "border-red-300 bg-red-50 dark:border-red-900 dark:bg-red-500/10" : "border-blue-200 bg-blue-50 dark:border-blue-900 dark:bg-blue-500/10"}>
    <CardHeader className="pb-3"><CardTitle className="flex items-center justify-between gap-3 text-base"><span>{restoreJob ? tx("恢复任务", "Restore task") : tx("备份任务", "Backup task")}</span><StatusBadge status={status} /></CardTitle><CardDescription>{tx("在任务中心执行；取消只在安全边界生效，重试会创建新尝试，旧任务保持只读。", "Runs in the task center. Cancellation stops at a safe point; a retry creates a new attempt and keeps the old one read-only.")}</CardDescription></CardHeader>
    <CardContent className="space-y-3 text-sm"><div className="flex items-center justify-between gap-3"><span>{tx("当前阶段", "Phase")}：{phase}</span><span className="font-medium">{tx("第 {n} 次", "Attempt {n}", { n: attempt })} · {progress === undefined ? tx("等待进度", "Waiting for progress") : `${progress}%`}</span></div><Progress value={progress} />
      {Boolean(job?.currentStep) && <p className="text-muted-foreground">{tx("当前步骤", "Step")}：{String(job?.currentStep)}</p>}
      {completedSteps && <p className="text-muted-foreground">{tx("已完成", "Completed")}：{completedSteps}</p>}
      {Boolean(job?.safeMessage) && <p>{String(job?.safeMessage)}</p>}
      {Boolean(job?.failureCategory || job?.failureCode) && <p className="text-amber-800 dark:text-amber-200">{tx("失败分类", "Failure")}：{String(job?.failureCategory || "UNKNOWN")}{job?.failureCode ? ` · ${String(job?.failureCode)}` : ""}{job?.failureStage ? ` · ${tx("阶段", "stage")}：${String(job?.failureStage)}` : ""}</p>}
      {Boolean(job?.retryOf) && <p className="text-muted-foreground">{tx("重试自", "Retry of")}：{String(job?.retryOf)}</p>}
      {Boolean(restoreJob?.rollbackTaskId) && <p className="text-muted-foreground">{tx("回滚任务", "Rollback task")}：{String(restoreJob?.rollbackTaskId)}</p>}
      {manual && <p className="font-medium text-red-800 dark:text-red-300">{tx("恢复未自动重试或覆盖目标：请人工确认目标状态后处理。", "The restore was not retried or overwritten automatically; check the target before acting.")}</p>}
      <div className="flex flex-wrap gap-2">{cancellable && <Button size="sm" variant="outline" onClick={onCancel} disabled={acting}>{tx("取消任务", "Cancel")}</Button>}{retryable && !manual && <Button size="sm" onClick={onRetry} disabled={acting}>{tx("创建重试", "Retry")}</Button>}{rollbackAvailable && <Button size="sm" variant="outline" onClick={onRollback} disabled={acting}>{tx("执行安全回滚", "Roll back")}</Button>}</div>
    </CardContent>
  </Card>;
}

function Restore({ tx, selected, remoteDirectory, target, setTarget, targetDatabase, setTargetDatabase, plan, overwrite, setOverwrite, planRestore, execute, acting }: { tx: Tx; selected?: V8BackupArtifact; remoteDirectory: boolean; target: string; setTarget: (value: string) => void; targetDatabase: string; setTargetDatabase: (value: string) => void; plan?: Record<string, unknown>; overwrite: boolean; setOverwrite: (value: boolean) => void; planRestore: () => Promise<void>; execute: () => Promise<void>; acting: boolean }) {
  const database = selected?.source.kind === "database";
  const application = selected?.source.kind === "application";
  const conflicts = Array.isArray(plan?.conflicts) ? plan.conflicts.map(String) : [];
  const warnings = Array.isArray(plan?.warnings) ? plan.warnings.map(String) : [];
  const parent = selected?.source.path ? selected.source.path.replace(/\/+$/, "").replace(/\/[^/]*$/, "") || "/" : "";
  return <Card><CardHeader><CardTitle className="flex items-center gap-2"><ArchiveRestore className="h-4 w-4 text-primary" />{tx("恢复", "Restore")}</CardTitle><CardDescription>{tx("归档 → 校验 → 冲突预览 → 确认 → 恢复任务 → 恢复后校验。", "Archive → verify → preview conflicts → confirm → restore task → post-restore verification.")}</CardDescription></CardHeader><CardContent className="space-y-4">{selected ? <>
    <div className="rounded-lg border p-3 text-sm"><p className="font-medium">{selected.name}</p><p className="mt-1 break-all text-xs text-muted-foreground">{sourceLabel(selected.source.kind, tx)}{selected.source.path ? ` · ${selected.source.path}` : ""} · {selected.checksum}</p></div>
    {database ? <input className={inputClass} value={targetDatabase} onChange={(event) => setTargetDatabase(event.target.value)} placeholder={tx("目标数据库名，例如 app_restore", "Target database, e.g. app_restore")} />
      : application ? <p className="text-sm text-muted-foreground">{tx("应用实例归档会恢复到原实例。", "Application archives restore into their instance.")}</p>
      : <div className="space-y-1"><input className={inputClass} value={target} onChange={(event) => setTarget(event.target.value)} placeholder={remoteDirectory ? tx("恢复到的目录（留空=原位置 {parent}）", "Restore into directory (empty = original location {parent})", { parent }) : tx("允许根目录内的绝对恢复目标", "Absolute target inside the allowed roots")} />{remoteDirectory ? <p className="text-xs text-muted-foreground">{tx("归档内的顶层目录会在该目录下重建；留空即原位恢复，覆盖前会自动做安全备份。", "The archived top-level directory is recreated inside this directory. Leave empty to restore in place; a safety backup is taken before overwriting.")}</p> : null}</div>}
    <div className="flex flex-wrap items-center gap-2"><Button variant="outline" onClick={() => void planRestore()} disabled={acting}>{tx("生成恢复计划", "Plan restore")}</Button><Button onClick={() => void execute()} disabled={acting || !plan || plan.canExecute !== true || (conflicts.length > 0 && !overwrite)}>{tx("确认恢复", "Restore")}</Button></div>
    {plan && <div className="space-y-2 rounded-lg bg-muted/50 p-4 text-sm"><p className="font-medium">{tx("计划预览", "Plan")}{plan.targetPath ? ` · ${String(plan.targetPath)}` : ""}</p><p>{Array.isArray(plan.steps) ? plan.steps.map(String).join(" → ") : ""}</p>
      {conflicts.length > 0 && <div className="rounded-md border border-amber-300 p-2 text-amber-800 dark:border-amber-800 dark:text-amber-200"><p>{tx("冲突", "Conflicts")}：{conflicts.join("；")}</p><label className="mt-2 flex items-center gap-2"><input type="checkbox" checked={overwrite} onChange={(event) => setOverwrite(event.target.checked)} />{tx("允许覆盖", "Allow overwrite")}{plan.requiresSafetyBackup ? ` · ${tx("会先创建安全备份", "a safety backup is taken first")}` : ""}</label></div>}
      {warnings.length > 0 && <p className="text-amber-700 dark:text-amber-300">{warnings.join("；")}</p>}
    </div>}
  </> : <p className="py-8 text-center text-sm text-muted-foreground">{tx("请先在归档清单选择已校验的归档。", "Select a verified archive in the archive list first.")}</p>}</CardContent></Card>;
}

function StatusBadge({ status }: { status: string }) { const normalized = status.toLowerCase(); const variant = normalized.includes("fail") || normalized.includes("block") || normalized.includes("cancel") ? "danger" : normalized.includes("warn") || normalized.includes("pending") || normalized.includes("not_") ? "warning" : normalized.includes("success") || normalized.includes("verified") || normalized === "enabled" || normalized === "writable" ? "success" : "secondary"; return <Badge variant={variant}>{status}</Badge>; }
