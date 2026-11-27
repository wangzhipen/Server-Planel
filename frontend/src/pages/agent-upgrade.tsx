import { useMemo, useState } from "react";
import { ArrowUpCircle, CheckCircle2, ChevronDown, Loader2, RotateCcw } from "lucide-react";
import { useRemembered } from "@/lib/remembered";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n, listSep } from "@/i18n";
import "@/i18n/pages/inspection-fixes";
import { notesBetween, releaseOf, useChangelog } from "@/lib/changelog";
import { errorMessage, responseError } from "@/errors";
import { bilingualText } from "@/pages/task-format";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { TaskProgress } from "@/pages/security-fleet";
import { Checkbox } from "@/components/ui/checkbox";
import { PlainButton } from "@/components/ui/plain-button";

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

/**
 * Shown even while the card is folded: there is a newer Agent, what it
 * changes, and one click to review and upgrade.
 */
function UpgradeCallout({ from, to, count, onReview }: { from: string[]; to: string; count: number; onReview: () => void }) {
  const { tx } = useI18n();
  const changelog = useChangelog(Boolean(to));
  const changes = agentChanges(changelog.data || [], from, to);
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-primary/30 bg-primary/5 px-3 py-2 text-sm">
      <div className="min-w-0 flex-1">
        <p className="font-medium">{tx("有新版本 Agent {v}，{n} 台主机可以升级", "Agent {v} is available for {n} hosts", { v: friendlyVersion(to), n: count })}</p>
        <p className="mt-0.5 truncate text-xs text-muted-foreground">
          {changes.length
            ? tx("{n} 项改动：{first}", "{n} changes: {first}", { n: changes.length, first: localize(changes[0].zh, changes[0].en) })
            : changelog.data ? tx("Agent 本身没有功能变化，升级让它与面板版本一致。", "The Agent itself has no changes; upgrading brings it level with the panel.") : ""}
        </p>
      </div>
      <Button size="sm" onClick={onReview}><ArrowUpCircle className="h-4 w-4" />{tx("查看更新内容并升级", "Review and upgrade")}</Button>
    </div>
  );
}

function ConfirmUpgrade({ open, names, version, from, busy, onCancel, onConfirm }: { open: boolean; names: string[]; version: string; from: string[]; busy: boolean; onCancel: () => void; onConfirm: () => void }) {
  const { tx } = useI18n();
  return (
    <Dialog open={open} onOpenChange={(value) => !value && !busy && onCancel()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{tx("升级 Agent 到 {v}", "Upgrade the Agent to {v}", { v: version })}</DialogTitle>
          <DialogDescription>{tx("从本面板下载同版本 Agent 并校验 SHA-256，替换后重启该主机上所有使用它的服务。新版本 150 秒内没有连上面板会自动换回旧版本。升级期间该主机的终端、文件等连接会中断约 10–30 秒，网站和业务服务不受影响。", "Downloads the matching Agent from this panel, verifies its SHA-256, swaps it and restarts every service running it. If the new version does not reconnect within 150 seconds the previous one is restored. Terminal and file sessions on the host drop for 10–30 seconds; websites and other services are not affected.")}</DialogDescription>
        </DialogHeader>
        <p className="rounded-lg bg-muted/40 p-3 text-sm">{names.join(listSep())}</p>
        <AgentReleaseNotes from={from} to={version} />
        {names.length > 1 && <p className="text-xs text-muted-foreground">{tx("多台主机逐台升级。某台没能开始（如离线）会跳过它继续；某台升级中途失败就停止，其余主机保持原版本。", "Hosts are upgraded one at a time. A host where the upgrade cannot start (offline, say) is skipped; a failure midway stops the batch and the rest keep their version.")}</p>}
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onCancel} disabled={busy}>{tx("取消", "Cancel")}</Button>
          <Button onClick={onConfirm} disabled={busy}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("开始升级", "Upgrade")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function useStartUpgrade(onStarted: (taskId: string) => void) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const start = async (hostIds: string[]) => {
    setBusy(true);
    try {
      const response = await v8Api.startSecurityBatch({ action: "agent-upgrade", hostIds });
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
  // Folded by default: the hosts are what this page is for.
  const [unfolded, setUnfolded] = useRemembered("agents.open", false);
  if (!release || !agentRows.length) return null;
  const open = unfolded || Boolean(taskId) || upgradable.some((row) => row.job);
  if (!upgradable.length && !taskId) {
    return <p className="flex items-center gap-1.5 text-xs text-muted-foreground"><CheckCircle2 className="h-3.5 w-3.5 text-success" />{tx("所有在线 Agent 都是面板版本 {v}", "Every online Agent runs the panel version {v}", { v: friendlyVersion(release.version) })}</p>;
  }
  return (
    <Card>
      <CardHeader className={open ? undefined : "py-3"}>
        <PlainButton type="button" className="flex w-full flex-wrap items-center gap-x-3 gap-y-1 text-left" aria-expanded={open} onClick={() => setUnfolded(!open)}>
          <CardTitle className="flex items-center gap-2"><ArrowUpCircle className="h-4 w-4 text-primary" />{tx("Agent 版本", "Agent versions")}</CardTitle>
          <CardDescription className="min-w-0 flex-1">{t(upgradable.length === 1 ? "inspectionFixes.upgradableOne" : "inspectionFixes.upgradable", { v: friendlyVersion(release.version), n: upgradable.length })}{failed.length > 0 && <span className="text-destructive"> {t(failed.length === 1 ? "inspectionFixes.upgradeFailedOne" : "inspectionFixes.upgradeFailed", { n: failed.length })}</span>}</CardDescription>
          <ChevronDown className={`h-4 w-4 shrink-0 text-muted-foreground transition-transform ${open ? "rotate-180" : ""}`} />
        </PlainButton>
        {!open && !taskId && <div className="pt-2"><UpgradeCallout from={upgradable.map((row) => row.version)} to={release.version} count={upgradable.length} onReview={() => { setUnfolded(true); setSelected(upgradable.filter((row) => !row.job).map((row) => row.hostId)); }} /></div>}
      </CardHeader>
      {open && <CardContent className="space-y-3">
        {taskId ? <TaskProgress taskId={taskId} onReplace={setTaskId} onFinished={() => versions.reload()} /> : null}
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
      </CardContent>}
      <ConfirmUpgrade open={confirming} names={chosen.map((row) => row.name || row.hostId)} version={release.version} from={chosen.map((row) => row.version)} busy={busy} onCancel={() => setConfirming(false)} onConfirm={() => void start(chosen.map((row) => row.hostId)).then((ok) => { if (ok) { setConfirming(false); setSelected([]); } })} />
    </Card>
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
      <ConfirmUpgrade open={confirming} names={[row?.name || hostId]} version={release?.version || ""} from={[row?.version || version || ""]} busy={busy} onCancel={() => setConfirming(false)} onConfirm={() => void start([hostId]).then((ok) => ok && setConfirming(false))} />
    </div>
  );
}
