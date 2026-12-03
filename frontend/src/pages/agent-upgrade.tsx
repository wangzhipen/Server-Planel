import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowUpCircle, CheckCircle2, Loader2, RotateCcw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useWorkbenchVisible } from "@/layouts/workbench-context";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n, listSep } from "@/i18n";
import "@/i18n/pages/inspection-fixes";
import { notesBetween, releaseOf, useChangelog } from "@/lib/changelog";
import { errorMessage, responseError } from "@/errors";
import { bilingualText } from "@/pages/task-format";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { DetailDrawer } from "@/components/detail-drawer";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { TaskProgress } from "@/pages/security-fleet";
import { Checkbox } from "@/components/ui/checkbox";
import { Field } from "@/components/ui/field";
import { Select } from "@/components/ui/select";

export type AgentRow = { hostId: string; name: string; mode: string; version: string; status: string; upgradable: boolean; reason?: string; job?: { id: string; status: string }; lastFailure?: UpgradeFailure; clockSkewSeconds?: number };

/** The host's latest upgrade, when it failed; unchanged: it failed before the Agent was touched. */
type UpgradeFailure = { at: string; error: string; unchanged: boolean };

function UpgradeFailureNote({ failure }: { failure?: UpgradeFailure }) {
  const { tx } = useI18n();
  if (!failure) return null;
  return (
    <p className="w-full text-xs text-destructive" title={bilingualText(failure.error)}>
      {failure.unchanged ? tx("上次升级没能开始，主机仍是原版本，可以直接重试：", "The last upgrade did not start; the host still runs its old version and can be retried: ") : tx("上次升级中途失败（新版本没连上时会自动换回原版本）；重试前请在任务中心查看原因：", "The last upgrade failed midway (a new version that does not reconnect is rolled back); check the Task Center before retrying: ")}
      <span className="break-all">{bilingualText(failure.error)}</span>
    </p>
  );
}

/** "慢了约 7 小时" for a host clock this many seconds behind the panel (negative: ahead); empty within a minute. */
export function clockSkewText(seconds: number | undefined, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  const value = Math.abs(seconds || 0);
  if (value < 60) return "";
  const amount = value >= 7200 ? tx("{n} 小时", "{n} h", { n: Math.round(value / 3600) }) : tx("{n} 分钟", "{n} min", { n: Math.round(value / 60) });
  return (seconds || 0) > 0 ? tx("主机时间比面板慢约 {a}", "Host clock about {a} behind the panel", { a: amount }) : tx("主机时间比面板快约 {a}", "Host clock about {a} ahead of the panel", { a: amount });
}
type Release = { version: string; agentSha256: string };

export function readAgentVersions(value: unknown): { rows: AgentRow[]; release?: Release } {
  const data = (value || {}) as { hosts?: AgentRow[]; release?: Release };
  return { rows: Array.isArray(data.hosts) ? data.hosts : [], release: data.release };
}

function useAgentVersions(enabled: boolean) {
  const { t } = useI18n();
  return useV8Query((signal) => v8Api.getSecurityAgents({ signal }).then((response) => { if (!response.success) throw responseError(response, t); return response; }), [enabled], { enabled, passSignal: true, dedupKey: "agent-versions" });
}

/** What the Agent gains going from the oldest of these versions to the panel's. */
export function AgentReleaseNotes({ from, to, compact }: { from: string[]; to: string; compact?: boolean }) {
  const { tx } = useI18n();
  const changelog = useChangelog(Boolean(to));
  const oldest = Math.min(...from.map(releaseOf).filter((value) => value > 0));
  const target = releaseOf(to);
  if (!changelog.data || !target || !Number.isFinite(oldest) || oldest >= target) return null;
  const notes = notesBetween(changelog.data, oldest, target, "agent");
  return (
    <div className={compact ? "text-xs" : "rounded-lg border p-3 text-xs"}>
      <p className="font-medium">{tx("Agent 更新内容（r{from} → r{to}）", "What changes in the Agent (r{from} → r{to})", { from: oldest, to: target })}</p>
      {notes.length ? (
        <ul className="mt-1 max-h-48 list-disc space-y-1 overflow-y-auto pl-5 text-muted-foreground">
          {notes.flatMap((note) => note.items.map((item, index) => <li key={`${note.release}-${index}`}><span className="font-mono">r{note.release}</span> {localize(item.zh, item.en)}</li>))}
        </ul>
      ) : <p className="mt-1 text-muted-foreground">{tx("这几个版本 Agent 本身没有功能变化，升级只是让它与面板版本一致。", "The Agent itself has no changes in these versions; upgrading only brings it level with the panel.")}</p>}
    </div>
  );
}

