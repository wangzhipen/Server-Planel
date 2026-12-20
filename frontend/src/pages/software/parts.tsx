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
import { useToast } from "@/components/ui/toast";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { useDefaultHost } from "@/lib/use-default-host";
import "@/i18n/pages/software-parts";
import "@/i18n/pages/market-enhancements";
import { translate } from "@/i18n";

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
  return parts.length ? translate("softwareParts.target", { platform: parts.join(" · ") }) : translate("softwareParts.hostPlatformNotDetected");
}

export function checkName(name: string) {
  const names: Record<string, string> = { OS: translate("softwareParts.operatingSystem"), Architecture: translate("softwareParts.architecture"), "Package manager": translate("softwareParts.packageManager") };
  return names[name] || name;
}

export function checkStatus(status: string) {
  const value = status.toUpperCase();
  return value === "PASS" ? translate("softwareParts.ok") : value === "FAIL" ? translate("softwareParts.notMet") : value === "WARN" ? translate("softwareParts.warning") : status || "—";
}

export function operationLabel(operation: string) {
  const labels: Record<string, string> = { install: translate("softwareParts.install"), uninstall: translate("softwareParts.uninstall"), upgrade: translate("softwareParts.upgrade"), repair: translate("softwareParts.repair") };
  return labels[operation] || operation;
}

export function SoftwareHostLabel({ host }: { host?: V8Host }) {
  return <span>{host?.name || host?.address || "—"}</span>;
}

export function SoftwareTaskObservation({ taskId }: { taskId: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const logBuffer = useRef<Row[]>([]);
  const logCursor = useRef(0);
  const preRef = useRef<HTMLPreElement>(null);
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
  useTaskPolling({ enabled: active, taskId, intervalMs: 1200, onPoll: () => { task.reload(); logs.reload(); } });
  const [busy, setBusy] = useState(false);
  const actionLock = useRef(false);
  const [actionError, setActionError] = useState("");
  const logRows = rows(logs.data, "logs");
  useEffect(() => {
    const node = preRef.current;
    if (node && node.scrollHeight - node.scrollTop - node.clientHeight < 120) {
      node.scrollTop = node.scrollHeight;
    }
  }, [logRows.length]);
  let progress: Row | undefined;
  for (const entry of logRows) {
    if (entry.stream !== "progress") continue;
    try { progress = JSON.parse(String(entry.message)); } catch { /* Old text logs remain readable below. */ }
  }
  const stages: Record<string, string> = { queued: translate("softwareParts.waitingToStart"), preflight: translate("softwareParts.resourceAndPermissionPreflight"), downloading: translate("softwareParts.downloading"), verifying_artifact: translate("softwareParts.verifyingDownload"), transferring: translate("softwareParts.transferringToHost"), verifying_transfer: translate("softwareParts.verifyingTransfer"), installing: translate("softwareParts.installing"), verifying_runtime: translate("softwareParts.verifyingInstalledVersionAnd"), completed: translate("softwareParts.completed"), failed: translate("softwareParts.failed"), cancelled: translate("softwareParts.cancelled"), timeout: translate("softwareParts.timedOut") };
  const stage = String(value.phase || "queued");
  const download = progress?.stage === "downloading" && stage === "downloading";
  const downloaded = Number(progress?.downloadedBytes || 0);
  const total = Number(progress?.totalBytes || 0);
  const logText = logRows.filter(entry => entry.stream !== "progress").map(entry => `${formatTimestamp(entry.createdAt)} ${String(entry.message || "")}`).join("\n");
  async function act(action: "start" | "cancel") {
    if (actionLock.current) return;
    actionLock.current = true; setBusy(true); setActionError("");
    try {
      const response = action === "start" ? await v8Api.startSoftwareTask(taskId) : await v8Api.cancelSoftwareTask(taskId);
      requireSuccess(response, t("core.operationFailed"));
    } catch (error) { setActionError(translate("softwareParts.checkThisTaskS", { error: errorMessage(error, t) })); }
    finally { actionLock.current = false; setBusy(false); task.reload(); logs.reload(); }
  }
  return <section className="mb-4 space-y-3 rounded-md border p-3" aria-label={translate("softwareParts.softwareTaskDetails")}>
    <div className="flex flex-wrap items-center justify-between gap-2">
      <div className="min-w-0">
        <p className="break-all text-xs text-muted-foreground">{translate("softwareParts.task")} {taskId} · {String(value.hostName || value.hostId || translate("softwareParts.waitingForHost"))}</p>
        <p role="status" className="flex flex-wrap items-center gap-2 text-sm">
          <span>{stages[stage] || stage} · {statusLabel(String(value.status || "pending"), t)}</span>
          {active && (
            <span className="inline-flex items-center gap-1 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-2 py-0.5 text-micro font-medium text-emerald-600 dark:text-emerald-400">
              <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-500" />
              {t("marketExt.classicLiveBadge")}
            </span>
          )}
        </p>
      </div>
      <div className="flex gap-2">
        <Button size="sm" variant="outline" disabled={!logText} onClick={() => void navigator.clipboard.writeText(logText).then(() => toast(t("marketExt.liveCopied"))).catch(() => undefined)}>{t("marketExt.classicCopyLog")}</Button>
        <Button size="sm" variant="outline" onClick={() => { task.reload(); logs.reload(); }}>{translate("softwareParts.refreshTask")}</Button>
        {value.status === "pending" && <Button size="sm" disabled={busy} onClick={() => void act("start")}>{translate("softwareParts.continueThisTask")}</Button>}
        {active && <Button size="sm" variant="outline" disabled={busy || Boolean(value.cancelRequested)} onClick={() => void act("cancel")}>{value.cancelRequested ? translate("softwareParts.waitingForSafeCancel") : translate("softwareParts.requestCancel")}</Button>}
      </div>
    </div>
    {download && <div className="space-y-1 text-xs" role="status">
      <p>{formatBytes(downloaded)}{total > 0 ? ` / ${formatBytes(total)}` : translate("softwareParts.totalSizeUnknown")} · {formatBytes(progress?.bytesPerSecond || 0)}/s · {translate("softwareParts.attempt", { count: progress?.attempt || 1 })}</p>
      {total > 0 && <progress className="w-full" value={downloaded} max={total} aria-label={translate("softwareParts.downloadedBytes")} />}
      {progress?.message && <p>{String(progress.message)}</p>}
    </div>}
    {(actionError || task.error || logs.error || value.errorMessage) && <p role="alert" className="break-words text-sm text-destructive">{actionError || value.errorMessage || errorMessage(task.error || logs.error, t)}</p>}
    <p className="text-xs text-muted-foreground">{translate("softwareParts.leavingThePageDoes")}</p>
    <pre ref={preRef} tabIndex={0} aria-label={translate("softwareParts.softwareTaskLog")} className="max-h-72 overflow-auto whitespace-pre-wrap break-all rounded-md border border-zinc-800 bg-zinc-950 p-3 font-mono text-xs leading-5 text-zinc-100">{logText || translate("softwareParts.noLogsYet")}</pre>
    <p className="text-xs text-muted-foreground">{translate("softwareParts.onlyTheLatest500")}{logs.data?.more && <Button variant="outline" size="sm" onClick={logs.reload}>{translate("softwareParts.loadMoreLogs")}</Button>}</p>
  </section>;
}
