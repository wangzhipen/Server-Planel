// The backup center's panels: overview, artifacts, policies, reliability and restore.
import { hostDisplayName } from "@/lib/host-name";
import { ArchiveRestore, CheckCircle2, Clock3, DatabaseBackup, FileArchive, Loader2, Power, ShieldCheck, Trash2, TriangleAlert } from "lucide-react";
import type { V8BackupArtifact, V8BackupJob, V8BackupOverview, V8BackupPolicy, V8BackupRestoreJob } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { BackupForecastCard, readForecast } from "@/pages/backup-forecast";
import { Progress } from "@/components/ui/progress";
import { normalizeTaskProgress } from "@/lib/task-progress";
import { useI18n } from "@/i18n";
import "@/i18n/pages/inspection-fixes";
import { restoreStageText } from "@/i18n/pages/restore-stages";
import { formatBytes, formatNumber, formatTimestamp } from "@/lib/formatters";
import { ArtifactOffsite, OffsiteHint } from "@/pages/backup-offsite";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";

export const inputClass = "h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring";

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

export type HostOption = { id: string; name?: string; address?: string; connectionMode?: string; enabled?: boolean };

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

export function Overview({ tx, overview, artifacts, onNavigate }: { tx: Tx; overview?: V8BackupOverview; artifacts: V8BackupArtifact[]; onNavigate: (path: string) => void }) {
  // Without a fleet overview (inside a host) the tiles count that host's archives.
  const count = (test: (item: V8BackupArtifact) => boolean) => artifacts.filter(test).length;
  const cards = [{ label: tx("归档", "Archives"), value: overview?.artifactCount ?? artifacts.length, icon: FileArchive }, { label: tx("已成功", "Succeeded"), value: overview?.succeededCount ?? count((item) => item.state === "succeeded"), icon: CheckCircle2 }, { label: tx("待完整性校验", "Awaiting verification"), value: overview?.pendingVerificationCount ?? count((item) => item.state === "succeeded" && item.verification !== "verified"), icon: ShieldCheck }, { label: tx("失败", "Failed"), value: overview?.failedCount ?? count((item) => item.state === "failed"), icon: TriangleAlert }];
  return <><OffsiteHint summary={overview?.offsite} onNavigate={onNavigate} /><section className="grid grid-cols-2 gap-3 xl:grid-cols-4">{cards.map((item) => { const Icon = item.icon; return <Card key={item.label}><CardContent className="flex items-center justify-between px-4 py-3"><div><p className="text-xs text-muted-foreground">{item.label}</p><p className="num mt-1 text-xl font-semibold">{formatNumber(item.value)}</p></div><Icon className="h-5 w-5 text-primary" /></CardContent></Card>; })}</section><BackupForecastCard forecast={readForecast(overview?.forecast)} /><Card><CardHeader><CardTitle>{tx("最近归档", "Recent archives")}</CardTitle><CardDescription>{tx("未完成 SHA-256 校验的归档不能用于恢复。", "Archives without SHA-256 verification cannot be restored.")}</CardDescription></CardHeader><CardContent>{artifacts.length ? <div className="space-y-2">{artifacts.slice(0, 5).map((item) => <div key={item.id} className="flex flex-col justify-between gap-2 rounded-lg border p-3 md:flex-row md:items-center"><div><p className="text-sm font-medium">{item.name}</p><p className="text-xs text-muted-foreground">{sourceLabel(item.source.kind, tx)}{item.source.path ? ` · ${item.source.path}` : ""} · {formatBytes(item.size)} · {formatTimestamp(item.createdAt)}</p></div><div className="flex items-center gap-2"><StatusBadge status={item.verification} /><Button size="sm" variant="outline" onClick={() => onNavigate(`/backups/artifacts/${encodeURIComponent(item.id)}`)}>{tx("详情", "Details")}</Button></div></div>)}</div> : <p className="py-8 text-center text-sm text-muted-foreground">{tx("暂无归档", "No archives yet")}</p>}</CardContent></Card></>;
}

