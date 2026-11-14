// What the software page uses: the host it works on, labels and task progress.
import { useEffect, useRef, useState } from "react";
import { v8Api, type V8Host } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useAppStore } from "@/stores/app-store";
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { useWorkbenchFocused } from "@/layouts/workbench-context";
import { Button } from "@/components/ui/button";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { useDefaultHost } from "@/lib/use-default-host";

type Row = Record<string, any>;

export function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function rows(value: unknown, key: string): Row[] {
  const data =
    value && typeof value === "object"
      ? (value as Record<string, unknown>)
      : {};
  return Array.isArray(data[key]) ? (data[key] as Row[]) : [];
}

export function display(value: unknown) {
  return value === undefined || value === null || value === ""
    ? "—"
    : typeof value === "object"
      ? JSON.stringify(value)
      : String(value);
}

export function taskIsActive(value: unknown) {
  const status = String(value || "").toLowerCase();
  return ["pending", "queued", "running", "installing", "uninstalling"].some(
    (item) => status.includes(item),
  );
}

export function useSoftwareHost(preferredHostId?: string) {
  const { t } = useI18n();
  const focused = useWorkbenchFocused();
  const { selectedHostId, setSelectedHostId } = useAppStore();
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
  const hostId = preferredHostId || selectedHostId;
  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  useEffect(() => {
    if (!focused) return;
    if (preferredHostId && preferredHostId !== selectedHostId)
      setSelectedHostId(preferredHostId, { syncUrl: false });
    else if (!hostId && fallbackHost)
      setSelectedHostId(fallbackHost.id, { syncUrl: false });
  }, [fallbackHost, focused, hostId, hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  const workspace = useV8Query(
    `software-workspace:${hostId || "none"}`,
    (signal) =>
      hostId
        ? v8Api
            .getHostWorkspace(hostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId],
    {
      enabled: Boolean(hostId),
      cacheTtlMs: 10000,
    },
  );
  const host = hosts.data?.hosts.find((item) => item.id === hostId) || workspace.data?.host;
  const capabilities = workspace.data;
  const mode = String(host?.connectionMode || "agent").toLowerCase();
  const ready = Boolean(
    hostId &&
    capabilities &&
    !workspace.error &&
    (mode === "direct" || capabilities.agent.status === "online") &&
    (mode === "direct" ||
      hasCapability(capabilities.agent.capabilities, "software")),
  );
  const availabilityState = resolveHostAvailability({
    hostsLoaded: hosts.data !== undefined,
    hostsCount: hosts.data?.hosts.length ?? 0,
    selectedHostId: hostId,
    selectedHostExists: hostId ? Boolean(host) : undefined,
    connectionMode: mode,
    hostStatus: readHostStatus(host),
    agentStatus: capabilities?.agent.status,
    capabilityReady: ready,
    capabilityKnown: Boolean(capabilities && !workspace.error),
  });
  const message = workspace.loading
    ? t("core.loading")
    : workspace.error
      ? hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "software", connectionMode: mode }) || errorMessage(workspace.error, t)
      : hostAvailabilityMessage(availabilityState, t, {
          isAdmin: true,
          capability: "software",
          connectionMode: mode,
        });
  return {
    hosts,
    host,
    hostId,
    setSelectedHostId,
    capabilities: workspace,
    ready,
    message,
    availabilityState,
  };
}

export function compatibilityLabel(status: string) {
  const names: Record<string, [string, string]> = {
    INSTALLABLE: ["当前系统可安装", "Installable here"],
    BLOCKED: ["暂不可安装", "Blocked"],
    UNSUPPORTED: ["当前系统不支持", "Not supported here"],
  };
  const name = names[status];
  return name ? localize(name[0], name[1]) : status;
}

