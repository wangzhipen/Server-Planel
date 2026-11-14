// What every operations page shares: the host and its readiness, running an
// operation on it, and the page shell.
import { PageBarActions } from "@/components/page-bar-actions";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Activity, Loader2, Play, Square } from "lucide-react";
import { v8Api, type V8Host, type V8HostOperationRequest } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { useWorkbenchFocused } from "@/layouts/workbench-context";
import { Card, CardContent } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { actionLabel, statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { Select } from "@/components/ui/select";
import { useDefaultHost } from "@/lib/use-default-host";

export type JsonRecord = Record<string, unknown>;

export type ReadyProps = {
  hostId?: string;
  hostReady?: boolean;
  hostReadyMessage?: string;
};

export function record(value: unknown): JsonRecord {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as JsonRecord)
    : {};
}

export function text(value: unknown, fallback = "—") {
  return value === undefined || value === null || value === ""
    ? fallback
    : String(value);
}

export function statusVariant(value: string) {
  return ["online", "running", "active", "success", "enabled"].some((item) =>
    value.toLowerCase().includes(item),
  )
    ? ("success" as const)
    : ["failed", "error", "offline", "dead"].some((item) =>
          value.toLowerCase().includes(item),
        )
      ? ("danger" as const)
      : ("warning" as const);
}

function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function operationResponseSucceeded(
  response: JsonRecord,
  area: string,
  action: string,
) {
  if (response.success !== true) return false;
  if (area !== "processes" || action !== "terminate") return true;
  const result = record(response.result);
  const task = record(response.task);
  if (result.success === false || task.success === false) return false;
  const status = String(result.status ?? task.status ?? "")
    .toLowerCase()
    .replace(/[\s-]+/g, "_");
  // A successful HTTP/contract envelope is not proof that the executor
  // terminated the process.  Require an explicit terminal state so an
  // incomplete backend response cannot produce a false-positive toast.
  if (!status) return false;
  return [
    "success",
    "succeeded",
    "completed",
    "done",
    "terminated",
    "already_exited",
    "exited",
  ].includes(status);
}

function useOperationHost(
  preferredHostId: string | undefined,
  capability: string,
) {
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  // A page in a background tab keeps its own host to itself: it used to pull
  // the selection back to that host whenever another page changed it.
  const focused = useWorkbenchFocused();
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
  const host = hosts.data?.hosts.find((item) => item.id === hostId);
  const capabilities = useV8Query(
    (signal) =>
      hostId
        ? v8Api
            .getHostCapabilities(hostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId],
    {
      enabled: Boolean(hostId && hosts.data && host),
      passSignal: true,
      dedupKey: hostId ? `host-capabilities:${hostId}` : undefined,
      cacheTtlMs: 5000,
    },
  );
  const mode = String(host?.connectionMode || "agent").toLowerCase();
  const ready = Boolean(
    hostId &&
    capabilities.data &&
    !capabilities.error &&
    (mode === "direct" || capabilities.data.agent.status === "online") &&
    (mode === "direct" ||
      hasCapability(capabilities.data.agent.capabilities, capability)),
  );
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId: hostId,
    selectedHostExists: Boolean(host),
    connectionMode: mode,
    hostStatus: readHostStatus(host),
    agentStatus: capabilities.data?.agent.status,
    capabilityReady: ready,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const message = capabilities.loading
    ? t("core.loading")
    : capabilities.error
      ? hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability, connectionMode: mode }) || errorMessage(capabilities.error, t)
      : hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability, connectionMode: mode });
  return {
    hosts,
    host,
    hostId,
    setSelectedHostId,
    capabilities,
    ready,
    message,
  };
}

function useHostOperation(
  hostId: string | undefined,
  area: string,
  ready: boolean,
  readinessMessage: string,
  initialAction?: string,
) {
  const { t } = useI18n();
  const [output, setOutput] = useState("");
  const [result, setResult] = useState<JsonRecord>({});
  const [lastAction, setLastAction] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const actionControllerRef = useRef<AbortController>();
  const actionVersionRef = useRef(0);
  const initialActionKeyRef = useRef("");
  const lastRequestRef = useRef<{ action: string; extra: JsonRecord }>();
  const runRef = useRef<(action: string, extra?: JsonRecord) => Promise<boolean>>();
  const run = useCallback(
    async (action: string, extra: JsonRecord = {}): Promise<boolean> => {
      if (!hostId) return false;
      if (!ready) {
        setError(new Error(readinessMessage || t("core.offlineHint")));
        return false;
      }
      actionControllerRef.current?.abort();
      const controller = new AbortController();
      actionControllerRef.current = controller;
      const version = ++actionVersionRef.current;
      lastRequestRef.current = { action, extra };
      setBusy(true);
      setError(undefined);
      try {
        const response = await v8Api.runHostOperation(
          hostId,
          area,
          {
            area,
            action,
            ...extra,
          } as V8HostOperationRequest,
          { signal: controller.signal },
        );
        if (controller.signal.aborted || version !== actionVersionRef.current)
          return false;
        if (!operationResponseSucceeded(response as unknown as JsonRecord, area, action)) {
          const responseBody = record(response.result);
          const failure =
            responseBody.error ||
            responseBody.message ||
            (response as unknown as JsonRecord).error ||
            (response as unknown as JsonRecord).message;
          throw new Error(
            typeof failure === "string" && failure.trim()
              ? failure
              : t("core.operationFailed"),
          );
        }
        const result = record(response.result);
        setResult(result);
        setLastAction(action);
        const value =
          result.output ?? result.Output ?? response;
        setOutput(
          typeof value === "string" ? value : JSON.stringify(value, null, 2),
        );
        // A change (every change is confirmed) is followed by the page's
        // own read, so the list shows the new state rather than the
        // change's reply.
        if (extra.confirm === true && initialAction && action !== initialAction)
          void runRef.current?.(initialAction);
        return true;
      } catch (value) {
        if (controller.signal.aborted || version !== actionVersionRef.current)
          return false;
        setError(value);
        return false;
      } finally {
        if (version === actionVersionRef.current) {
          setBusy(false);
          if (actionControllerRef.current === controller)
            actionControllerRef.current = undefined;
        }
      }
    },
    [area, hostId, initialAction, readinessMessage, ready, t],
  );
  runRef.current = run;
  useEffect(() => {
    const key = initialAction && hostId ? `${hostId}:${initialAction}` : "";
    if (
      initialAction &&
      ready &&
      hostId &&
      !busy &&
      key !== initialActionKeyRef.current
    ) {
      initialActionKeyRef.current = key;
      void run(initialAction);
    }
  }, [busy, hostId, initialAction, ready, run]);
  useEffect(
    () => () => {
      actionVersionRef.current += 1;
      actionControllerRef.current?.abort();
      actionControllerRef.current = undefined;
    },
    [],
  );
  const retry = useCallback(
    () =>
      lastRequestRef.current
        ? run(lastRequestRef.current.action, lastRequestRef.current.extra)
        : Promise.resolve(false),
    [run],
  );
  return { output, setOutput, result, lastAction, busy, error, run, retry };
}

