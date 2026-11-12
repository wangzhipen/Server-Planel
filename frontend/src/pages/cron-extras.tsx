import { useEffect, useState } from "react";
import { CheckCircle2, Loader2, XCircle } from "lucide-react";
import { uiLocale } from "@/lib/formatters";
import { v8Api, type V8HostOperationRequest } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { operationResponseSucceeded } from "./operations-pages";
import { TIMEOUT_EXIT, runStats, type CronRun, type CronTask, type Scope } from "./cron-schedule";
import { Checkbox } from "@/components/ui/checkbox";

/* Run history of one cron task, and copying a task to other hosts. */

export function durationText(seconds: number, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  if (seconds < 60) return tx("{n} 秒", "{n}s", { n: seconds });
  if (seconds < 3600) return tx("{m} 分 {s} 秒", "{m}m {s}s", { m: Math.floor(seconds / 60), s: seconds % 60 });
  return tx("{h} 小时 {m} 分", "{h}h {m}m", { h: Math.floor(seconds / 3600), m: Math.floor((seconds % 3600) / 60) });
}

const short = (value?: string) => {
  if (!value) return "—";
  const at = new Date(value);
  return Number.isNaN(at.getTime()) ? value : at.toLocaleString(uiLocale(), { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" });
};

/** Bars of each run's duration (green ok, red failed, grey skipped) and the figures under them. */
export function CronHistory({ hostId, scope, name }: { hostId: string; scope: Scope; name: string }) {
  const { t, tx } = useI18n();
  const [runs, setRuns] = useState<CronRun[] | null>(null);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    let alive = true;
    setRuns(null);
    setError(null);
    v8Api.call<{ runs: CronRun[] }>("POST", "/api/v8/cron/history", { hostId, scope, name })
      .then((response) => alive && setRuns(response.runs || []))
      .catch((reason) => alive && setError(reason));
    return () => { alive = false; };
  }, [hostId, scope, name]);
  if (error) return <p className="text-sm text-destructive">{errorMessage(error, t)}</p>;
  if (!runs) return <div className="flex justify-center py-8"><Loader2 className="h-5 w-5 animate-spin" /></div>;
  if (!runs.length) return <p className="py-6 text-center text-sm text-muted-foreground">{tx("还没有执行记录", "No runs yet")}</p>;
  const stats = runStats(runs);
  const recent = runs.slice(-80);
  const top = Math.max(1, ...recent.map((run) => run.seconds ?? 0));
  const figures: Array<[string, string, string?]> = [
    [tx("成功率", "Success rate"), stats.total ? `${Math.round(stats.rate * 100)}%` : "—", stats.failed ? "text-destructive" : "text-success"],
    [tx("执行 / 失败", "Runs / failed"), `${stats.total} / ${stats.failed}`],
    [tx("耗时中位数", "Median time"), durationText(stats.median, tx)],
    [tx("P95 耗时", "P95 time"), durationText(stats.p95, tx)],
    [tx("最长", "Longest"), durationText(stats.longest, tx)],
    [tx("超时 / 跳过", "Timed out / skipped"), `${stats.timedOut} / ${stats.skipped}`],
  ];
  return (
    <div className="space-y-3">
      <div className="grid grid-cols-3 gap-2 sm:grid-cols-6">
        {figures.map(([label, value, tone]) => <div key={label} className="rounded-lg border p-2"><p className="text-micro text-muted-foreground">{label}</p><p className={cn("text-sm font-semibold tabular-nums", tone)}>{value}</p></div>)}
      </div>
      <div className="flex h-28 items-end gap-px rounded-lg border bg-muted/20 p-2" role="img" aria-label={tx("最近执行的耗时", "Duration of recent runs")}>
        {recent.map((run, index) => {
          const tone = run.skipped ? "bg-muted-foreground/40" : run.exitCode === undefined ? "bg-primary/50" : run.exitCode === 0 ? "bg-success" : "bg-destructive";
          const height = run.skipped || run.exitCode === undefined ? 8 : Math.max(4, ((run.seconds ?? 0) / top) * 100);
          const label = run.skipped ? tx("跳过：上一次还没结束", "Skipped: the previous run was still going") : run.exitCode === undefined ? tx("运行中或被中断", "Running or interrupted") : run.exitCode === TIMEOUT_EXIT ? tx("超时被停止", "Stopped by the time limit") : tx("退出码 {c}", "Exit {c}", { c: run.exitCode });
          return <div key={index} className={cn("min-w-[3px] flex-1 rounded-t-sm", tone)} style={{ height: `${height}%` }} title={`${short(run.started)} · ${label}${run.seconds !== undefined ? ` · ${durationText(run.seconds, tx)}` : ""}`} />;
        })}
      </div>
      <div className="max-h-56 overflow-auto rounded-lg border text-xs">
        {[...runs].reverse().slice(0, 50).map((run, index) => (
          <div key={index} className="flex items-center gap-3 border-b px-2 py-1">
            {run.skipped ? <span className="w-4 text-muted-foreground">–</span> : run.exitCode === undefined ? <Loader2 className="h-3.5 w-3.5 animate-spin text-primary" /> : run.exitCode === 0 ? <CheckCircle2 className="h-3.5 w-3.5 text-success" /> : <XCircle className="h-3.5 w-3.5 text-destructive" />}
            <span className="w-28 tabular-nums">{short(run.started)}</span>
            <span className="w-24 tabular-nums text-muted-foreground">{run.seconds !== undefined ? durationText(run.seconds, tx) : ""}</span>
            <span className={cn("min-w-0 flex-1 truncate", run.exitCode && "text-destructive")}>{run.skipped ? tx("跳过（上一次还没结束）", "Skipped (previous run still going)") : run.exitCode === undefined ? tx("运行中或被中断", "Running or interrupted") : run.exitCode === 0 ? tx("成功", "OK") : run.exitCode === TIMEOUT_EXIT ? tx("超时被停止（退出码 124）", "Stopped by the time limit (exit 124)") : tx("失败，退出码 {c}", "Failed, exit {c}", { c: run.exitCode })}</span>
          </div>
        ))}
      </div>
      <p className="text-xs text-muted-foreground">{tx("时间为主机时间。失败的执行会进入告警中心，下一次成功后自动恢复。", "Times are host time. Failed runs raise an alert in the alert center, cleared by the next successful run.")}</p>
    </div>
  );
}