// "CentOS 7 · amd64 · yum" instead of the raw platform record.
export function platformSummary(value: unknown) {
  if (!value || typeof value !== "object") return "";
  const platform = value as Record<string, unknown>;
  const known = (key: string) => {
    const text = String(platform[key] ?? "").trim();
    return text && text !== "unknown" ? text : "";
  };
  const system = [known("distribution"), known("distributionVersion")].filter(Boolean).join(" ");
  const parts = [system, known("architecture"), known("packageManager")].filter(Boolean);
  return parts.length ? localize("目标系统：{platform}", "Target: {platform}", { platform: parts.join(" · ") }) : localize("未识别到主机系统信息", "Host platform not detected");
}

export function checkName(name: string) {
  const names: Record<string, string> = { OS: localize("操作系统", "Operating system"), Architecture: localize("架构", "Architecture"), "Package manager": localize("包管理器", "Package manager") };
  return names[name] || name;
}

export function checkStatus(status: string) {
  const value = status.toUpperCase();
  return value === "PASS" ? localize("满足", "OK") : value === "FAIL" ? localize("不满足", "Not met") : value === "WARN" ? localize("有提示", "Warning") : status || "—";
}

export function operationLabel(operation: string) {
  const labels: Record<string, string> = { install: localize("安装", "Install"), uninstall: localize("卸载", "Uninstall"), upgrade: localize("升级", "Upgrade"), repair: localize("修复", "Repair") };
  return labels[operation] || operation;
}

export function SoftwareHostLabel({ host }: { host?: V8Host }) {
  return <span>{host?.name || host?.address || "—"}</span>;
}

