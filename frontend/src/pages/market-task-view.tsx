import { useEffect, useRef, useState } from "react";
import { CheckCircle2, ExternalLink, Loader2, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { AppAvatar } from "@/pages/market-avatar";
import type { TaskRow } from "@/pages/market-types";
import { PlainButton } from "@/components/ui/plain-button";
import { NextSteps } from "@/pages/market-next-steps";
import "@/i18n/pages/market-task-view";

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

export function MarketTaskView({ taskId, onDone }: { taskId: string; onDone?: () => void }) {
  const { t, language } = useI18n();
  const [logs, setLogs] = useState<TaskRow[]>([]);
  const cursor = useRef(0);
  const consoleRef = useRef<HTMLDivElement>(null);
  const [showAll, setShowAll] = useState(false);
  const task = useV8Query(`market-task:${taskId}`, (signal) => v8Api.getSoftwareTask(taskId, { signal }), [taskId]);
  const value = (task.data?.task || {}) as TaskRow;
  const active = value.status === "pending" || value.status === "running" || !value.status;
  const finished = useRef(false);
  useEffect(() => {
    let stop = false;
    async function pull() {
      try {
        for (let page = 0; page < 6; page++) {
          const response = await v8Api.getSoftwareTaskLogs(taskId, { query: { after: cursor.current, limit: 500 } });
          const entries = (response.logs || []) as TaskRow[];
          if (!entries.length) break;
          cursor.current = Math.max(cursor.current, ...entries.map((entry) => Number(entry.sequence || 0)));
          if (!stop) setLogs((current) => [...current, ...entries].slice(-3000));
          if (entries.length < 500) break;
        }
      } catch { /* next tick retries */ }
    }
    void pull();
    const timer = window.setInterval(() => { void pull(); task.reload(); }, 2000);
    return () => { stop = true; window.clearInterval(timer); };
  }, [taskId]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!active && value.status && !finished.current) { finished.current = true; onDone?.(); }
  }, [active, value.status, onDone]);
  useEffect(() => {
    const node = consoleRef.current;
    if (node && node.scrollHeight - node.scrollTop - node.clientHeight < 120) node.scrollTop = node.scrollHeight;
  }, [logs.length, showAll]);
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
          <Badge variant={value.status === "success" ? "success" : value.status === "failed" ? "danger" : "default"}>{value.status === "success" ? t("marketTaskView.done") : value.status === "failed" ? t("marketTaskView.failed") : value.status === "cancelled" ? t("marketTaskView.cancelled") : t("marketTaskView.running")}</Badge>
          <span className="text-xs text-muted-foreground">{String(value.hostName || "")}</span>
          {active && Boolean(value.status) && <Button size="sm" variant="outline" className="ml-auto" onClick={() => void v8Api.cancelSoftwareTask(taskId).then(() => task.reload())}>{t("marketTaskView.cancel")}</Button>}
        </div>
        <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className={cn("h-full transition-all duration-500", value.status === "failed" ? "bg-destructive" : "bg-primary")} style={{ width: `${Math.max(3, progress)}%` }} /></div>
        <TaskSteps steps={steps} intro={intro} operation={String(value.operation || "install")} />
        {(value.status === "failed" || value.status === "cancelled") && <p role="alert" className="break-words rounded-md border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{String(value.errorMessage || value.message || "")}</p>}
        {visibleResults.length > 0 && <div className="rounded-lg border border-success/30 bg-success/5 p-3">
          <p className="mb-2 flex items-center gap-2 text-sm font-medium text-success"><CheckCircle2 className="h-4 w-4" />{value.operation === "uninstall" ? t("marketTaskView.uninstallResult") : t("marketTaskView.installResult")}</p>
          <dl className="grid gap-x-6 gap-y-1.5 text-xs sm:grid-cols-2">
            {visibleResults.map((item) => <div key={item.key} className="min-w-0"><dt className="text-muted-foreground">{resultLabel(item.key, en)}</dt>
              <dd className="break-all font-mono">{(item.key === "url" || item.key.endsWith(".url")) && /^https?:\/\//i.test(item.value.trim()) ? <a className="text-primary underline" href={item.value.trim()} target="_blank" rel="noreferrer noopener">{item.value}</a> : item.key === "checksum" ? item.value.slice(0, 24) + "…" : item.value}</dd></div>)}
          </dl>
          {note && <p className="mt-2 text-xs text-muted-foreground">{note}</p>}
          {value.status === "success" && mainUrl && /^https?:\/\//i.test(mainUrl.trim()) && <a href={mainUrl.trim()} target="_blank" rel="noreferrer noopener" className="mt-3 inline-flex h-8 items-center gap-1.5 rounded-md bg-primary px-3 text-sm font-medium text-primary-foreground hover:bg-primary/90"><ExternalLink className="h-3.5 w-3.5" />{t("marketTaskView.openTheApp")}</a>}
          {value.status === "success" && value.operation !== "uninstall" && <div className="mt-3"><NextSteps app={String(value.softwareId || "").slice(7)} results={visibleResults.filter((item) => item.key !== "url")} hostId={String(value.hostId || "")} /></div>}
        </div>}
        <div>
          <PlainButton type="button" className="text-xs text-muted-foreground underline-offset-2 hover:underline" onClick={() => setShowAll((value) => !value)}>{showAll ? t("marketTaskView.hideFullOutput") : t("marketTaskView.showFullOutput")}</PlainButton>
          {showAll && <div ref={consoleRef} tabIndex={0} aria-label={t("marketTaskView.fullOutput")} className="mt-2 max-h-[420px] overflow-auto rounded-lg border bg-muted/40 p-3 font-mono text-xs leading-5">
            {logs.filter((entry) => entry.stream !== "result" && entry.stream !== "progress" && entry.stream !== "stage").map((entry, index) => <LogLine key={index} entry={entry} />)}
          </div>}
        </div>
      </CardContent>
    </Card>
  );
}
