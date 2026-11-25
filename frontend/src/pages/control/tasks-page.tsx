// The task center: every background task, its stages, KPIs, bulk actions and logs.
import "@/i18n/pages/tasks";
import { PageBarActions } from "@/components/page-bar-actions";
import { uiLocale, formatTimestamp } from "@/lib/formatters";
import { useRemembered } from "@/lib/remembered";
import { AskAIButton } from "@/components/ask-ai-button";
import { askPrompts } from "@/lib/ask-ai";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  CheckCircle2,
  Clock,
  Copy,
  Download,
  Loader2,
  Pause,
  Play,
  RefreshCw,
  RotateCcw,
  Square,
  Trash2,
  XCircle,
  ArrowDownToLine,
  Database,
} from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useI18n } from "@/i18n";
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
import { Progress } from "@/components/ui/progress";
import { Select } from "@/components/ui/select";
import { AIRunsCard } from "@/components/ai-runs";
import { requireSuccess, type Row, rows, taskIsActive, value, variant } from "@/pages/control/shared";

interface TaskSummaryData {
  total: number;
  active: number;
  queued: number;
  running: number;
  paused: number;
  cancelling: number;
  success: number;
  failed: number;
  cancelled: number;
  interrupted: number;
  failed24h: number;
  completed24h: number;
  successRate: number;
  avgDurationMs: number;
  p95DurationMs: number;
  topFailingSources: Array<{ key: string; count: number }>;
  topFailingHosts: Array<{ key: string; count: number }>;
}

interface TaskStage {
  taskId: string;
  sequence: number;
  name: string;
  status: string;
  progress: number;
  message?: string;
  startedAt?: string;
  finishedAt?: string;
}

interface RetentionReport {
  cutoff: string;
  candidates: number;
  deleted: number;
}

interface ConcurrencyStats {
  policy: {
    maxGlobal: number;
    maxPerHost: number;
    maxPerSource?: Record<string, number>;
  };
  activeGlobal: number;
  waitingCount: number;
}

const LOG_PAGE_SIZE = 200;

