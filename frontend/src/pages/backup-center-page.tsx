import { useEffect, useMemo, useState } from "react";
import {
  ArchiveRestore,
  CheckCircle2,
  Clock3,
  DatabaseBackup,
  FileArchive,
  Loader2,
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
import { formatNumber, formatTimestamp } from "@/lib/formatters";
import { createRequestId } from "@/lib/request-id";
import { backupArtifactIDFromPath } from "./backup-artifact-route";
import { useConfirm } from "@/components/confirm-dialog";

const inputClass = "h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring";

export function BackupCenterPage({
  pathname = "/backups",
  onNavigate,
}: {
  pathname?: string;
  onNavigate: (path: string) => void;
}) {
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const { t } = useI18n();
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
  const [sourceName, setSourceName] = useState("文件备份");
  const [sourcePath, setSourcePath] = useState("");
  const [sourceHostId, setSourceHostId] = useState(hostId);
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
  const [policyDraft, setPolicyDraft] = useState<V8BackupPolicy>(() => ({
    id: "",
    name: "每日应用文件备份",
    source: { id: "policy-files", kind: "files", name: "应用文件", path: "", engine: "", port: 0, database: "", credentialId: "", hostId: "", applicationInstanceId: "", includes: [], excludes: [] },
    storageId: "local",
    schedule: "daily",
    cron: "",
    retentionCount: 7,
    maxAgeDays: 30,
    enabled: true,
  }));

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

  async function runPreflight() {
    if (sourceKind === "application" && !applicationInstanceId) { toast("缺少应用实例", "请从应用实例详情进入备份中心"); return; }
    setActing(true);
    try {
      const response = await v8Api.preflightBackup({ source: sourceFromForm(), storageId: "local" });
      setPreflight({ status: response.status, checks: response.checks as Array<Record<string, string>> });
      setBackupPlan(undefined);
      toast(response.status === "BLOCKED" ? "预检被阻止" : "预检完成", response.status);
    } catch (error) { toast("预检失败", errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function runPlan() {
    if (sourceKind === "application" && !applicationInstanceId) { toast("缺少应用实例", "请从应用实例详情进入备份中心"); return; }
    setActing(true);
    try {
      const response = await v8Api.planBackup({ source: sourceFromForm(), storageId: "local" });
      setBackupPlan(response.plan);
      toast(response.plan.canExecute ? "计划已生成" : "计划被阻止", String(response.plan.status || ""));
    } catch (error) { toast("计划生成失败", errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function createBackup() {
    if (sourceKind === "application" && !applicationInstanceId) { toast("缺少应用实例", "请从应用实例详情进入备份中心"); return; }
    if (sourceKind === "database" && (!sourceHostId || !databaseName.trim() || !databaseCredentialId)) { toast("数据库参数不完整", "请选择主机、凭据并填写数据库名"); return; }
    if (sourceKind !== "database" && sourceKind !== "application" && !sourcePath.trim()) { toast("请输入源路径", "备份源不能为空"); return; }
    if (preflight.status === "BLOCKED") { toast("不能执行备份", "请先修复 BLOCKED 预检项"); return; }
    if (!backupPlan || backupPlan.canExecute !== true) { toast("不能执行备份", "请先完成预检并生成可执行计划"); return; }
    if (!(await confirm("系统将生成新的 Artifact 并写入本地存储。", { title: "确认创建备份", confirmLabel: "创建备份" }))) return;
    setActing(true);
    try {
      const payload: V8BackupCreateRequest = { source: sourceFromForm(), planId: String(backupPlan.id || ""), storageId: "local", policyId: "", confirm: true, idempotencyKey: createRequestId() };
      const response = await v8Api.createBackupArtifact(payload);
      setActiveTaskId(String(response.task?.id || ""));
      setActiveRestoreJobId("");
      setRestorePlan(undefined);
      setBackupJob(response.backupJob);
      toast("备份已创建", "可在 Artifact 详情中执行完整性校验");
      reload();
      onNavigate("/backups/artifacts");
    } catch (error) { toast("备份失败", errorMessage(error, t)); }
    finally { setActing(false); }
  }

  function sourceFromForm(): V8BackupSource {
    return { id: `${sourceKind}-${sourceName}`, kind: sourceKind, name: sourceName, path: sourceKind === "database" ? "" : sourcePath, engine: sourceKind === "database" ? databaseEngine : "", port: sourceKind === "database" ? databasePort : 0, database: sourceKind === "database" ? databaseName : "", credentialId: sourceKind === "database" ? databaseCredentialId : "", hostId: sourceKind === "database" || sourceKind === "files" ? sourceHostId : "", applicationInstanceId, includes: [], excludes: [] };
  }

  async function verify(item: V8BackupArtifact) {
    setActing(true);
    try { await v8Api.verifyBackupArtifact(item.id); toast("校验通过", `${item.name} 已验证`); reload(); }
    catch (error) { toast("校验失败", errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function download(item: V8BackupArtifact) {
    setActing(true);
    try {
      const response = await v8Api.downloadBackupArtifact(item.id);
      const url = URL.createObjectURL(await response.blob());
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = `${item.id}.${item.format === "sql" ? "sql" : "zip"}`;
      anchor.click();
      URL.revokeObjectURL(url);
      toast("下载已开始", item.name);
    } catch (error) { toast("下载失败", errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function remove(item: V8BackupArtifact) {
    if (!(await confirm(`删除 Artifact「${item.name}」后不可恢复。`, { title: "确认删除", confirmLabel: "删除", destructive: true }))) return;
    setActing(true);
    try { await v8Api.deleteBackupArtifact(item.id, { confirm: true }); toast("Artifact 已删除", item.name); setSelected(undefined); reload(); }
    catch (error) { toast("删除被阻止", errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function createRestorePlan() {
    if (!selected) { toast("缺少恢复目标", "请选择 Artifact 并填写恢复目标"); return; }
    if (selected.source.kind === "database" ? !restoreTargetDatabase.trim() : !restoreTarget.trim()) { toast("缺少恢复目标", selected.source.kind === "database" ? "请填写目标数据库名" : "请填写目标路径"); return; }
    setActing(true);
    try { const response = await v8Api.planBackupRestore({ artifactId: selected.id, targetPath: restoreTarget, targetDatabase: restoreTargetDatabase }); setRestorePlan(response.plan); onNavigate("/backups/restore"); }
    catch (error) { toast("恢复计划失败", errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function executeRestore() {
    if (!selected || (selected.source.kind === "database" ? !restoreTargetDatabase.trim() : !restoreTarget.trim()) || !restorePlan) return;
    if (!(await confirm("默认不会覆盖已存在目标；请确认影响范围。", { title: "确认执行恢复", confirmLabel: "开始恢复", destructive: true }))) return;
    setActing(true);
    try {
      const response = await v8Api.executeBackupRestore(selected.id, { targetPath: restoreTarget, targetDatabase: restoreTargetDatabase, confirm: true, force: false, safetyBackupReady: false, idempotencyKey: createRequestId() });
      setBackupJob(undefined);
      setActiveTaskId(String(response.task?.id || ""));
      setActiveRestoreJobId(String(response.restore?.id || ""));
      toast("恢复任务已提交", "可在下方查看阶段、取消与恢复决策");
      reload();
    }
    catch (error) { toast("恢复被阻止", errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function cancelActive() {
    if (!activeTaskId) return;
    setActing(true);
    try {
      if (activeRestoreJobId) await v8Api.cancelBackupRestore(activeRestoreJobId);
      else await v8Api.cancelBackupTask(activeTaskId);
      toast("已请求取消", "系统将在安全边界完成清理后确认取消");
      taskDetail.reload();
      restoreDetail.reload();
    } catch (error) { toast("取消未完成", errorMessage(error, t)); }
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
      toast("已创建新的重试尝试", "原失败任务保持只读");
      reload();
    } catch (error) { toast("重试未完成", errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function rollbackActive() {
    if (!activeRestoreJobId) return;
    setActing(true);
    try {
      const response = await v8Api.rollbackBackupRestore(activeRestoreJobId);
      setActiveTaskId(String(response.task?.id || activeTaskId));
      toast("回滚任务已提交", "请等待安全备份恢复与恢复后校验");
      reload();
    } catch (error) { toast("回滚未完成", errorMessage(error, t)); }
    finally { setActing(false); }
  }

  async function savePolicy() {
    if (!policyDraft.source.path.trim()) { toast("策略源路径不能为空", "请填写允许根目录下的路径"); return; }
    setActing(true);
    try { await v8Api.createBackupPolicy(policyDraft); toast("策略已保存", policyDraft.name); reload(); }
    catch (error) { toast("策略保存失败", errorMessage(error, t)); }
    finally { setActing(false); }
  }

  const items = artifacts.data?.artifacts || [];
  return (
    <div className="space-y-6">
      {confirmDialog}
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">备份与恢复中心</p>
          <p className="mt-1 text-sm text-muted-foreground">统一管理 Backup Source、Artifact、完整性校验与安全恢复计划。</p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button variant={section === "overview" ? "default" : "outline"} onClick={() => onNavigate("/backups")}>总览</Button>
          <Button variant={section === "artifacts" ? "default" : "outline"} onClick={() => onNavigate("/backups/artifacts")}>Artifacts</Button>
          <Button variant={section === "policies" ? "default" : "outline"} onClick={() => onNavigate("/backups/policies")}>策略</Button>
          <Button variant={section === "storage" ? "default" : "outline"} onClick={() => onNavigate("/backups/storage")}>存储</Button>
          <Button variant="outline" onClick={reload} disabled={acting}><RefreshCw className="h-4 w-4" />刷新</Button>
        </div>
      </div>

      {(overview.error || artifacts.error || policies.error || artifactDetail.error || backupJobDetail.error || backupTasks.error || restoreDetail.error || taskDetail.error) && <Card className="border-amber-200 bg-amber-50"><CardContent className="pt-5 text-sm text-amber-800">{errorMessage(overview.error || artifacts.error || policies.error || artifactDetail.error || backupJobDetail.error || backupTasks.error || restoreDetail.error || taskDetail.error, t)}</CardContent></Card>}
      {(activeTaskId || backupJob || restoreJob) && <ReliabilityPanel task={activeTask} backupJob={backupJobDetail.data?.backupJob || backupJob} restoreJob={restoreJob} acting={acting} onCancel={() => void cancelActive()} onRetry={() => void retryActive()} onRollback={() => void rollbackActive()} />}
      {applicationInstanceId && <Card className="border-blue-200 bg-blue-50"><CardContent className="pt-5 text-sm text-blue-900">已从应用实例进入备份中心：{applicationInstanceId}。预检与计划由后端按当前 Agent 能力决定；如果能力不可用，会返回结构化阻断原因，不会伪装成已完成。</CardContent></Card>}

      {section === "overview" && <Overview overview={overview.data} artifacts={items} onNavigate={onNavigate} />}
      {section === "artifacts" && <Artifacts items={items} selected={selected} setSelected={setSelected} acting={acting} verify={verify} download={download} remove={remove} onNavigate={onNavigate} setRestoreTarget={setRestoreTarget} />}
      {section === "policies" && <Policies policies={policies.data?.policies || []} draft={policyDraft} setDraft={setPolicyDraft} save={savePolicy} acting={acting} />}
      {section === "storage" && <Storage overview={overview.data} />}
      {section === "restore" && <Restore selected={selected} target={restoreTarget} setTarget={setRestoreTarget} targetDatabase={restoreTargetDatabase} setTargetDatabase={setRestoreTargetDatabase} plan={restorePlan} planRestore={createRestorePlan} execute={executeRestore} acting={acting} />}

      <Card>
        <CardHeader><CardTitle className="flex items-center gap-2"><FileArchive className="h-4 w-4 text-primary" />手动备份</CardTitle><CardDescription>流程：选择源 → 预检 → 生成计划 → 确认 → 进入共享 Task Center。数据库备份只保存凭据 ID，密码始终由服务端解析。</CardDescription></CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2 xl:grid-cols-4 xl:items-end">
          <label className="space-y-2 text-sm"><span className="text-muted-foreground">源类型</span><select className={inputClass} disabled={Boolean(applicationInstanceId)} value={sourceKind} onChange={(event) => { setSourceKind(event.target.value); setPreflight({}); setBackupPlan(undefined); }}><option value="files">文件/目录（可执行）</option><option value="panel">面板包（可执行）</option><option value="database">数据库（MySQL/MariaDB/PostgreSQL）</option><option value="application">应用实例（从实例进入）</option></select></label>
          <label className="space-y-2 text-sm"><span className="text-muted-foreground">备份名称</span><input className={inputClass} value={sourceName} onChange={(event) => setSourceName(event.target.value)} /></label>
          {sourceKind === "database" ? <>
            <label className="space-y-2 text-sm"><span className="text-muted-foreground">目标主机</span><select className={inputClass} value={sourceHostId} onChange={(event) => { setSourceHostId(event.target.value); setPreflight({}); setBackupPlan(undefined); }}><option value="">请选择已授权主机</option>{hosts.data?.hosts.filter((item) => item.enabled !== false).map((item) => <option key={item.id} value={item.id}>{item.name || item.address} · {item.id}</option>)}</select></label>
            <label className="space-y-2 text-sm"><span className="text-muted-foreground">数据库引擎 / 端口</span><span className="flex gap-2"><select className={inputClass} value={databaseEngine} onChange={(event) => { const value = event.target.value; setDatabaseEngine(value); setDatabasePort(value === "postgresql" ? 5432 : 3306); setPreflight({}); setBackupPlan(undefined); }}><option value="mysql">MySQL</option><option value="mariadb">MariaDB</option><option value="postgresql">PostgreSQL</option></select><input className={inputClass} type="number" min={1} max={65535} value={databasePort} onChange={(event) => setDatabasePort(Number(event.target.value))} /></span></label>
            <label className="space-y-2 text-sm"><span className="text-muted-foreground">数据库名</span><input className={inputClass} value={databaseName} placeholder="例如 app" onChange={(event) => { setDatabaseName(event.target.value); setPreflight({}); setBackupPlan(undefined); }} /></label>
            <label className="space-y-2 text-sm"><span className="text-muted-foreground">数据库凭据</span><select className={inputClass} value={databaseCredentialId} onChange={(event) => { setDatabaseCredentialId(event.target.value); setPreflight({}); setBackupPlan(undefined); }}><option value="">请选择服务端凭据</option>{credentials.data?.credentials.map((item) => <option key={item.id} value={item.id}>{item.displayName || item.id}</option>)}</select></label>
          </> : <>
            {sourceKind === "files" && <label className="space-y-2 text-sm"><span className="text-muted-foreground">所在主机</span><select className={inputClass} value={sourceHostId} onChange={(event) => { setSourceHostId(event.target.value); setPreflight({}); setBackupPlan(undefined); }}><option value="">面板服务器本机</option>{hosts.data?.hosts.filter((item) => item.enabled !== false && item.connectionMode === "direct").map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}</select></label>}
            <label className={`space-y-2 text-sm ${sourceKind === "files" ? "" : "xl:col-span-2"}`}><span className="text-muted-foreground">源路径</span><input className={inputClass} value={sourcePath} placeholder={sourceKind === "files" && sourceHostId ? "主机允许目录内的绝对路径，例如 /var/www/site" : "允许根目录内的绝对路径"} onChange={(event) => { setSourcePath(event.target.value); setPreflight({}); setBackupPlan(undefined); }} /></label>
          </>}
          <div className="flex flex-wrap gap-2"><Button variant="outline" onClick={() => void runPreflight()} disabled={acting}><ShieldCheck className="h-4 w-4" />预检</Button><Button variant="outline" onClick={() => void runPlan()} disabled={acting}><FileArchive className="h-4 w-4" />生成计划</Button><Button onClick={() => void createBackup()} disabled={acting}>{acting ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArchiveRestore className="h-4 w-4" />}创建</Button></div>
        </CardContent>
        {preflight.status && <CardContent className="border-t pt-4"><div className="flex items-center gap-2 text-sm"><StatusBadge status={preflight.status} />{preflight.status === "BLOCKED" ? "预检阻止执行" : "可以继续，但请阅读 Warning"}</div><div className="mt-3 grid gap-2 md:grid-cols-2">{preflight.checks?.map((check) => <div key={check.key} className="rounded-md border p-2 text-xs"><span className="font-medium">{check.key}</span><span className="ml-2 text-muted-foreground">{check.detail}</span></div>)}</div></CardContent>}
      </Card>
      {backupPlan && <Card className={backupPlan.canExecute === true ? "border-emerald-200 bg-emerald-50" : "border-amber-200 bg-amber-50"}><CardContent className="pt-5 text-sm"><div className="flex items-center gap-2"><StatusBadge status={String(backupPlan.status || "BLOCKED")} />{backupPlan.canExecute === true ? "计划允许执行，确认后才会创建 Artifact" : "计划阻止执行，请处理检查项"}</div>{Array.isArray(backupPlan.warnings) && backupPlan.warnings.length > 0 && <ul className="mt-2 list-disc pl-5 text-muted-foreground">{backupPlan.warnings.map((warning) => <li key={String(warning)}>{String(warning)}</li>)}</ul>}</CardContent></Card>}
    </div>
  );
}

function Overview({ overview, artifacts, onNavigate }: { overview?: V8BackupOverview; artifacts: V8BackupArtifact[]; onNavigate: (path: string) => void }) {
  const cards = [{ label: "Artifacts", value: overview?.artifactCount ?? artifacts.length, icon: FileArchive }, { label: "已成功", value: overview?.succeededCount ?? 0, icon: CheckCircle2 }, { label: "完整性待校验", value: overview?.pendingVerificationCount ?? 0, icon: ShieldCheck }, { label: "失败", value: overview?.failedCount ?? 0, icon: TriangleAlert }];
  return <><section className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">{cards.map((item) => { const Icon = item.icon; return <Card key={item.label}><CardContent className="flex items-center justify-between pt-5"><div><p className="text-sm text-muted-foreground">{item.label}</p><p className="mt-2 text-2xl font-semibold">{formatNumber(item.value)}</p></div><Icon className="h-5 w-5 text-primary" /></CardContent></Card>; })}</section><Card><CardHeader><CardTitle>最近 Artifact</CardTitle><CardDescription>未完成 SHA-256 校验的 Artifact 不允许进入恢复执行。</CardDescription></CardHeader><CardContent>{artifacts.length ? <div className="space-y-2">{artifacts.slice(0, 5).map((item) => <div key={item.id} className="flex flex-col justify-between gap-2 rounded-lg border p-3 md:flex-row md:items-center"><div><p className="text-sm font-medium">{item.name}</p><p className="text-xs text-muted-foreground">{item.source.kind} · {formatNumber(item.size)} bytes · {formatTimestamp(item.createdAt)}</p></div><div className="flex items-center gap-2"><StatusBadge status={item.verification} /><Button size="sm" variant="outline" onClick={() => onNavigate("/backups/artifacts")}>详情</Button></div></div>)}</div> : <p className="py-8 text-center text-sm text-muted-foreground">暂无 Artifact</p>}</CardContent></Card></>;
}

function Artifacts({ items, selected, setSelected, acting, verify, download, remove, onNavigate, setRestoreTarget }: { items: V8BackupArtifact[]; selected?: V8BackupArtifact; setSelected: (item?: V8BackupArtifact) => void; acting: boolean; verify: (item: V8BackupArtifact) => Promise<void>; download: (item: V8BackupArtifact) => Promise<void>; remove: (item: V8BackupArtifact) => Promise<void>; onNavigate: (path: string) => void; setRestoreTarget: (value: string) => void }) {
  return <Card><CardHeader><CardTitle className="flex items-center gap-2"><FileArchive className="h-4 w-4 text-primary" />Artifact 清单</CardTitle><CardDescription>支持按来源、状态、校验状态筛选；删除会检查锁与引用。</CardDescription></CardHeader><CardContent><div className="overflow-x-auto"><table className="w-full text-left text-sm"><thead className="border-b text-xs text-muted-foreground"><tr><th className="p-3">名称</th><th className="p-3">来源</th><th className="p-3">大小</th><th className="p-3">校验</th><th className="p-3">状态</th><th className="p-3">操作</th></tr></thead><tbody>{items.map((item) => <tr key={item.id} className={`border-b last:border-0 ${selected?.id === item.id ? "bg-muted/50" : ""}`}><td className="p-3 font-medium">{item.name}<div className="text-xs text-muted-foreground">{formatTimestamp(item.createdAt)}</div></td><td className="p-3">{item.source.kind}</td><td className="p-3">{formatNumber(item.size)} B</td><td className="p-3"><StatusBadge status={item.verification} /></td><td className="p-3"><StatusBadge status={item.state} /></td><td className="p-3"><div className="flex flex-wrap gap-2"><Button size="sm" variant="outline" onClick={() => { setSelected(item); onNavigate(`/backups/artifacts/${encodeURIComponent(item.id)}`); }}>详情</Button><Button size="sm" variant="outline" onClick={() => void verify(item)} disabled={acting || item.verification === "verified"}><ShieldCheck className="h-3.5 w-3.5" />校验</Button><Button size="sm" variant="outline" onClick={() => void download(item)} disabled={acting || item.verification !== "verified"}>下载</Button><Button size="sm" variant="outline" onClick={() => { setSelected(item); setRestoreTarget(""); onNavigate(`/backups/restore?artifactId=${encodeURIComponent(item.id)}`); }} disabled={item.verification !== "verified"}>恢复</Button><Button size="sm" variant="ghost" onClick={() => void remove(item)} disabled={acting || item.locked}><Trash2 className="h-3.5 w-3.5" /></Button></div></td></tr>)}</tbody></table></div>{!items.length && <p className="py-10 text-center text-sm text-muted-foreground">暂无 Artifact</p>}</CardContent></Card>;
}

function Policies({ policies, draft, setDraft, save, acting }: { policies: Array<Record<string, unknown>>; draft: V8BackupPolicy; setDraft: (value: V8BackupPolicy) => void; save: () => Promise<void>; acting: boolean }) {
  return <section className="grid gap-6 xl:grid-cols-[1.2fr_.8fr]"><Card><CardHeader><CardTitle className="flex items-center gap-2"><Clock3 className="h-4 w-4 text-primary" />备份策略</CardTitle><CardDescription>每日/每周/自定义 Cron，保留数量与最大保存天数同时生效。</CardDescription></CardHeader><CardContent className="space-y-3">{policies.map((policy) => <div key={String(policy.id)} className="flex items-center justify-between rounded-lg border p-3"><div><p className="text-sm font-medium">{String(policy.name)}</p><p className="text-xs text-muted-foreground">{String(policy.schedule)} · 保留 {String(policy.retentionCount)} 份</p></div><StatusBadge status={policy.enabled ? "enabled" : "disabled"} /></div>)}{!policies.length && <p className="py-8 text-center text-sm text-muted-foreground">暂无策略</p>}</CardContent></Card><Card><CardHeader><CardTitle>新建策略</CardTitle><CardDescription>保存前仍会由后端校验源类型、存储和保留边界。</CardDescription></CardHeader><CardContent className="space-y-3"><input className={inputClass} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} placeholder="策略名称" /><input className={inputClass} value={draft.source.path} onChange={(event) => setDraft({ ...draft, source: { ...draft.source, path: event.target.value } })} placeholder="源路径" /><div className="grid grid-cols-2 gap-3"><select className={inputClass} value={draft.schedule} onChange={(event) => setDraft({ ...draft, schedule: event.target.value })}><option value="daily">每日</option><option value="weekly">每周</option><option value="cron">Cron</option></select><input className={inputClass} type="number" min={1} max={365} value={draft.retentionCount} onChange={(event) => setDraft({ ...draft, retentionCount: Number(event.target.value) })} /></div><Button onClick={() => void save()} disabled={acting}>保存策略</Button></CardContent></Card></section>;
}

function Storage({ overview }: { overview?: V8BackupOverview }) { return <Card><CardHeader><CardTitle className="flex items-center gap-2"><DatabaseBackup className="h-4 w-4 text-primary" />存储健康</CardTitle><CardDescription>本地存储优先；存储不可写或空间不足时后端预检必须阻断执行。</CardDescription></CardHeader><CardContent className="grid gap-3 md:grid-cols-2">{overview?.storage?.map((item) => <div key={item.id} className="rounded-lg border p-4"><div className="flex justify-between"><p className="font-medium">{item.name}</p><StatusBadge status={item.writable ? "writable" : "blocked"} /></div><p className="mt-2 text-sm text-muted-foreground">{formatNumber(item.usedBytes)} B 已使用 · {item.freeBytes < 0 ? "可用空间未知" : `${formatNumber(item.freeBytes)} B 可用`} · {formatNumber(item.artifactCount)} 个 Artifact</p><p className="mt-1 text-xs text-muted-foreground">{item.root}</p></div>) || <p className="text-sm text-muted-foreground">暂无存储信息</p>}</CardContent></Card>; }

function ReliabilityPanel({
  task,
  backupJob,
  restoreJob,
  acting,
  onCancel,
  onRetry,
  onRollback,
}: {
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
  return <Card className={manual ? "border-red-300 bg-red-50" : "border-blue-200 bg-blue-50"}>
    <CardHeader className="pb-3"><CardTitle className="flex items-center justify-between gap-3 text-base"><span>可靠性任务状态</span><StatusBadge status={status} /></CardTitle><CardDescription>共享 Task Center 执行；取消只在安全边界生效，重试创建新 Attempt，旧任务保持只读。</CardDescription></CardHeader>
    <CardContent className="space-y-3 text-sm"><div className="flex items-center justify-between gap-3"><span>当前阶段：{phase}</span><span className="font-medium">Attempt {attempt} · {progress === undefined ? "等待后端进度" : `${progress}%`}</span></div><Progress value={progress} />
      {Boolean(job?.currentStep) && <p className="text-muted-foreground">当前步骤：{String(job?.currentStep)}</p>}
      {completedSteps && <p className="text-muted-foreground">已完成步骤：{completedSteps}</p>}
      {Boolean(job?.safeMessage) && <p>{String(job?.safeMessage)}</p>}
      {Boolean(job?.failureCategory || job?.failureCode) && <p className="text-amber-800">失败分类：{String(job?.failureCategory || "UNKNOWN")}{job?.failureCode ? ` · ${String(job?.failureCode)}` : ""}{job?.failureStage ? ` · 阶段：${String(job?.failureStage)}` : ""}</p>}
      {Boolean(job?.retryOf) && <p className="text-muted-foreground">本次重试关联原任务：{String(job?.retryOf)}</p>}
      {Boolean(restoreJob?.rollbackTaskId) && <p className="text-muted-foreground">回滚任务：{String(restoreJob?.rollbackTaskId)}</p>}
      {manual && <p className="font-medium text-red-800">恢复未自动重试或覆盖目标：需要人工确认目标状态后处理。</p>}
      <div className="flex flex-wrap gap-2">{cancellable && <Button size="sm" variant="outline" onClick={onCancel} disabled={acting}>取消任务</Button>}{retryable && !manual && <Button size="sm" onClick={onRetry} disabled={acting}>创建重试</Button>}{rollbackAvailable && <Button size="sm" variant="outline" onClick={onRollback} disabled={acting}>执行安全回滚</Button>}</div>
    </CardContent>
  </Card>;
}

function Restore({ selected, target, setTarget, targetDatabase, setTargetDatabase, plan, planRestore, execute, acting }: { selected?: V8BackupArtifact; target: string; setTarget: (value: string) => void; targetDatabase: string; setTargetDatabase: (value: string) => void; plan?: Record<string, unknown>; planRestore: () => Promise<void>; execute: () => Promise<void>; acting: boolean }) { const database = selected?.source.kind === "database"; return <Card><CardHeader><CardTitle className="flex items-center gap-2"><ArchiveRestore className="h-4 w-4 text-primary" />恢复计划</CardTitle><CardDescription>Artifact → 校验 → 冲突预览 → 确认 → Restore Job → 恢复后校验。</CardDescription></CardHeader><CardContent className="space-y-4">{selected ? <><div className="rounded-lg border p-3 text-sm"><p className="font-medium">{selected.name}</p><p className="mt-1 text-xs text-muted-foreground">{selected.source.kind} · {selected.checksum}</p></div>{database ? <input className={inputClass} value={targetDatabase} onChange={(event) => setTargetDatabase(event.target.value)} placeholder="目标数据库名，例如 app_restore" /> : <input className={inputClass} value={target} onChange={(event) => setTarget(event.target.value)} placeholder="允许根目录内的绝对恢复目标" />}<div className="flex gap-2"><Button variant="outline" onClick={() => void planRestore()} disabled={acting}>生成恢复计划</Button><Button onClick={() => void execute()} disabled={acting || !plan || plan.canExecute !== true}>确认恢复</Button></div>{plan && <div className="rounded-lg bg-muted/50 p-4 text-sm"><p className="font-medium">计划预览</p><p className="mt-2">{Array.isArray(plan.steps) ? plan.steps.map(String).join(" → ") : "后端已返回恢复计划"}</p>{Array.isArray(plan.conflicts) && plan.conflicts.length > 0 && <p className="mt-2 text-warning">冲突：{plan.conflicts.map(String).join("；")}</p>}{Array.isArray(plan.warnings) && plan.warnings.length > 0 && <p className="mt-2 text-warning">{plan.warnings.map(String).join("；")}</p>}</div>}</> : <p className="py-8 text-center text-sm text-muted-foreground">请先在 Artifact 清单选择已校验的 Artifact。</p>}</CardContent></Card>; }

function StatusBadge({ status }: { status: string }) { const normalized = status.toLowerCase(); const variant = normalized.includes("fail") || normalized.includes("block") || normalized.includes("cancel") ? "danger" : normalized.includes("warn") || normalized.includes("pending") || normalized.includes("not_") ? "warning" : normalized.includes("success") || normalized.includes("verified") || normalized === "enabled" || normalized === "writable" ? "success" : "secondary"; return <Badge variant={variant}>{status}</Badge>; }