function Header({
  title,
  description,
  actions,
}: {
  title: string;
  description: string;
  actions?: ReactNode;
}) {
  return (
    <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
      <div>
        <p className="text-2xl font-semibold tracking-tight">{title}</p>
        <p className="mt-1 text-sm text-muted-foreground">{description}</p>
      </div>
      <PageBarActions>
        {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
      </PageBarActions>
    </div>
  );
}

function HostSelect({
  value,
  hosts,
  onChange,
}: {
  value: string;
  hosts: V8Host[];
  onChange: (value: string) => void;
}) {
  const { t } = useI18n();
  return (
    <Select
      aria-label={t("common.selectHost")}
      value={value}
      onChange={(event) => onChange(event.target.value)}
      className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
    >
      <option value="">{t("common.selectHost")}</option>
      {hosts.map((host) => (
        <option key={host.id} value={host.id}>
          {host.name || host.address}
        </option>
      ))}
    </Select>
  );
}

function Readiness({ message }: { message: string }) {
  return (
    <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30">
      <CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">
        {message}
      </CardContent>
    </Card>
  );
}

export function Busy() {
  const { t } = useI18n();
  return (
    <div className="flex justify-center py-10">
      <Loader2
        aria-label={t("core.loading")}
        className="h-5 w-5 animate-spin text-muted-foreground"
      />
    </div>
  );
}

export function Output({
  value,
  busy,
  placeholder,
}: {
  value: string;
  busy: boolean;
  placeholder: string;
}) {
  const { t } = useI18n();
  return (
    <pre className="max-h-[32rem] min-h-40 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-4 text-sm leading-6">
      {busy ? t("core.loading") : value || placeholder}
    </pre>
  );
}

export type OperationState = ReturnType<typeof useHostOperation> & ReturnType<typeof useOperationHost>;

export function Shell({
  area,
  title,
  description,
  preferredHostId,
  capability,
  requestedReady,
  requestedMessage,
  initialAction,
  children,
}: ReadyProps & {
  preferredHostId?: string;
  area: string;
  title: string;
  description: string;
  capability: string;
  requestedReady?: boolean;
  requestedMessage?: string;
  initialAction?: string;
  children: (
    state: ReturnType<typeof useHostOperation> &
      ReturnType<typeof useOperationHost>,
  ) => ReactNode;
}) {
  const { t } = useI18n();
  const state = useOperationHost(preferredHostId, capability);
  const ready = requestedReady ?? state.ready;
  const message = requestedMessage || state.message;
  const operation = useHostOperation(
    state.hostId,
    area,
    ready,
    message,
    initialAction,
  );
  const combined = { ...state, ...operation, ready, message } as ReturnType<
    typeof useHostOperation
  > &
    ReturnType<typeof useOperationHost>;
  return (
    <div className="space-y-6">
      <Header
        title={title}
        description={description}
        actions={
          !preferredHostId ? (
            <HostSelect
              value={state.hostId}
              hosts={state.hosts.data?.hosts || []}
              onChange={state.setSelectedHostId}
            />
          ) : undefined
        }
      />
      {!ready && <Readiness message={message || t("core.hostNotReady")} />}
      {children(combined)}
    </div>
  );
}

export function structuredRows(value: unknown): JsonRecord[] {
  return Array.isArray(value)
    ? value.filter((item): item is JsonRecord =>
        Boolean(item && typeof item === "object" && !Array.isArray(item)),
      )
    : [];
}

export function ServiceActionIcon({ action }: { action: string }) {
  return action === "start" ? (
    <Play className="h-4 w-4" />
  ) : action === "stop" ? (
    <Square className="h-4 w-4" />
  ) : (
    <Activity className="h-4 w-4" />
  );
}

export { actionLabel, statusLabel };
