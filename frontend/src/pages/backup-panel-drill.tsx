import { useEffect, useState } from "react";
import { Loader2, PlayCircle, ShieldCheck } from "lucide-react";

import { v8Api } from "@/api/v8";
import type { V8BackupPanelDrill, V8BackupPanelDrillList, V8BackupPanelDrillRunResult, V8BackupPanelDrillSettingsResult, V8BackupPanelDrillTarget } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Select } from "@/components/ui/select";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-message-lookup";
import { useI18n } from "@/i18n";
import { formatBytes, formatDuration, formatTimestamp } from "@/lib/formatters";

const path = "/api/v8/backups/offsite/panel-drills";
const intervals = [1, 3, 7, 14, 30];

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

/** Drill errors come from the server in Chinese; English readers get the known English. */
function useServerText() {
  const { language } = useI18n();
  return (text = "") => (language === "en-US" ? englishServerMessage(text) || text : text);
}

function statusBadge(drill: V8BackupPanelDrill | undefined, tx: Tx) {
  if (!drill) return <Badge variant="secondary">{tx("尚未演练", "Not drilled yet")}</Badge>;
  if (drill.status === "passed") return <Badge variant="success">{tx("通过", "Passed")}</Badge>;
  if (drill.status === "running") return <Badge variant="warning"><Loader2 className="h-3 w-3 animate-spin" />{tx("演练中", "Running")}</Badge>;
  return <Badge variant="danger">{tx("失败", "Failed")}</Badge>;
}

function checkName(name: string, tx: Tx) {
  return ({ fetch: tx("取回并校验", "Fetch and checksum"), bundle: tx("包内容", "Bundle contents"), database: tx("试恢复数据库", "Trial database restore"), interrupted: tx("被中断", "Interrupted") } as Record<string, string>)[name] || name;
}

function DrillTarget({ target, tx }: { target: V8BackupPanelDrillTarget; tx: Tx }) {
  const serverText = useServerText();
  const drill = target.lastDrill;
  return (
    <div className="space-y-2 rounded-xl border p-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{target.name}</span>
        {statusBadge(drill, tx)}
        {!target.hasCopy && <span className="text-muted-foreground">{tx("还没有已上传的面板备份", "No panel backup uploaded yet")}</span>}
      </div>
      {drill && (
        <div className="space-y-1 text-muted-foreground">
          <p>
            {tx("{time} · {trigger} · 用时 {duration}", "{time} · {trigger} · took {duration}", {
              time: formatTimestamp(drill.startedAt),
              trigger: drill.trigger === "manual" ? tx("手动", "manual") : tx("定时", "scheduled"),
              duration: formatDuration(drill.durationMs / 1000),
            })}
          </p>
          {drill.bundle && <p className="break-all">{tx("备份包 {name}（{size}{encrypted}）", "Bundle {name} ({size}{encrypted})", { name: drill.bundle, size: formatBytes(drill.fetchedBytes), encrypted: drill.encrypted ? tx("，已加密", ", encrypted") : "" })}</p>}
          {drill.status === "passed" && <p>{tx("恢复出 {tables} 张表；凭据密钥、证书齐全", "Restored {tables} tables; credential key and certificates present", { tables: drill.tables })}</p>}
          {drill.checks.length > 0 && (
            <ul className="space-y-0.5">
              {drill.checks.map((check) => (
                <li key={check.name} className={check.ok ? "" : "text-destructive"}>
                  {check.ok ? "✓" : "✗"} {checkName(check.name, tx)}{check.detail ? ` — ${serverText(check.detail)}` : ""}
                </li>
              ))}
            </ul>
          )}
          {drill.error && drill.status !== "passed" && <p className="break-all text-destructive">{serverText(drill.error)}</p>}
        </div>
      )}
      <p className="text-muted-foreground">
        {tx("上次通过：{passed} · 下次：{next}", "Last passed: {passed} · Next: {next}", { passed: formatTimestamp(target.lastPassedAt), next: formatTimestamp(target.nextDueAt) })}
      </p>
    </div>
  );
}

/**
 * The off-site restore drill of the panel's own recovery bundle: admins see
 * the last drill on each target that keeps panel bundles and can run one now.
 */