export function ProductTasksPage({ compact = false }: { compact?: boolean } = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [status, setStatus] = useRemembered("tasks.status", "");
  const [source, setSource] = useRemembered("tasks.source", "");
  const [hostFilter, setHostFilter] = useRemembered("tasks.host", "");
  const [since, setSince] = useRemembered("tasks.since", "");
  const [limit, setLimit] = useState(50);
  const [query, setQuery] = useRemembered("tasks.query", "");
  const [debouncedQuery, setDebouncedQuery] = useState(query);
  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQuery(query.trim()), 250);
    return () => window.clearTimeout(timer);
  }, [query]);

  const listQueryString = useMemo(() => {
    const params = new URLSearchParams();
    params.set("limit", String(limit));
    if (status === "active") params.set("activeOnly", "1");
    else if (status) params.set("status", status);
    if (source) params.set("source", source);
    if (hostFilter) params.set("hostId", hostFilter);
    if (since) params.set("since", since);
    if (debouncedQuery) params.set("q", debouncedQuery);
    return params.toString();
  }, [limit, status, source, hostFilter, since, debouncedQuery]);

  const summaryQueryString = useMemo(() => {
    const params = new URLSearchParams();
    if (source) params.set("source", source);
    if (hostFilter) params.set("hostId", hostFilter);
    if (since) params.set("since", since);
    return params.toString();
  }, [source, hostFilter, since]);

  const tasks = useV8Query(
    (signal) =>
      v8Api
        .call<{ success: boolean; tasks?: Row[]; total?: number; message?: string }>(
          "GET",
          `/api/v8/tasks?${listQueryString}`,
          undefined,
          { signal },
        )
        .then((response) => requireSuccess(response, t("core.operationFailed"))),
    [listQueryString, t],
    { passSignal: true, dedupKey: `tasks-list:${listQueryString}` },
  );

  const summaryQuery = useV8Query(
    (signal) =>
      compact
        ? Promise.resolve(undefined)
        : v8Api
            .call<{ success: boolean; summary?: TaskSummaryData }>(
              "GET",
              `/api/v8/tasks/summary${summaryQueryString ? `?${summaryQueryString}` : ""}`,
              undefined,
              { signal },
            )
            .then((response) => requireSuccess(response, t("core.operationFailed"))),
    [compact, summaryQueryString, t],
    { passSignal: true, dedupKey: compact ? undefined : `tasks-summary:${summaryQueryString}` },
  );

  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], {
    passSignal: true,
    dedupKey: "hosts-list",
  });
  const hostRows = useMemo(() => rows(hosts.data, "hosts"), [hosts.data]);
  const hostNames = useMemo(
    () => new Map(hostRows.map((host) => [String(host.id), value(host, "name", "hostname", "id")])),
    [hostRows],
  );

  const total = Number((tasks.data as Row | undefined)?.total || 0);
  const list = useMemo(
    () =>
      rows(tasks.data, "tasks")
        .slice()
        .sort((a, b) => String(b.createdAt || "").localeCompare(String(a.createdAt || ""))),
    [tasks.data],
  );

  // Sync selectedId with ?task=<id> both on mount and on subsequent navigations.
  const [selectedId, setSelectedId] = useState(
    () => new URLSearchParams(window.location.search).get("task") || "",
  );
  useEffect(() => {
    const syncFromUrl = () => {
      const next = new URLSearchParams(window.location.search).get("task") || "";
      if (next) setSelectedId(next);
    };
    window.addEventListener("popstate", syncFromUrl);
    return () => window.removeEventListener("popstate", syncFromUrl);
  }, []);

  const selectTask = useCallback((id: string) => {
    setSelectedId(id);
    setConfirmAction("");
    setExtraLogs([]);
    setHasMoreLogs(false);
    setRawOpen(false);
    if (!compact && typeof window !== "undefined") {
      const url = new URL(window.location.href);
      if (id) url.searchParams.set("task", id);
      else url.searchParams.delete("task");
      window.history.replaceState(null, "", url.pathname + url.search);
    }
  }, [compact]);

  const detail = useV8Query(
    (signal) =>
      selectedId
        ? v8Api
            .getTask(selectedId, { signal })
            .then((response) => requireSuccess(response, t("core.operationFailed")))
        : Promise.resolve(undefined),
    [selectedId, t],
    { passSignal: true, dedupKey: selectedId ? "task-detail-" + selectedId : undefined },
  );

  const logs = useV8Query(
    (signal) =>
      selectedId
        ? v8Api
            .call<{ success: boolean; logs?: Row[] }>(
              "GET",
              `/api/v8/tasks/${encodeURIComponent(selectedId)}/logs?after=0&limit=${LOG_PAGE_SIZE}`,
              undefined,
              { signal },
            )
            .then((response) => requireSuccess(response, t("core.operationFailed")))
        : Promise.resolve(undefined),
    [selectedId, t],
    { passSignal: true, dedupKey: selectedId ? "task-logs-" + selectedId : undefined },
  );

  const [extraLogs, setExtraLogs] = useState<Row[]>([]);
  const [loadingMoreLogs, setLoadingMoreLogs] = useState(false);
  const [hasMoreLogs, setHasMoreLogs] = useState(false);
  const [logSearch, setLogSearch] = useState("");
  const [followLogs, setFollowLogs] = useState(true);
  const [rawOpen, setRawOpen] = useState(false);
  const logContainerRef = useRef<HTMLDivElement | null>(null);

  const baseLogs = useMemo(() => rows(logs.data, "logs"), [logs.data]);
  useEffect(() => {
    setExtraLogs([]);
    setHasMoreLogs(baseLogs.length >= LOG_PAGE_SIZE);
  }, [selectedId, baseLogs]);

  const logLines = useMemo(() => {
    if (!extraLogs.length) return baseLogs;
    const seen = new Set(baseLogs.map((l) => Number(l.sequence)));
    return [...baseLogs, ...extraLogs.filter((l) => !seen.has(Number(l.sequence)))];
  }, [baseLogs, extraLogs]);

  const visibleLogs = useMemo(() => {
    const needle = logSearch.trim().toLowerCase();
    return logLines.filter((line) => {
      if (line.stream === "result" || !String(line.message || "").trim()) return false;
      if (!needle) return true;
      return String(line.message || "").toLowerCase().includes(needle);
    });
  }, [logLines, logSearch]);

  useEffect(() => {
    if (followLogs && logContainerRef.current) {
      logContainerRef.current.scrollTop = logContainerRef.current.scrollHeight;
    }
  }, [visibleLogs.length, followLogs]);

  const task = detail.data?.task as Row | undefined;
  const stages = useMemo(
    () => (Array.isArray((detail.data as Row | undefined)?.stages) ? ((detail.data as Row).stages as TaskStage[]) : []),
    [detail.data],
  );
  const taskStatus = value(task || {}, "status").toLowerCase();
  const isTerminal = ["completed", "success", "failed", "cancelled", "interrupted"].some((item) =>
    taskStatus.includes(item),
  );

  const reloadAll = useCallback(() => {
    tasks.reload();
    if (!compact) summaryQuery.reload();
    if (selectedId) {
      detail.reload();
      logs.reload();
    }
  }, [tasks, summaryQuery, compact, selectedId, detail, logs]);

  // Listen to SSE runtime events for real-time updates (debounced).
  useEffect(() => {
    let timer = 0;
    const onEvent = (event: Event) => {
      const detailEvt = (event as CustomEvent<{ type?: string; taskId?: string }>).detail;
      if (!detailEvt?.type?.startsWith("task.")) return;
      window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        tasks.reload();
        if (!compact) summaryQuery.reload();
        if (selectedId && (!detailEvt.taskId || detailEvt.taskId === selectedId)) {
          detail.reload();
          logs.reload();
        }
      }, 400);
    };
    window.addEventListener("server-panel:runtime-event", onEvent);
    return () => {
      window.removeEventListener("server-panel:runtime-event", onEvent);
      window.clearTimeout(timer);
    };
  }, [tasks, summaryQuery, compact, selectedId, detail, logs]);

  // Slower fallback poll (10s) only while selected task is active, covering dropped SSE.
  useTaskPolling({
    enabled: Boolean(selectedId && taskIsActive(taskStatus)),
    intervalMs: 10_000,
    onPoll: reloadAll,
  });

  const [busyAction, setBusyAction] = useState("");
  const [confirmAction, setConfirmAction] = useState<"" | "cancel" | "delete">("");

  async function taskAction(action: "cancel" | "retry" | "pause" | "resume" | "delete") {
    if (!selectedId || busyAction) return;
    if ((action === "cancel" || action === "delete") && confirmAction !== action) {
      setConfirmAction(action);
      return;
    }
    setConfirmAction("");
    setBusyAction(action);
    try {
      if (action === "cancel") {
        requireSuccess(await v8Api.cancelTask(selectedId), t("core.operationFailed"));
        toast(t("core.taskCancelled"));
      } else if (action === "retry") {
        const res = requireSuccess(await v8Api.retryTask(selectedId), t("core.operationFailed")) as {
          success: boolean;
          task?: Row;
        };
        toast(t("core.taskRetried"));
        const childId = String(res.task?.id || "");
        if (childId && childId !== selectedId) {
          selectTask(childId);
        }
      } else if (action === "pause") {
        requireSuccess(
          await v8Api.call<{ success: boolean }>("POST", `/api/v8/tasks/${encodeURIComponent(selectedId)}/pause`, {}),
          t("core.operationFailed"),
        );
        toast(t("tasks.taskPaused"));
      } else if (action === "resume") {
        requireSuccess(
          await v8Api.call<{ success: boolean }>("POST", `/api/v8/tasks/${encodeURIComponent(selectedId)}/resume`, {}),
          t("core.operationFailed"),
        );
        toast(t("tasks.taskResumed"));
      } else if (action === "delete") {
        requireSuccess(
          await v8Api.call<{ success: boolean }>("DELETE", `/api/v8/tasks/${encodeURIComponent(selectedId)}`),
          t("core.operationFailed"),
        );
        toast(t("tasks.taskDeleted"));
        selectTask("");
      }
      reloadAll();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusyAction("");
    }
  }

  // Bulk selection & actions
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [bulkBusy, setBulkBusy] = useState(false);

  const toggleSelect = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const selectAllVisible = () => {
    setSelectedIds(new Set(list.map((item) => String(item.id || "")).filter(Boolean)));
  };

  async function runBulk(action: "cancel" | "retry" | "delete") {
    const ids = Array.from(selectedIds);
    if (!ids.length || bulkBusy) return;
    setBulkBusy(true);
    try {
      const res = requireSuccess(
        await v8Api.call<{
          success: boolean;
          succeeded?: string[];
          failed?: Array<{ id: string; error: string }>;
        }>("POST", "/api/v8/tasks/bulk", { action, ids }),
        t("core.operationFailed"),
      );
      const ok = res.succeeded?.length || 0;
      const fail = res.failed?.length || 0;
      const actionLabel =
        action === "cancel"
          ? t("tasks.bulkCancel")
          : action === "retry"
            ? t("tasks.bulkRetry")
            : t("tasks.bulkDelete");
      toast(t("tasks.bulkDone", { action: actionLabel, ok, fail }));
      if (action === "delete" && selectedId && res.succeeded?.includes(selectedId)) {
        selectTask("");
      }
      setSelectedIds(new Set());
      reloadAll();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBulkBusy(false);
    }
  }

  // Export CSV / JSON
  function exportTasks(format: "csv" | "json") {
    if (!list.length) return;
    const stamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
    if (format === "json") {
      downloadBlob(
        JSON.stringify(list, null, 2),
        `tasks-${stamp}.json`,
        "application/json;charset=utf-8",
      );
    } else {
      const headers = ["id", "name", "source", "hostId", "hostName", "status", "progress", "attempt", "userId", "createdAt", "startedAt", "finishedAt", "message", "errorMessage"];
      const csvEscape = (v: unknown) => `"${String(v ?? "").replace(/"/g, '""')}"`;
      const lines = [
        headers.join(","),
        ...list.map((item) =>
          [
            item.id,
            item.name,
            item.source,
            item.hostId,
            hostNames.get(String(item.hostId)) || "",
            item.status,
            item.progress,
            item.attempt,
            item.userId,
            item.createdAt,
            item.startedAt,
            item.finishedAt,
            item.message,
            item.errorMessage,
          ]
            .map(csvEscape)
            .join(","),
        ),
      ];
      downloadBlob("\uFEFF" + lines.join("\n"), `tasks-${stamp}.csv`, "text/csv;charset=utf-8");
    }
    toast(t("tasks.exported", { n: list.length }));
  }

  // Retention modal/panel (admin)
  const [retentionOpen, setRetentionOpen] = useState(false);
  const [keepDays, setKeepDays] = useState(30);
  const [retentionReport, setRetentionReport] = useState<RetentionReport | null>(null);
  const [retentionBusy, setRetentionBusy] = useState(false);

  // Concurrency policy panel (admin)
  const [concurrencyOpen, setConcurrencyOpen] = useState(false);
  const [concurrencyStats, setConcurrencyStats] = useState<ConcurrencyStats | null>(null);
  const [maxGlobalInput, setMaxGlobalInput] = useState(32);
  const [maxPerHostInput, setMaxPerHostInput] = useState(4);
  const [concurrencyBusy, setConcurrencyBusy] = useState(false);

  async function openConcurrencyPanel() {
    const next = !concurrencyOpen;
    setConcurrencyOpen(next);
    if (!next) return;
    setConcurrencyBusy(true);
    try {
      const res = requireSuccess(
        await v8Api.call<{ success: boolean; concurrency?: ConcurrencyStats }>("GET", "/api/v8/tasks/concurrency"),
        t("core.operationFailed"),
      );
      if (res.concurrency) {
        setConcurrencyStats(res.concurrency);
        setMaxGlobalInput(res.concurrency.policy.maxGlobal);
        setMaxPerHostInput(res.concurrency.policy.maxPerHost);
      }
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setConcurrencyBusy(false);
    }
  }

  async function saveConcurrencyPolicy() {
    setConcurrencyBusy(true);
    try {
      const res = requireSuccess(
        await v8Api.call<{ success: boolean; concurrency?: ConcurrencyStats }>("PUT", "/api/v8/tasks/concurrency", {
          maxGlobal: maxGlobalInput,
          maxPerHost: maxPerHostInput,
          maxPerSource: concurrencyStats?.policy.maxPerSource || {},
        }),
        t("core.operationFailed"),
      );
      if (res.concurrency) setConcurrencyStats(res.concurrency);
      toast(t("tasks.policySaved"));
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setConcurrencyBusy(false);
    }
  }

  // Schedule / priority / dependency editor for queued tasks
  const [schedPriority, setSchedPriority] = useState(0);
  const [schedDependsOn, setSchedDependsOn] = useState("");
  const [schedTimeout, setSchedTimeout] = useState(0);
  const [schedRunAfter, setSchedRunAfter] = useState("");
  const [schedBusy, setSchedBusy] = useState(false);

  useEffect(() => {
    if (!task) return;
    setSchedPriority(Number(task.priority || 0));
    setSchedDependsOn(String(task.dependsOn || ""));
    setSchedTimeout(Number(task.timeoutSeconds || 0));
    setSchedRunAfter(task.runAfter ? String(task.runAfter).slice(0, 16) : "");
  }, [task?.id, task?.priority, task?.dependsOn, task?.timeoutSeconds, task?.runAfter]);

  async function saveTaskSchedule() {
    if (!selectedId || schedBusy) return;
    setSchedBusy(true);
    try {
      const runAfterIso = schedRunAfter ? new Date(schedRunAfter).toISOString() : "";
      requireSuccess(
        await v8Api.call<{ success: boolean; task?: Row }>(
          "PATCH",
          `/api/v8/tasks/${encodeURIComponent(selectedId)}/schedule`,
          {
            priority: schedPriority,
            dependsOn: schedDependsOn.trim(),
            timeoutSeconds: Math.max(0, schedTimeout),
            runAfter: runAfterIso,
          },
        ),
        t("core.operationFailed"),
      );
      toast(t("tasks.scheduleSaved"));
      reloadAll();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setSchedBusy(false);
    }
  }

  async function previewRetention() {
    setRetentionBusy(true);
    try {
      const res = requireSuccess(
        await v8Api.call<{ success: boolean; report?: RetentionReport }>(
          "GET",
          `/api/v8/tasks/retention?keepDays=${encodeURIComponent(String(keepDays))}`,
        ),
        t("core.operationFailed"),
      );
      setRetentionReport(res.report || null);
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setRetentionBusy(false);
    }
  }

  async function executeRetentionPrune() {
    setRetentionBusy(true);
    try {
      const res = requireSuccess(
        await v8Api.call<{ success: boolean; report?: RetentionReport }>(
          "POST",
          "/api/v8/tasks/retention/prune",
          { keepDays, batchSize: 500, dryRun: false },
        ),
        t("core.operationFailed"),
      );
      const deleted = res.report?.deleted || 0;
      toast(deleted > 0 ? t("tasks.retentionPruned", { n: deleted }) : t("tasks.retentionNone"));
      setRetentionReport(res.report || null);
      reloadAll();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setRetentionBusy(false);
    }
  }

  // Incremental log load more
  async function loadMoreLogs() {
    if (!selectedId || loadingMoreLogs) return;
    const lastSeq = logLines.length ? Number(logLines[logLines.length - 1].sequence || 0) : 0;
    setLoadingMoreLogs(true);
    try {
      const res = requireSuccess(
        await v8Api.call<{ success: boolean; logs?: Row[] }>(
          "GET",
          `/api/v8/tasks/${encodeURIComponent(selectedId)}/logs?after=${lastSeq}&limit=${LOG_PAGE_SIZE}`,
        ),
        t("core.operationFailed"),
      );
      const batch = rows(res, "logs");
      setExtraLogs((prev) => [...prev, ...batch]);
      setHasMoreLogs(batch.length >= LOG_PAGE_SIZE);
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setLoadingMoreLogs(false);
    }
  }

  function formatLogsText(items: Row[]) {
    return items
      .map(
        (line) =>
          `${clockTime(line.createdAt)}  ${line.stream === "stderr" || line.stream === "error" ? "! " : ""}${line.message}`,
      )
      .join("\n");
  }

  async function copyLogs() {
    if (!visibleLogs.length) return;
    try {
      await navigator.clipboard.writeText(formatLogsText(visibleLogs));
      toast(t("tasks.logCopied"));
    } catch {
      toast(t("core.operationFailed"));
    }
  }

  function downloadLogs() {
    if (!visibleLogs.length || !selectedId) return;
    downloadBlob(formatLogsText(visibleLogs), `task-${selectedId}.log`, "text/plain;charset=utf-8");
  }

  const statuses: Array<[string, string]> = [
    ["", t("tasks.statusAll")],
    ["active", t("tasks.statusActive")],
    ["queued", t("tasks.statusQueued")],
    ["running", t("tasks.statusRunning")],
    ["paused", t("tasks.statusPaused")],
    ["cancelling", t("tasks.statusCancelling")],
    ["success", t("tasks.statusSuccess")],
    ["failed", t("tasks.statusFailed")],
    ["interrupted", t("tasks.statusInterrupted")],
    ["cancelled", t("tasks.statusCancelled")],
  ];

  const summary = (summaryQuery.data as { summary?: TaskSummaryData } | undefined)?.summary;
  const rawJson = useMemo(() => {
    if (!rawOpen || !detail.data) return "";
    return JSON.stringify({ task: detail.data?.task, stages, logs: logLines }, null, 2);
  }, [rawOpen, detail.data, stages, logLines]);

  const navigateHost = (hostId: string) => {
    if (!hostId) return;
    window.history.pushState(null, "", `/hosts/${encodeURIComponent(hostId)}`);
    window.dispatchEvent(new PopStateEvent("popstate"));
  };

  return (
    <div className={compact ? "space-y-3" : "space-y-5"}>
      {!compact && (
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div>
            <p className="text-2xl font-semibold tracking-tight">{t("nav.tasks.label")}</p>
            <p className="mt-1 text-sm text-muted-foreground">{t("core.tasksDescription")}</p>
          </div>
          <PageBarActions>
            <Button variant="outline" size="sm" onClick={() => exportTasks("csv")} disabled={!list.length}>
              <Download className="h-4 w-4" />
              {t("tasks.exportCsv")}
            </Button>
            <Button variant="outline" size="sm" onClick={() => exportTasks("json")} disabled={!list.length}>
              <Download className="h-4 w-4" />
              {t("tasks.exportJson")}
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={() => void openConcurrencyPanel()}
            >
              <Clock className="h-4 w-4" />
              {t("tasks.concurrency")}
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setRetentionOpen((v) => !v);
                setRetentionReport(null);
              }}
            >
              <Database className="h-4 w-4" />
              {t("tasks.retention")}
            </Button>
            <Button variant="outline" size="sm" onClick={reloadAll}>
              <RefreshCw className="h-4 w-4" />
              {t("common.refresh")}
            </Button>
          </PageBarActions>
        </div>
      )}

      {!compact && concurrencyOpen && (
        <Card className="border-primary/30 bg-muted/20">
          <CardHeader className="py-3">
            <div className="flex items-center justify-between gap-2">
              <div>
                <CardTitle className="text-sm">{t("tasks.concurrencyTitle")}</CardTitle>
                {concurrencyStats && (
                  <CardDescription className="text-xs">
                    {t("tasks.concurrencyLive", {
                      active: concurrencyStats.activeGlobal,
                      waiting: concurrencyStats.waitingCount,
                    })}
                  </CardDescription>
                )}
              </div>
              <PlainButton
                type="button"
                className="text-xs text-muted-foreground hover:text-foreground"
                onClick={() => setConcurrencyOpen(false)}
              >
                {t("tasks.close")}
              </PlainButton>
            </div>
          </CardHeader>
          <CardContent className="flex flex-wrap items-center gap-3 pt-0 pb-3 text-sm">
            <label className="flex items-center gap-2 text-xs text-muted-foreground">
              <span>{t("tasks.maxGlobal")}</span>
              <Input
                type="number"
                min={0}
                max={512}
                value={maxGlobalInput}
                onChange={(e) => setMaxGlobalInput(Math.max(0, Math.min(512, Number(e.target.value) || 0)))}
                className="h-8 w-20 rounded-md border bg-background px-2 text-sm"
              />
            </label>
            <label className="flex items-center gap-2 text-xs text-muted-foreground">
              <span>{t("tasks.maxPerHost")}</span>
              <Input
                type="number"
                min={0}
                max={128}
                value={maxPerHostInput}
                onChange={(e) => setMaxPerHostInput(Math.max(0, Math.min(128, Number(e.target.value) || 0)))}
                className="h-8 w-20 rounded-md border bg-background px-2 text-sm"
              />
            </label>
            <Button size="sm" disabled={concurrencyBusy} onClick={() => void saveConcurrencyPolicy()}>
              {concurrencyBusy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t("tasks.savePolicy")}
            </Button>
          </CardContent>
        </Card>
      )}

      {!compact && retentionOpen && (
        <Card className="border-primary/30 bg-muted/20">
          <CardHeader className="py-3">
            <div className="flex items-center justify-between gap-2">
              <CardTitle className="text-sm">{t("tasks.retentionTitle")}</CardTitle>
              <PlainButton
                type="button"
                className="text-xs text-muted-foreground hover:text-foreground"
                onClick={() => setRetentionOpen(false)}
              >
                {t("tasks.close")}
              </PlainButton>
            </div>
          </CardHeader>
          <CardContent className="flex flex-wrap items-center gap-3 pt-0 pb-3 text-sm">
            <label className="flex items-center gap-2 text-xs text-muted-foreground">
              <span>{t("tasks.retentionKeepDays")}</span>
              <Input
                type="number"
                min={1}
                max={3650}
                value={keepDays}
                onChange={(e) => setKeepDays(Math.max(1, Math.min(3650, Number(e.target.value) || 30)))}
                className="h-8 w-24 rounded-md border bg-background px-2 text-sm"
              />
            </label>
            <Button size="sm" variant="outline" disabled={retentionBusy} onClick={() => void previewRetention()}>
              {retentionBusy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t("tasks.retentionPreview")}
            </Button>
            <Button
              size="sm"
              variant="destructive"
              disabled={retentionBusy || (retentionReport !== null && retentionReport.candidates === 0)}
              onClick={() => void executeRetentionPrune()}
            >
              {t("tasks.retentionRun")}
            </Button>
            {retentionReport && (
              <span className="text-xs text-muted-foreground">
                {t("tasks.retentionCandidates", {
                  n: retentionReport.candidates,
                  cutoff: formatTimestamp(retentionReport.cutoff),
                })}
              </span>
            )}
          </CardContent>
        </Card>
      )}

      {!compact && summary && (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <Card
            className="cursor-pointer transition hover:border-primary/40"
            onClick={() => {
              setStatus("active");
              setLimit(50);
            }}
          >
            <CardContent className="p-4">
              <p className="text-xs text-muted-foreground">{t("tasks.kpiActive")}</p>
              <p className="mt-1 text-2xl font-semibold tabular-nums">{summary.active}</p>
              <p className="mt-1 text-xs text-muted-foreground">
                {t("tasks.kpiActiveHint", { running: summary.running, queued: summary.queued })}
              </p>
            </CardContent>
          </Card>
          <Card
            className="cursor-pointer transition hover:border-destructive/40"
            onClick={() => {
              setStatus("failed");
              setLimit(50);
            }}
          >
            <CardContent className="p-4">
              <p className="text-xs text-muted-foreground">{t("tasks.kpiFailed24h")}</p>
              <p className={`mt-1 text-2xl font-semibold tabular-nums ${summary.failed24h > 0 ? "text-destructive" : ""}`}>
                {summary.failed24h}
              </p>
              <p className="mt-1 text-xs text-muted-foreground">
                {t("tasks.kpiFailedTotal", { n: summary.failed + summary.interrupted })}
              </p>
            </CardContent>
          </Card>
          <Card>
            <CardContent className="p-4">
              <p className="text-xs text-muted-foreground">{t("tasks.kpiSuccessRate")}</p>
              <p className="mt-1 text-2xl font-semibold tabular-nums">{summary.successRate.toFixed(1)}%</p>
              <p className="mt-1 text-xs text-muted-foreground">{t("tasks.kpiTotalTasks", { n: summary.total })}</p>
            </CardContent>
          </Card>
          <Card>
            <CardContent className="p-4">
              <p className="text-xs text-muted-foreground">{t("tasks.kpiDuration")}</p>
              <p className="mt-1 text-2xl font-semibold tabular-nums">
                {formatDurationMs(summary.avgDurationMs)} / {formatDurationMs(summary.p95DurationMs)}
              </p>
              <p className="mt-1 text-xs text-muted-foreground">
                {t("tasks.kpiCompleted24h", { n: summary.completed24h })}
              </p>
            </CardContent>
          </Card>
        </div>
      )}

      {!compact && <AIRunsCard hostName={(id) => (id ? hostNames.get(id) : undefined)} />}

      <div className="grid gap-4 lg:grid-cols-[1fr_1.25fr]">
        <Card>
          <CardHeader className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <Input
                value={query}
                onChange={(event) => {
                  setQuery(event.target.value);
                  setLimit(50);
                }}
                placeholder={t("tasks.searchPlaceholder")}
                aria-label={t("core.search")}
                className="h-9 min-w-[160px] flex-1 rounded-lg border bg-background px-3 text-sm"
              />
              <Select
                value={source}
                onChange={(event) => {
                  setSource(event.target.value);
                  setLimit(50);
                }}
                aria-label={t("tasks.category")}
                className="h-9 w-auto rounded-lg border bg-background px-2 text-sm"
              >
                <option value="">{t("tasks.allCategories")}</option>
                {TASK_SOURCES.map((key) => (
                  <option key={key} value={key}>
                    {taskSourceLabel(key)}
                  </option>
                ))}
              </Select>
              <Select
                value={hostFilter}
                onChange={(event) => {
                  setHostFilter(event.target.value);
                  setLimit(50);
                }}
                aria-label={t("tasks.host")}
                className="h-9 w-auto max-w-[160px] rounded-lg border bg-background px-2 text-sm"
              >
                <option value="">{t("tasks.allHosts")}</option>
                {hostRows.map((host) => (
                  <option key={String(host.id)} value={String(host.id)}>
                    {value(host, "name", "hostname", "id")}
                  </option>
                ))}
              </Select>
              <Select
                value={since}
                onChange={(event) => {
                  setSince(event.target.value);
                  setLimit(50);
                }}
                aria-label={t("tasks.allTime")}
                className="h-9 w-auto rounded-lg border bg-background px-2 text-sm"
              >
                <option value="">{t("tasks.allTime")}</option>
                <option value="24h">{t("tasks.last24h")}</option>
                <option value="7d">{t("tasks.last7d")}</option>
                <option value="30d">{t("tasks.last30d")}</option>
              </Select>
              {compact && (
                <Button variant="outline" size="sm" onClick={reloadAll} aria-label={t("common.refresh")}>
                  <RefreshCw className="h-4 w-4" />
                </Button>
              )}
            </div>
            <div className="flex flex-wrap gap-1">
              {statuses.map(([key, label]) => (
                <PlainButton
                  key={key || "all"}
                  type="button"
                  onClick={() => {
                    setStatus(key);
                    setLimit(50);
                  }}
                  className={`h-7 rounded-full border px-2.5 text-xs ${
                    status === key
                      ? "border-primary bg-primary text-primary-foreground"
                      : "bg-card hover:bg-muted"
                  }`}
                >
                  {label}
                </PlainButton>
              ))}
            </div>
            {selectedIds.size > 0 && (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border bg-muted/40 px-3 py-2 text-xs">
                <span className="font-medium">{t("tasks.selectedCount", { n: selectedIds.size })}</span>
                <div className="flex flex-wrap items-center gap-1.5">
                  <Button size="sm" variant="outline" disabled={bulkBusy} onClick={() => void runBulk("cancel")}>
                    {t("tasks.bulkCancel")}
                  </Button>
                  <Button size="sm" variant="outline" disabled={bulkBusy} onClick={() => void runBulk("retry")}>
                    {t("tasks.bulkRetry")}
                  </Button>
                  <Button size="sm" variant="destructive" disabled={bulkBusy} onClick={() => void runBulk("delete")}>
                    {t("tasks.bulkDelete")}
                  </Button>
                  <PlainButton
                    type="button"
                    className="px-2 text-muted-foreground hover:text-foreground"
                    onClick={() => setSelectedIds(new Set())}
                  >
                    {t("tasks.clearSelection")}
                  </PlainButton>
                </div>
              </div>
            )}
          </CardHeader>
          <CardContent>
            {tasks.loading && !list.length ? (
              <LoadingState />
            ) : tasks.error ? (
              <ErrorNotice error={tasks.error} onRetry={tasks.reload} />
            ) : !list.length ? (
              <EmptyState
                title={query || status || source || hostFilter || since ? t("tasks.noMatch") : t("tasks.emptyTitle")}
                hint={t("tasks.emptyHint")}
              />
            ) : (
              <div>
                <div className="mb-1 flex items-center justify-between px-2 text-xs text-muted-foreground">
                  <PlainButton type="button" className="hover:text-foreground" onClick={selectAllVisible}>
                    {t("tasks.selectAll")}
                  </PlainButton>
                  <span>{total}</span>
                </div>
                <div className="divide-y">
                  {list.map((item, index) => {
                    const id = value(item, "id");
                    const itemStatus = value(item, "status");
                    const host = hostNames.get(String(item.hostId));
                    const attempt = Number(item.attempt || 1);
                    const checked = id !== "—" && selectedIds.has(id);
                    return (
                      <div
                        key={id === "—" ? index : id}
                        className={`flex items-start gap-2 px-2 py-2.5 text-sm hover:bg-muted/50 ${
                          id === selectedId ? "bg-muted/60" : ""
                        }`}
                      >
                        {id !== "—" && (
                          <PlainButton
                            type="button"
                            role="checkbox"
                            aria-checked={checked}
                            aria-label={taskTitle(value(item, "name", "id"))}
                            onClick={() => toggleSelect(id)}
                            className={`mt-1 flex h-4 w-4 shrink-0 items-center justify-center rounded border ${
                              checked
                                ? "border-primary bg-primary text-primary-foreground"
                                : "border-input bg-background hover:bg-muted"
                            }`}
                          >
                            {checked && <CheckCircle2 className="h-3 w-3" />}
                          </PlainButton>
                        )}
                        <PlainButton
                          type="button"
                          className="flex min-w-0 flex-1 items-start gap-2 text-left"
                          onClick={() => id !== "—" && selectTask(id)}
                        >
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center gap-1.5">
                              <p className="truncate font-medium" title={value(item, "name")}>
                                {taskTitle(value(item, "name", "id"))}
                              </p>
                              {attempt > 1 && (
                                <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-xs font-medium text-muted-foreground">
                                  #{attempt}
                                </span>
                              )}
                            </div>
                            <p className="truncate text-xs text-muted-foreground">
                              {[
                                host,
                                taskSourceLabel(value(item, "source")),
                                formatTimestamp(item.createdAt),
                              ]
                                .filter((part) => part && part !== "—")
                                .join(" · ")}
                            </p>
                          </div>
                          <Badge variant={variant(itemStatus)}>{statusLabel(itemStatus, t)}</Badge>
                        </PlainButton>
                      </div>
                    );
                  })}
                  {total > list.length && (
                    <div className="pt-3 text-center">
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={tasks.loading}
                        onClick={() => setLimit((current) => current + 50)}
                      >
                        {tasks.loading && <Loader2 className="h-4 w-4 animate-spin" />}
                        {t("tasks.loadMore", { n: total })}
                      </Button>
                    </div>
                  )}
                </div>
              </div>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-start justify-between gap-2">
              <div className="min-w-0 flex-1">
                <CardTitle className="truncate">
                  {task ? taskTitle(value(task, "name", "id")) : t("tasks.detailsTitle")}
                </CardTitle>
                {task && (
                  <CardDescription className="mt-0.5 flex flex-wrap items-center gap-2">
                    <span>{statusLabel(taskStatus, t)}</span>
                    {value(task, "progress") !== "—" && taskIsActive(taskStatus) && (
                      <span>· {value(task, "progress")}%</span>
                    )}
                    {taskDuration(task.startedAt, task.finishedAt) && (
                      <span>· {taskDuration(task.startedAt, task.finishedAt)}</span>
                    )}
                  </CardDescription>
                )}
              </div>
              <div className="flex flex-wrap shrink-0 gap-1.5">
                {task && taskStatus === "running" && (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={Boolean(busyAction)}
                    onClick={() => void taskAction("pause")}
                  >
                    <Pause className="h-3.5 w-3.5" />
                    {t("tasks.pause")}
                  </Button>
                )}
                {task && taskStatus === "paused" && (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={Boolean(busyAction)}
                    onClick={() => void taskAction("resume")}
                  >
                    <Play className="h-3.5 w-3.5" />
                    {t("tasks.resume")}
                  </Button>
                )}
                {task && !isTerminal && (
                  <Button
                    size="sm"
                    variant={confirmAction === "cancel" ? "destructive" : "outline"}
                    disabled={Boolean(busyAction) || taskStatus === "cancelling"}
                    onClick={() => void taskAction("cancel")}
                  >
                    {busyAction === "cancel" ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <Square className="h-3.5 w-3.5" />
                    )}
                    {confirmAction === "cancel" ? t("tasks.confirmCancelHint") : t("core.cancelTask")}
                  </Button>
                )}
                {task &&
                  ["failed", "error", "cancelled", "interrupted"].some((item) =>
                    taskStatus.includes(item),
                  ) && (
                    <Button
                      size="sm"
                      disabled={Boolean(busyAction)}
                      onClick={() => void taskAction("retry")}
                    >
                      {busyAction === "retry" ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <RotateCcw className="h-3.5 w-3.5" />
                      )}
                      {t("core.retry")}
                    </Button>
                  )}
                {task && isTerminal && (
                  <Button
                    size="sm"
                    variant={confirmAction === "delete" ? "destructive" : "outline"}
                    disabled={Boolean(busyAction)}
                    onClick={() => void taskAction("delete")}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    {confirmAction === "delete" ? t("tasks.confirmDelete") : t("tasks.delete")}
                  </Button>
                )}
                {task &&
                  ["failed", "error", "interrupted"].some((item) => taskStatus.includes(item)) && (
                    <AskAIButton
                      hostId={value(task, "hostId") === "—" ? undefined : value(task, "hostId")}
                      prompt={() =>
                        askPrompts.task(
                          value(task, "name", "type", "id"),
                          JSON.stringify({ task: detail.data?.task, logs: logLines }, null, 2),
                        )
                      }
                    />
                  )}
              </div>
            </div>
            {task && (taskIsActive(taskStatus) || Number(task.progress || 0) > 0) && (
              <div className="mt-2 flex items-center gap-2">
                <Progress value={Math.max(0, Math.min(100, Number(task.progress || 0)))} className="h-1.5 flex-1" />
                <span className="text-xs tabular-nums text-muted-foreground">{Number(task.progress || 0)}%</span>
              </div>
            )}
          </CardHeader>
          <CardContent>
            {detail.loading && !task ? (
              <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />
            ) : detail.error ? (
              <ErrorNotice error={detail.error} onRetry={detail.reload} />
            ) : selectedId && task ? (
              <div className="space-y-4">
                <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
                  <div>
                    <dt className="text-xs text-muted-foreground">{t("tasks.host")}</dt>
                    <dd>
                      {task.hostId ? (
                        <PlainButton
                          type="button"
                          className="text-primary hover:underline"
                          onClick={() => navigateHost(String(task.hostId))}
                        >
                          {hostNames.get(String(task.hostId)) || String(task.hostId)}
                        </PlainButton>
                      ) : (
                        t("tasks.panel")
                      )}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-xs text-muted-foreground">{t("tasks.category")}</dt>
                    <dd>{taskSourceLabel(value(task, "source"))}</dd>
                  </div>
                  <div>
                    <dt className="text-xs text-muted-foreground">{t("tasks.created")}</dt>
                    <dd>{formatTimestamp(task.createdAt)}</dd>
                  </div>
                  <div>
                    <dt className="text-xs text-muted-foreground">{t("tasks.duration")}</dt>
                    <dd>{taskDuration(task.startedAt, task.finishedAt) || "—"}</dd>
                  </div>
                  <div>
                    <dt className="text-xs text-muted-foreground">{t("tasks.attempt")}</dt>
                    <dd>#{Number(task.attempt || 1)}</dd>
                  </div>
                  <div>
                    <dt className="text-xs text-muted-foreground">{t("tasks.owner")}</dt>
                    <dd className="truncate font-mono text-xs">{value(task, "userId")}</dd>
                  </div>
                  {task.retryOf && (
                    <div className="col-span-2">
                      <dt className="text-xs text-muted-foreground">{t("tasks.retryOf")}</dt>
                      <dd>
                        <PlainButton
                          type="button"
                          className="font-mono text-xs text-primary hover:underline"
                          onClick={() => selectTask(String(task.retryOf))}
                        >
                          {t("tasks.viewParent")} ({String(task.retryOf).slice(0, 8)})
                        </PlainButton>
                      </dd>
                    </div>
                  )}
                  {(Number(task.priority || 0) !== 0 || task.runAfter || task.dependsOn || Number(task.timeoutSeconds || 0) > 0) && (
                    <>
                      <div>
                        <dt className="text-xs text-muted-foreground">{t("tasks.priority")}</dt>
                        <dd>{priorityLabel(Number(task.priority || 0), t)}</dd>
                      </div>
                      {Number(task.timeoutSeconds || 0) > 0 && (
                        <div>
                          <dt className="text-xs text-muted-foreground">{t("tasks.timeoutSec")}</dt>
                          <dd>{Number(task.timeoutSeconds)}s</dd>
                        </div>
                      )}
                      {task.runAfter && (
                        <div className="col-span-2">
                          <dt className="text-xs text-muted-foreground">{t("tasks.runAfter")}</dt>
                          <dd>{formatTimestamp(task.runAfter)}</dd>
                        </div>
                      )}
                      {task.dependsOn && (
                        <div className="col-span-2">
                          <dt className="text-xs text-muted-foreground">{t("tasks.dependsOn")}</dt>
                          <dd>
                            <PlainButton
                              type="button"
                              className="font-mono text-xs text-primary hover:underline"
                              onClick={() => selectTask(String(task.dependsOn))}
                            >
                              {String(task.dependsOn)}
                            </PlainButton>
                          </dd>
                        </div>
                      )}
                    </>
                  )}
                  {value(task, "message") !== "—" && (
                    <div className="col-span-2">
                      <dt className="text-xs text-muted-foreground">{t("tasks.result")}</dt>
                      <dd className="break-words">{value(task, "message")}</dd>
                    </div>
                  )}
                  {value(task, "errorMessage") !== "—" && (
                    <div className="col-span-2">
                      <dt className="text-xs text-muted-foreground">{t("tasks.errorDetail")}</dt>
                      <dd className="break-words font-mono text-xs text-destructive">
                        {value(task, "errorMessage")}
                      </dd>
                    </div>
                  )}
                </dl>

                {["failed", "error", "interrupted"].some((item) => taskStatus.includes(item)) && (
                  <FailureReasonCard
                    sources={[
                      String(task.errorMessage || task.error || ""),
                      String(task.message || ""),
                      logLines
                        .filter(
                          (line) =>
                            line.stream === "stderr" ||
                            line.stream === "error" ||
                            /error|fail|denied|refused/i.test(String(line.message || "")),
                        )
                        .map((line) => String(line.message || "")),
                    ]}
                  />
                )}

                {taskStatus === "queued" && (
                  <div className="space-y-2 rounded-lg border bg-muted/20 p-3 text-xs">
                    <p className="font-medium text-muted-foreground">{t("tasks.scheduleEdit")}</p>
                    <div className="grid gap-2 sm:grid-cols-2">
                      <label className="space-y-1">
                        <span className="text-muted-foreground">{t("tasks.priority")}</span>
                        <Select
                          value={String(schedPriority)}
                          onChange={(e) => setSchedPriority(Number(e.target.value))}
                          className="h-8 w-full rounded-md border bg-background px-2 text-xs"
                        >
                          <option value="-10">{t("tasks.priorityLow")} (-10)</option>
                          <option value="0">{t("tasks.priorityNormal")} (0)</option>
                          <option value="10">{t("tasks.priorityHigh")} (10)</option>
                          <option value="20">{t("tasks.priorityUrgent")} (20)</option>
                        </Select>
                      </label>
                      <label className="space-y-1">
                        <span className="text-muted-foreground">{t("tasks.timeoutSec")}</span>
                        <Input
                          type="number"
                          min={0}
                          max={86400}
                          value={schedTimeout}
                          onChange={(e) => setSchedTimeout(Math.max(0, Number(e.target.value) || 0))}
                          className="h-8 rounded-md border bg-background px-2 text-xs"
                        />
                      </label>
                      <label className="space-y-1">
                        <span className="text-muted-foreground">{t("tasks.runAfter")}</span>
                        <Input
                          type="datetime-local"
                          value={schedRunAfter}
                          onChange={(e) => setSchedRunAfter(e.target.value)}
                          className="h-8 rounded-md border bg-background px-2 text-xs"
                        />
                      </label>
                      <label className="space-y-1">
                        <span className="text-muted-foreground">{t("tasks.dependsOn")}</span>
                        <Input
                          value={schedDependsOn}
                          onChange={(e) => setSchedDependsOn(e.target.value)}
                          placeholder="task-id"
                          className="h-8 rounded-md border bg-background px-2 font-mono text-xs"
                        />
                      </label>
                    </div>
                    <Button size="sm" variant="outline" disabled={schedBusy} onClick={() => void saveTaskSchedule()}>
                      {schedBusy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                      {t("tasks.saveSchedule")}
                    </Button>
                  </div>
                )}

                {stages.length > 0 && (
                  <div>
                    <p className="mb-2 text-xs font-medium text-muted-foreground">{t("tasks.stagesTitle")}</p>
                    <ol className="space-y-2 rounded-lg border bg-muted/20 p-3">
                      {stages.map((stage) => {
                        const st = stage.status.toLowerCase();
                        return (
                          <li key={stage.sequence} className="space-y-1 text-xs">
                            <div className="flex items-center justify-between gap-2">
                              <div className="flex min-w-0 items-center gap-1.5">
                                {st === "success" ? (
                                  <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" />
                                ) : st === "failed" ? (
                                  <XCircle className="h-3.5 w-3.5 shrink-0 text-destructive" />
                                ) : st === "running" ? (
                                  <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-primary" />
                                ) : (
                                  <Clock className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                                )}
                                <span className="truncate font-medium">{stage.name}</span>
                              </div>
                              <div className="flex shrink-0 items-center gap-2 text-muted-foreground">
                                {stage.startedAt && (
                                  <span>{taskDuration(stage.startedAt, stage.finishedAt) || "—"}</span>
                                )}
                                <Badge variant={variant(stage.status)}>{statusLabel(stage.status, t)}</Badge>
                              </div>
                            </div>
                            {stage.progress > 0 && stage.progress < 100 && (
                              <Progress value={stage.progress} className="h-1" />
                            )}
                            {stage.message && (
                              <p className="pl-5 text-muted-foreground">{stage.message}</p>
                            )}
                          </li>
                        );
                      })}
                    </ol>
                  </div>
                )}

                <div>
                  <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                    <p className="text-xs font-medium text-muted-foreground">{t("tasks.logTitle")}</p>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Input
                        value={logSearch}
                        onChange={(e) => setLogSearch(e.target.value)}
                        placeholder={t("tasks.logSearchPlaceholder")}
                        className="h-7 w-40 rounded-md border bg-background px-2 text-xs"
                      />
                      <PlainButton
                        type="button"
                        onClick={() => setFollowLogs((v) => !v)}
                        className={`flex h-7 items-center gap-1 rounded-md border px-2 text-xs ${
                          followLogs ? "border-primary text-primary" : "text-muted-foreground hover:bg-muted"
                        }`}
                      >
                        <ArrowDownToLine className="h-3 w-3" />
                        {followLogs ? t("tasks.logFollowOn") : t("tasks.logFollowOff")}
                      </PlainButton>
                      <PlainButton
                        type="button"
                        onClick={() => void copyLogs()}
                        disabled={!visibleLogs.length}
                        className="flex h-7 items-center gap-1 rounded-md border px-2 text-xs text-muted-foreground hover:bg-muted disabled:opacity-40"
                      >
                        <Copy className="h-3 w-3" />
                        {t("tasks.logCopy")}
                      </PlainButton>
                      <PlainButton
                        type="button"
                        onClick={downloadLogs}
                        disabled={!visibleLogs.length}
                        className="flex h-7 items-center gap-1 rounded-md border px-2 text-xs text-muted-foreground hover:bg-muted disabled:opacity-40"
                      >
                        <Download className="h-3 w-3" />
                        {t("tasks.logDownload")}
                      </PlainButton>
                    </div>
                  </div>
                  {logs.error ? (
                    <ErrorNotice error={logs.error} onRetry={logs.reload} />
                  ) : visibleLogs.length ? (
                    <div
                      ref={logContainerRef}
                      className="max-h-[26rem] overflow-auto rounded-lg bg-muted/40 p-3 font-mono text-xs leading-relaxed"
                    >
                      {visibleLogs.map((line, i) => {
                        const isErr = line.stream === "stderr" || line.stream === "error";
                        return (
                          <div
                            key={`${line.sequence ?? i}`}
                            className={`whitespace-pre-wrap break-all ${isErr ? "text-destructive" : ""}`}
                          >
                            <span className="mr-2 select-none text-muted-foreground">
                              {clockTime(line.createdAt)}
                            </span>
                            {isErr && <span className="mr-1 font-bold">!</span>}
                            <span>{String(line.message || "")}</span>
                          </div>
                        );
                      })}
                      {hasMoreLogs && (
                        <div className="mt-2 text-center">
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={loadingMoreLogs}
                            onClick={() => void loadMoreLogs()}
                          >
                            {loadingMoreLogs && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                            {t("tasks.logLoadMore")}
                          </Button>
                        </div>
                      )}
                    </div>
                  ) : (
                    <p className="text-sm text-muted-foreground">{t("tasks.noLog")}</p>
                  )}
                </div>

                <details
                  className="text-xs"
                  open={rawOpen}
                  onToggle={(e) => setRawOpen((e.currentTarget as HTMLDetailsElement).open)}
                >
                  <summary className="cursor-pointer text-muted-foreground">{t("tasks.rawData")}</summary>
                  {rawOpen && (
                    <pre className="mt-2 max-h-80 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-3">
                      {rawJson}
                    </pre>
                  )}
                </details>
              </div>
            ) : (
              <p className="py-10 text-center text-sm text-muted-foreground">{t("tasks.pickTask")}</p>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

function priorityLabel(p: number, t: (key: string) => string) {
  if (p >= 20) return `${t("tasks.priorityUrgent")} (${p})`;
  if (p >= 10) return `${t("tasks.priorityHigh")} (${p})`;
  if (p < 0) return `${t("tasks.priorityLow")} (${p})`;
  return `${t("tasks.priorityNormal")} (${p})`;
}

function clockTime(value: unknown) {
  const date = new Date(String(value || ""));
  return Number.isNaN(date.getTime())
    ? ""
    : date.toLocaleTimeString(uiLocale(), { hour12: false });
}

function formatDurationMs(ms: number) {
  if (!ms || ms <= 0) return "—";
  if (ms < 1000) return `${ms}ms`;
  const sec = Math.round(ms / 1000);
  if (sec < 60) return `${sec}s`;
  const min = Math.floor(sec / 60);
  const rem = sec % 60;
  return rem ? `${min}m ${rem}s` : `${min}m`;
}

function downloadBlob(content: string, filename: string, mime: string) {
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  URL.revokeObjectURL(url);
}