/** The Agent changes between the oldest of these versions and the panel's, newest first. */
export function agentChanges(changelog: Parameters<typeof notesBetween>[0], from: string[], to: string) {
  const oldest = Math.min(...from.map(releaseOf).filter((value) => value > 0));
  const target = releaseOf(to);
  if (!target || !Number.isFinite(oldest) || oldest >= target) return [];
  return notesBetween(changelog, oldest, target, "agent")
    .sort((a, b) => b.release - a.release)
    .flatMap((note) => note.items.map((item) => ({ release: note.release, zh: item.zh, en: item.en })));
}

/** How a multi-host upgrade advances: the canary host first, then batches. */
export type RolloutChoice = { canary: string; batchSize: number; soakSeconds: number };

export const ROLLOUT_BATCH_SIZES = [1, 2, 3, 5, 10, 20];
export const ROLLOUT_SOAK_SECONDS = [0, 60, 120, 300, 600];

/** The default plan for these hosts: the first as canary, then batches of 3 watched for 2 minutes. */
export function defaultRollout(hostIds: string[]): RolloutChoice {
  return { canary: hostIds[0] || "", batchSize: 3, soakSeconds: 120 };
}

/** The batch request for a plan: the canary moves to the front, and the plan goes in param. One host needs no plan. */
export function rolloutRequest(hostIds: string[], choice?: RolloutChoice): { hostIds: string[]; param?: string } {
  if (hostIds.length < 2 || !choice) return { hostIds };
  const canary = hostIds.includes(choice.canary) ? choice.canary : "";
  const ordered = canary ? [canary, ...hostIds.filter((id) => id !== canary)] : hostIds;
  return { hostIds: ordered, param: JSON.stringify({ canary: canary ? 1 : 0, batchSize: choice.batchSize, soakSeconds: choice.soakSeconds }) };
}

function soakLabel(seconds: number, t: (key: string, values?: Record<string, string | number>) => string) {
  if (!seconds) return t("inspectionFixes.rolloutNoWait");
  return seconds % 60 === 0 ? t("inspectionFixes.rolloutMinutes", { n: seconds / 60 }) : t("inspectionFixes.rolloutSeconds", { n: seconds });
}

function RolloutOptions({ hosts, value, onChange, disabled }: { hosts: { id: string; name: string }[]; value: RolloutChoice; onChange: (value: RolloutChoice) => void; disabled: boolean }) {
  const { t } = useI18n();
  const canary = hosts.find((host) => host.id === value.canary);
  const rest = hosts.length - (canary ? 1 : 0);
  const batches = Math.ceil(rest / value.batchSize);
  return (
    <div className="space-y-3 rounded-lg border p-3">
      <p className="text-sm font-medium">{t("inspectionFixes.rolloutTitle")}</p>
      <div className="grid gap-3 sm:grid-cols-3">
        <Field label={t("inspectionFixes.rolloutCanary")}>
          <Select value={value.canary} disabled={disabled} onChange={(event) => onChange({ ...value, canary: event.target.value })}>
            {hosts.map((host) => <option key={host.id} value={host.id}>{host.name}</option>)}
            <option value="">{t("inspectionFixes.rolloutNoCanary")}</option>
          </Select>
        </Field>
        <Field label={t("inspectionFixes.rolloutBatch")}>
          <Select value={String(value.batchSize)} disabled={disabled} onChange={(event) => onChange({ ...value, batchSize: Number(event.target.value) })}>
            {ROLLOUT_BATCH_SIZES.map((size) => <option key={size} value={size}>{t("inspectionFixes.rolloutHosts", { n: size })}</option>)}
          </Select>
        </Field>
        <Field label={t("inspectionFixes.rolloutSoak")}>
          <Select value={String(value.soakSeconds)} disabled={disabled} onChange={(event) => onChange({ ...value, soakSeconds: Number(event.target.value) })}>
            {ROLLOUT_SOAK_SECONDS.map((seconds) => <option key={seconds} value={seconds}>{soakLabel(seconds, t)}</option>)}
          </Select>
        </Field>
      </div>
      <p className="text-xs text-muted-foreground">
        {canary ? t("inspectionFixes.rolloutCanaryFirst", { c: canary.name }) : ""}
        {t("inspectionFixes.rolloutRest", { n: rest, b: batches })}
        {t("inspectionFixes.rolloutRule")}
      </p>
    </div>
  );
}