export function PanelDrillCard({ refresh }: { refresh: number }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const session = useV8Query(() => v8Api.getCurrentSession(), [], { dedupKey: "current-session" });
  const admin = session.data?.user?.role === "admin";
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);
  const report = useV8Query<V8BackupPanelDrillList>((signal) => v8Api.call("GET", path, undefined, { signal }), [refresh, tick], { passSignal: true, enabled: admin, dedupKey: "backup-panel-drills" });
  const running = Boolean(report.data?.running);

  useEffect(() => {
    if (!running) return;
    const timer = window.setTimeout(() => setTick((value) => value + 1), 5000);
    return () => window.clearTimeout(timer);
  }, [running, report.data]);

  if (!admin) return null;
  const targets = report.data?.targets || [];
  const settings = report.data?.settings;

  async function runNow() {
    setBusy(true);
    try {
      const result = await v8Api.call<V8BackupPanelDrillRunResult>("POST", path, {});
      toast(tx("演练已开始", "Drill started"), tx("正在取回 {n} 个异地存储上的最新面板备份", "Fetching the newest panel backup from {n} offsite targets", { n: result.drills.length }));
    } catch (error) {
      toast(tx("无法开始演练", "Could not start the drill"), errorMessage(error, t));
    } finally {
      setBusy(false);
      setTick((value) => value + 1);
    }
  }

  async function saveInterval(days: number) {
    setBusy(true);
    try {
      await v8Api.call<V8BackupPanelDrillSettingsResult>("POST", `${path}/settings`, { intervalDays: days });
      toast(tx("已保存", "Saved"), tx("每 {n} 天演练一次", "A drill every {n} days", { n: days }));
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
      setTick((value) => value + 1);
    }
  }

  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3 space-y-0">
        <div className="min-w-0 space-y-1">
          <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4" />{tx("面板异地恢复演练", "Panel offsite restore drill")}</CardTitle>
          <CardDescription>{tx("定期从异地存储取回最新的面板灾备包，解密、核对校验和，确认数据库、凭据密钥和证书都在，并把数据库试恢复到临时库。", "Regularly fetches the newest panel recovery bundle from offsite storage, decrypts it, checks its checksums, confirms the database, credential key and certificates are there, and trial-restores the database into a throwaway one.")}</CardDescription>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {settings && (
            <Select className="h-9 w-auto rounded-md border bg-background px-2 text-sm" aria-label={tx("演练间隔", "Drill interval")} value={String(settings.intervalDays)} disabled={busy} onChange={(event) => void saveInterval(Number(event.target.value))}>
              {[...new Set([...intervals, settings.intervalDays])].sort((a, b) => a - b).map((days) => <option key={days} value={days}>{tx("每 {n} 天", "Every {n} days", { n: days })}</option>)}
            </Select>
          )}
          <Button size="sm" onClick={() => void runNow()} disabled={busy || running || !targets.some((target) => target.hasCopy)}>
            {busy || running ? <Loader2 className="h-4 w-4 animate-spin" /> : <PlayCircle className="h-4 w-4" />}
            {running ? tx("演练中…", "Drilling…") : tx("立即演练", "Run drill now")}
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {report.error && !report.data && <p className="text-sm text-destructive">{errorMessage(report.error, t)}</p>}
        {report.data && !targets.length && (
          <p className="text-sm text-muted-foreground">{tx("还没有接收面板灾备包的异地存储。在异地存储里勾选「同时复制面板自身的每日灾备包」，面板服务器损坏后才能在新机器上重建。", "No offsite storage takes the panel's recovery bundles. Tick \"Also copy the panel's daily recovery bundles\" on an offsite target, so the panel can be rebuilt on a new machine if this server is lost.")}</p>
        )}
        {targets.map((target) => <DrillTarget key={target.id} target={target} tx={tx} />)}
        {settings && targets.length > 0 && (
          <p className="text-xs text-muted-foreground">{tx("演练失败，或连续 {n} 天没有一次通过时会发出告警。", "An alert fires when a drill fails, or when none has passed for {n} days.", { n: settings.staleDays })}</p>
        )}
      </CardContent>
    </Card>
  );
}
