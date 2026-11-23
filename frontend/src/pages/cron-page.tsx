import { ErrorNotice } from "@/components/error-notice";
import { uiLocale } from "@/lib/formatters";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { CheckCircle2, Clock, Copy, FileText, Loader2, Lock, Pencil, Play, Plus, RefreshCw, Timer, Trash2, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { Shell, operationResponseSucceeded, parseCronList, type OperationState, type ReadyProps } from "./operations-pages";
import type { V8HostOperationRequest } from "@/api/v8";
import { CopyTaskDialog, CronHistory } from "./cron-extras";
import { AIFillButton } from "@/components/ai-entry/lazy";
import { DEFAULT_PLAN, TIMEOUT_EXIT, adoptName, describeExpr, exprToPlan, nextRuns, parseExpr, parseExternalCron, parseSystemCron, parseSystemExternalCron, planToExpr, unwrapCommand, weekdayName, wrapCommand, type CronTask, type ExternalCron, type Freq, type Plan, type Scope } from "./cron-schedule";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { onPanelNavigate, prefillFor } from "@/lib/panel-links";

type Run = { name: string; scope: Scope; started?: string; finished?: string; exitCode?: number; running: boolean; size: number };

type Template = "custom" | "backup" | "cleanup" | "url" | "restart";

type Draft = {
  existing: boolean;
  name: string;
  scope: Scope;
  plan: Plan;
  template: Template;
  command: string;
  logged: boolean;
  /** Time limit in minutes ("" or 0 = none) and the no-overlap lock; both need the run log. */
  timeout: string;
  lock: boolean;
  fields: Record<string, string>;
};

const guardOf = (draft: Draft) => (draft.logged ? { timeout: Math.round(Number(draft.timeout || 0) * 60), lock: draft.lock } : { timeout: 0, lock: false });

const NAME = /^[A-Za-z0-9_.-]{1,64}$/;
const PATH = /^(\/|\$HOME\/?)[A-Za-z0-9._\-/]*$/;
const inputClass = "h-9 w-full rounded-lg border bg-background px-3 text-sm";

function templateCommand(template: Template, fields: Record<string, string>, name: string): { command: string; error?: string } {
  const f = (key: string) => (fields[key] || "").trim();
  switch (template) {
    case "backup": {
      const source = f("source").replace(/\/+$/, "");
      const dest = f("dest").replace(/\/+$/, "");
      const keep = Number(f("keep") || 7);
      if (!PATH.test(source) || source === "/" || !PATH.test(dest)) return { command: "", error: "path" };
      if (!Number.isInteger(keep) || keep < 1 || keep > 3650) return { command: "", error: "keep" };
      const slash = source.lastIndexOf("/");
      const parent = source.slice(0, slash) || "/";
      const base = source.slice(slash + 1);
      return { command: `mkdir -p ${dest} && tar -czf ${dest}/${name || "backup"}-$(date +%Y%m%d-%H%M%S).tar.gz -C ${parent} ${base} && find ${dest} -maxdepth 1 -name '${name || "backup"}-*.tar.gz' -mtime +${keep} -delete` };
    }
    case "cleanup": {
      const dir = f("dir").replace(/\/+$/, "");
      const pattern = f("pattern") || "*.log";
      const days = Number(f("days") || 30);
      if (!PATH.test(dir) || dir === "" || dir === "/") return { command: "", error: "path" };
      if (!/^[A-Za-z0-9*?._-]+$/.test(pattern)) return { command: "", error: "pattern" };
      if (!Number.isInteger(days) || days < 1 || days > 3650) return { command: "", error: "days" };
      return { command: `find ${dir} -type f -name '${pattern}' -mtime +${days} -print -delete` };
    }
    case "url": {
      const url = f("url");
      if (!/^https?:\/\/[^\s'"`$;|&<>\\]+$/.test(url)) return { command: "", error: "url" };
      return { command: `curl -fsS -m 30 -o /dev/null -w '%{http_code}\\n' '${url}'` };
    }
    case "restart": {
      const service = f("service");
      if (!/^[A-Za-z0-9@._-]+$/.test(service)) return { command: "", error: "service" };
      return { command: `systemctl restart ${service} && systemctl is-active ${service}` };
    }
    default:
      return { command: f("command") };
  }
}

function newDraft(scope: Scope): Draft {
  return { existing: false, name: "", scope, plan: { ...DEFAULT_PLAN }, template: "custom", command: "", logged: true, timeout: "", lock: false, fields: { command: "", source: "/var/www", dest: scope === "system" ? "/var/backups/server-panel" : "$HOME/backups", keep: "7", dir: "/var/log", pattern: "*.log", days: "30", url: "https://", service: "nginx" } };
}

function timeText(value?: string) {
  if (!value) return "—";
  const at = new Date(value);
  return Number.isNaN(at.getTime()) ? value : at.toLocaleString(uiLocale(), { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" });
}

export function ProductCronPage({ hostId, hostReady, hostReadyMessage }: ReadyProps = {}) {
  const { t } = useI18n();
  return (
    <Shell area="cron" title={t("nav.cron.label")} description={t("core.cronDescription")} preferredHostId={hostId} capability="cron" requestedReady={hostReady} requestedMessage={hostReadyMessage} initialAction="list">
      {(state) => <CronBody state={state} />}
    </Shell>
  );
}

function CronBody({ state }: { state: OperationState }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [scope, setScope] = useState<Scope>("user");
  const [tasks, setTasks] = useState<CronTask[] | null>(null);
  const [other, setOther] = useState<string[]>([]);
  const [runs, setRuns] = useState<Record<string, Run>>({});
  const [draft, setDraft] = useState<Draft | null>(null);
  const [saving, setSaving] = useState(false);
  const [viewer, setViewer] = useState<{ task: CronTask; text: string; loading: boolean; logged: boolean } | null>(null);
  const [viewerTab, setViewerTab] = useState<"log" | "history">("log");
  const logReqRef = useRef(0);
  const logAbortRef = useRef<AbortController | null>(null);
  useEffect(() => () => { logAbortRef.current?.abort(); }, []);
  const [copying, setCopying] = useState<CronTask | null>(null);
  const [busyTask, setBusyTask] = useState("");
  // A link from the assistant (plan I2) opens the new-task form filled in;
  // the user checks it and saves it themselves.
  useEffect(() => {
    const apply = (search: string) => {
      const values = prefillFor(search, "cron");
      if (!values) return;
      const base = newDraft(values.scope === "system" ? "system" : "user");
      const command = values.command || "";
      setDraft({ ...base, name: values.name || "", plan: values.schedule ? exprToPlan(values.schedule) : base.plan, command, fields: { ...base.fields, command } });
    };
    apply(window.location.search);
    return onPanelNavigate(apply);
  }, []);
  const hostId = state.hostId;
  // Windows Agents keep the same crontab format but run every task as SYSTEM
  // with cmd.exe and log each run themselves.
  const windows = /windows/i.test(String((state.capabilities.data as { system?: { os?: string } } | undefined)?.system?.os ?? ""));

  // Keep the last parsed list; other actions replace the shared output.
  useEffect(() => {
    if (state.lastAction !== "list" || state.busy) return;
    if (scope === "system") {
      setTasks(parseSystemCron(state.output));
      setOther(state.output.split("\n"));
    } else {
      const parsed = parseCronList(state.output);
      setTasks(parsed.tasks);
      setOther(parsed.other);
    }
  }, [state.output, state.lastAction, state.busy, scope]);

  const loadRuns = useCallback(async () => {
    if (!hostId || !state.ready) return;
    if (windows) { setRuns({}); return; }
    try {
      const response = await v8Api.call<{ runs: Run[] }>("POST", "/api/v8/cron/status", { hostId });
      setRuns(Object.fromEntries((response.runs || []).map((run) => [`${run.scope}:${run.name}`, run])));
    } catch {
      setRuns({});
    }
  }, [hostId, state.ready, windows]);
  useEffect(() => { void loadRuns(); }, [loadRuns]);

  const list = useCallback(async (next: Scope = scope) => {
    await state.run("list", { scope: next });
    void loadRuns();
  }, [scope, state, loadRuns]);

  function switchScope(next: Scope) {
    setScope(next);
    setTasks(null);
    void state.run("list", { scope: next });
  }

  // Changes call the API directly so their own output and errors come back
  // here; the shared operation state stays on the task list.
  async function operate(action: string, task: { name: string; schedule?: string; command?: string }, taskScope: Scope) {
    if (!hostId) throw new Error(t("core.offlineHint"));
    const response = await v8Api.runHostOperation(hostId, "cron", { area: "cron", action, name: task.name, schedule: task.schedule || "", command: task.command || "", scope: taskScope, user: taskScope === "system" ? "root" : "", confirm: true } as V8HostOperationRequest);
    const result = (response.result || {}) as Record<string, unknown>;
    if (!operationResponseSucceeded(response as unknown as Record<string, unknown>, "cron", action)) {
      const failure = String(result.error || result.output || (response as unknown as Record<string, unknown>).message || "").trim();
      throw new Error(failure || t("core.operationFailed"));
    }
    return String(result.output ?? "");
  }
  const mutate = (action: "create" | "update" | "delete" | "enable" | "disable" | "adopt", task: { name: string; schedule?: string; command?: string }, taskScope: Scope) => operate(action, task, taskScope);

  // Jobs that were on the server before the panel (or added by hand).
  const external = useMemo(() => (scope === "system" ? parseSystemExternalCron(other.join("\n")) : parseExternalCron(other)), [other, scope]);

  async function adopt(entry: ExternalCron) {
    const name = adoptName(entry.command, (tasks || []).map((task) => task.name));
    if (!await confirm(tx("接管这条定时任务？它会改由面板管理，名称为「{n}」，执行时间和命令保持不变，之后可以编辑、立即执行、停用和删除。\n\n{c}", "Take over this job? The panel manages it from now on as \"{n}\"; schedule and command stay the same, and you can then edit, run, disable or delete it.\n\n{c}", { n: name, c: `${entry.schedule} ${entry.command}` }), { title: tx("接管定时任务", "Take over job"), confirmLabel: tx("接管", "Take over") })) return;
    setBusyTask(entry.raw);
    try {
      await mutate("adopt", { name, schedule: entry.schedule, command: entry.command }, "user");
      toast(tx("已接管", "Taken over"), name);
      await list("user");
    } catch (error) {
      toast(tx("接管失败", "Take-over failed"), /unknown|invalid/i.test(String((error as Error)?.message)) ? tx("这台主机的 Agent 版本太旧，请先在主机页升级 Agent", "This host's Agent is too old; upgrade it on the Hosts page first") : errorMessage(error, t));
    } finally {
      setBusyTask("");
    }
  }

  async function save() {
    if (!draft) return;
    const built = templateCommand(draft.template, draft.fields, draft.name);
    const inner = draft.template === "custom" ? draft.command.trim() : built.command;
    const command = draft.logged && !windows ? wrapCommand(draft.name, draft.scope, inner, guardOf(draft)) : inner;
    const schedule = planToExpr(draft.plan);
    setSaving(true);
    try {
      await mutate(draft.existing ? "update" : "create", { name: draft.name, schedule, command }, draft.scope);
      toast(draft.existing ? tx("任务已更新", "Task updated") : tx("任务已创建", "Task created"), `${draft.name} · ${describeExpr(schedule, tx)}`);
      setDraft(null);
      if (draft.scope !== scope) setScope(draft.scope);
      await list(draft.scope);
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function showLog(task: CronTask, logged: boolean, tab: "log" | "history" = "log") {
    logAbortRef.current?.abort();
    const controller = new AbortController();
    logAbortRef.current = controller;
    const req = ++logReqRef.current;
    setViewerTab(tab);
    if (windows) {
      setViewer({ task, text: "", loading: true, logged: true });
      try {
        const text = await operate("logs", task, scope);
        if (req !== logReqRef.current) return;
        setViewer({ task, text, loading: false, logged: true });
      } catch (error) {
        if (req !== logReqRef.current) return;
        setViewer({ task, text: errorMessage(error, t), loading: false, logged: true });
      }
      return;
    }
    setViewer({ task, text: "", loading: true, logged });
    if (!logged) { setViewer({ task, text: "", loading: false, logged }); return; }
    try {
      const response = await v8Api.call<{ log: string }>("POST", "/api/v8/cron/log", { hostId, scope, name: task.name, lines: 300 }, { signal: controller.signal });
      if (req !== logReqRef.current || controller.signal.aborted) return;
      setViewer({ task, text: response.log || "", loading: false, logged });
    } catch (error) {
      if (req !== logReqRef.current || controller.signal.aborted) return;
      setViewer({ task, text: errorMessage(error, t), loading: false, logged });
    }
  }

  async function runNow(task: CronTask) {
    const logged = windows || unwrapCommand(task.command).logged;
    if (!await confirm(tx("立即执行「{n}」？命令会以定时任务相同的账号运行。", "Run \"{n}\" now? It runs as the same account as the schedule.", { n: task.name }), { title: tx("立即执行", "Run now"), confirmLabel: tx("执行", "Run") })) return;
    setBusyTask(task.name);
    try {
      const output = await operate("run", task, scope);
      if (windows) await new Promise((resolve) => window.setTimeout(resolve, 1500));
      if (logged) {
        await loadRuns();
        await showLog(task, true);
      } else {
        setViewer({ task, text: output || tx("（命令没有输出）", "(no output)"), loading: false, logged: false });
      }
      void list();
    } catch (error) {
      toast(tx("执行失败", "Run failed"), errorMessage(error, t));
    } finally {
      setBusyTask("");
    }
  }

  async function toggle(task: CronTask) {
    setBusyTask(task.name);
    try {
      await mutate(task.enabled ? "disable" : "enable", task, scope);
      toast(task.enabled ? tx("任务已停用", "Task disabled") : tx("任务已启用", "Task enabled"), task.name);
      await list();
    } catch (error) {
      toast(tx("操作失败", "Action failed"), errorMessage(error, t));
    } finally {
      setBusyTask("");
    }
  }

  async function remove(task: CronTask) {
    if (!await confirm(tx("删除定时任务「{n}」？已有的执行日志会保留在主机上。", "Delete the task \"{n}\"? Its run log stays on the host.", { n: task.name }), { title: tx("删除定时任务", "Delete task"), confirmLabel: tx("删除", "Delete"), destructive: true })) return;
    setBusyTask(task.name);
    try {
      await mutate("delete", task, scope);
      toast(tx("任务已删除", "Task deleted"), task.name);
      await list();
    } catch (error) {
      toast(tx("删除失败", "Delete failed"), errorMessage(error, t));
    } finally {
      setBusyTask("");
    }
  }

  function edit(task: CronTask) {
    const { command, logged, timeout, lock } = unwrapCommand(task.command);
    const base = newDraft(scope);
    setDraft({ ...base, existing: true, name: task.name, plan: exprToPlan(task.schedule), command, logged, timeout: timeout ? String(Math.round(timeout / 6) / 10) : "", lock, fields: { ...base.fields, command } });
  }

  const ready = state.ready;
  return (
    <>
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <CardTitle>{tx("任务列表", "Tasks")}</CardTitle>
              <CardDescription>{windows ? tx("Windows：由 Agent 每分钟调度，以 SYSTEM 身份用 cmd.exe 运行，每次运行的输出都会记录。", "Windows: the Agent schedules tasks every minute and runs them as SYSTEM with cmd.exe, logging each run.") : scope === "user" ? tx("以面板连接这台主机的账号运行（crontab）。", "Run as the account the panel uses on this host (crontab).") : tx("以 root 运行（/etc/cron.d），适合备份、重启服务等需要权限的任务。", "Run as root (/etc/cron.d), for backups, service restarts and other privileged work.")}</CardDescription>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <div className={cn("inline-flex rounded-lg border p-0.5 text-sm", windows && "hidden")}>
                {(["user", "system"] as const).map((item) => <PlainButton key={item} type="button" onClick={() => switchScope(item)} className={cn("rounded-md px-3 py-1", scope === item ? "bg-primary/15 font-medium" : "text-muted-foreground hover:text-foreground")}>{item === "user" ? tx("当前账号", "Account") : tx("系统（root）", "System (root)")}</PlainButton>)}
              </div>
              <Button variant="outline" size="sm" onClick={() => void list()} disabled={!ready || state.busy}><RefreshCw className={cn("h-4 w-4", state.busy && "animate-spin")} />{t("common.refresh")}</Button>
              <Button size="sm" onClick={() => setDraft(newDraft(scope))} disabled={!ready}><Plus className="h-4 w-4" />{tx("新建任务", "New task")}</Button>
            </div>
          </div>
        </CardHeader>
        <CardContent>
          {state.error && !draft ? <ErrorNotice error={state.error} compact className="mb-3" /> : null}
          {tasks === null ? (
            <div className="flex justify-center py-10"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div>
          ) : tasks.length ? (
            <ul className="divide-y rounded-xl border">
              {tasks.map((task) => {
                const { command, logged, timeout, lock } = unwrapCommand(task.command);
                const run = runs[`${scope}:${task.name}`];
                const next = task.enabled ? nextRuns(task.schedule, 1)[0] : undefined;
                return (
                  <li key={task.name} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-3 py-3">
                    <div className="min-w-0 flex-1 basis-72">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-medium">{task.name}</span>
                        <Badge variant={task.enabled ? "success" : "secondary"}>{task.enabled ? tx("启用", "Enabled") : tx("已停用", "Disabled")}</Badge>
                        <span className="text-xs text-muted-foreground">{describeExpr(task.schedule, tx)}</span>
                        {timeout > 0 && <span className="inline-flex items-center gap-0.5 text-xs text-muted-foreground" title={tx("超过时间会被停止，记为失败（退出码 124）", "Stopped when it runs too long, counted as failed (exit 124)")}><Timer className="h-3 w-3" />{tx("限时 {n} 分钟", "{n} min limit", { n: Math.round(timeout / 6) / 10 })}</span>}
                        {lock && <span className="inline-flex items-center gap-0.5 text-xs text-muted-foreground" title={tx("上一次还没结束时跳过这一次", "Skips a run while the previous one is still going")}><Lock className="h-3 w-3" />{tx("防重入", "No overlap")}</span>}
                      </div>
                      <p className="mt-1 truncate font-mono text-xs text-muted-foreground" title={command}>{command}</p>
                      <div className="mt-1 flex flex-wrap gap-x-4 gap-y-0.5 text-xs text-muted-foreground">
                        {next && <span className="inline-flex items-center gap-1"><Clock className="h-3 w-3" />{tx("下次 {t}", "Next {t}", { t: next.toLocaleString(uiLocale(), { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }) })}</span>}
                        {logged ? run ? run.running ? <span className="inline-flex items-center gap-1 text-primary"><Loader2 className="h-3 w-3 animate-spin" />{tx("运行中（{t} 开始）", "Running (since {t})", { t: timeText(run.started) })}</span> : run.exitCode === 0 ? <span className="inline-flex items-center gap-1 text-success"><CheckCircle2 className="h-3 w-3" />{tx("上次成功 · {t}", "Last run OK · {t}", { t: timeText(run.finished) })}</span> : <span className="inline-flex items-center gap-1 text-destructive"><XCircle className="h-3 w-3" />{run.exitCode === TIMEOUT_EXIT && timeout > 0 ? tx("上次超时被停止 · {t}", "Last run hit the time limit · {t}", { t: timeText(run.finished) }) : tx("上次失败（退出码 {c}）· {t}", "Last run failed (exit {c}) · {t}", { c: run.exitCode ?? "?", t: timeText(run.finished) })}</span> : <span>{tx("还没有执行记录", "No runs yet")}</span> : <span>{tx("未记录执行日志", "Run log off")}</span>}
                      </div>
                    </div>
                    <div className="flex flex-wrap justify-end gap-1">
                      <Button size="sm" variant="ghost" onClick={() => edit(task)} disabled={!ready || state.busy}><Pencil className="h-4 w-4" />{tx("编辑", "Edit")}</Button>
                      <Button size="sm" variant="ghost" onClick={() => void runNow(task)} disabled={!ready || state.busy}>{busyTask === task.name ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{tx("执行", "Run")}</Button>
                      <Button size="sm" variant="ghost" onClick={() => void showLog(task, logged)}><FileText className="h-4 w-4" />{tx("日志", "Log")}</Button>
                      {!windows && <Button size="sm" variant="ghost" onClick={() => setCopying(task)} disabled={!ready} title={tx("把这个任务写到其他主机", "Write this task to other hosts")} aria-label={tx("下发到其他主机", "Copy to other hosts")}><Copy className="h-4 w-4" /></Button>}
                      <Button size="sm" variant="ghost" onClick={() => void toggle(task)} disabled={!ready || state.busy}>{task.enabled ? tx("停用", "Disable") : tx("启用", "Enable")}</Button>
                      <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => void remove(task)} disabled={!ready || state.busy} aria-label={tx("删除", "Delete")}><Trash2 className="h-4 w-4" /></Button>
                    </div>
                  </li>
                );
              })}
            </ul>
          ) : (
            <div className="grid place-items-center gap-2 py-10 text-center text-sm text-muted-foreground">
              <p>{tx("还没有由面板创建的定时任务", "No tasks created by the panel yet")}</p>
              <Button size="sm" variant="outline" onClick={() => setDraft(newDraft(scope))} disabled={!ready}><Plus className="h-4 w-4" />{tx("新建第一个任务", "Create the first task")}</Button>
            </div>
          )}
          {external.length > 0 && (
            <div className="mt-5 space-y-2">
              <div>
                <p className="text-sm font-medium">{scope === "system" ? tx("系统中已有的定时任务（{n}）", "Jobs already on this system ({n})", { n: external.length }) : tx("这个账号已有的定时任务（{n}）", "Jobs already in this account ({n})", { n: external.length })}</p>
                <p className="text-xs text-muted-foreground">{scope === "system" ? tx("来自 /etc/crontab 和 /etc/cron.d，通常由系统或软件包维护，这里只读显示；需要修改可在文件管理中编辑对应文件。", "From /etc/crontab and /etc/cron.d, usually maintained by the system or packages; shown read-only — edit the file in Files if needed.") : tx("不是面板创建的任务。点「接管」后改由面板管理，执行时间和命令不变。", "Not created by the panel. Take one over to manage it here; schedule and command stay the same.")}</p>
              </div>
              <ul className="divide-y rounded-lg border">
                {external.map((entry, index) => {
                  const parsed = parseExpr(entry.schedule);
                  const next = parsed ? nextRuns(entry.schedule, 1)[0] : undefined;
                  return (
                    <li key={`${entry.file || ""}:${index}`} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-3 py-3">
                      <div className="min-w-0 flex-1 basis-72">
                        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                          <span>{parsed ? describeExpr(entry.schedule, tx) : entry.schedule}</span>
                          {entry.user && <Badge variant="secondary">{entry.user}</Badge>}
                          {entry.file && <span className="font-mono">{entry.file}</span>}
                          {next && <span className="inline-flex items-center gap-1"><Clock className="h-3 w-3" />{tx("下次 {t}", "Next {t}", { t: next.toLocaleString(uiLocale(), { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }) })}</span>}
                        </div>
                        <p className="mt-1 break-all font-mono text-xs" title={entry.raw}>{entry.command}</p>
                      </div>
                      {scope === "user" && !windows && (entry.adoptable
                        ? <Button size="sm" variant="outline" onClick={() => void adopt(entry)} disabled={!ready || state.busy || busyTask !== ""}>{busyTask === entry.raw ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{tx("接管", "Take over")}</Button>
                        : <span className="text-xs text-muted-foreground">{tx("时间写法不支持接管", "Schedule format not supported")}</span>)}
                    </li>
                  );
                })}
              </ul>
            </div>
          )}
        </CardContent>
      </Card>

      {copying && hostId && <CopyTaskDialog hosts={state.hosts.data?.hosts || []} currentHostId={hostId} task={copying} scope={scope} onClose={() => setCopying(null)} />}
      {draft && <TaskDialog draft={draft} onChange={setDraft} onClose={() => !saving && setDraft(null)} onSave={() => void save()} saving={saving} windows={windows} taken={!draft.existing && Boolean(tasks?.some((task) => task.name === draft.name))} />}

      <Dialog open={Boolean(viewer)} onOpenChange={(open) => !open && setViewer(null)}>
        <DialogContent className="max-w-3xl">
          <DialogHeader>
            <DialogTitle>{viewer?.task.name} · {tx("执行日志", "Run log")}</DialogTitle>
            {viewer?.logged && !windows && (
              <div role="tablist" className="mt-1 inline-flex w-fit rounded-lg border p-0.5 text-sm">
                {(["log", "history"] as const).map((item) => <PlainButton key={item} type="button" role="tab" aria-selected={viewerTab === item} onClick={() => setViewerTab(item)} className={cn("rounded-md px-3 py-1", viewerTab === item ? "bg-primary/15 font-medium" : "text-muted-foreground")}>{item === "log" ? tx("输出", "Output") : tx("执行历史", "History")}</PlainButton>)}
              </div>
            )}
            <DialogDescription>{viewer?.logged ? tx("最近 300 行；每次执行以 ==sp start / ==sp exit 标记开始和退出码。", "Last 300 lines; each run is marked by ==sp start and ==sp exit with its exit code.") : tx("这个任务没有开启执行日志。编辑任务并勾选「记录执行日志」后，每次执行的输出和结果都会保存。", "This task does not keep a run log. Edit it and turn on \"Keep a run log\" to save every run's output and result.")}</DialogDescription>
          </DialogHeader>
          {viewerTab === "history" && viewer?.logged && !windows && hostId ? <CronHistory hostId={hostId} scope={scope} name={viewer.task.name} /> : viewer?.loading ? <div className="flex justify-center py-8"><Loader2 className="h-5 w-5 animate-spin" /></div> : (viewer?.logged || viewer?.text) ? <pre className="max-h-[28rem] min-h-32 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-3 font-mono text-xs leading-5">{viewer?.text || tx("（还没有执行记录）", "(no runs yet)")}</pre> : null}
          {viewer?.logged && !viewer.loading && viewerTab === "log" && (
            <div className="flex justify-between">
              <Button variant="ghost" size="sm" onClick={async () => { if (!viewer) return; if (!await confirm(tx("清空「{n}」的执行日志？", "Clear the run log of \"{n}\"?", { n: viewer.task.name }), { title: tx("清空日志", "Clear log"), confirmLabel: tx("清空", "Clear"), destructive: true })) return; try { await v8Api.call("POST", "/api/v8/cron/log/clear", { hostId, scope, name: viewer.task.name }); setViewer({ ...viewer, text: "" }); void loadRuns(); } catch (error) { toast(tx("清空失败", "Clear failed"), errorMessage(error, t)); } }}>{tx("清空日志", "Clear log")}</Button>
              <Button variant="outline" size="sm" onClick={() => viewer && void showLog(viewer.task, true)}><RefreshCw className="h-4 w-4" />{t("common.refresh")}</Button>
            </div>
          )}
        </DialogContent>
      </Dialog>
      {confirmDialog}
    </>
  );
}

const FREQS: [Freq, [string, string]][] = [["minutes", ["每隔几分钟", "Every N minutes"]], ["hourly", ["每小时", "Hourly"]], ["daily", ["每天", "Daily"]], ["weekly", ["每周", "Weekly"]], ["monthly", ["每月", "Monthly"]], ["custom", ["Cron 表达式", "Cron expression"]]];

function TaskDialog({ draft, onChange, onClose, onSave, saving, taken, windows = false }: { draft: Draft; onChange: (draft: Draft) => void; onClose: () => void; onSave: () => void; saving: boolean; taken: boolean; windows?: boolean }) {
  const { tx } = useI18n();
  const plan = draft.plan;
  const setPlan = (patch: Partial<Plan>) => onChange({ ...draft, plan: { ...plan, ...patch } });
  const setField = (key: string, value: string) => onChange({ ...draft, fields: { ...draft.fields, [key]: value } });
  const expr = planToExpr(plan);
  const valid = Boolean(parseExpr(expr));
  const upcoming = useMemo(() => (valid ? nextRuns(expr, 3) : []), [expr, valid]);
  const built = templateCommand(draft.template, draft.fields, draft.name);
  const inner = draft.template === "custom" ? draft.command.trim() : built.command;
  const finalCommand = draft.logged && !windows && NAME.test(draft.name) ? wrapCommand(draft.name, draft.scope, inner, guardOf(draft)) : inner;
  const timeoutValue = Number(draft.timeout || 0);
  const timeoutError = draft.logged && !windows && (!Number.isFinite(timeoutValue) || timeoutValue < 0 || timeoutValue > 1440) ? tx("超时需为 0–1440 分钟", "The time limit must be 0–1440 minutes") : "";
  const fieldError = built.error ? ({ path: tx("请填写完整路径（以 / 或 $HOME 开头，不能是根目录）", "Enter a full path (starting with / or $HOME, not the root)"), keep: tx("保留天数需为 1–3650", "Keep 1–3650 days"), pattern: tx("文件名规则只能包含字母、数字和 * ? . _ -", "The pattern may use letters, digits and * ? . _ -"), days: tx("天数需为 1–3650", "Days must be 1–3650"), url: tx("请输入以 http:// 或 https:// 开头、不含空格和引号的网址", "Enter an http(s) URL without spaces or quotes"), service: tx("服务名只能包含字母、数字和 @ . _ -", "Service names may use letters, digits and @ . _ -") } as Record<string, string>)[built.error] : "";
  const error = !NAME.test(draft.name) ? tx("名称只能包含字母、数字和 . _ -，最长 64 个字符", "Names may use letters, digits and . _ -, up to 64 characters") : taken ? tx("已有同名任务", "A task with this name exists") : !valid ? tx("执行周期无效", "The schedule is invalid") : timeoutError || fieldError || (!inner ? tx("请填写要执行的命令", "Enter the command to run") : /[\r\n]/.test(inner) ? tx("命令只能是一行；多条命令可以用 && 或 ; 连接", "The command must be one line; join several with && or ;") : finalCommand.length > 1024 ? tx("命令太长（含日志包装后超过 1024 个字符）", "The command is too long (over 1024 characters with logging)") : "");
  const templates: [Template, [string, string], [string, string]][] = [
    ["custom", ["自定义命令", "Custom command"], ["执行任意 Shell 命令", "Any shell command"]],
    ["backup", ["备份目录", "Back up a folder"], ["打包成 tar.gz 并只保留最近几天", "tar.gz archives, keep recent days"]],
    ["cleanup", ["清理旧文件", "Clean old files"], ["删除超过天数的日志等文件", "Delete files older than N days"]],
    ["url", ["访问网址", "Call a URL"], ["定时请求接口或页面", "Request an endpoint on schedule"]],
    ["restart", ["重启服务", "Restart a service"], ["systemctl restart（需系统级）", "systemctl restart (system scope)"]],
  ];
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{draft.existing ? tx("编辑定时任务", "Edit task") : tx("新建定时任务", "New task")}</DialogTitle>
          <DialogDescription>{tx("保存后写入主机的 crontab；勾选执行日志后，可以在列表里看到每次执行的结果。", "Saved to the host's crontab; with a run log you can see every run's result in the list.")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4 text-sm">
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1.5"><span className="text-muted-foreground">{tx("任务名称", "Name")}</span><Input autoFocus={!draft.existing} disabled={draft.existing} value={draft.name} onChange={(event) => onChange({ ...draft, name: event.target.value.trim() })} placeholder="backup-www" className={`w-auto ${cn(inputClass, "font-mono disabled:opacity-60")}`} /></label>
            {windows ? <label className="space-y-1.5"><span className="text-muted-foreground">{tx("运行身份", "Runs as")}</span><p className="flex h-9 items-center rounded-lg border bg-muted/30 px-2.5 text-muted-foreground">SYSTEM（cmd.exe）</p></label> : <label className="space-y-1.5"><span className="text-muted-foreground">{tx("运行身份", "Runs as")}</span>
              <Select disabled={draft.existing} value={draft.scope} onChange={(event) => { const scope = event.target.value as Scope; onChange({ ...draft, scope, fields: { ...draft.fields, dest: draft.fields.dest === "$HOME/backups" || draft.fields.dest === "/var/backups/server-panel" ? (scope === "system" ? "/var/backups/server-panel" : "$HOME/backups") : draft.fields.dest } }); }} className={`w-auto ${cn(inputClass, "disabled:opacity-60")}`}>
                <option value="user">{tx("当前账号（crontab）", "Account (crontab)")}</option>
                <option value="system">{tx("系统 root（/etc/cron.d）", "System root (/etc/cron.d)")}</option>
              </Select>
            </label>}
          </div>

          <div className="space-y-2 rounded-xl border p-3">
            <div className="flex items-center justify-between gap-2"><p className="font-medium">{tx("执行周期", "Schedule")}</p>{!windows && <AIFillButton kind="cron" value={planToExpr(plan)} onFill={(expr) => onChange({ ...draft, plan: exprToPlan(expr) })} />}</div>
            <div className="flex flex-wrap gap-1">
              {FREQS.map(([freq, [zh, en]]) => <PlainButton key={freq} type="button" onClick={() => setPlan(freq === "custom" ? { freq, expr } : { freq })} className={cn("rounded-md border px-2.5 py-1 text-xs", plan.freq === freq ? "border-primary bg-primary/10 font-medium" : "text-muted-foreground hover:bg-muted")}>{tx(zh, en)}</PlainButton>)}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {plan.freq === "minutes" && <>{tx("每", "Every")}<Input type="number" min={1} max={59} value={plan.every} onChange={(event) => setPlan({ every: Number(event.target.value) })} className={`w-auto ${cn(inputClass, "w-20")}`} />{tx("分钟", "minutes")}</>}
              {plan.freq === "hourly" && <>{tx("每", "Every")}<Input type="number" min={1} max={23} value={plan.every} onChange={(event) => setPlan({ every: Number(event.target.value) })} className={`w-auto ${cn(inputClass, "w-20")}`} />{tx("小时，在第", "hour(s), at minute")}<Input type="number" min={0} max={59} value={plan.minute} onChange={(event) => setPlan({ minute: Number(event.target.value) })} className={`w-auto ${cn(inputClass, "w-20")}`} />{tx("分", "")}</>}
              {plan.freq === "monthly" && <>{tx("每月", "Day")}<Input type="number" min={1} max={31} value={plan.monthDay} onChange={(event) => setPlan({ monthDay: Number(event.target.value) })} className={`w-auto ${cn(inputClass, "w-20")}`} />{tx("日", "of the month")}</>}
              {plan.freq === "weekly" && <div className="flex flex-wrap gap-1">{[1, 2, 3, 4, 5, 6, 0].map((day) => { const on = plan.weekdays.includes(day); return <PlainButton key={day} type="button" onClick={() => setPlan({ weekdays: on ? plan.weekdays.filter((item) => item !== day) : [...plan.weekdays, day] })} className={cn("rounded-md border px-2 py-1 text-xs", on ? "border-primary bg-primary/10" : "text-muted-foreground")}>{weekdayName(day, tx)}</PlainButton>; })}</div>}
              {(plan.freq === "daily" || plan.freq === "weekly" || plan.freq === "monthly") && <Input type="time" value={`${String(plan.hour).padStart(2, "0")}:${String(plan.minute).padStart(2, "0")}`} onChange={(event) => { const [hour, minute] = event.target.value.split(":").map(Number); setPlan({ hour: hour || 0, minute: minute || 0 }); }} className={`w-auto ${cn(inputClass, "w-32")}`} />}
              {plan.freq === "custom" && <Input value={plan.expr} onChange={(event) => setPlan({ expr: event.target.value })} placeholder="*/10 * * * *" className={`w-auto ${cn(inputClass, "w-56 font-mono")}`} />}
            </div>
            <p className="text-xs text-muted-foreground">
              <span className="font-mono">{expr}</span> · {describeExpr(expr, tx)}
              {upcoming.length > 0 && <> · {tx("接下来：", "Next: ")}{upcoming.map((at) => at.toLocaleString(uiLocale(), { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" })).join("，")}</>}
              {plan.freq === "custom" && <span className="block">{tx("格式：分 时 日 月 周，例如 30 2 * * 1-5 表示工作日 02:30。时间按主机时区执行。", "Format: minute hour day month weekday, e.g. 30 2 * * 1-5 means weekdays at 02:30. Runs in the host's time zone.")}</span>}
            </p>
          </div>

          <div className="space-y-2 rounded-xl border p-3">
            <p className="font-medium">{tx("要做什么", "What to do")}</p>
            {!draft.existing && !windows && (
              <div className="grid gap-2 sm:grid-cols-5">
                {templates.map(([key, [zh, en], [hintZh, hintEn]]) => <PlainButton key={key} type="button" onClick={() => onChange({ ...draft, template: key, scope: key === "restart" ? "system" : draft.scope })} className={cn("rounded-lg border p-2 text-left text-xs", draft.template === key ? "border-primary bg-primary/5" : "hover:bg-muted/50")}><p className="font-medium">{tx(zh, en)}</p><p className="mt-0.5 text-muted-foreground">{tx(hintZh, hintEn)}</p></PlainButton>)}
              </div>
            )}
            {draft.template === "custom" && <Textarea value={draft.command} onChange={(event) => onChange({ ...draft, command: event.target.value })} rows={3} spellCheck={false} placeholder="/usr/local/bin/sync.sh && echo done" className="w-full rounded-lg border bg-background p-2 font-mono text-xs" />}
            {draft.template === "backup" && <div className="grid gap-2 sm:grid-cols-3"><label className="space-y-1 sm:col-span-1"><span className="text-xs text-muted-foreground">{tx("要备份的目录", "Folder")}</span><Input value={draft.fields.source} onChange={(event) => setField("source", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label><label className="space-y-1"><span className="text-xs text-muted-foreground">{tx("备份保存到", "Save to")}</span><Input value={draft.fields.dest} onChange={(event) => setField("dest", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label><label className="space-y-1"><span className="text-xs text-muted-foreground">{tx("保留天数", "Keep days")}</span><Input type="number" min={1} value={draft.fields.keep} onChange={(event) => setField("keep", event.target.value)} className={`w-auto ${inputClass}`} /></label></div>}
            {draft.template === "cleanup" && <div className="grid gap-2 sm:grid-cols-3"><label className="space-y-1"><span className="text-xs text-muted-foreground">{tx("目录", "Folder")}</span><Input value={draft.fields.dir} onChange={(event) => setField("dir", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label><label className="space-y-1"><span className="text-xs text-muted-foreground">{tx("文件名规则", "Pattern")}</span><Input value={draft.fields.pattern} onChange={(event) => setField("pattern", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label><label className="space-y-1"><span className="text-xs text-muted-foreground">{tx("超过多少天", "Older than (days)")}</span><Input type="number" min={1} value={draft.fields.days} onChange={(event) => setField("days", event.target.value)} className={`w-auto ${inputClass}`} /></label></div>}
            {draft.template === "url" && <label className="block space-y-1"><span className="text-xs text-muted-foreground">{tx("网址（返回非 2xx/3xx 视为失败）", "URL (non-2xx/3xx counts as a failure)")}</span><Input value={draft.fields.url} onChange={(event) => setField("url", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label>}
            {draft.template === "restart" && <label className="block space-y-1"><span className="text-xs text-muted-foreground">{tx("服务名", "Service")}</span><Input value={draft.fields.service} onChange={(event) => setField("service", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label>}
            {draft.template !== "custom" && built.command && <p className="break-all rounded-md bg-muted/40 p-2 font-mono text-xs text-muted-foreground">{built.command}</p>}
            {windows ? <p className="pt-1 text-xs text-muted-foreground">{tx("命令用 cmd.exe /c 运行（可写 powershell -Command ...）；每次运行的输出和退出码都会记录在任务日志里。", "Commands run with cmd.exe /c (use powershell -Command ... for PowerShell); every run's output and exit code go to the task log.")}</p> : null}
            <label className={cn("flex items-start gap-2 pt-1", windows && "hidden")}><Checkbox className="mt-0.5" checked={draft.logged} onChange={(event) => onChange({ ...draft, logged: event.target.checked })} /><span>{tx("记录执行日志", "Keep a run log")}<span className="block text-xs text-muted-foreground">{draft.scope === "system" ? tx("保存在 /var/log/server-panel-cron/，列表中显示上次结果，日志自动截断。", "Kept in /var/log/server-panel-cron/; the list shows the last result; the log is trimmed automatically.") : tx("保存在 ~/.server-panel-cron/，列表中显示上次结果，日志自动截断。", "Kept in ~/.server-panel-cron/; the list shows the last result; the log is trimmed automatically.")}</span></span></label>
            {!windows && (
              <div className={cn("grid gap-3 rounded-lg bg-muted/30 p-2 sm:grid-cols-2", !draft.logged && "opacity-60")}>
                <label className="space-y-1"><span className="text-xs text-muted-foreground">{tx("超时（分钟，留空不限）", "Time limit (minutes, empty = none)")}</span><Input type="number" min={0} max={1440} step="any" disabled={!draft.logged} value={draft.timeout} onChange={(event) => onChange({ ...draft, timeout: event.target.value })} placeholder="30" className={`w-auto ${inputClass}`} /></label>
                <label className="flex items-start gap-2 pt-5"><Checkbox className="mt-0.5" disabled={!draft.logged} checked={draft.lock} onChange={(event) => onChange({ ...draft, lock: event.target.checked })} /><span>{tx("防重入", "No overlap")}<span className="block text-xs text-muted-foreground">{tx("上一次还没结束就跳过本次（flock），并记在执行历史里", "Skip a run while the previous one is still going (flock); skips show in the history")}</span></span></label>
                {!draft.logged && <p className="text-xs text-muted-foreground sm:col-span-2">{tx("超时和防重入需要开启执行日志。", "The time limit and no-overlap need the run log.")}</p>}
              </div>
            )}
          </div>

          {error && (draft.name || draft.existing) && <p className="text-xs text-destructive">{error}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={onClose} disabled={saving}>{tx("取消", "Cancel")}</Button>
            <Button onClick={onSave} disabled={saving || Boolean(error)}>{saving && <Loader2 className="h-4 w-4 animate-spin" />}{draft.existing ? tx("保存", "Save") : tx("创建", "Create")}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
