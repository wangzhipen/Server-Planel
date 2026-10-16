import { AskAIButton } from "@/components/ask-ai-button";
import { askPrompts } from "@/lib/ask-ai";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import {
  ArrowLeftRight,
  Check,
  KeyRound,
  Loader2,
  RefreshCw,
  Shield,
  Trash2,
  UserPlus,
} from "lucide-react";

import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { taskDuration, taskSourceLabel, taskTitle } from "./task-format";
import { auditActionLabel, systemAuditActions } from "./audit-format";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

type Row = Record<string, any>;
function rows(value: unknown, key: string) {
  const data =
    value && typeof value === "object"
      ? (value as Record<string, unknown>)
      : {};
  return Array.isArray(data[key]) ? (data[key] as Row[]) : [];
}
function value(row: Row, ...keys: string[]) {
  for (const key of keys)
    if (row[key] !== undefined && row[key] !== null && row[key] !== "")
      return typeof row[key] === "object"
        ? JSON.stringify(row[key])
        : String(row[key]);
  return "—";
}
function variant(status: string) {
  return ["running", "active", "success", "completed", "enabled"].some((item) =>
    status.toLowerCase().includes(item),
  )
    ? ("success" as const)
    : ["failed", "error", "denied", "offline"].some((item) =>
          status.toLowerCase().includes(item),
        )
      ? ("danger" as const)
      : ("warning" as const);
}
function taskIsActive(status: string) {
  const normalized = status.toLowerCase();
  return [
    "queued",
    "pending",
    "running",
    "starting",
    "transferring",
    "copying",
    "verifying",
  ].some((item) => normalized.includes(item));
}
function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}
export function taskDetailView(
  selected: string,
  detailError?: unknown,
  logsError?: unknown,
) {
  if (!selected) return "select" as const;
  if (detailError || logsError) return "error" as const;
  return "content" as const;
}