function ConfirmUpgrade({ open, hosts, version, from, busy, onCancel, onConfirm }: { open: boolean; hosts: { id: string; name: string }[]; version: string; from: string[]; busy: boolean; onCancel: () => void; onConfirm: (request: { hostIds: string[]; param?: string }) => void }) {
  const { tx } = useI18n();
  const names = hosts.map((host) => host.name);
  const ids = hosts.map((host) => host.id).join(",");
  const [rollout, setRollout] = useState<RolloutChoice>(() => defaultRollout(hosts.map((host) => host.id)));
  // A new selection starts from the default plan again.
  useEffect(() => { if (open) setRollout(defaultRollout(ids ? ids.split(",") : [])); }, [open, ids]);
  return (
    <Dialog open={open} onOpenChange={(value) => !value && !busy && onCancel()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{tx("升级 Agent 到 {v}", "Upgrade the Agent to {v}", { v: version })}</DialogTitle>
          <DialogDescription>{tx("从本面板下载同版本 Agent 并校验 SHA-256，替换后重启该主机上所有使用它的服务。新版本 150 秒内没有连上面板会自动换回旧版本。升级期间该主机的终端、文件等连接会中断约 10–30 秒，网站和业务服务不受影响。", "Downloads the matching Agent from this panel, verifies its SHA-256, swaps it and restarts every service running it. If the new version does not reconnect within 150 seconds the previous one is restored. Terminal and file sessions on the host drop for 10–30 seconds; websites and other services are not affected.")}</DialogDescription>
        </DialogHeader>
        <p className="rounded-lg bg-muted/40 p-3 text-sm">{names.join(listSep())}</p>
        <AgentReleaseNotes from={from} to={version} />
        {hosts.length > 1 && <RolloutOptions hosts={hosts} value={rollout} onChange={setRollout} disabled={busy} />}
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onCancel} disabled={busy}>{tx("取消", "Cancel")}</Button>
          <Button onClick={() => onConfirm(rolloutRequest(hosts.map((host) => host.id), rollout))} disabled={busy}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("开始升级", "Upgrade")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function useStartUpgrade(onStarted: (taskId: string) => void) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const start = async ({ hostIds, param }: { hostIds: string[]; param?: string }) => {
    setBusy(true);
    try {
      const response = await v8Api.startSecurityBatch(param ? { action: "agent-upgrade", hostIds, param } : { action: "agent-upgrade", hostIds });
      const task = (response as { task?: { id?: string } }).task;
      if (!response.success || !task?.id) throw responseError(response, t);
      onStarted(String(task.id));
      return true;
    } catch (error) {
      toast(tx("无法开始升级", "Could not start the upgrade"), errorMessage(error, t));
      return false;
    } finally {
      setBusy(false);
    }
  };
  return { busy, start };
}

/** "v1.2.0-a4ce80a-r447+90a68811f3" → "r447"; anything else as is. Comparing by rN avoids false major-version alarm when product semver bumps. */
export function friendlyVersion(version?: string) {
  const text = String(version || "").trim();
  const match = /^v?\d+\.\d+\.\d+-[0-9a-f]+-(r\d+)/.exec(text);
  return match ? match[1] : text || "—";
}

const FINISHED_TASKS = ["task.completed", "task.failed", "task.cancelled"];

/** Fleet view on the hosts page: Agent versions against the panel version. */
export function AgentUpgradePanel() {
  const { t, tx } = useI18n();
  const versions = useAgentVersions(true);
  const { rows, release } = readAgentVersions(versions.data);
  const agentRows = rows.filter((row) => row.mode === "agent");
  const upgradable = agentRows.filter((row) => row.upgradable);
  const [selected, setSelected] = useState<string[]>([]);
  const [confirming, setConfirming] = useState(false);
  const [taskId, setTaskId] = useState("");
  const { busy, start } = useStartUpgrade(setTaskId);
  const chosen = useMemo(() => upgradable.filter((row) => selected.includes(row.hostId)), [upgradable, selected]);
  const failed = upgradable.filter((row) => row.lastFailure && !row.job);
  const [open, setOpen] = useState(false);
  // The task started here is followed whether or not the drawer is open.
  const [ended, setEnded] = useState("");
  const following = Boolean(taskId) && ended !== taskId;
  const finish = () => { setEnded(taskId); versions.reload(); };
  useTaskPolling({
    enabled: following,
    taskId,
    onPoll: async () => {
      const response = (await v8Api.getTask(taskId).catch(() => undefined)) as { task?: { status?: string } } | undefined;
      if (["success", "failed", "cancelled", "interrupted"].includes(String(response?.task?.status))) finish();
    },
  });
  // Upgrades started elsewhere, or before this page was loaded, end without a
  // task followed here; so does one that ends while the page is in the background.
  useTaskPolling({ enabled: !following, intervalMs: 30_000, eventTypes: FINISHED_TASKS, onPoll: () => versions.reload() });
  const visible = useWorkbenchVisible();
  const wasVisible = useRef(visible);
  useEffect(() => {
    if (visible && !wasVisible.current) versions.reload();
    wasVisible.current = visible;
  }, [visible]); // eslint-disable-line react-hooks/exhaustive-deps
  if (!release || !agentRows.length) return null;
  const running = following || agentRows.some((row) => row.job);
  const latest = release.version;
  if (!upgradable.length && !running && !open) {
    return <p className="flex items-center gap-1.5 text-xs text-muted-foreground"><CheckCircle2 className="h-3.5 w-3.5 text-success" />{tx("所有在线 Agent 都是面板版本 {v}", "Every online Agent runs the panel version {v}", { v: friendlyVersion(release.version) })}</p>;
  }
  return (
    <>
      <div role="status" className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-primary/30 bg-primary/5 px-3 py-2 text-sm">
        {running ? <Loader2 className="h-4 w-4 shrink-0 animate-spin text-primary" /> : <ArrowUpCircle className="h-4 w-4 shrink-0 text-primary" />}
        <p className="min-w-0 flex-1">
          {running ? t("inspectionFixes.upgrading") : !upgradable.length ? t("inspectionFixes.upgradeEnded") : t(upgradable.length === 1 ? "inspectionFixes.upgradableOne" : "inspectionFixes.upgradable", { v: friendlyVersion(latest), n: upgradable.length })}
          {failed.length > 0 && <span className="text-destructive"> {t(failed.length === 1 ? "inspectionFixes.upgradeFailedOne" : "inspectionFixes.upgradeFailed", { n: failed.length })}</span>}
        </p>
        <Button size="sm" variant="outline" onClick={() => setOpen(true)}>{tx("查看更新内容并升级", "Review and upgrade")}</Button>
      </div>
      <DetailDrawer open={open} onClose={() => setOpen(false)} title={tx("Agent 版本", "Agent versions")}>
        <div className="space-y-3">
        {taskId ? <TaskProgress taskId={taskId} onReplace={setTaskId} onFinished={finish} /> : null}
        <AgentReleaseNotes from={upgradable.map((row) => row.version)} to={release.version} />
        <div className="divide-y rounded-lg border text-sm">
          {agentRows.map((row) => (
            <label key={row.hostId} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
              <Checkbox disabled={!row.upgradable || Boolean(row.job)} checked={selected.includes(row.hostId)} onChange={(event) => setSelected((value) => event.target.checked ? [...value, row.hostId] : value.filter((id) => id !== row.hostId))} />
              <span className="w-32 truncate font-medium">{row.name || row.hostId}</span>
              <span className="font-mono text-xs text-muted-foreground" title={row.version}>{friendlyVersion(row.version)}</span>
              {clockSkewText(row.clockSkewSeconds, tx) && <span className="text-xs text-warning">{clockSkewText(row.clockSkewSeconds, tx)}</span>}
              <span className="ml-auto text-xs">{row.job ? <Badge variant="secondary"><Loader2 className="h-3 w-3 animate-spin" />{tx("升级中", "Upgrading")}</Badge> : row.lastFailure ? <Badge variant="danger">{tx("升级失败", "Upgrade failed")}</Badge> : row.upgradable ? <Badge variant="warning">{tx("可升级", "Upgrade available")}</Badge> : <span className="text-muted-foreground">{bilingualText(row.reason || "")}</span>}</span>
              {!row.job && <UpgradeFailureNote failure={row.lastFailure} />}
            </label>
          ))}
        </div>
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={() => setSelected(upgradable.filter((row) => !row.job).map((row) => row.hostId))}>{tx("全选可升级", "Select all")}</Button>
          {failed.length > 0 && <Button size="sm" variant="outline" onClick={() => { setSelected(failed.map((row) => row.hostId)); setConfirming(true); }}><RotateCcw className="h-4 w-4" />{tx("重试失败的 {n} 台", "Retry {n} failed", { n: failed.length })}</Button>}
          <Button size="sm" disabled={!chosen.length || busy} onClick={() => setConfirming(true)}><ArrowUpCircle className="h-4 w-4" />{tx("升级选中的 {n} 台", "Upgrade {n} selected", { n: chosen.length })}</Button>
        </div>
        </div>
      </DetailDrawer>
      <ConfirmUpgrade open={confirming} hosts={chosen.map((row) => ({ id: row.hostId, name: row.name || row.hostId }))} version={release.version} from={chosen.map((row) => row.version)} busy={busy} onCancel={() => setConfirming(false)} onConfirm={(request) => void start(request).then((ok) => { if (ok) { setConfirming(false); setSelected([]); } })} />
    </>
  );
}

/** One host: its Agent version, with an upgrade button when it is behind. */
export function AgentVersionDetail({ hostId, version, isAdmin }: { hostId: string; version?: string; isAdmin: boolean }) {
  const { t, tx } = useI18n();
  const versions = useAgentVersions(isAdmin);
  const { rows, release } = readAgentVersions(versions.data);
  const row = rows.find((item) => item.hostId === hostId);
  const [confirming, setConfirming] = useState(false);
  const [taskId, setTaskId] = useState("");
  const { busy, start } = useStartUpgrade(setTaskId);
  return (
    <div className="rounded-lg border p-3 sm:col-span-2">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs text-muted-foreground">{t("common.agent")}</span>
        <span className="font-mono text-sm" title={row?.version || version}>{friendlyVersion(row?.version || version)}</span>
        {row?.upgradable && !taskId && !row.job && <Button size="sm" variant="outline" className="ml-auto" onClick={() => setConfirming(true)}><ArrowUpCircle className="h-4 w-4" />{tx("升级到 {v}", "Upgrade to {v}", { v: friendlyVersion(release?.version) })}</Button>}
        {row && !row.upgradable && row.reason && <span className="ml-auto text-xs text-muted-foreground">{bilingualText(row.reason)}</span>}
      </div>
      {row?.upgradable && !taskId && !row.job && <div className="mt-2"><AgentReleaseNotes compact from={[row.version]} to={release?.version || ""} /></div>}
      {!taskId && !row?.job && <div className="mt-2"><UpgradeFailureNote failure={row?.lastFailure} /></div>}
      {clockSkewText(row?.clockSkewSeconds, tx) && <p className="mt-2 text-xs text-warning" title={tx("时间不准会让监控、证书校验和计划任务出错。在主机上执行 chronyc makestep 校准，并确认时间同步服务正常。", "A wrong clock breaks monitoring, certificate checks and scheduled jobs. Run chronyc makestep on the host and check the time service.")}>{clockSkewText(row?.clockSkewSeconds, tx)}{tx("，请在主机上同步时间（如 chronyc makestep）", "; sync the host's time (e.g. chronyc makestep)")}</p>}
      {taskId ? <div className="mt-3"><TaskProgress taskId={taskId} onReplace={setTaskId} onFinished={() => versions.reload()} /></div> : null}
      <ConfirmUpgrade open={confirming} hosts={[{ id: hostId, name: row?.name || hostId }]} version={release?.version || ""} from={[row?.version || version || ""]} busy={busy} onCancel={() => setConfirming(false)} onConfirm={(request) => void start(request).then((ok) => ok && setConfirming(false))} />
    </div>
  );
}
