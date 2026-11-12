// The task center: every background task, its steps and its output.
import { PageBarActions } from "@/components/page-bar-actions";
import { uiLocale, formatTimestamp } from "@/lib/formatters";
import { useRemembered } from "@/lib/remembered";
import { AskAIButton } from "@/components/ask-ai-button";
import { askPrompts } from "@/lib/ask-ai";
import { useMemo, useState } from "react";
import { Loader2, RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { TASK_SOURCES, taskDuration, taskSourceLabel, taskTitle } from "@/pages/task-format";
import { ErrorNotice } from "@/components/error-notice";
import { EmptyState, LoadingState } from "@/components/ui/states";
import { FailureReasonCard } from "@/components/failure-reason";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { AIRunsCard } from "@/components/ai-runs";
import { requireSuccess, type Row, rows, taskDetailView, taskIsActive, value, variant } from "@/pages/control/shared";

export function ProductTasksPage({ compact = false }: { compact?: boolean } = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [status, setStatus] = useRemembered("tasks.status", "");
  const [source, setSource] = useRemembered("tasks.source", "");
  const [limit, setLimit] = useState(50);
  const [query, setQuery] = useRemembered("tasks.query", "");
  const tasks = useV8Query(
    (signal) =>
      v8Api
        .listTasks({ signal, query: { limit, status: status || undefined, source: source || undefined } })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [limit, status, source],
    { passSignal: true, dedupKey: `tasks-list:${limit}:${status}:${source}` },
  );
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const hostNames = useMemo(() => new Map(rows(hosts.data, "hosts").map((host) => [String(host.id), value(host, "name", "hostname", "id")])), [hosts.data]);
  const total = Number((tasks.data as Row | undefined)?.total || 0);
  const list = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return rows(tasks.data, "tasks")
      .slice()
      .sort((a, b) => String(b.createdAt || "").localeCompare(String(a.createdAt || "")))
      .filter((item) => !needle || `${taskTitle(value(item, "name", "id"))} ${value(item, "name")} ${value(item, "message")} ${hostNames.get(String(item.hostId)) || ""}`.toLowerCase().includes(needle));
  }, [tasks.data, query, hostNames]);
  // The task tray links here with ?task=<id>.
  const [selectedId, setSelectedId] = useState(() => new URLSearchParams(window.location.search).get("task") || "");
  const detail = useV8Query(
    (signal) =>
      selectedId
        ? v8Api
            .getTask(selectedId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [selectedId, t],
    {
      passSignal: true,
      dedupKey: selectedId ? "task-detail-" + selectedId : undefined,
    },
  );
  const logs = useV8Query(
    (signal) =>
      selectedId
        ? v8Api
            .getTaskLogs(selectedId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [selectedId, t],
    {
      passSignal: true,
      dedupKey: selectedId ? "task-logs-" + selectedId : undefined,
    },
  );
  const detailView = taskDetailView(selectedId, detail.error, logs.error);
  const task = detail.data?.task as Row | undefined;
  const taskStatus = value(task || {}, "status").toLowerCase();
  const logLines = rows(logs.data, "logs");
  useTaskPolling({
    enabled: Boolean(selectedId && taskIsActive(taskStatus)),
    intervalMs: 3000,
    onPoll: () => {
      tasks.reload();
      detail.reload();
      logs.reload();
    },
  });
  async function taskAction(action: "cancel" | "retry") {
    if (detailView === "select") return;
    try {
      if (action === "cancel")
        requireSuccess(
          await v8Api.cancelTask(selectedId),
          t("core.operationFailed"),
        );
      else
        requireSuccess(
          await v8Api.retryTask(selectedId),
          t("core.operationFailed"),
        );
      toast(
        action === "cancel" ? t("core.taskCancelled") : t("core.taskRetried"),
      );
      tasks.reload();
      detail.reload();
      logs.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }
  const statuses: [string, [string, string]][] = [["", ["全部", "All"]], ["running", ["进行中", "Running"]], ["success", ["成功", "Succeeded"]], ["failed", ["失败", "Failed"]], ["interrupted", ["已中断", "Interrupted"]], ["cancelled", ["已取消", "Cancelled"]]];
  return (
    <div className={compact ? "space-y-3" : "space-y-6"}>
      {!compact && <div className="flex items-end justify-between gap-4">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("nav.tasks.label")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("core.tasksDescription")}
          </p>
        </div>
        <PageBarActions>
          <Button variant="outline" onClick={tasks.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </PageBarActions>
      </div>}
      {!compact && <AIRunsCard hostName={(id) => (id ? hostNames.get(id) : undefined)} />}
      <div className="grid gap-4 lg:grid-cols-[1fr_1.2fr]">
        <Card>
          <CardHeader className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <Input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={localize("搜索任务名、主机、结果…", "Search name, host, result…")} aria-label={t("core.search")} className="h-9 min-w-[160px] flex-1 rounded-lg border bg-background px-3 text-sm" />
              <Select value={source} onChange={(event) => { setSource(event.target.value); setLimit(50); }} aria-label={localize("类别", "Category")} className="w-auto h-9 rounded-lg border bg-background px-2 text-sm">
                <option value="">{localize("全部类别", "All categories")}</option>
                {TASK_SOURCES.map((key) => <option key={key} value={key}>{taskSourceLabel(key)}</option>)}
              </Select>
              <div className="flex flex-wrap gap-1">
                {statuses.map(([key, [zh, en]]) => <PlainButton key={key || "all"} type="button" onClick={() => { setStatus(key); setLimit(50); }} className={`h-8 rounded-full border px-3 text-xs ${status === key ? "border-primary bg-primary text-primary-foreground" : "bg-card hover:bg-muted"}`}>{localize(zh, en)}</PlainButton>)}
              </div>
            </div>
          </CardHeader>
          <CardContent>
            {tasks.loading && !list.length ? (
              <LoadingState />
            ) : tasks.error ? (
              <ErrorNotice error={tasks.error} onRetry={tasks.reload} />
            ) : !list.length ? (
              <EmptyState title={query || status || source ? localize("没有符合条件的任务", "No tasks match") : localize("还没有任务", "No tasks yet")} hint={localize("安装软件、备份、部署、K8s 迁移等长操作会出现在这里。", "Long operations such as installs, backups, deployments and K8s migrations show here.")} />
            ) : (
              <div className="divide-y">
                {list.map((item, index) => {
                  const id = value(item, "id");
                  const itemStatus = value(item, "status");
                  const host = hostNames.get(String(item.hostId));
                  return (
                    <PlainButton
                      key={id === "—" ? index : id}
                      type="button"
                      className={`flex w-full items-start gap-3 px-2 py-2.5 text-left text-sm hover:bg-muted/50 ${id === selectedId ? "bg-muted/60" : ""}`}
                      onClick={() => id !== "—" && setSelectedId(id)}
                    >
                      <div className="min-w-0 flex-1">
                        <p className="truncate font-medium" title={value(item, "name")}>{taskTitle(value(item, "name", "id"))}</p>
                        <p className="truncate text-xs text-muted-foreground">
                          {[host, taskSourceLabel(value(item, "source")), formatTimestamp(item.createdAt)].filter((part) => part && part !== "—").join(" · ")}
                        </p>
                      </div>
                      <Badge variant={variant(itemStatus)}>{statusLabel(itemStatus, t)}</Badge>
                    </PlainButton>
                  );
                })}
                {total > rows(tasks.data, "tasks").length && (
                  <div className="pt-3 text-center">
                    <Button size="sm" variant="outline" disabled={tasks.loading} onClick={() => setLimit((current) => current + 50)}>
                      {tasks.loading && <Loader2 className="h-4 w-4 animate-spin" />}
                      {localize("加载更多（共 {n} 条）", "Load more ({n} total)", { n: total })}
                    </Button>
                  </div>
                )}
              </div>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <div className="flex items-center justify-between gap-2">
              <div className="min-w-0">
                <CardTitle className="truncate">{task ? taskTitle(value(task, "name", "id")) : localize("任务详情", "Task details")}</CardTitle>
                {task && <CardDescription>{statusLabel(taskStatus, t)}{value(task, "progress") !== "—" && taskIsActive(taskStatus) ? ` · ${value(task, "progress")}%` : ""}</CardDescription>}
              </div>
              <div className="flex shrink-0 gap-2">
                {task &&
                  !["completed", "success", "failed", "cancelled", "interrupted"].some(
                    (item) => taskStatus.includes(item),
                  ) && (
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => void taskAction("cancel")}
                    >
                      {t("core.cancelTask")}
                    </Button>
                  )}
                {task &&
                  ["failed", "error", "cancelled", "interrupted"].some((item) =>
                    taskStatus.includes(item),
                  ) && (
                    <Button size="sm" onClick={() => void taskAction("retry")}>
                      {t("core.retry")}
                    </Button>
                  )}
                {task && ["failed", "error"].some((item) => taskStatus.includes(item)) && (
                  <AskAIButton
                    hostId={value(task, "hostId") === "—" ? undefined : value(task, "hostId")}
                    prompt={() => askPrompts.task(value(task, "name", "type", "id"), JSON.stringify({ task: detail.data?.task, logs: logs.data?.logs }, null, 2))}
                  />
                )}
              </div>
            </div>
          </CardHeader>
          <CardContent>
            {(detail.loading || logs.loading) && !task ? (
              <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />
            ) : detail.error ? (
              <p className="text-sm text-red-600">
                {errorMessage(detail.error, t)}
              </p>
            ) : selectedId && task ? (
              <div className="space-y-4">
                <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
                  <div><dt className="text-xs text-muted-foreground">{localize("主机", "Host")}</dt><dd>{hostNames.get(String(task.hostId)) || (task.hostId ? String(task.hostId) : localize("面板", "Panel"))}</dd></div>
                  <div><dt className="text-xs text-muted-foreground">{localize("类别", "Category")}</dt><dd>{taskSourceLabel(value(task, "source"))}</dd></div>
                  <div><dt className="text-xs text-muted-foreground">{localize("创建时间", "Created")}</dt><dd>{formatTimestamp(task.createdAt)}</dd></div>
                  <div><dt className="text-xs text-muted-foreground">{localize("用时", "Duration")}</dt><dd>{taskDuration(task.startedAt, task.finishedAt) || "—"}</dd></div>
                  {value(task, "message") !== "—" && <div className="col-span-2"><dt className="text-xs text-muted-foreground">{localize("结果", "Result")}</dt><dd className="break-words">{value(task, "message")}</dd></div>}
                </dl>
                {["failed", "error", "interrupted"].some((item) => taskStatus.includes(item)) && (
                  <FailureReasonCard sources={[String(task.message || ""), String(task.error || ""), logLines.filter((line) => line.stream === "stderr" || /error|fail|denied|refused/i.test(String(line.message || ""))).map((line) => String(line.message || ""))]} />
                )}
                <div>
                  <p className="mb-1 text-xs text-muted-foreground">{localize("执行日志", "Log")}</p>
                  {logLines.length ? (
                    <pre className="max-h-[26rem] overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-3 font-mono text-xs leading-relaxed">
                      {logLines.filter((line) => line.stream !== "result" && String(line.message || "").trim()).map((line) => `${clockTime(line.createdAt)}  ${line.stream === "stderr" ? "! " : ""}${line.message}`).join("\n")}
                    </pre>
                  ) : <p className="text-sm text-muted-foreground">{localize("没有日志", "No log")}</p>}
                </div>
                <details className="text-xs">
                  <summary className="cursor-pointer text-muted-foreground">{localize("原始数据（排错用）", "Raw data (for troubleshooting)")}</summary>
                  <pre className="mt-2 max-h-80 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-3">{JSON.stringify({ task: detail.data?.task, logs: logs.data?.logs }, null, 2)}</pre>
                </details>
              </div>
            ) : (
              <p className="py-10 text-center text-sm text-muted-foreground">
                {localize("从左侧选择一个任务查看详情与日志", "Pick a task on the left to see details and log")}
              </p>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

function clockTime(value: unknown) {
  const date = new Date(String(value || ""));
  return Number.isNaN(date.getTime()) ? "" : date.toLocaleTimeString(uiLocale(), { hour12: false });
}