export function Artifacts({ loading, failed, tx, refresh, reload, items, selected, setSelected, acting, verify, download, remove, onNavigate, setRestoreTarget, hosts }: { loading: boolean; failed: boolean; tx: Tx; refresh: number; reload: () => void; items: V8BackupArtifact[]; selected?: V8BackupArtifact; setSelected: (item?: V8BackupArtifact) => void; acting: boolean; verify: (item: V8BackupArtifact) => Promise<void>; download: (item: V8BackupArtifact) => Promise<void>; remove: (item: V8BackupArtifact) => Promise<void>; onNavigate: (path: string) => void; setRestoreTarget: (value: string) => void; hosts: HostOption[] }) {
  const { t } = useI18n();
  const hostName = (id: string) => hostDisplayName(id, hosts.length ? hosts : undefined, t);
  const metadata = (selected?.metadata || {}) as Record<string, unknown>;
  return <>
    <Card><CardHeader><CardTitle className="flex items-center gap-2"><FileArchive className="h-4 w-4 text-primary" />{tx("归档清单", "Archives")}</CardTitle><CardDescription>{tx("点「恢复」即可还原；未校验的归档会在恢复或下载前自动校验。", "Click Restore; unverified archives are verified automatically before a restore or download.")}</CardDescription></CardHeader><CardContent><ul className="divide-y rounded-xl border">{items.map((item) => <li key={item.id} className={`flex flex-wrap items-center gap-x-4 gap-y-2 px-3 py-2.5 ${selected?.id === item.id ? "bg-muted/50" : ""}`}>
      <div className="min-w-0 flex-1 basis-60">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1"><span className="truncate font-medium" title={item.name}>{item.name}</span><StatusBadge status={item.state} />{(item.metadata as Record<string, unknown> | undefined)?.restoreSafetyFor ? <Badge variant="secondary" title={t("inspectionFixes.restoreSafetyHint", { date: formatTimestamp(item.expiresAt) })}>{t("inspectionFixes.restoreSafety")}</Badge> : null}{item.state !== "failed" && <StatusBadge status={item.verification} />}</div>
        <p className="mt-0.5 truncate text-xs text-muted-foreground">{sourceLabel(item.source.kind, tx)}{item.source.hostId ? ` · ${hostName(item.source.hostId)}` : ""}{item.source.path || item.source.database ? ` · ${item.source.path || item.source.database}` : ""} · <span className="num">{formatBytes(item.size)}</span> · {formatTimestamp(item.createdAt)}</p>
      </div>
      <div className="flex flex-wrap items-center justify-end gap-1">
        <Button size="sm" variant="ghost" onClick={() => { setSelected(item); setRestoreTarget(""); onNavigate(`/backups/restore?artifactId=${encodeURIComponent(item.id)}`); }} disabled={item.state === "failed"}><ArchiveRestore className="h-3.5 w-3.5" />{tx("恢复", "Restore")}</Button>
        <Button size="sm" variant="ghost" onClick={() => void download(item)} disabled={acting || item.state !== "succeeded"}>{tx("下载", "Download")}</Button>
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

export function DedupToggle({ tx, checked, onChange }: { tx: Tx; checked: boolean; onChange: (value: boolean) => void }) {
  return <label className="flex items-start gap-2 text-sm">
    <Checkbox className="mt-1" checked={checked} onChange={(event) => onChange(event.target.checked)} />
    <span><span className="font-medium">{tx("去重存储", "Deduplicated storage")}</span><span className="block text-xs text-muted-foreground">{tx("按数据块保存，和之前备份相同的部分不再重复占用空间；恢复、下载和异地副本仍是完整归档。", "Kept as chunks, so parts unchanged since earlier backups take no extra space; restores, downloads and offsite copies are still whole archives.")}</span></span>
  </label>;
}

function Info({ label, value }: { label: string; value: string }) {
  return <div className="rounded-md border p-2"><p className="text-xs text-muted-foreground">{label}</p><p className="mt-0.5 break-all text-sm">{value}</p></div>;
}

export function Policies({ tx, policies, draft, setDraft, save, toggle, remove, acting, hosts }: { tx: Tx; policies: Array<Record<string, unknown>>; draft: V8BackupPolicy; setDraft: (value: V8BackupPolicy) => void; save: () => Promise<void>; toggle: (policy: Record<string, unknown>) => Promise<void>; remove: (policy: Record<string, unknown>) => Promise<void>; acting: boolean; hosts: HostOption[] }) {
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

export function Storage({ tx, overview }: { tx: Tx; overview?: V8BackupOverview }) { return <><Card><CardHeader><CardTitle className="flex items-center gap-2"><DatabaseBackup className="h-4 w-4 text-primary" />{tx("存储健康", "Storage health")}</CardTitle><CardDescription>{tx("存储不可写或空间不足时预检会阻断执行。", "Preflight blocks backups when storage is not writable or is out of space.")}</CardDescription></CardHeader><CardContent className="grid gap-3 md:grid-cols-2">{overview?.storage?.map((item) => <div key={item.id} className="rounded-lg border p-4"><div className="flex justify-between"><p className="font-medium">{item.id === "local" ? tx("本地存储", "Local storage") : item.name}</p><StatusBadge status={item.writable ? "writable" : "blocked"} /></div><p className="mt-2 text-sm text-muted-foreground">{tx("已用 {used} · {free} · {count} 个归档", "{used} used · {free} · {count} archives", { used: formatBytes(item.usedBytes), free: item.freeBytes < 0 ? tx("可用空间未知", "free space unknown") : tx("可用 {n}", "{n} free", { n: formatBytes(item.freeBytes) }), count: formatNumber(item.artifactCount) })}</p>{item.dedupLogicalBytes ? <p className="mt-1 text-sm text-muted-foreground">{tx("去重数据块占用 {stored}，相当于 {logical} 的独立归档", "Deduplicated chunks take {stored}, standing in for {logical} of separate archives", { stored: formatBytes(item.dedupBytes || 0), logical: formatBytes(item.dedupLogicalBytes) })}</p> : null}<p className="mt-1 text-xs text-muted-foreground">{item.root}</p></div>) || <p className="text-sm text-muted-foreground">{tx("暂无存储信息", "No storage information")}</p>}</CardContent></Card><BackupForecastCard forecast={readForecast(overview?.forecast)} /></>; }

export function ReliabilityPanel({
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
  const { t } = useI18n();
  const completedSteps = Array.isArray(restoreJob?.completedSteps) ? restoreJob.completedSteps.map((step) => restoreStageText(String(step), t)).join(" → ") : "";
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

export function Restore({ tx, selected, remoteDirectory, target, setTarget, targetDatabase, setTargetDatabase, plan, overwrite, setOverwrite, planRestore, execute, acting }: { tx: Tx; selected?: V8BackupArtifact; remoteDirectory: boolean; target: string; setTarget: (value: string) => void; targetDatabase: string; setTargetDatabase: (value: string) => void; plan?: Record<string, unknown>; overwrite: boolean; setOverwrite: (value: boolean) => void; planRestore: () => Promise<void>; execute: () => Promise<void>; acting: boolean }) {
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
