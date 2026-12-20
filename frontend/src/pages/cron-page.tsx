import { LoadingState } from "@/components/ui/states";
import { PageActions } from "@/components/page-shell";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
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
import "@/i18n/pages/cron-page";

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
const WIN_PATH = /^[A-Za-z]:\\[A-Za-z0-9._\-\s\\]*$/;
const inputClass = "h-9 w-full rounded-lg border bg-background px-3 text-sm";

function psQuoteCron(value: string) {
  return `'${value.replace(/'/g, "''")}'`;
}

function templateCommand(template: Template, fields: Record<string, string>, name: string, windows = false): { command: string; error?: string } {
  const f = (key: string) => (fields[key] || "").trim();
  if (windows) {
    switch (template) {
      case "backup": {
        const source = f("source").replace(/\\+$/, "");
        const dest = f("dest").replace(/\\+$/, "");
        const keep = Number(f("keep") || 7);
        if (!WIN_PATH.test(source) || /^[A-Za-z]:$/.test(source) || !WIN_PATH.test(dest)) return { command: "", error: "path" };
        if (!Number.isInteger(keep) || keep < 1 || keep > 3650) return { command: "", error: "keep" };
        const prefix = name || "backup";
        return {
          command: `powershell -NoProfile -Command "New-Item -ItemType Directory -Force -Path ${psQuoteCron(dest)} | Out-Null; Compress-Archive -Path ${psQuoteCron(source)} -DestinationPath (${psQuoteCron(dest + "\\" + prefix + "-")} + (Get-Date -Format 'yyyyMMdd-HHmmss') + '.zip') -Force; Get-ChildItem ${psQuoteCron(dest)} -Filter ${psQuoteCron(prefix + "-*.zip")} | Where-Object { $_.LastWriteTime -lt (Get-Date).AddDays(-${keep}) } | Remove-Item -Force"`,
        };
      }
      case "cleanup": {
        const dir = f("dir").replace(/\\+$/, "");
        const pattern = f("pattern") || "*.log";
        const days = Number(f("days") || 30);
        if (!WIN_PATH.test(dir) || /^[A-Za-z]:$/.test(dir)) return { command: "", error: "path" };
        if (!/^[A-Za-z0-9*?._-]+$/.test(pattern)) return { command: "", error: "pattern" };
        if (!Number.isInteger(days) || days < 1 || days > 3650) return { command: "", error: "days" };
        return {
          command: `powershell -NoProfile -Command "Get-ChildItem ${psQuoteCron(dir)} -Filter ${psQuoteCron(pattern)} -File -Recurse -ErrorAction SilentlyContinue | Where-Object { $_.LastWriteTime -lt (Get-Date).AddDays(-${days}) } | Remove-Item -Force"`,
        };
      }
      case "url": {
        const url = f("url");
        if (!/^https?:\/\/[^\s'"`$;|&<>\\]+$/.test(url)) return { command: "", error: "url" };
        return { command: `powershell -NoProfile -Command "(Invoke-WebRequest -UseBasicParsing -TimeoutSec 30 -Uri ${psQuoteCron(url)}).StatusCode"` };
      }
      case "restart": {
        const service = f("service");
        if (!/^[A-Za-z0-9@._-]+$/.test(service)) return { command: "", error: "service" };
        return { command: `powershell -NoProfile -Command "Restart-Service -Name ${psQuoteCron(service)} -Force; (Get-Service -Name ${psQuoteCron(service)}).Status"` };
      }
      default:
        return { command: f("command") };
    }
  }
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

function newDraft(scope: Scope, windows = false): Draft {
  return {
    existing: false,
    name: "",
    scope,
    plan: { ...DEFAULT_PLAN },
    template: "custom",
    command: "",
    logged: true,
    timeout: "",
    lock: false,
    fields: windows
      ? { command: "", source: "C:\\inetpub\\wwwroot", dest: "C:\\Backups\\ServerPanel", keep: "7", dir: "C:\\Logs", pattern: "*.log", days: "30", url: "https://", service: "W3SVC" }
      : { command: "", source: "/var/www", dest: scope === "system" ? "/var/backups/server-panel" : "$HOME/backups", keep: "7", dir: "/var/log", pattern: "*.log", days: "30", url: "https://", service: "nginx" },
  };
}

type WinSchedTask = { path: string; name: string; state: string; nextRun: string; lastRun: string; command: string };

function parseWindowsScheduledTasks(output: string): WinSchedTask[] {
  const rows: WinSchedTask[] = [];
  for (const raw of output.replace(/\r/g, "").split("\n")) {
    const line = raw.trim();
    if (!line.startsWith("WINTASK|")) continue;
    const parts = line.split("|");
    if (parts.length < 7) continue;
    rows.push({
      path: parts[1],
      name: parts[2],
      state: parts[3],
      nextRun: parts[4],
      lastRun: parts[5],
      command: parts.slice(6).join("|"),
    });
  }
  return rows;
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

  const [winTasks, setWinTasks] = useState<WinSchedTask[] | null>(null);
  // Keep the last parsed list; other actions replace the shared output.
  useEffect(() => {
    if (state.lastAction !== "list" || state.busy) return;
    if (windows && scope === "system") {
      setWinTasks(parseWindowsScheduledTasks(state.output));
      setTasks([]);
      setOther([]);
    } else if (scope === "system") {
      setWinTasks(null);
      setTasks(parseSystemCron(state.output));
      setOther(state.output.split("\n"));
    } else {
      setWinTasks(null);
      const parsed = parseCronList(state.output);
      setTasks(parsed.tasks);
      setOther(parsed.other);
    }
  }, [state.output, state.lastAction, state.busy, scope, windows]);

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
    if (!await confirm(t("cronPage.takeOverThisJob", { n: name, c: `${entry.schedule} ${entry.command}` }), { title: t("cronPage.takeOverJob"), confirmLabel: t("cronPage.takeOver") })) return;
    setBusyTask(entry.raw);
    try {
      await mutate("adopt", { name, schedule: entry.schedule, command: entry.command }, "user");
      toast(t("cronPage.takenOver"), name);
      await list("user");
    } catch (error) {
      toast(t("cronPage.takeOverFailed"), /unknown|invalid/i.test(String((error as Error)?.message)) ? t("cronPage.thisHostSAgent") : errorMessage(error, t));
    } finally {
      setBusyTask("");
    }
  }

  async function save() {
    if (!draft) return;
    const built = templateCommand(draft.template, draft.fields, draft.name, windows);
    const inner = draft.template === "custom" ? draft.command.trim() : built.command;
    const command = draft.logged && !windows ? wrapCommand(draft.name, draft.scope, inner, guardOf(draft)) : inner;
    const schedule = planToExpr(draft.plan);
    setSaving(true);
    try {
      await mutate(draft.existing ? "update" : "create", { name: draft.name, schedule, command }, draft.scope);
      toast(draft.existing ? t("cronPage.taskUpdated") : t("cronPage.taskCreated"), `${draft.name} · ${describeExpr(schedule, tx)}`);
      setDraft(null);
      if (draft.scope !== scope) setScope(draft.scope);
      await list(draft.scope);
    } catch (error) {
      toast(t("cronPage.saveFailed"), errorMessage(error, t));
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
    if (!await confirm(t("cronPage.runNowItRuns", { n: task.name }), { title: t("cronPage.runNow"), confirmLabel: t("cronPage.run") })) return;
    setBusyTask(task.name);
    try {
      const output = await operate("run", task, scope);
      if (windows) await new Promise((resolve) => window.setTimeout(resolve, 1500));
      if (logged) {
        await loadRuns();
        await showLog(task, true);
      } else {
        setViewer({ task, text: output || t("cronPage.noOutput"), loading: false, logged: false });
      }
      void list();
    } catch (error) {
      toast(t("cronPage.runFailed"), errorMessage(error, t));
    } finally {
      setBusyTask("");
    }
  }

  async function toggle(task: CronTask) {
    setBusyTask(task.name);
    try {
      await mutate(task.enabled ? "disable" : "enable", task, scope);
      toast(task.enabled ? t("cronPage.taskDisabled") : t("cronPage.taskEnabled"), task.name);
      await list();
    } catch (error) {
      toast(t("cronPage.actionFailed"), errorMessage(error, t));
    } finally {
      setBusyTask("");
    }
  }

  async function remove(task: CronTask) {
    if (!await confirm(t("cronPage.deleteTheTaskIts", { n: task.name }), { title: t("cronPage.deleteTask"), confirmLabel: t("cronPage.delete"), destructive: true })) return;
    setBusyTask(task.name);
    try {
      await mutate("delete", task, scope);
      toast(t("cronPage.taskDeleted"), task.name);
      await list();
    } catch (error) {
      toast(t("cronPage.deleteFailed"), errorMessage(error, t));
    } finally {
      setBusyTask("");
    }
  }

  function edit(task: CronTask) {
    const { command, logged, timeout, lock } = unwrapCommand(task.command);
    const base = newDraft(scope, windows);
    setDraft({ ...base, existing: true, name: task.name, plan: exprToPlan(task.schedule), command, logged, timeout: timeout ? String(Math.round(timeout / 6) / 10) : "", lock, fields: { ...base.fields, command } });
  }

  const ready = state.ready;
  return (
    <>
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <CardTitle>{t("cronPage.tasks")}</CardTitle>
              <CardDescription>{windows ? (scope === "system" ? tx("直接读取并管理 Windows 原生任务计划程序（Task Scheduler），Agent 停止后仍由系统调度。", "Manage native Windows Task Scheduler tasks directly; tasks run independently of the Agent.") : t("cronPage.windowsTheAgentSchedules")) : scope === "user" ? t("cronPage.runAsTheAccount") : t("cronPage.runAsRootEtc")}</CardDescription>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <div className="inline-flex rounded-lg border p-0.5 text-sm">
                {(["user", "system"] as const).map((item) => <PlainButton key={item} type="button" onClick={() => switchScope(item)} className={cn("rounded-md px-3 py-1", scope === item ? "bg-primary/15 font-medium" : "text-muted-foreground hover:text-foreground")}>{windows ? (item === "user" ? tx("Agent 定时任务", "Agent tasks") : tx("Windows 任务计划程序", "Task Scheduler")) : (item === "user" ? t("cronPage.account") : t("cronPage.systemRoot"))}</PlainButton>)}
              </div>
              <PageActions primary={<Button size="sm" onClick={() => setDraft(newDraft(scope, windows))} disabled={!ready}><Plus className="h-4 w-4" />{t("cronPage.newTask")}</Button>}><Button variant="outline" size="sm" onClick={() => void list()} disabled={!ready || state.busy}><RefreshCw className={cn("h-4 w-4", state.busy && "animate-spin")} />{t("common.refresh")}</Button></PageActions>
            </div>
          </div>
        </CardHeader>
        <CardContent>
          {state.error && !draft ? <ErrorNotice error={state.error} compact className="mb-3" /> : null}
          {windows && scope === "system" ? (
            winTasks === null ? (
              <LoadingState />
            ) : winTasks.length ? (
              <ul className="divide-y rounded-xl border">
                {winTasks.map((wt) => {
                  const enabled = !/disabled/i.test(wt.state);
                  const canManage = NAME.test(wt.name);
                  const asTask: CronTask = { name: wt.name, schedule: "", command: wt.command, enabled };
                  return (
                    <li key={`${wt.path}${wt.name}`} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-3 py-3">
                      <div className="min-w-0 flex-1 basis-72">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-medium">{wt.name}</span>
                          <Badge variant={enabled ? "success" : "secondary"}>{enabled ? t("cronPage.enabled") : t("cronPage.disabled")}</Badge>
                          <span className="font-mono text-xs text-muted-foreground">{wt.path}</span>
                        </div>
                        {wt.command && <p className="mt-1 truncate font-mono text-xs text-muted-foreground" title={wt.command}>{wt.command}</p>}
                        <div className="mt-1 flex flex-wrap gap-x-4 gap-y-0.5 text-xs text-muted-foreground">
                          {wt.nextRun && <span className="inline-flex items-center gap-1"><Clock className="h-3 w-3" />{tx("下次运行", "Next")}: {wt.nextRun}</span>}
                          {wt.lastRun && <span>{tx("上次运行", "Last")}: {wt.lastRun}</span>}
                        </div>
                      </div>
                      {canManage && (
                        <div className="flex flex-wrap justify-end gap-1">
                          <Button size="sm" variant="ghost" onClick={() => void runNow(asTask)} disabled={!ready || state.busy}>{busyTask === wt.name ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{t("cronPage.run")}</Button>
                          <Button size="sm" variant="ghost" onClick={() => void showLog(asTask, true)}><FileText className="h-4 w-4" />{t("cronPage.log")}</Button>
                          <Button size="sm" variant="ghost" onClick={() => void toggle(asTask)} disabled={!ready || state.busy}>{enabled ? t("cronPage.disable") : t("cronPage.enable")}</Button>
                          {!wt.path.startsWith("\\Microsoft\\") && <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => void remove(asTask)} disabled={!ready || state.busy} aria-label={t("cronPage.delete")}><Trash2 className="h-4 w-4" /></Button>}
                        </div>
                      )}
                    </li>
                  );
                })}
              </ul>
            ) : (
              <div className="grid place-items-center gap-2 py-10 text-center text-sm text-muted-foreground">
                <p>{tx("未找到自定义 Windows 计划任务。", "No custom Windows scheduled tasks found.")}</p>
                <Button size="sm" variant="outline" onClick={() => setDraft(newDraft("system", true))} disabled={!ready}><Plus className="h-4 w-4" />{t("cronPage.createTheFirstTask")}</Button>
              </div>
            )
          ) : tasks === null ? (
            <LoadingState />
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
                        <Badge variant={task.enabled ? "success" : "secondary"}>{task.enabled ? t("cronPage.enabled") : t("cronPage.disabled")}</Badge>
                        <span className="text-xs text-muted-foreground">{describeExpr(task.schedule, tx)}</span>
                        {timeout > 0 && <span className="inline-flex items-center gap-0.5 text-xs text-muted-foreground" title={t("cronPage.stoppedWhenItRuns")}><Timer className="h-3 w-3" />{t("cronPage.minLimit", { n: Math.round(timeout / 6) / 10 })}</span>}
                        {lock && <span className="inline-flex items-center gap-0.5 text-xs text-muted-foreground" title={t("cronPage.skipsARunWhile")}><Lock className="h-3 w-3" />{t("cronPage.noOverlap")}</span>}
                      </div>
                      <p className="mt-1 truncate font-mono text-xs text-muted-foreground" title={command}>{command}</p>
                      <div className="mt-1 flex flex-wrap gap-x-4 gap-y-0.5 text-xs text-muted-foreground">
                        {next && <span className="inline-flex items-center gap-1"><Clock className="h-3 w-3" />{t("cronPage.next", { t: next.toLocaleString(uiLocale(), { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }) })}</span>}
                        {logged ? run ? run.running ? <span className="inline-flex items-center gap-1 text-primary"><Loader2 className="h-3 w-3 animate-spin" />{t("cronPage.runningSince", { t: timeText(run.started) })}</span> : run.exitCode === 0 ? <span className="inline-flex items-center gap-1 text-success"><CheckCircle2 className="h-3 w-3" />{t("cronPage.lastRunOk", { t: timeText(run.finished) })}</span> : <span className="inline-flex items-center gap-1 text-destructive"><XCircle className="h-3 w-3" />{run.exitCode === TIMEOUT_EXIT && timeout > 0 ? t("cronPage.lastRunHitThe", { t: timeText(run.finished) }) : t("cronPage.lastRunFailedExit", { c: run.exitCode ?? "?", t: timeText(run.finished) })}</span> : <span>{t("cronPage.noRunsYet")}</span> : <span>{t("cronPage.runLogOff")}</span>}
                      </div>
                    </div>
                    <div className="flex flex-wrap justify-end gap-1">
                      <Button size="sm" variant="ghost" onClick={() => edit(task)} disabled={!ready || state.busy}><Pencil className="h-4 w-4" />{t("cronPage.edit")}</Button>
                      <Button size="sm" variant="ghost" onClick={() => void runNow(task)} disabled={!ready || state.busy}>{busyTask === task.name ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{t("cronPage.run")}</Button>
                      <Button size="sm" variant="ghost" onClick={() => void showLog(task, logged)}><FileText className="h-4 w-4" />{t("cronPage.log")}</Button>
                      {!windows && <Button size="sm" variant="ghost" onClick={() => setCopying(task)} disabled={!ready} title={t("cronPage.writeThisTaskTo")} aria-label={t("cronPage.copyToOtherHosts")}><Copy className="h-4 w-4" /></Button>}
                      <Button size="sm" variant="ghost" onClick={() => void toggle(task)} disabled={!ready || state.busy}>{task.enabled ? t("cronPage.disable") : t("cronPage.enable")}</Button>
                      <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => void remove(task)} disabled={!ready || state.busy} aria-label={t("cronPage.delete")}><Trash2 className="h-4 w-4" /></Button>
                    </div>
                  </li>
                );
              })}
            </ul>
          ) : (
            <div className="grid place-items-center gap-2 py-10 text-center text-sm text-muted-foreground">
              <p>{t("cronPage.noTasksCreatedBy")}</p>
              <Button size="sm" variant="outline" onClick={() => setDraft(newDraft(scope, windows))} disabled={!ready}><Plus className="h-4 w-4" />{t("cronPage.createTheFirstTask")}</Button>
            </div>
          )}
          {external.length > 0 && (
            <div className="mt-5 space-y-2">
              <div>
                <p className="text-sm font-medium">{scope === "system" ? t("cronPage.jobsAlreadyOnThis", { n: external.length }) : t("cronPage.jobsAlreadyInThis", { n: external.length })}</p>
                <p className="text-xs text-muted-foreground">{scope === "system" ? t("cronPage.fromEtcCrontabAnd") : t("cronPage.notCreatedByThe")}</p>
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
                          {next && <span className="inline-flex items-center gap-1"><Clock className="h-3 w-3" />{t("cronPage.next", { t: next.toLocaleString(uiLocale(), { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }) })}</span>}
                        </div>
                        <p className="mt-1 break-all font-mono text-xs" title={entry.raw}>{entry.command}</p>
                      </div>
                      {scope === "user" && !windows && (entry.adoptable
                        ? <Button size="sm" variant="outline" onClick={() => void adopt(entry)} disabled={!ready || state.busy || busyTask !== ""}>{busyTask === entry.raw ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("cronPage.takeOver")}</Button>
                        : <span className="text-xs text-muted-foreground">{t("cronPage.scheduleFormatNotSupported")}</span>)}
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
            <DialogTitle>{viewer?.task.name} · {t("cronPage.runLog")}</DialogTitle>
            {viewer?.logged && !windows && (
              <TabBar className="mt-1">
                {(["log", "history"] as const).map((item) => <TabBarItem key={item} active={viewerTab === item} onClick={() => setViewerTab(item)}>{item === "log" ? t("cronPage.output") : t("cronPage.history")}</TabBarItem>)}
              </TabBar>
            )}
            <DialogDescription>{viewer?.logged ? t("cronPage.last300LinesEach") : t("cronPage.thisTaskDoesNot")}</DialogDescription>
          </DialogHeader>
          {viewerTab === "history" && viewer?.logged && !windows && hostId ? <CronHistory hostId={hostId} scope={scope} name={viewer.task.name} /> : viewer?.loading ? <LoadingState className="py-8" /> : (viewer?.logged || viewer?.text) ? <pre className="max-h-[28rem] min-h-32 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-3 font-mono text-xs leading-5">{viewer?.text || t("cronPage.noRunsYet2")}</pre> : null}
          {viewer?.logged && !viewer.loading && viewerTab === "log" && (
            <div className="flex justify-between">
              <Button variant="ghost" size="sm" onClick={async () => { if (!viewer) return; if (!await confirm(t("cronPage.clearTheRunLog", { n: viewer.task.name }), { title: t("cronPage.clearLog"), confirmLabel: t("cronPage.clear"), destructive: true })) return; try { await v8Api.call("POST", "/api/v8/cron/log/clear", { hostId, scope, name: viewer.task.name }); setViewer({ ...viewer, text: "" }); void loadRuns(); } catch (error) { toast(t("cronPage.clearFailed"), errorMessage(error, t)); } }}>{t("cronPage.clearLog")}</Button>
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
  const { t, tx } = useI18n();
  const plan = draft.plan;
  const setPlan = (patch: Partial<Plan>) => onChange({ ...draft, plan: { ...plan, ...patch } });
  const setField = (key: string, value: string) => onChange({ ...draft, fields: { ...draft.fields, [key]: value } });
  const expr = planToExpr(plan);
  const valid = Boolean(parseExpr(expr));
  const upcoming = useMemo(() => (valid ? nextRuns(expr, 3) : []), [expr, valid]);
  const built = templateCommand(draft.template, draft.fields, draft.name, windows);
  const inner = draft.template === "custom" ? draft.command.trim() : built.command;
  const finalCommand = draft.logged && !windows && NAME.test(draft.name) ? wrapCommand(draft.name, draft.scope, inner, guardOf(draft)) : inner;
  const timeoutValue = Number(draft.timeout || 0);
  const timeoutError = draft.logged && !windows && (!Number.isFinite(timeoutValue) || timeoutValue < 0 || timeoutValue > 1440) ? t("cronPage.theTimeLimitMust") : "";
  const fieldError = built.error ? ({ path: windows ? tx("请输入完整的 Windows 绝对路径（例如 C:\\Backups）", "Enter a full Windows path (e.g. C:\\Backups)") : t("cronPage.enterAFullPath"), keep: t("cronPage.keep13650Days"), pattern: t("cronPage.thePatternMayUse"), days: t("cronPage.daysMustBe1"), url: t("cronPage.enterAnHttpS"), service: t("cronPage.serviceNamesMayUse") } as Record<string, string>)[built.error] : "";
  const error = !NAME.test(draft.name) ? t("cronPage.namesMayUseLetters") : taken ? t("cronPage.aTaskWithThis") : !valid ? t("cronPage.theScheduleIsInvalid") : timeoutError || fieldError || (!inner ? t("cronPage.enterTheCommandTo") : /[\r\n]/.test(inner) ? t("cronPage.theCommandMustBe") : finalCommand.length > 1024 ? t("cronPage.theCommandIsToo") : "");
  const templates: [Template, [string, string], [string, string]][] = windows
    ? [
        ["custom", ["自定义命令", "Custom command"], ["执行 PowerShell 或 CMD 命令", "Any PowerShell or CMD command"]],
        ["backup", ["备份目录", "Back up a folder"], ["使用 Compress-Archive 打包成 .zip 并按天清理", "Zip archive and prune older files"]],
        ["cleanup", ["清理旧文件", "Clean old files"], ["按 PowerShell 清理超过天数的日志或缓存", "Remove files older than N days"]],
        ["url", ["访问网址", "Call a URL"], ["使用 Invoke-WebRequest 定时请求接口", "Invoke-WebRequest on schedule"]],
        ["restart", ["重启 Windows 服务", "Restart a service"], ["执行 Restart-Service 定时重启服务", "Restart-Service on schedule"]],
      ]
    : [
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
          <DialogTitle>{draft.existing ? t("cronPage.editTask") : t("cronPage.newTask2")}</DialogTitle>
          <DialogDescription>{t("cronPage.savedToTheHost")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4 text-sm">
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1.5"><span className="text-muted-foreground">{t("cronPage.name")}</span><Input autoFocus={!draft.existing} disabled={draft.existing} value={draft.name} onChange={(event) => onChange({ ...draft, name: event.target.value.trim() })} placeholder="backup-www" className={`w-auto ${cn(inputClass, "font-mono disabled:opacity-60")}`} /></label>
            {windows ? <label className="space-y-1.5"><span className="text-muted-foreground">{t("cronPage.runsAs")}</span><p className="flex h-9 items-center rounded-lg border bg-muted/30 px-2.5 text-muted-foreground">SYSTEM（cmd.exe）</p></label> : <label className="space-y-1.5"><span className="text-muted-foreground">{t("cronPage.runsAs")}</span>
              <Select disabled={draft.existing} value={draft.scope} onChange={(event) => { const scope = event.target.value as Scope; onChange({ ...draft, scope, fields: { ...draft.fields, dest: draft.fields.dest === "$HOME/backups" || draft.fields.dest === "/var/backups/server-panel" ? (scope === "system" ? "/var/backups/server-panel" : "$HOME/backups") : draft.fields.dest } }); }} className={`w-auto ${cn(inputClass, "disabled:opacity-60")}`}>
                <option value="user">{t("cronPage.accountCrontab")}</option>
                <option value="system">{t("cronPage.systemRootEtcCron")}</option>
              </Select>
            </label>}
          </div>

          <div className="space-y-2 rounded-xl border p-3">
            <div className="flex items-center justify-between gap-2"><p className="font-medium">{t("cronPage.schedule")}</p>{!windows && <AIFillButton kind="cron" value={planToExpr(plan)} onFill={(expr) => onChange({ ...draft, plan: exprToPlan(expr) })} />}</div>
            <div className="flex flex-wrap gap-1">
              {FREQS.map(([freq, [zh, en]]) => <PlainButton key={freq} type="button" onClick={() => setPlan(freq === "custom" ? { freq, expr } : { freq })} className={cn("rounded-md border px-2.5 py-1 text-xs", plan.freq === freq ? "border-primary bg-primary/10 font-medium" : "text-muted-foreground hover:bg-muted")}>{tx(zh, en)}</PlainButton>)}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {plan.freq === "minutes" && <>{t("cronPage.every")}<Input type="number" min={1} max={59} value={plan.every} onChange={(event) => setPlan({ every: Number(event.target.value) })} className={`w-auto ${cn(inputClass, "w-20")}`} />{t("cronPage.minutes")}</>}
              {plan.freq === "hourly" && <>{t("cronPage.every")}<Input type="number" min={1} max={23} value={plan.every} onChange={(event) => setPlan({ every: Number(event.target.value) })} className={`w-auto ${cn(inputClass, "w-20")}`} />{t("cronPage.hourSAtMinute")}<Input type="number" min={0} max={59} value={plan.minute} onChange={(event) => setPlan({ minute: Number(event.target.value) })} className={`w-auto ${cn(inputClass, "w-20")}`} />{t("cronPage.text")}</>}
              {plan.freq === "monthly" && <>{t("cronPage.day")}<Input type="number" min={1} max={31} value={plan.monthDay} onChange={(event) => setPlan({ monthDay: Number(event.target.value) })} className={`w-auto ${cn(inputClass, "w-20")}`} />{t("cronPage.ofTheMonth")}</>}
              {plan.freq === "weekly" && <div className="flex flex-wrap gap-1">{[1, 2, 3, 4, 5, 6, 0].map((day) => { const on = plan.weekdays.includes(day); return <PlainButton key={day} type="button" onClick={() => setPlan({ weekdays: on ? plan.weekdays.filter((item) => item !== day) : [...plan.weekdays, day] })} className={cn("rounded-md border px-2 py-1 text-xs", on ? "border-primary bg-primary/10" : "text-muted-foreground")}>{weekdayName(day, tx)}</PlainButton>; })}</div>}
              {(plan.freq === "daily" || plan.freq === "weekly" || plan.freq === "monthly") && <Input type="time" value={`${String(plan.hour).padStart(2, "0")}:${String(plan.minute).padStart(2, "0")}`} onChange={(event) => { const [hour, minute] = event.target.value.split(":").map(Number); setPlan({ hour: hour || 0, minute: minute || 0 }); }} className={`w-auto ${cn(inputClass, "w-32")}`} />}
              {plan.freq === "custom" && <Input value={plan.expr} onChange={(event) => setPlan({ expr: event.target.value })} placeholder="*/10 * * * *" className={`w-auto ${cn(inputClass, "w-56 font-mono")}`} />}
            </div>
            <p className="text-xs text-muted-foreground">
              <span className="font-mono">{expr}</span> · {describeExpr(expr, tx)}
              {upcoming.length > 0 && <> · {t("cronPage.next2")}{upcoming.map((at) => at.toLocaleString(uiLocale(), { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" })).join("，")}</>}
              {plan.freq === "custom" && <span className="block">{t("cronPage.formatMinuteHourDay")}</span>}
            </p>
          </div>

          <div className="space-y-2 rounded-xl border p-3">
            <p className="font-medium">{t("cronPage.whatToDo")}</p>
            {!draft.existing && !windows && (
              <div className="grid gap-2 sm:grid-cols-5">
                {templates.map(([key, [zh, en], [hintZh, hintEn]]) => <PlainButton key={key} type="button" onClick={() => onChange({ ...draft, template: key, scope: key === "restart" ? "system" : draft.scope })} className={cn("rounded-lg border p-2 text-left text-xs", draft.template === key ? "border-primary bg-primary/5" : "hover:bg-muted/50")}><p className="font-medium">{tx(zh, en)}</p><p className="mt-0.5 text-muted-foreground">{tx(hintZh, hintEn)}</p></PlainButton>)}
              </div>
            )}
            {draft.template === "custom" && <Textarea value={draft.command} onChange={(event) => onChange({ ...draft, command: event.target.value })} rows={3} spellCheck={false} placeholder="/usr/local/bin/sync.sh && echo done" className="w-full rounded-lg border bg-background p-2 font-mono text-xs" />}
            {draft.template === "backup" && <div className="grid gap-2 sm:grid-cols-3"><label className="space-y-1 sm:col-span-1"><span className="text-xs text-muted-foreground">{t("cronPage.folder")}</span><Input value={draft.fields.source} onChange={(event) => setField("source", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label><label className="space-y-1"><span className="text-xs text-muted-foreground">{t("cronPage.saveTo")}</span><Input value={draft.fields.dest} onChange={(event) => setField("dest", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label><label className="space-y-1"><span className="text-xs text-muted-foreground">{t("cronPage.keepDays")}</span><Input type="number" min={1} value={draft.fields.keep} onChange={(event) => setField("keep", event.target.value)} className={`w-auto ${inputClass}`} /></label></div>}
            {draft.template === "cleanup" && <div className="grid gap-2 sm:grid-cols-3"><label className="space-y-1"><span className="text-xs text-muted-foreground">{t("cronPage.folder2")}</span><Input value={draft.fields.dir} onChange={(event) => setField("dir", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label><label className="space-y-1"><span className="text-xs text-muted-foreground">{t("cronPage.pattern")}</span><Input value={draft.fields.pattern} onChange={(event) => setField("pattern", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label><label className="space-y-1"><span className="text-xs text-muted-foreground">{t("cronPage.olderThanDays")}</span><Input type="number" min={1} value={draft.fields.days} onChange={(event) => setField("days", event.target.value)} className={`w-auto ${inputClass}`} /></label></div>}
            {draft.template === "url" && <label className="block space-y-1"><span className="text-xs text-muted-foreground">{t("cronPage.urlNon2xx3xx")}</span><Input value={draft.fields.url} onChange={(event) => setField("url", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label>}
            {draft.template === "restart" && <label className="block space-y-1"><span className="text-xs text-muted-foreground">{t("cronPage.service")}</span><Input value={draft.fields.service} onChange={(event) => setField("service", event.target.value)} className={`w-auto ${cn(inputClass, "font-mono")}`} /></label>}
            {draft.template !== "custom" && built.command && <p className="break-all rounded-md bg-muted/40 p-2 font-mono text-xs text-muted-foreground">{built.command}</p>}
            {windows ? <p className="pt-1 text-xs text-muted-foreground">{t("cronPage.commandsRunWithCmd")}</p> : null}
            <label className={cn("flex items-start gap-2 pt-1", windows && "hidden")}><Checkbox className="mt-0.5" checked={draft.logged} onChange={(event) => onChange({ ...draft, logged: event.target.checked })} /><span>{t("cronPage.keepARunLog")}<span className="block text-xs text-muted-foreground">{draft.scope === "system" ? t("cronPage.keptInVarLog") : t("cronPage.keptInServerPanel")}</span></span></label>
            {!windows && (
              <div className={cn("grid gap-3 rounded-lg bg-muted/30 p-2 sm:grid-cols-2", !draft.logged && "opacity-60")}>
                <label className="space-y-1"><span className="text-xs text-muted-foreground">{t("cronPage.timeLimitMinutesEmpty")}</span><Input type="number" min={0} max={1440} step="any" disabled={!draft.logged} value={draft.timeout} onChange={(event) => onChange({ ...draft, timeout: event.target.value })} placeholder="30" className={`w-auto ${inputClass}`} /></label>
                <label className="flex items-start gap-2 pt-5"><Checkbox className="mt-0.5" disabled={!draft.logged} checked={draft.lock} onChange={(event) => onChange({ ...draft, lock: event.target.checked })} /><span>{t("cronPage.noOverlap")}<span className="block text-xs text-muted-foreground">{t("cronPage.skipARunWhile")}</span></span></label>
                {!draft.logged && <p className="text-xs text-muted-foreground sm:col-span-2">{t("cronPage.theTimeLimitAnd")}</p>}
              </div>
            )}
          </div>

          {error && (draft.name || draft.existing) && <p className="text-xs text-destructive">{error}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={onClose} disabled={saving}>{t("cronPage.cancel")}</Button>
            <Button onClick={onSave} disabled={saving || Boolean(error)}>{saving && <Loader2 className="h-4 w-4 animate-spin" />}{draft.existing ? t("cronPage.save") : t("cronPage.create")}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
