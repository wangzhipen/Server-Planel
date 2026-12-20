import { useEffect, useMemo, useRef, useState } from "react";
import { CheckCircle2, ChevronDown, ChevronRight, Copy, Download, ExternalLink, Loader2, Search, Terminal, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { AppAvatar } from "@/pages/market-avatar";
import type { TaskRow } from "@/pages/market-types";
import { PlainButton } from "@/components/ui/plain-button";
import { NextSteps } from "@/pages/market-next-steps";
import "@/i18n/pages/market-task-view";
import "@/i18n/pages/market-enhancements";

const STAGES = ["preflight", "resolving_dependencies", "downloading", "verifying_artifact", "installing", "configuring", "starting", "health_check", "verifying_runtime"] as const;

/** Result keys emitted by install scripts, in display order. */
export function parseResults(logs: TaskRow[]): Array<{ key: string; value: string }> {
  for (let index = logs.length - 1; index >= 0; index--) {
    if (logs[index].stream !== "result") continue;
    try {
      const parsed = JSON.parse(String(logs[index].message));
      if (Array.isArray(parsed)) return parsed.filter((item) => item && typeof item.key === "string").map((item) => ({ key: item.key, value: String(item.value ?? "") }));
    } catch { /* not a result payload */ }
  }
  return [];
}

const resultLabels: Record<string, [string, string]> = {
  version: ["版本", "Version"], dir: ["安装目录", "Install path"], bin: ["可执行文件", "Binary"], data: ["数据目录", "Data"], service: ["服务", "Service"], status: ["服务状态", "Status"], port: ["端口", "Port"], url: ["访问地址", "URL"], config: ["配置文件", "Config"], logs: ["日志", "Logs"], secret: ["凭据文件", "Credentials"], connect: ["连接方式", "Connect"], env: ["环境变量", "Environment"], package: ["软件包", "Package"], packages: ["软件包", "Packages"], checksum: ["SHA 校验和", "Checksum"], verified: ["发布方校验", "Publisher verified"], source: ["下载源", "Source"], removed: ["已卸载", "Removed"], note: ["说明", "Note"], compose: ["Compose 文件", "Compose file"], site: ["网站目录", "Site root"], webapps: ["部署目录（webapps）", "Deploy dir (webapps)"], app: ["示例应用", "Sample app"], components: ["组件", "Components"],
};

const UNINSTALL_STAGES = ["preflight", "installing", "verifying_runtime"] as const;

// What each step does, in the words a user reads while it runs.
const STEP_TEXT: Record<string, { title: [string, string]; detail: [string, string] }> = {
  preflight: { title: ["检查系统环境", "Check the system"], detail: ["确认操作系统、glibc、内存和磁盘空间满足要求", "Confirm the OS, glibc, memory and disk space meet the requirements"] },
  resolving_dependencies: { title: ["准备依赖", "Prepare dependencies"], detail: ["安装编译或运行所需的系统软件包", "Install the system packages needed to build or run it"] },
  downloading: { title: ["下载软件", "Download"], detail: ["从官方源或国内镜像下载安装包，中断后自动续传", "Download from the official source or a mirror, resuming after interruptions"] },
  verifying_artifact: { title: ["校验文件", "Verify the download"], detail: ["核对 SHA-256 校验和或发布方签名，防止文件损坏或被篡改", "Check the SHA-256 checksum or publisher signature"] },
  installing: { title: ["安装文件", "Install files"], detail: ["解压到独立安装目录并创建命令链接，不影响系统自带版本", "Unpack into its own directory and link its commands, leaving system copies alone"] },
  configuring: { title: ["写入配置", "Configure"], detail: ["生成配置文件、数据目录和专用运行用户", "Create the config file, data directory and service user"] },
  starting: { title: ["启动服务", "Start the service"], detail: ["注册 systemd 服务并设为开机自启", "Register the systemd service and enable it at boot"] },
  health_check: { title: ["健康检查", "Health check"], detail: ["等待端口开始监听，确认服务能正常响应", "Wait for the port to listen and the service to respond"] },
  verifying_runtime: { title: ["核验版本", "Confirm the version"], detail: ["运行程序确认实际版本，并记录安装信息", "Run the program to confirm its version and record the install"] },
};
const UNINSTALL_STEP_TEXT: Record<string, { title: [string, string]; detail: [string, string] }> = {
  preflight: { title: ["检查安装记录", "Check the install record"], detail: ["确认该版本是通过软件市场安装的", "Confirm this version was installed from the market"] },
  installing: { title: ["停止并移除", "Stop and remove"], detail: ["停止服务、删除服务文件和安装目录，或通过包管理器卸载软件包", "Stop its services and delete them and the install directory, or remove the package"] },
  verifying_runtime: { title: ["完成清理", "Finish cleanup"], detail: ["删除安装记录并确认已卸载", "Delete the install record and confirm the removal"] },
};

type StepState = "done" | "current" | "failed" | "skipped" | "pending";
export type TaskStep = { id: string; state: StepState; lines: TaskRow[] };

// groupTaskSteps assigns each output line to the step it ran in (the runner
// logs a "stage" entry whenever the host script enters a step). Tasks from
// before those entries existed fall back to the task's current phase.
export function groupTaskSteps(logs: TaskRow[], operation: string, status: string, phase: string): { steps: TaskStep[]; intro: TaskRow[] } {
  const order: readonly string[] = operation === "uninstall" ? UNINSTALL_STAGES : STAGES;
  const lines: Record<string, TaskRow[]> = {};
  const intro: TaskRow[] = [];
  const seen = new Set<string>();
  let current = "";
  for (const entry of logs) {
    if (entry.stream === "stage") {
      current = String(entry.message || "");
      seen.add(current);
      continue;
    }
    if (entry.stream === "result" || entry.stream === "progress" || !String(entry.message || "").trim()) continue;
    if (current) (lines[current] ||= []).push(entry);
    else intro.push(entry);
  }
  const marked = seen.size > 0;
  const active = !status || status === "pending" || status === "running";
  const last = marked ? [...order].reverse().find((id) => seen.has(id)) || "" : phase;
  const lastIndex = order.indexOf(last);
  const steps = order.map((id, index): TaskStep => {
    let state: StepState = "pending";
    // A finished step that printed nothing did no work for this app (for
    // example "start the service" for a command-line package).
    const idle = marked && !(lines[id] || []).length && id !== "preflight" && id !== "verifying_runtime";
    if (status === "success") state = !marked || (seen.has(id) && !idle) ? "done" : "skipped";
    else if (index < lastIndex) state = !marked || seen.has(id) ? "done" : "skipped";
    else if (index === lastIndex) state = active ? "current" : status === "failed" || status === "cancelled" ? "failed" : "done";
    return { id, state, lines: lines[id] || [] };
  });
  return { steps, intro };
}

/** "nginx.url" → "nginx · 访问地址": stacks prefix their components' results. */
function resultLabel(key: string, en: boolean) {
  const [owner, own] = key.includes(".") ? key.split(".", 2) : ["", key];
  const label = resultLabels[own] ? (en ? resultLabels[own][1] : resultLabels[own][0]) : own;
  return owner ? `${owner} · ${label}` : label;
}

// The runner's two opening lines are the panel's words, not the host's output.
function runnerLine(text: string, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  const started = /^host job started \((.+)\)$/.exec(text);
  if (started) return tx("已在主机上启动任务（{how}）", "Job started on the host ({how})", { how: started[1] });
  const target = /^(install|uninstall|upgrade|repair) (.+) → (.+)$/.exec(text);
  if (!target) return text;
  const verb = target[1] === "uninstall" ? tx("卸载", "Uninstall") : target[1] === "upgrade" ? tx("升级", "Upgrade") : target[1] === "repair" ? tx("修复", "Repair") : tx("安装", "Install");
  return `${verb} ${target[2]} → ${target[3]}`;
}

function LogLine({ entry }: { entry: TaskRow }) {
  const { tx } = useI18n();
  const raw = String(entry.message || "").replace(/^==> /, "").replace(/^ {4}/, "");
  const text = entry.stream === "system" ? runnerLine(raw, tx) : raw;
  return <span className={cn("block whitespace-pre-wrap break-all", entry.stream === "stderr" && "text-destructive", entry.stream === "warning" && "text-amber-700 dark:text-amber-400", entry.stream === "system" && "text-muted-foreground")}>{text}</span>;
}

function StepIcon({ state }: { state: StepState }) {
  if (state === "done") return <CheckCircle2 className="h-5 w-5 text-success" />;
  if (state === "current") return <Loader2 className="h-5 w-5 animate-spin text-primary" />;
  if (state === "failed") return <XCircle className="h-5 w-5 text-destructive" />;
  return <span className={cn("m-0.5 block h-4 w-4 rounded-full border-2", state === "skipped" ? "border-dashed border-muted-foreground/40" : "border-muted-foreground/30")} />;
}

function TaskSteps({ steps, intro, operation }: { steps: TaskStep[]; intro: TaskRow[]; operation: string }) {
  const { t, language } = useI18n();
  const en = language === "en-US";
  const [open, setOpen] = useState<Record<string, boolean>>({});
  const text = operation === "uninstall" ? UNINSTALL_STEP_TEXT : STEP_TEXT;
  return (
    <div className="space-y-3">
      {intro.length > 0 && <div className="text-xs text-muted-foreground">{intro.map((entry, index) => <LogLine key={index} entry={entry} />)}</div>}
      <ol>
        {steps.map((step, index) => {
          const { title, detail } = text[step.id] || { title: [step.id, step.id], detail: ["", ""] };
          const expanded = open[step.id] ?? (step.state === "current" || step.state === "failed");
          const quiet = step.state === "pending" || step.state === "skipped";
          return (
            <li key={step.id} className="flex gap-3">
              <div className="flex flex-col items-center">
                <StepIcon state={step.state} />
                {index < steps.length - 1 && <span className={cn("my-1 w-px flex-1", step.state === "done" ? "bg-success/40" : "bg-border")} />}
              </div>
              <div className="min-w-0 flex-1 pb-4">
                <PlainButton type="button" disabled={!step.lines.length} onClick={() => setOpen((value) => ({ ...value, [step.id]: !expanded }))} className="flex w-full items-start justify-between gap-3 text-left disabled:cursor-default">
                  <span className="min-w-0">
                    <span className={cn("block text-sm font-medium", quiet && "text-muted-foreground")}>{en ? title[1] : title[0]}{step.state === "skipped" && <span className="ml-2 text-xs font-normal">{t("marketTaskView.notNeeded")}</span>}</span>
                    <span className="block text-xs text-muted-foreground">{en ? detail[1] : detail[0]}</span>
                  </span>
                  {step.lines.length > 0 && <span className="shrink-0 pt-0.5 text-xs text-muted-foreground">{expanded ? t("marketTaskView.hide") : t("marketTaskView.lines", { count: step.lines.length })}</span>}
                </PlainButton>
                {expanded && step.lines.length > 0 && (
                  <div ref={(node) => { if (node && step.state === "current") node.scrollTop = node.scrollHeight; }} className="mt-2 max-h-56 overflow-auto rounded-md border bg-muted/40 p-2 font-mono text-xs leading-5">
                    {step.lines.map((entry, line) => <LogLine key={line} entry={entry} />)}
                  </div>
                )}
              </div>
            </li>
          );
        })}
      </ol>
    </div>
  );
}

function formatElapsed(seconds: number) {
  const s = Math.max(0, Math.floor(seconds));
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return `${String(m).padStart(2, "0")}:${String(rem).padStart(2, "0")}`;
}

export function MarketTaskView({ taskId, onDone, compact }: { taskId: string; onDone?: () => void; compact?: boolean }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [logs, setLogs] = useState<TaskRow[]>([]);
  const cursor = useRef(0);
  const consoleRef = useRef<HTMLDivElement>(null);
  const [showConsole, setShowConsole] = useState(true);
  const [showSteps, setShowSteps] = useState(!compact);
  const [autoScroll, setAutoScroll] = useState(true);
  const [logFilter, setLogFilter] = useState("");
  const [nowMs, setNowMs] = useState(() => Date.now());
  const task = useV8Query(`market-task:${taskId}`, (signal) => v8Api.getSoftwareTask(taskId, { signal }), [taskId]);
  const value = (task.data?.task || {}) as TaskRow;
  const active = value.status === "pending" || value.status === "running" || !value.status;
  const finished = useRef(false);
  const activeRef = useRef(active);
  activeRef.current = active;

  useEffect(() => {
    cursor.current = 0;
    setLogs([]);
    finished.current = false;
  }, [taskId]);

  useEffect(() => {
    let stop = false;
    let timer: number | undefined;
    async function pull() {
      try {
        for (let page = 0; page < 6; page++) {
          const response = await v8Api.getSoftwareTaskLogs(taskId, { query: { after: cursor.current, limit: 500 } });
          const entries = (response.logs || []) as TaskRow[];
          if (!entries.length) break;
          cursor.current = Math.max(cursor.current, ...entries.map((entry) => Number(entry.sequence || 0)));
          if (!stop) setLogs((current) => [...current, ...entries].slice(-4000));
          if (entries.length < 500) break;
        }
      } catch { /* next tick retries */ }
    }
    async function tick() {
      await pull();
      if (stop) return;
      if (activeRef.current) {
        task.reload();
        timer = window.setTimeout(() => void tick(), 1000);
      }
    }
    void tick();
    return () => {
      stop = true;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [taskId]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (!active) return;
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [active]);

  useEffect(() => {
    if (!active && value.status && !finished.current) {
      finished.current = true;
      onDone?.();
    }
  }, [active, value.status, onDone]);

  const consoleLines = useMemo(() => {
    const raw = logs.filter((entry) => entry.stream !== "result" && entry.stream !== "progress");
    const q = logFilter.trim().toLowerCase();
    if (!q) return raw;
    return raw.filter((entry) => String(entry.message || "").toLowerCase().includes(q));
  }, [logs, logFilter]);

  useEffect(() => {
    const node = consoleRef.current;
    if (node && autoScroll && showConsole) {
      node.scrollTop = node.scrollHeight;
    }
  }, [consoleLines.length, autoScroll, showConsole]);

  function handleConsoleScroll() {
    const node = consoleRef.current;
    if (!node) return;
    const atBottom = node.scrollHeight - node.scrollTop - node.clientHeight < 48;
    if (atBottom !== autoScroll) setAutoScroll(atBottom);
  }

  function plainLogText() {
    return consoleLines
      .map((entry) => {
        if (entry.stream === "stage") return `===== STAGE: ${String(entry.message || "")} =====`;
        return String(entry.message || "");
      })
      .join("\n");
  }

  async function copyLogs() {
    try {
      await navigator.clipboard.writeText(plainLogText());
      toast(t("marketExt.liveCopied"));
    } catch { /* clipboard unavailable */ }
  }

  function downloadLogs() {
    const blob = new Blob([plainLogText()], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `${String(value.softwareId || "install").replace(/[^a-zA-Z0-9._-]/g, "_")}-${taskId.slice(0, 8)}.log`;
    link.click();
    URL.revokeObjectURL(url);
  }

  const startedAtMs = value.startedAt ? Date.parse(String(value.startedAt)) : value.createdAt ? Date.parse(String(value.createdAt)) : 0;
  const finishedAtMs = value.finishedAt ? Date.parse(String(value.finishedAt)) : 0;
  const elapsedSec = startedAtMs ? ((finishedAtMs && !active ? finishedAtMs : nowMs) - startedAtMs) / 1000 : 0;

  const results = parseResults(logs);
  const progress = value.status === "success" ? 100 : Number(value.progress || 0);
  const { steps, intro } = groupTaskSteps(logs, String(value.operation || "install"), String(value.status || ""), String(value.phase || ""));
  const en = language === "en-US";
  const visibleResults = results.filter((item) => !["noteEn", "note"].includes(item.key));
  const note = results.find((item) => item.key === (en ? "noteEn" : "note"))?.value;
  const mainUrl = results.find((item) => item.key === "url")?.value;
  return (
    <Card className="overflow-hidden">
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <AppAvatar id={String(value.softwareId || "").slice(7)} name={String(value.softwareId || "").slice(7) || "?"} small />
          <p className="font-medium">{String(value.softwareId || "").slice(7)} {String(value.version || "")}</p>
          <Badge variant={value.status === "success" ? "success" : value.status === "failed" ? "danger" : "default"}>
            {value.status === "success" ? t("marketTaskView.done") : value.status === "failed" ? t("marketTaskView.failed") : value.status === "cancelled" ? t("marketTaskView.cancelled") : t("marketTaskView.running")}
          </Badge>
          {active && (
            <span className="inline-flex items-center gap-1.5 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-2 py-0.5 text-micro font-medium text-emerald-600 dark:text-emerald-400">
              <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-500" />
              {t("marketExt.liveStreaming")}
            </span>
          )}
          <span className="text-xs text-muted-foreground">{String(value.hostName || "")}</span>
          {startedAtMs > 0 && (
            <span className="font-mono text-xs text-muted-foreground">{t("marketExt.liveElapsed", { time: formatElapsed(elapsedSec) })}</span>
          )}
          {active && Boolean(value.status) && (
            <Button size="sm" variant="outline" className="ml-auto" onClick={() => void v8Api.cancelSoftwareTask(taskId).then(() => task.reload())}>
              {t("marketTaskView.cancel")}
            </Button>
          )}
        </div>
        <div className="h-1.5 overflow-hidden rounded-full bg-muted">
          <div className={cn("h-full transition-all duration-500", value.status === "failed" ? "bg-destructive" : "bg-primary")} style={{ width: `${Math.max(3, progress)}%` }} />
        </div>

        <div className="rounded-lg border border-border/80 bg-zinc-950 text-zinc-100">
          <div className="flex flex-wrap items-center gap-2 border-b border-zinc-800 px-3 py-2">
            <PlainButton
              type="button"
              onClick={() => setShowConsole((prev) => !prev)}
              className="flex items-center gap-1.5 text-xs font-medium text-zinc-100 hover:text-white"
            >
              {showConsole ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
              <Terminal className="h-3.5 w-3.5 text-emerald-400" />
              <span>{t("marketExt.liveConsoleTitle")}</span>
              <span className="font-mono text-micro text-zinc-400">({t("marketExt.liveLinesCount", { n: consoleLines.length })})</span>
            </PlainButton>
            <div className="ml-auto flex flex-wrap items-center gap-2">
              {showConsole && (
                <>
                  <div className="relative w-40 sm:w-48">
                    <Search className="pointer-events-none absolute left-2 top-1/2 h-3 w-3 -translate-y-1/2 text-zinc-400" />
                    <Input
                      value={logFilter}
                      onChange={(e) => setLogFilter(e.target.value)}
                      placeholder={t("marketExt.liveFilterPlaceholder")}
                      aria-label={t("marketExt.liveFilterPlaceholder")}
                      className="h-7 rounded border-zinc-700 bg-zinc-900 pl-7 pr-2 text-xs text-zinc-100 placeholder:text-zinc-500"
                    />
                  </div>
                  <label className="flex items-center gap-1.5 text-micro text-zinc-300">
                    <Checkbox checked={autoScroll} onChange={(e) => setAutoScroll(e.target.checked)} />
                    {t("marketExt.liveAutoScroll")}
                  </label>
                </>
              )}
              <Button size="sm" variant="ghost" className="h-7 px-2 text-xs text-zinc-300 hover:bg-zinc-800 hover:text-white" onClick={() => void copyLogs()} disabled={!consoleLines.length}>
                <Copy className="h-3.5 w-3.5" />
                {t("marketExt.liveCopy")}
              </Button>
              <Button size="sm" variant="ghost" className="h-7 px-2 text-xs text-zinc-300 hover:bg-zinc-800 hover:text-white" onClick={downloadLogs} disabled={!consoleLines.length}>
                <Download className="h-3.5 w-3.5" />
                {t("marketExt.liveDownload")}
              </Button>
            </div>
          </div>
          {showConsole && (
            <div
              ref={consoleRef}
              onScroll={handleConsoleScroll}
              tabIndex={0}
              aria-label={t("marketTaskView.fullOutput")}
              className="max-h-[360px] min-h-[160px] overflow-auto p-3 font-mono text-xs leading-5"
            >
              {consoleLines.length === 0 ? (
                <p className="flex items-center gap-2 text-zinc-400">
                  {active && <Loader2 className="h-3.5 w-3.5 animate-spin text-emerald-400" />}
                  {t("marketExt.liveWaitingOutput")}
                </p>
              ) : (
                consoleLines.map((entry, index) => {
                  if (entry.stream === "stage") {
                    const stageKey = String(entry.message || "");
                    const stepMeta = (value.operation === "uninstall" ? UNINSTALL_STEP_TEXT : STEP_TEXT)[stageKey];
                    const stageTitle = stepMeta ? (en ? stepMeta.title[1] : stepMeta.title[0]) : stageKey;
                    return (
                      <div key={index} className="my-1.5 flex items-center gap-2 text-sky-400">
                        <span className="h-px flex-1 bg-sky-500/30" />
                        <span className="text-micro font-semibold uppercase tracking-wide">{stageTitle}</span>
                        <span className="h-px flex-1 bg-sky-500/30" />
                      </div>
                    );
                  }
                  return (
                    <div key={index} className="flex gap-2.5">
                      <span className="w-8 shrink-0 select-none text-right text-micro text-zinc-600">{index + 1}</span>
                      <div className="min-w-0 flex-1">
                        <LogLine entry={entry} />
                      </div>
                    </div>
                  );
                })
              )}
            </div>
          )}
        </div>

        <div>
          <PlainButton type="button" className="mb-2 flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground" onClick={() => setShowSteps((prev) => !prev)}>
            {showSteps ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
            {showSteps ? t("marketExt.liveHideSteps") : t("marketExt.liveShowSteps")}
          </PlainButton>
          {showSteps && <TaskSteps steps={steps} intro={intro} operation={String(value.operation || "install")} />}
        </div>

        {(value.status === "failed" || value.status === "cancelled") && (
          <p role="alert" className="break-words rounded-md border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">
            {String(value.errorMessage || value.message || "")}
          </p>
        )}
        {visibleResults.length > 0 && (
          <div className="rounded-lg border border-success/30 bg-success/5 p-3">
            <p className="mb-2 flex items-center gap-2 text-sm font-medium text-success">
              <CheckCircle2 className="h-4 w-4" />
              {value.operation === "uninstall" ? t("marketTaskView.uninstallResult") : t("marketTaskView.installResult")}
            </p>
            <dl className="grid gap-x-6 gap-y-1.5 text-xs sm:grid-cols-2">
              {visibleResults.map((item) => (
                <div key={item.key} className="min-w-0">
                  <dt className="text-muted-foreground">{resultLabel(item.key, en)}</dt>
                  <dd className="break-all font-mono">
                    {(item.key === "url" || item.key.endsWith(".url")) && /^https?:\/\//i.test(item.value.trim()) ? (
                      <a className="text-primary underline" href={item.value.trim()} target="_blank" rel="noreferrer noopener">
                        {item.value}
                      </a>
                    ) : item.key === "checksum" ? (
                      item.value.slice(0, 24) + "…"
                    ) : (
                      item.value
                    )}
                  </dd>
                </div>
              ))}
            </dl>
            {note && <p className="mt-2 text-xs text-muted-foreground">{note}</p>}
            {value.status === "success" && mainUrl && /^https?:\/\//i.test(mainUrl.trim()) && (
              <a
                href={mainUrl.trim()}
                target="_blank"
                rel="noreferrer noopener"
                className="mt-3 inline-flex h-8 items-center gap-1.5 rounded-md bg-primary px-3 text-sm font-medium text-primary-foreground hover:bg-primary/90"
              >
                <ExternalLink className="h-3.5 w-3.5" />
                {t("marketTaskView.openTheApp")}
              </a>
            )}
            {value.status === "success" && value.operation !== "uninstall" && (
              <div className="mt-3">
                <NextSteps app={String(value.softwareId || "").slice(7)} results={visibleResults.filter((item) => item.key !== "url")} hostId={String(value.hostId || "")} />
              </div>
            )}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