export function ProductTransfersPage({ compact = false }: { compact?: boolean } = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const hostLabel = (id: string) => hosts.data?.hosts.find((host) => host.id === id)?.name || id;
  const transfers = useV8Query(
    (signal) =>
      v8Api
        .listTransfers({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "transfers-list" },
  );
  const [selectedId, setSelectedId] = useState("");
  const [statusFilter, setStatusFilter] = useState("all");
  const [sourceHostId, setSourceHostId] = useState("");
  const [destinationHostId, setDestinationHostId] = useState("");
  const [sourcePath, setSourcePath] = useState("");
  const [destinationPath, setDestinationPath] = useState("");
  const [message, setMessage] = useState("");
  const [acting, setActing] = useState(false);
  const [pendingCancel, setPendingCancel] = useState("");
  const detail = useV8Query(
    (signal) =>
      selectedId
        ? v8Api
            .getTransfer(selectedId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [selectedId, t],
    {
      passSignal: true,
      dedupKey: selectedId ? "transfer-detail-" + selectedId : undefined,
    },
  );
  const allTasks = rows(transfers.data, "tasks");
  const filteredTasks = useMemo(
    () =>
      statusFilter === "all"
        ? allTasks
        : allTasks.filter(
            (item) => value(item, "status").toLowerCase() === statusFilter,
          ),
    [allTasks, statusFilter],
  );
  const selectedTask = (detail.data?.task ||
    allTasks.find((item) => value(item, "id") === selectedId)) as
    Row | undefined;
  const selectedTaskStatus = value(selectedTask || {}, "status");

  useTaskPolling({
    enabled: Boolean(selectedId && taskIsActive(selectedTaskStatus)),
    intervalMs: 5000,
    onPoll: () => {
      transfers.reload();
      detail.reload();
    },
  });

  async function create(event: FormEvent) {
    event.preventDefault();
    if (!sourceHostId || !destinationHostId || !sourcePath || !destinationPath)
      return;
    setActing(true);
    try {
      requireSuccess(
        await v8Api.createTransfer({
          sourceHostId,
          destinationHostId,
          sourcePath,
          destinationPath,
        }),
        t("core.operationFailed"),
      );
      setMessage(t("core.transferCreatedHint"));
      setSourcePath("");
      setDestinationPath("");
      transfers.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setActing(false);
    }
  }

  async function runAction(id: string, action: "start" | "resume" | "cancel") {
    if (!id) return;
    setActing(true);
    try {
      if (action === "start")
        requireSuccess(
          await v8Api.startTransfer(id),
          t("core.operationFailed"),
        );
      if (action === "resume")
        requireSuccess(
          await v8Api.resumeTransfer(id),
          t("core.operationFailed"),
        );
      if (action === "cancel")
        requireSuccess(
          await v8Api.cancelTransfer(id),
          t("core.operationFailed"),
        );
      toast(
        action === "cancel"
          ? t("core.transferCancelled")
          : action === "resume"
            ? t("core.transferResumed")
            : t("core.transferStarted"),
      );
      transfers.reload();
      if (id === selectedId) detail.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setActing(false);
      setPendingCancel("");
    }
  }

  return (
    <div className={compact ? "space-y-3" : "space-y-6"}>
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        {!compact && <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("nav.transfers.label")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("core.transferDescription")}
          </p>
        </div>}
        <div className="flex gap-2">
          <select
            aria-label={t("core.transferStatusFilter")}
            value={statusFilter}
            onChange={(event) => setStatusFilter(event.target.value)}
            className="h-10 rounded-md border bg-background px-3 text-sm"
          >
            <option value="all">{t("core.allStatuses")}</option>
            <option value="queued">{t("core.queued")}</option>
            <option value="running">{t("core.running")}</option>
            <option value="paused">{t("core.paused")}</option>
            <option value="interrupted">{t("core.interrupted")}</option>
            <option value="success">{t("core.succeeded")}</option>
            <option value="failed">{t("core.failed")}</option>
            <option value="cancelled">{t("core.cancelledStatus")}</option>
          </select>
          <Button variant="outline" onClick={transfers.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </div>
      </div>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <ArrowLeftRight className="h-4 w-4" />
            {t("core.createTransfer")}
          </CardTitle>
          <CardDescription>
            {t("core.transferAccessDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form className="grid gap-3 md:grid-cols-2" onSubmit={create}>
            <select
              required
              aria-label={t("core.sourceHost")}
              value={sourceHostId}
              onChange={(event) => setSourceHostId(event.target.value)}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("core.sourceHost")}</option>
              {hosts.data?.hosts.map((host) => (
                <option key={host.id} value={host.id}>
                  {host.name || host.address}
                </option>
              ))}
            </select>
            <select
              required
              aria-label={t("core.destinationHost")}
              value={destinationHostId}
              onChange={(event) => setDestinationHostId(event.target.value)}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("core.destinationHost")}</option>
              {hosts.data?.hosts.map((host) => (
                <option key={host.id} value={host.id}>
                  {host.name || host.address}
                </option>
              ))}
            </select>
            <input
              required
              value={sourcePath}
              onChange={(event) => setSourcePath(event.target.value)}
              placeholder={t("core.sourcePath")}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            />
            <input
              required
              value={destinationPath}
              onChange={(event) => setDestinationPath(event.target.value)}
              placeholder={t("core.destinationPath")}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            />
            <Button
              type="submit"
              disabled={acting || !hosts.data?.hosts.length}
            >
              {acting && <Loader2 className="h-4 w-4 animate-spin" />}
              {t("core.createTask")}
            </Button>
          </form>
          {message && (
            <p className="mt-3 text-sm text-muted-foreground">{message}</p>
          )}
        </CardContent>
      </Card>
      <div className="grid gap-4 lg:grid-cols-[1.4fr_1fr]">
        <Card>
          <CardHeader>
            <CardTitle>{t("core.list")}</CardTitle>
            <CardDescription>
              {t("core.transferListDescription")}
            </CardDescription>
          </CardHeader>
          <CardContent>
            {transfers.loading ? (
              <Loader2 className="mx-auto my-10 h-5 w-5" />
            ) : transfers.error ? (
              <p className="text-sm text-red-600">
                {errorMessage(transfers.error, t)}
              </p>
            ) : !filteredTasks.length ? (
              <p className="py-10 text-center text-sm text-muted-foreground">
                {t("core.noMatchingTransfers")}
              </p>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("core.task")}</TableHead>
                    <TableHead>{t("core.sourceToDestination")}</TableHead>
                    <TableHead>{t("core.progress")}</TableHead>
                    <TableHead>{t("common.status")}</TableHead>
                    <TableHead className="text-right">{t("core.actions")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filteredTasks.map((item, index) => {
                    const id = value(item, "id");
                    const status = value(item, "status").toLowerCase();
                    const total = Number(item.totalBytes || item.size || 0);
                    const done = Number(
                      item.transferredBytes || item.transferred || 0,
                    );
                    const progress =
                      total > 0
                        ? `${Math.min(100, Math.round((done * 100) / total))}%`
                        : "—";
                    return (
                      <TableRow
                        key={id === "—" ? index : id}
                        className="cursor-pointer"
                        data-state={id === selectedId ? "selected" : undefined}
                        onClick={() => id !== "—" && setSelectedId(id)}
                      >
                        <TableCell className="font-mono text-xs">
                          {id}
                        </TableCell>
                        <TableCell className="max-w-72 truncate" title={`${hostLabel(value(item, "sourceHostId"))}:${value(item, "sourcePath")} → ${hostLabel(value(item, "destinationHostId"))}:${value(item, "destinationPath")}`}>
                          <span className="font-medium">{hostLabel(value(item, "sourceHostId"))}</span>:{value(item, "sourcePath")} →{" "}
                          <span className="font-medium">{hostLabel(value(item, "destinationHostId"))}</span>:{value(item, "destinationPath")}
                        </TableCell>
                        <TableCell>{progress}</TableCell>
                        <TableCell>
                          <Badge variant={variant(status)}>
                            {statusLabel(status, t)}
                          </Badge>
                        </TableCell>
                        <TableCell>
                          <div className="flex justify-end gap-1">
                            {status === "queued" && (
                              <Button
                                size="sm"
                                variant="outline"
                                disabled={acting}
                                onClick={(event) => {
                                  event.stopPropagation();
                                  void runAction(id, "start");
                                }}
                              >
                                {t("core.start")}
                              </Button>
                            )}
                            {["paused", "interrupted"].includes(status) && (
                              <Button
                                size="sm"
                                variant="outline"
                                disabled={acting}
                                onClick={(event) => {
                                  event.stopPropagation();
                                  void runAction(id, "resume");
                                }}
                              >
                                {t("core.resume")}
                              </Button>
                            )}
                            {[
                              "queued",
                              "running",
                              "paused",
                              "interrupted",
                            ].includes(status) && (
                              <Button
                                size="sm"
                                variant="ghost"
                                disabled={acting}
                                onClick={(event) => {
                                  event.stopPropagation();
                                  setPendingCancel(id);
                                }}
                              >
                                {t("core.cancelTask")}
                              </Button>
                            )}
                          </div>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>{t("core.transferDetails")}</CardTitle>
            <CardDescription>
              {selectedId || t("core.selectTask")}
            </CardDescription>
          </CardHeader>
          <CardContent>
            {!selectedId ? (
              <p className="py-10 text-center text-sm text-muted-foreground">
                {t("core.selectTaskHint")}
              </p>
            ) : detail.loading ? (
              <Loader2 className="mx-auto my-10 h-5 w-5" />
            ) : detail.error ? (
              <p className="text-sm text-red-600">
                {errorMessage(detail.error, t)}
              </p>
            ) : selectedTask ? (
              <TransferDetails task={selectedTask} />
            ) : (
              <p className="py-10 text-center text-sm text-muted-foreground">
                {t("core.taskNotFound")}
              </p>
            )}
          </CardContent>
        </Card>
      </div>
      <Dialog
        open={Boolean(pendingCancel)}
        onOpenChange={(open) => !open && setPendingCancel("")}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>
              {t("core.cancelTransferDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingCancel("")}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              disabled={acting}
              onClick={() => void runAction(pendingCancel, "cancel")}
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function TransferDetails({ task }: { task: Row }) {
  const { t } = useI18n();
  const total = Number(task.totalBytes || task.size || 0);
  const done = Number(task.transferredBytes || task.transferred || 0);
  const progress =
    total > 0 ? Math.min(100, Math.round((done * 100) / total)) : undefined;
  return (
    <div className="space-y-4 text-sm">
      <div className="grid gap-3 sm:grid-cols-2">
        <Detail label={t("common.status")} value={value(task, "status")} />
        <Detail label={t("core.transferred")} value={formatBytes(done)} />
        <Detail
          label={t("core.totalSize")}
          value={total > 0 ? formatBytes(total) : "—"}
        />
        <Detail
          label={t("core.speed")}
          value={value(task, "speed", "speedBytesPerSecond")}
        />
        <Detail label={t("core.checksum")} value={value(task, "checksum")} />
        <Detail label={t("core.updatedAt")} value={value(task, "updatedAt")} />
      </div>
      {progress !== undefined && (
        <div>
          <div className="mb-1 flex justify-between text-xs text-muted-foreground">
            <span>{t("core.transferProgress")}</span>
            <span>{progress}%</span>
          </div>
          <div className="h-2 overflow-hidden rounded-full bg-muted">
            <div
              className="h-full rounded-full bg-primary transition-all"
              style={{ width: `${progress}%` }}
            />
          </div>
        </div>
      )}
      <div className="rounded-lg bg-muted/40 p-3 text-xs">
        <p>
          {value(task, "sourceHostId")}：{value(task, "sourcePath")}
        </p>
        <p className="mt-1">
          {value(task, "destinationHostId")}：{value(task, "destinationPath")}
        </p>
      </div>
    </div>
  );
}

function Detail({ label, value: content }: { label: string; value: string }) {
  return (
    <div>
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className="mt-1 break-all font-medium">{content}</p>
    </div>
  );
}
export function ProductTasksPage({ compact = false }: { compact?: boolean } = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [status, setStatus] = useState("");
  const [limit, setLimit] = useState(50);
  const [query, setQuery] = useState("");
  const tasks = useV8Query(
    (signal) =>
      v8Api
        .listTasks({ signal, query: { limit, status: status || undefined } })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [limit, status],
    { passSignal: true, dedupKey: `tasks-list:${limit}:${status}` },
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
  const [selectedId, setSelectedId] = useState("");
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
        <Button variant="outline" onClick={tasks.reload}>
          <RefreshCw className="h-4 w-4" />
          {t("common.refresh")}
        </Button>
      </div>}
      <div className="grid gap-4 lg:grid-cols-[1fr_1.2fr]">
        <Card>
          <CardHeader className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={localize("搜索任务名、主机、结果…", "Search name, host, result…")} aria-label={t("core.search")} className="h-9 min-w-[160px] flex-1 rounded-lg border bg-background px-3 text-sm" />
              <div className="flex flex-wrap gap-1">
                {statuses.map(([key, [zh, en]]) => <button key={key || "all"} type="button" onClick={() => { setStatus(key); setLimit(50); }} className={`h-8 rounded-full border px-3 text-xs ${status === key ? "border-primary bg-primary text-primary-foreground" : "bg-card hover:bg-muted"}`}>{localize(zh, en)}</button>)}
              </div>
            </div>
          </CardHeader>
          <CardContent>
            {tasks.loading && !list.length ? (
              <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />
            ) : tasks.error ? (
              <p className="text-sm text-red-600">
                {errorMessage(tasks.error, t)}
              </p>
            ) : !list.length ? (
              <p className="py-10 text-center text-sm text-muted-foreground">{t("core.noData")}</p>
            ) : (
              <div className="divide-y">
                {list.map((item, index) => {
                  const id = value(item, "id");
                  const itemStatus = value(item, "status");
                  const host = hostNames.get(String(item.hostId));
                  return (
                    <button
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
                    </button>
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
  return Number.isNaN(date.getTime()) ? "" : date.toLocaleTimeString(undefined, { hour12: false });
}

export function ProductAuditPage() {
  const { t } = useI18n();
  // Every API call is audited as "api.v8.request" (plus live connections and
  // inventory refreshes); hide those by default so operator actions stay visible.
  const [showRequests, setShowRequests] = useState(false);
  const audit = useV8Query(
    (signal) =>
      v8Api
        .listAudit({ signal, query: showRequests ? "?limit=200" : `?limit=200&excludeAction=${encodeURIComponent(systemAuditActions.join(","))}` })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [showRequests],
    { passSignal: true, dedupKey: `audit-list:${showRequests}` },
  );
  const [query, setQuery] = useState("");
  const events = useMemo(
    () =>
      rows(audit.data, "events").filter(
        (item) =>
          !query ||
          `${JSON.stringify(item)} ${auditActionLabel(String(item.action || ""))}`.toLowerCase().includes(query.toLowerCase()),
      ),
    [audit.data, query],
  );
  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("nav.audit.label")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("core.auditDescription")}
          </p>
        </div>
        <div className="flex gap-2">
          <input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t("core.search")}
            aria-label={t("core.search")}
            className="h-10 w-56 rounded-lg border bg-background px-3 text-sm"
          />
          <label className="flex h-10 cursor-pointer items-center gap-2 whitespace-nowrap rounded-lg border bg-background px-3 text-sm text-muted-foreground">
            <input type="checkbox" checked={showRequests} onChange={(event) => setShowRequests(event.target.checked)} />
            {localize("显示系统事件（接口请求、连接）", "Show system events (API requests, connections)")}
          </label>
          <Button variant="outline" onClick={audit.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </div>
      </div>
      <Card>
        <CardContent className="pt-5">
          {audit.loading ? (
            <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />
          ) : audit.error ? (
            <p className="text-sm text-red-600">
              {errorMessage(audit.error, t)}
            </p>
          ) : !events.length ? (
            <p className="py-10 text-center text-sm text-muted-foreground">
              {t("core.noData")}
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("core.createdAt")}</TableHead>
                  <TableHead>{t("core.user")}</TableHead>
                  <TableHead>{t("core.actions")}</TableHead>
                  <TableHead>{t("common.status")}</TableHead>
                  <TableHead>{localize("目标", "Target")}</TableHead>
                  <TableHead>{t("core.details")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {events.map((item, index) => (
                  <TableRow
                    key={value(item, "id") === "—" ? index : value(item, "id")}
                  >
                    <TableCell className="whitespace-nowrap tabular-nums text-muted-foreground">{formatTimestamp(item.createdAt || item.time)}</TableCell>
                    <TableCell>{value(item, "username", "userId")}</TableCell>
                    <TableCell>
                      <span className="whitespace-nowrap" title={value(item, "action", "event")}>{auditActionLabel(value(item, "action", "event"))}</span>
                    </TableCell>
                    <TableCell>
                      <Badge
                        variant={variant(value(item, "outcome", "status"))}
                      >
                        {statusLabel(value(item, "outcome", "status"), t)}
                      </Badge>
                    </TableCell>
                    <TableCell className="max-w-[16rem] truncate text-muted-foreground" title={value(item, "target", "hostId")}>{value(item, "target", "hostId")}</TableCell>
                    <TableCell className="max-w-xs truncate">
                      {value(item, "message", "reason")}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

export function ProductUsersPage() {
  const { t } = useI18n();
  const { toast } = useToast();
  const users = useV8Query(
    (signal) =>
      v8Api
        .listUsers({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "users-list" },
  );
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [role, setRole] = useState("member");
  const [selected, setSelected] = useState<Row | null>(null);
  const [access, setAccess] = useState<string[]>([]);
  const [pendingDelete, setPendingDelete] = useState<Row | null>(null);
  const [message, setMessage] = useState("");
  async function create(event: FormEvent) {
    event.preventDefault();
    try {
      requireSuccess(
        await v8Api.createUser({ username, password, role }),
        t("core.operationFailed"),
      );
      setUsername("");
      setPassword("");
      setMessage(t("core.userCreated"));
      users.reload();
    } catch (error) {
      setMessage(errorMessage(error, t));
    }
  }
  async function showAccess(user: Row) {
    const id = value(user, "id", "userId");
    if (id === "—") return;
    setSelected(user);
    try {
      const result = requireSuccess(
        await v8Api.listUserHosts(id),
        t("core.operationFailed"),
      );
      setAccess(result.hostIds || []);
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }
  async function toggleHost(hostId: string) {
    if (!selected) return;
    const id = value(selected, "id", "userId");
    try {
      if (access.includes(hostId)) {
        requireSuccess(
          await v8Api.revokeUserHost(id, hostId),
          t("core.operationFailed"),
        );
        setAccess((items) => items.filter((item) => item !== hostId));
      } else {
        requireSuccess(
          await v8Api.grantUserHost(id, { hostId }),
          t("core.operationFailed"),
        );
        setAccess((items) => [...items, hostId]);
      }
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }
  async function remove() {
    if (!pendingDelete) return;
    const id = value(pendingDelete, "id", "userId");
    try {
      requireSuccess(await v8Api.deleteUser(id), t("core.operationFailed"));
      toast(t("core.userDeleted"));
      users.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setPendingDelete(null);
    }
  }
  return (
    <div className="space-y-6">
      <div>
        <p className="text-2xl font-semibold tracking-tight">
          {t("nav.users.label")}
        </p>
        <p className="mt-1 text-sm text-muted-foreground">
          {t("core.usersDescription")}
        </p>
      </div>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <UserPlus className="h-4 w-4" />
            {t("core.create")}
          </CardTitle>
          <CardDescription>{t("core.userPasswordDescription")}</CardDescription>
        </CardHeader>
        <CardContent>
          <form className="grid gap-3 md:grid-cols-4" onSubmit={create}>
            <input
              required
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              placeholder={t("core.user")}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            />
            <input
              required
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              placeholder="••••••••"
              className="h-10 rounded-md border bg-background px-3 text-sm"
            />
            <select
              value={role}
              onChange={(event) => setRole(event.target.value)}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="member">{t("core.member")}</option>
              <option value="admin">{t("core.admin")}</option>
            </select>
            <Button type="submit">{t("core.create")}</Button>
          </form>
          {message && (
            <p className="mt-3 text-sm text-muted-foreground">{message}</p>
          )}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <div className="flex items-center justify-between">
            <CardTitle>{t("core.list")}</CardTitle>
            <Button variant="outline" onClick={users.reload}>
              <RefreshCw className="h-4 w-4" />
              {t("common.refresh")}
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          {users.loading ? (
            <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />
          ) : users.error ? (
            <p className="text-sm text-red-600">
              {errorMessage(users.error, t)}
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("core.user")}</TableHead>
                  <TableHead>{t("core.role")}</TableHead>
                  <TableHead>{t("common.status")}</TableHead>
                  <TableHead className="text-right">
                    {t("core.actions")}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows(users.data, "users").map((user, index) => (
                  <TableRow
                    key={value(user, "id") === "—" ? index : value(user, "id")}
                  >
                    <TableCell className="font-medium">
                      {value(user, "username", "name")}
                    </TableCell>
                    <TableCell>{value(user, "role")}</TableCell>
                    <TableCell>
                      <Badge variant={variant(value(user, "status"))}>
                        {statusLabel(value(user, "status"), t)}
                      </Badge>
                    </TableCell>
                    <TableCell>
                      <div className="flex justify-end gap-2">
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => void showAccess(user)}
                        >
                          <KeyRound className="h-4 w-4" />
                          {t("core.hostAccess")}
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => setPendingDelete(user)}
                        >
                          <Trash2 className="h-4 w-4" />
                          {t("core.delete")}
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      <Dialog
        open={Boolean(selected)}
        onOpenChange={(open) => !open && setSelected(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.hostAccessDialogTitle")}</DialogTitle>
            <DialogDescription>
              {value(selected || {}, "username", "name")}{" "}
              {t("core.hostAccessDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            {hosts.data?.hosts.map((host) => (
              <button
                type="button"
                key={host.id}
                onClick={() => void toggleHost(host.id)}
                className="flex w-full items-center justify-between rounded-md border p-3 text-left hover:bg-muted/50"
              >
                <span>{host.name || host.address}</span>
                {access.includes(host.id) ? (
                  <Check className="h-4 w-4 text-emerald-600" />
                ) : (
                  <span className="text-xs text-muted-foreground">
                    {t("core.unauthorized")}
                  </span>
                )}
              </button>
            ))}
          </div>
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => !open && setPendingDelete(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>
              {t("core.deleteUserDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingDelete(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="destructive" onClick={() => void remove()}>
              {t("core.delete")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export function PermissionBoundaryNote() {
  const { t } = useI18n();
  return (
    <div className="flex items-center gap-2 text-xs text-muted-foreground">
      <Shield className="h-4 w-4 text-primary" />
      {t("core.permissionBoundaryNote")}
    </div>
  );
}