type HostRow = { id: string; name?: string; address?: string; os?: string };
type CopyState = Record<string, { status: "running" | "ok" | "failed"; message?: string }>;

/** Writes the same task (name, schedule, command with its wrapper) to other Linux hosts. */
export function CopyTaskDialog({ hosts, currentHostId, task, scope, onClose }: { hosts: HostRow[]; currentHostId: string; task: CronTask; scope: Scope; onClose: () => void }) {
  const { t, tx } = useI18n();
  const targets = hosts.filter((host) => host.id !== currentHostId && !/windows/i.test(host.os || ""));
  const [chosen, setChosen] = useState<string[]>([]);
  const [state, setState] = useState<CopyState>({});
  const [disabled, setDisabled] = useState(!task.enabled);
  const running = Object.values(state).some((item) => item.status === "running");
  async function write(hostId: string, action: string) {
    const response = await v8Api.runHostOperation(hostId, "cron", { area: "cron", action, name: task.name, schedule: task.schedule, command: task.command, scope, user: scope === "system" ? "root" : "", confirm: true } as V8HostOperationRequest);
    if (!operationResponseSucceeded(response as unknown as Record<string, unknown>, "cron", action)) {
      const result = (response.result || {}) as Record<string, unknown>;
      throw new Error(String(result.error || result.output || (response as unknown as Record<string, unknown>).message || "").trim() || t("core.operationFailed"));
    }
  }
  async function run() {
    setState(Object.fromEntries(chosen.map((id) => [id, { status: "running" as const }])));
    const queue = [...chosen];
    const worker = async () => {
      for (let id = queue.shift(); id; id = queue.shift()) {
        try {
          // Saving replaces a task of the same name, so copying twice is safe.
          await write(id, "create");
          if (disabled) await write(id, "disable");
          setState((current) => ({ ...current, [id]: { status: "ok" } }));
        } catch (reason) {
          setState((current) => ({ ...current, [id]: { status: "failed", message: errorMessage(reason, t) } }));
        }
      }
    };
    await Promise.all([worker(), worker()]);
  }
  return (
    <Dialog open onOpenChange={(open) => !open && !running && onClose()}>
      <DialogContent className="max-h-[90vh] max-w-lg grid-cols-[minmax(0,1fr)] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{tx("下发「{n}」到其他主机", "Copy \"{n}\" to other hosts", { n: task.name })}</DialogTitle>
          <DialogDescription>{tx("在选中的主机上写入同名任务（{s}），执行周期、命令、日志和运行限制都相同；已有同名任务会被覆盖。", "Writes a task of the same name ({s}) on the chosen hosts with the same schedule, command, log and limits; a task of that name is replaced.", { s: scope === "system" ? tx("系统 root", "system root") : tx("面板连接账号", "the panel's account") })}</DialogDescription>
        </DialogHeader>
        <div className="space-y-3 text-sm">
          {targets.length ? (
            <div className="max-h-64 space-y-1 overflow-y-auto rounded-lg border p-2">
              <label className="flex items-center gap-2 border-b pb-1 text-xs text-muted-foreground"><Checkbox disabled={running} checked={chosen.length === targets.length} onChange={(event) => setChosen(event.target.checked ? targets.map((host) => host.id) : [])} />{tx("全选（其他 Linux 主机）", "All other Linux hosts")}</label>
              {targets.map((host) => {
                const item = state[host.id];
                return (
                  <label key={host.id} className="flex items-center gap-2">
                    <Checkbox checked={chosen.includes(host.id)} disabled={running} onChange={() => setChosen((current) => (current.includes(host.id) ? current.filter((id) => id !== host.id) : [...current, host.id]))} />
                    <span className="min-w-0 flex-1 truncate">{host.name || host.address}</span>
                    {item?.status === "running" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                    {item?.status === "ok" && <CheckCircle2 className="h-3.5 w-3.5 text-success" />}
                    {item?.status === "failed" && <span className="flex min-w-0 items-center gap-1 text-xs text-destructive" title={item.message}><XCircle className="h-3.5 w-3.5 shrink-0" /><span className="truncate">{item.message}</span></span>}
                  </label>
                );
              })}
            </div>
          ) : <p className="text-muted-foreground">{tx("没有其他 Linux 主机", "No other Linux hosts")}</p>}
          <label className="flex items-center gap-2 text-xs"><Checkbox checked={disabled} disabled={running} onChange={(event) => setDisabled(event.target.checked)} />{tx("下发后先停用，确认无误再启用", "Copy it disabled, enable it after checking")}</label>
          <div className="flex justify-end gap-2">
            <Button variant="outline" disabled={running} onClick={onClose}>{t("common.close")}</Button>
            <Button disabled={running || !chosen.length} onClick={() => void run()}>{running && <Loader2 className="h-4 w-4 animate-spin" />}{tx("下发到 {n} 台主机", "Copy to {n} hosts", { n: chosen.length })}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