export function SoftwareTaskObservation({ taskId }: { taskId: string }) {
  const { t } = useI18n();
  const logBuffer = useRef<Row[]>([]);
  const logCursor = useRef(0);
  const task = useV8Query(
    (signal) => v8Api.getSoftwareTask(taskId, { signal }).then(response => requireSuccess(response, t("core.operationFailed"))),
    [taskId], { passSignal: true },
  );
  const logs = useV8Query(
    async (signal) => {
      let cursor = logCursor.current;
      let buffer = [...logBuffer.current];
      let more = false;
      for (let page = 0; page < 4; page++) {
        const response = requireSuccess(await v8Api.getSoftwareTaskLogs(taskId, { signal, query: { after: cursor, limit: 500 } }), t("core.operationFailed"));
        const entries = rows(response, "logs");
        buffer = [...buffer, ...entries].slice(-500);
        cursor = Math.max(cursor, ...entries.map(entry => Number(entry.sequence || 0)));
        more = entries.length === 500;
        if (!more) break;
      }
      if (signal.aborted) throw new DOMException("Aborted", "AbortError");
      logCursor.current = cursor; logBuffer.current = buffer;
      return { success: true, logs: buffer, more };
    },
    [taskId], { passSignal: true },
  );
  const value = (task.data?.task || {}) as Row;
  const active = taskIsActive(value.status);
  useTaskPolling({ enabled: active, taskId, intervalMs: 3000, onPoll: () => { task.reload(); logs.reload(); } });
  const [busy, setBusy] = useState(false);
  const actionLock = useRef(false);
  const [actionError, setActionError] = useState("");
  const logRows = rows(logs.data, "logs");
  let progress: Row | undefined;
  for (const entry of logRows) {
    if (entry.stream !== "progress") continue;
    try { progress = JSON.parse(String(entry.message)); } catch { /* Old text logs remain readable below. */ }
  }
  const stages: Record<string, string> = { queued: localize("等待启动", "Waiting to start"), preflight: localize("资源与权限预检", "Resource and permission preflight"), downloading: localize("下载", "Downloading"), verifying_artifact: localize("校验下载文件", "Verifying download"), transferring: localize("传输至目标主机", "Transferring to host"), verifying_transfer: localize("目标传输校验", "Verifying transfer"), installing: localize("安装", "Installing"), verifying_runtime: localize("核验实际版本与清单", "Verifying installed version and manifest"), completed: localize("完成", "Completed"), failed: localize("失败", "Failed"), cancelled: localize("已取消", "Cancelled"), timeout: localize("超时", "Timed out") };
  const stage = String(value.phase || "queued");
  const download = progress?.stage === "downloading" && stage === "downloading";
  const downloaded = Number(progress?.downloadedBytes || 0);
  const total = Number(progress?.totalBytes || 0);
  async function act(action: "start" | "cancel") {
    if (actionLock.current) return;
    actionLock.current = true; setBusy(true); setActionError("");
    try {
      const response = action === "start" ? await v8Api.startSoftwareTask(taskId) : await v8Api.cancelSoftwareTask(taskId);
      requireSuccess(response, t("core.operationFailed"));
    } catch (error) { setActionError(localize("{error}；请查询此任务确认状态，不要重新提交安装。", "{error}; check this task's state and do not resubmit the install.", { error: errorMessage(error, t) })); }
    finally { actionLock.current = false; setBusy(false); task.reload(); logs.reload(); }
  }
  return <section className="mb-4 space-y-3 rounded-md border p-3" aria-label={localize("软件任务详情", "Software task details")}>
    <div className="flex flex-wrap items-center justify-between gap-2">
      <div className="min-w-0"><p className="break-all text-xs text-muted-foreground">{localize("任务", "Task")} {taskId} · {String(value.hostName || value.hostId || localize("等待主机信息", "waiting for host"))}</p><p role="status" className="text-sm">{stages[stage] || stage} · {statusLabel(String(value.status || "pending"), t)}</p></div>
      <div className="flex gap-2">
        <Button size="sm" variant="outline" onClick={() => { task.reload(); logs.reload(); }}>{localize("刷新原任务", "Refresh task")}</Button>
        {value.status === "pending" && <Button size="sm" disabled={busy} onClick={() => void act("start")}>{localize("继续此任务", "Continue this task")}</Button>}
        {active && <Button size="sm" variant="outline" disabled={busy || Boolean(value.cancelRequested)} onClick={() => void act("cancel")}>{value.cancelRequested ? localize("等待安全取消", "Waiting for safe cancel") : localize("请求取消", "Request cancel")}</Button>}
      </div>
    </div>
    {download && <div className="space-y-1 text-xs" role="status">
      <p>{formatBytes(downloaded)}{total > 0 ? ` / ${formatBytes(total)}` : localize(" · 总大小未知", " · total size unknown")} · {formatBytes(progress?.bytesPerSecond || 0)}/s · {localize("网络尝试 {count}", "attempt {count}", { count: progress?.attempt || 1 })}</p>
      {total > 0 && <progress className="w-full" value={downloaded} max={total} aria-label={localize("真实下载字节进度", "Downloaded bytes")} />}
      {progress?.message && <p>{String(progress.message)}</p>}
    </div>}
    {(actionError || task.error || logs.error || value.errorMessage) && <p role="alert" className="break-words text-sm text-destructive">{actionError || value.errorMessage || errorMessage(task.error || logs.error, t)}</p>}
    <p className="text-xs text-muted-foreground">{localize("离开页面不会取消已接受任务。取消为有界安全请求；终态以服务端核验为准。失败后重新安装是新任务，不等于断点续传。", "Leaving the page does not cancel an accepted task. Cancel is a bounded, safe request; the final state is what the server verifies. Reinstalling after a failure starts a new task, not a resume.")}</p>
    <pre tabIndex={0} aria-label={localize("软件任务日志", "Software task log")} className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded bg-muted p-2 text-xs">{logRows.filter(entry => entry.stream !== "progress").map(entry => `${formatTimestamp(entry.createdAt)} ${String(entry.message || "")}`).join("\n") || localize("暂无日志", "No logs yet")}</pre>
    <p className="text-xs text-muted-foreground">{localize("仅保留最近 500 条日志；完整结果可在任务中心定位。", "Only the latest 500 log lines are kept; find the full result in the task center.")}{logs.data?.more && <Button variant="outline" size="sm" onClick={logs.reload}>{localize("继续读取后续日志", "Load more logs")}</Button>}</p>
  </section>;
}
