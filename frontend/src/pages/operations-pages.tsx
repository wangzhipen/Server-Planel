import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import {
  Activity,
  FileText,
  Loader2,
  Play,
  RefreshCw,
  Search,
  ShieldCheck,
  Square,
  Trash2,
} from "lucide-react";
import { v8Api, type V8Host, type V8HostOperationRequest } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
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
import { Textarea } from "@/components/ui/textarea";
import { FirewallPanel, NetworkToolsPanel } from "./network-tools";
import { useI18n } from "@/i18n";
import { actionLabel, statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { formatTimestamp } from "@/lib/formatters";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";

type JsonRecord = Record<string, unknown>;
type ReadyProps = {
  hostId?: string;
  hostReady?: boolean;
  hostReadyMessage?: string;
};

function record(value: unknown): JsonRecord {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as JsonRecord)
    : {};
}
function text(value: unknown, fallback = "—") {
  return value === undefined || value === null || value === ""
    ? fallback
    : String(value);
}
function statusVariant(value: string) {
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
  useEffect(() => {
    if (preferredHostId && preferredHostId !== selectedHostId)
      setSelectedHostId(preferredHostId, { syncUrl: false });
    else if (!hostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hostId, hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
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
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const actionControllerRef = useRef<AbortController>();
  const actionVersionRef = useRef(0);
  const initialActionKeyRef = useRef("");
  const lastRequestRef = useRef<{ action: string; extra: JsonRecord }>();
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
        const value =
          result.output ?? result.Output ?? response;
        setOutput(
          typeof value === "string" ? value : JSON.stringify(value, null, 2),
        );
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
    [area, hostId, readinessMessage, ready, t],
  );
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
  return { output, setOutput, result, busy, error, run, retry };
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
      {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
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
    <select
      aria-label={t("common.selectHost")}
      value={value}
      onChange={(event) => onChange(event.target.value)}
      className="h-10 rounded-md border bg-background px-3 text-sm"
    >
      <option value="">{t("common.selectHost")}</option>
      {hosts.map((host) => (
        <option key={host.id} value={host.id}>
          {host.name || host.address}
        </option>
      ))}
    </select>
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
function Busy() {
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
function Output({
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
function Shell({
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

type ProcessRow = {
  pid: number;
  user: string;
  command: string;
  cpu: string;
  memory: string;
  startTime: string;
  elapsedSeconds: number;
  raw: string;
};

function structuredRows(value: unknown): JsonRecord[] {
  return Array.isArray(value)
    ? value.filter((item): item is JsonRecord =>
        Boolean(item && typeof item === "object" && !Array.isArray(item)),
      )
    : [];
}
function processRows(value: JsonRecord, query: string): ProcessRow[] {
  const rows = structuredRows(value.processes ?? value.Processes).map(
    (item) => ({
      pid: Number(item.pid ?? item.PID ?? 0),
      user: text(item.user ?? item.User),
      command: text(item.command ?? item.Command ?? item.name ?? item.Name),
      cpu: String(item.cpuPercent ?? item.CPUPercent ?? 0),
      memory: String(item.memoryPercent ?? item.MemoryPercent ?? 0),
      startTime: text(item.startTime ?? item.StartTime),
      elapsedSeconds: Number(item.elapsedSeconds ?? item.ElapsedSeconds ?? 0),
      raw: JSON.stringify(item),
    }),
  );
  return rows.filter(
    (row) => !query || row.raw.toLowerCase().includes(query.toLowerCase()),
  );
}

export function ProcessesPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState<ProcessRow | null>(null);
  const [sort, setSort] = useState<"cpu" | "memory">("cpu");
  const { toast } = useToast();
  return (
    <Shell
      area="processes"
      title={t("nav.processes.label")}
      description={t("core.operationDescription")}
      preferredHostId={hostId}
      capability="processes"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
      initialAction="list"
    >
      {(state) => {
        const rows = processRows(state.result, query).sort(
          (left, right) => Number(right[sort]) - Number(left[sort]),
        );
        async function terminate() {
          if (!selected || !state.hostId) return;
          const ok = await state.run("terminate", {
            pid: selected.pid,
            confirm: true,
          });
          if (ok) {
            toast(t("core.operationSuccess"));
            setSelected(null);
          }
        }
        return (
          <>
            <Card>
              <CardHeader>
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <CardTitle>{t("core.processes")}</CardTitle>
                    <CardDescription>
                      {t("core.operationDescription")}
                    </CardDescription>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <div className="relative">
                      <Search className="absolute left-2 top-2.5 h-4 w-4 text-muted-foreground" />
                      <input
                        value={query}
                        onChange={(event) => setQuery(event.target.value)}
                        placeholder={t("core.search")}
                        className="h-9 w-44 rounded-md border bg-background pl-8 pr-3 text-sm"
                      />
                    </div>
                    <Button
                      size="sm"
                      variant={sort === "cpu" ? "default" : "outline"}
                      onClick={() => setSort("cpu")}
                    >
                      {t("core.cpu")}
                    </Button>
                    <Button
                      size="sm"
                      variant={sort === "memory" ? "default" : "outline"}
                      onClick={() => setSort("memory")}
                    >
                      {t("core.memory")}
                    </Button>
                    <Button
                      variant="outline"
                      onClick={() => void state.run("list")}
                      disabled={!state.ready || state.busy}
                    >
                      <RefreshCw className="h-4 w-4" />
                      {t("core.refreshData")}
                    </Button>
                  </div>
                </div>
              </CardHeader>
              <CardContent>
                {state.error ? (
                  <div
                    className="flex flex-wrap items-center gap-3 text-sm text-red-600"
                    role="alert"
                  >
                    <span>{errorMessage(state.error, t)}</span>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => void state.retry()}
                    >
                      {t("common.retry")}
                    </Button>
                  </div>
                ) : state.busy && !state.output ? (
                  <Busy />
                ) : rows.length ? (
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t("core.pid")}</TableHead>
                        <TableHead>{t("core.user")}</TableHead>
                        <TableHead>{t("core.processName")}</TableHead>
                        <TableHead>{t("core.cpu")}</TableHead>
                        <TableHead>{t("core.memory")}</TableHead>
                        <TableHead>{t("core.startTime")}</TableHead>
                        <TableHead>{t("core.duration")}</TableHead>
                        <TableHead className="text-right">
                          {t("core.actions")}
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {rows.map((row) => (
                        <TableRow key={`${row.pid}-${row.command}`}>
                          <TableCell className="font-mono">{row.pid}</TableCell>
                          <TableCell>{row.user}</TableCell>
                          <TableCell className="font-medium">
                            {row.command}
                          </TableCell>
                          <TableCell>{row.cpu}%</TableCell>
                          <TableCell>{row.memory}%</TableCell>
                          <TableCell>{row.startTime}</TableCell>
                          <TableCell>
                            {row.elapsedSeconds
                              ? `${Math.floor(row.elapsedSeconds / 3600)}h ${Math.floor(row.elapsedSeconds / 60) % 60}m`
                              : "-"}
                          </TableCell>
                          <TableCell className="text-right">
                            <Button
                              size="sm"
                              variant="destructive"
                              onClick={() => setSelected(row)}
                              disabled={!state.ready}
                            >
                              {t("core.danger")}
                            </Button>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                ) : (
                  <Output
                    value={state.output}
                    busy={state.busy}
                    placeholder={t("core.noData")}
                  />
                )}
              </CardContent>
            </Card>
            <Dialog
              open={Boolean(selected)}
              onOpenChange={(open) => !open && setSelected(null)}
            >
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{t("core.confirmAction")}</DialogTitle>
                  <DialogDescription>
                    {t("core.terminateDescription", {
                      pid: selected?.pid || "—",
                    })}
                  </DialogDescription>
                </DialogHeader>
                <div className="flex justify-end gap-2">
                  <Button variant="outline" onClick={() => setSelected(null)}>
                    {t("common.cancel")}
                  </Button>
                  <Button
                    variant="destructive"
                    onClick={() => void terminate()}
                  >
                    {t("common.confirm")}
                  </Button>
                </div>
              </DialogContent>
            </Dialog>
          </>
        );
      }}
    </Shell>
  );
}
export function parseProcesses(output: string): ProcessRow[] {
  return output
    .split(/\r?\n/)
    .map((raw) => {
      const match = raw
        .trim()
        .match(/^(\d+)\s+(\S+)\s+(\S+)\s+([\d.]+)\s+([\d.]+)/);
      return match
        ? {
            pid: Number(match[1]),
            user: match[2],
            command: match[3],
            cpu: match[4],
            memory: match[5],
            startTime: "-",
            elapsedSeconds: 0,
            raw,
          }
        : null;
    })
    .filter((row): row is ProcessRow => Boolean(row));
}

export function PortsPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  return (
    <Shell
      area="ports"
      title={t("nav.ports.label")}
      description={t("core.portDescription")}
      preferredHostId={hostId}
      capability="network"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
      initialAction="list"
    >
      {(state) => {
        const rows = structuredRows(
          state.result.ports ?? state.result.Ports,
        ).filter(
          (item) =>
            !query ||
            JSON.stringify(item).toLowerCase().includes(query.toLowerCase()),
        );
        return (
          <Card>
            <CardHeader>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <CardTitle>{t("nav.ports.label")}</CardTitle>
                  <CardDescription>
                    {t("core.normalizedByAdapter")}
                  </CardDescription>
                </div>
                <div className="flex gap-2">
                  <input
                    value={query}
                    onChange={(event) => setQuery(event.target.value)}
                    placeholder={t("core.search")}
                    className="h-9 w-44 rounded-md border bg-background px-3 text-sm"
                  />
                  <Button
                    variant="outline"
                    onClick={() => void state.run("list")}
                    disabled={!state.ready || state.busy}
                  >
                    <RefreshCw className="h-4 w-4" />
                    {t("core.refreshData")}
                  </Button>
                  <Button
                    variant="outline"
                    onClick={() => void state.run("connections")}
                    disabled={!state.ready || state.busy}
                  >
                    {t("core.connections")}
                  </Button>
                </div>
              </div>
            </CardHeader>
            <CardContent>
              {state.error ? (
                <p className="text-sm text-red-600">
                  {errorMessage(state.error, t)}
                </p>
              ) : state.busy && !state.output ? (
                <Busy />
              ) : rows.length ? (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("core.protocol")}</TableHead>
                      <TableHead>{t("core.localAddress")}</TableHead>
                      <TableHead>{t("core.port")}</TableHead>
                      <TableHead>{t("common.status")}</TableHead>
                      <TableHead>PID</TableHead>
                      <TableHead>{t("core.processName")}</TableHead>
                      <TableHead>{t("core.remoteAddress")}</TableHead>
                      <TableHead>{t("core.remotePort")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {rows.map((row, index) => (
                      <TableRow
                        key={`${String(row.protocol)}-${String(row.localPort)}-${index}`}
                      >
                        <TableCell>
                          {text(row.protocol ?? row.Protocol)}
                        </TableCell>
                        <TableCell className="font-mono">
                          {text(row.localAddress ?? row.LocalAddress)}
                        </TableCell>
                        <TableCell className="font-mono">
                          {text(row.localPort ?? row.LocalPort)}
                        </TableCell>
                        <TableCell>{text(row.state ?? row.State)}</TableCell>
                        <TableCell className="font-mono">
                          {text(row.pid ?? row.PID)}
                        </TableCell>
                        <TableCell>
                          {text(row.process ?? row.Process)}
                        </TableCell>
                        <TableCell className="font-mono">
                          {text(row.remoteAddress ?? row.RemoteAddress)}
                        </TableCell>
                        <TableCell className="font-mono">
                          {text(row.remotePort ?? row.RemotePort)}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              ) : (
                <Output
                  value={state.output}
                  busy={state.busy}
                  placeholder={t("core.noData")}
                />
              )}
            </CardContent>
          </Card>
        );
      }}
    </Shell>
  );
}

function NetworkOutputPage({
  area,
  titleKey,
  description,
  capability,
  hostId,
  hostReady,
  hostReadyMessage,
  actions,
}: ReadyProps & {
  area: string;
  titleKey: string;
  description: string;
  capability: string;
  actions: string[];
}) {
  const { t, tx } = useI18n();
  return (
    <Shell
      area={area}
      title={t(titleKey)}
      description={description}
      preferredHostId={hostId}
      capability={capability}
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
      initialAction={actions[0]}
    >
      {(state) => {
        return (
          <>
          <Card>
            <CardHeader>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <CardTitle>{t(titleKey)}</CardTitle>
                  <CardDescription>
                    {t("core.realData")} · {t("common.permission")} +{" "}
                    {t("common.audit")}
                  </CardDescription>
                </div>
                <div className="flex gap-2">
                  {actions.map((action) => (
                    <Button
                      key={action}
                      size="sm"
                      variant={
                        state.output && action === actions[0]
                          ? "default"
                          : "outline"
                      }
                      disabled={!state.ready || state.busy}
                      onClick={() => void state.run(action)}
                    >
                    {networkActionLabel(action, tx) || (action === "connections" ? t("core.connections") : t("core.list"))}
                    </Button>
                  ))}
                  <Button
                    variant="outline"
                    onClick={() => void state.run(actions[0])}
                    disabled={!state.ready || state.busy}
                  >
                    <RefreshCw className="h-4 w-4" />
                    {t("core.refreshData")}
                  </Button>
                </div>
              </div>
            </CardHeader>
            <CardContent>
              <Output
                value={state.output}
                busy={state.busy}
                placeholder={t("core.noData")}
              />
            </CardContent>
          </Card>
          {area === "network" ? <>
            <NetworkToolsPanel hostId={state.hostId} enabled={state.ready} />
            <FirewallPanel hostId={state.hostId} enabled={state.ready} />
          </> : null}
          </>
        );
      }}
    </Shell>
  );
}

function networkActionLabel(action: string, tx: (zh: string, en: string) => string) {
  const labels: Record<string, [string, string]> = { status: ["概览", "Overview"], interfaces: ["网卡", "Interfaces"], routes: ["路由", "Routes"], dns: ["DNS", "DNS"], ports: ["监听端口", "Listening ports"], connections: ["连接", "Connections"] };
  const label = labels[action];
  return label ? tx(label[0], label[1]) : "";
}

export function NetworkPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  return (
    <NetworkOutputPage
      area="network"
      titleKey="nav.network.label"
      description={t("core.networkDescription")}
      capability="network"
      hostId={hostId}
      hostReady={hostReady}
      hostReadyMessage={hostReadyMessage}
      actions={[
        "status",
        "interfaces",
        "routes",
        "dns",
        "ports",
        "connections",
      ]}
    />
  );
}

export function CronPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  const [name, setName] = useState("");
  const [schedule, setSchedule] = useState("*/5 * * * *");
  const [command, setCommand] = useState("echo server-panel");
  const [scope, setScope] = useState("user");
  const { toast } = useToast();
  return (
    <Shell
      area="cron"
      title={t("nav.cron.label")}
      description={t("core.cronLegacyDescription")}
      preferredHostId={hostId}
      capability="cron"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
    >
      {(state) => {
        useEffect(() => {
          if (state.ready && state.hostId && !state.output)
            void state.run("list");
        }, [state.hostId, state.output, state.ready, state.run]);
        async function submit(event: FormEvent) {
          event.preventDefault();
          await state.run("create", {
            name,
            schedule,
            command,
            scope,
            user: scope === "system" ? "root" : "",
            confirm: true,
          });
          toast(t("core.operationSuccess"));
        }
        return (
          <>
            <Card>
              <CardHeader>
                <CardTitle>{t("core.create")}</CardTitle>
                <CardDescription>
                  {t("core.cronBackendValidation")}
                </CardDescription>
              </CardHeader>
              <CardContent>
                <form className="grid gap-3 md:grid-cols-5" onSubmit={submit}>
                  <input
                    required
                    value={name}
                    onChange={(event) => setName(event.target.value)}
                    placeholder={t("core.taskName")}
                    className="h-10 rounded-md border bg-background px-3 text-sm"
                  />
                  <input
                    required
                    value={schedule}
                    onChange={(event) => setSchedule(event.target.value)}
                    placeholder="*/5 * * * *"
                    className="h-10 rounded-md border bg-background px-3 font-mono text-sm"
                  />
                  <input
                    required
                    value={command}
                    onChange={(event) => setCommand(event.target.value)}
                    placeholder="echo server-panel"
                    className="h-10 rounded-md border bg-background px-3 font-mono text-sm"
                  />
                  <select
                    value={scope}
                    onChange={(event) => setScope(event.target.value)}
                    className="h-10 rounded-md border bg-background px-3 text-sm"
                  >
                    <option value="user">{t("core.userScope")}</option>
                    <option value="system">{t("core.systemScope")}</option>
                  </select>
                  <Button type="submit" disabled={!state.ready || state.busy}>
                    <Play className="h-4 w-4" />
                    {t("core.create")}
                  </Button>
                </form>
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <div className="flex items-center justify-between">
                  <div>
                    <CardTitle>{t("core.list")}</CardTitle>
                    <CardDescription>
                      {t("core.cronOutputDescription")}
                    </CardDescription>
                  </div>
                  <Button
                    variant="outline"
                    onClick={() => void state.run("list")}
                    disabled={!state.ready || state.busy}
                  >
                    <RefreshCw className="h-4 w-4" />
                    {t("core.refreshData")}
                  </Button>
                </div>
              </CardHeader>
              <CardContent>
                {state.error ? (
                  <p className="text-sm text-red-600" role="alert">
                    {errorMessage(state.error, t)}
                  </p>
                ) : (
                  <Output
                    value={state.output}
                    busy={state.busy}
                    placeholder={t("core.noData")}
                  />
                )}
                <div className="mt-4 flex flex-wrap gap-2">
                  <Button
                    variant="outline"
                    onClick={() => void state.run("logs")}
                    disabled={!state.ready || state.busy}
                  >
                    <FileText className="h-4 w-4" />
                    {t("core.serviceLogs")}
                  </Button>
                  {name && (
                    <>
                      <Button
                        variant="outline"
                        onClick={() =>
                          void state.run("run", {
                            name,
                            command,
                            confirm: true,
                          })
                        }
                        disabled={!state.ready || state.busy}
                      >
                        {t("common.execute")}
                      </Button>
                      <Button
                        variant="destructive"
                        onClick={() =>
                          void state.run("delete", {
                            name,
                            scope,
                            confirm: true,
                          })
                        }
                        disabled={!state.ready || state.busy}
                      >
                        <Trash2 className="h-4 w-4" />
                        {t("core.delete")}
                      </Button>
                    </>
                  )}
                </div>
              </CardContent>
            </Card>
          </>
        );
      }}
    </Shell>
  );
}

export function WebsitePage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  const [domain, setDomain] = useState("");
  const [root, setRoot] = useState("/var/www/example");
  const [proxy, setProxy] = useState("");
  const [pending, setPending] = useState<string | null>(null);
  const { toast } = useToast();
  return (
    <Shell
      area="website"
      title={t("nav.websites.label")}
      description={t("core.websiteLegacyDescription")}
      preferredHostId={hostId}
      capability="website"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
    >
      {(state) => {
        useEffect(() => {
          if (state.ready && state.hostId && !state.output)
            void state.run("list");
        }, [state.hostId, state.output, state.ready, state.run]);
        async function create(event: FormEvent) {
          event.preventDefault();
          await state.run("create", { domain, root, proxy, confirm: true });
          toast(t("core.operationSuccess"));
        }
        return (
          <>
            <Card>
              <CardHeader>
                <CardTitle>{t("core.create")}</CardTitle>
                <CardDescription>
                  {t("core.websiteRootProxyValidation")}
                </CardDescription>
              </CardHeader>
              <CardContent>
                <form className="grid gap-3 md:grid-cols-4" onSubmit={create}>
                  <input
                    required
                    value={domain}
                    onChange={(event) => setDomain(event.target.value)}
                    placeholder={t("core.domain")}
                    className="h-10 rounded-md border bg-background px-3 text-sm"
                  />
                  <input
                    value={root}
                    onChange={(event) => setRoot(event.target.value)}
                    placeholder={t("core.root")}
                    className="h-10 rounded-md border bg-background px-3 text-sm"
                  />
                  <input
                    value={proxy}
                    onChange={(event) => setProxy(event.target.value)}
                    placeholder={t("core.optionalProxyAddress")}
                    className="h-10 rounded-md border bg-background px-3 text-sm"
                  />
                  <Button type="submit" disabled={!state.ready || state.busy}>
                    {t("core.create")}
                  </Button>
                </form>
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <div className="flex items-center justify-between">
                  <div>
                    <CardTitle>{t("core.list")}</CardTitle>
                    <CardDescription>
                      {t("core.websiteConfigDescription")}
                    </CardDescription>
                  </div>
                  <Button
                    variant="outline"
                    onClick={() => void state.run("list")}
                    disabled={!state.ready || state.busy}
                  >
                    <RefreshCw className="h-4 w-4" />
                    {t("core.refreshData")}
                  </Button>
                </div>
              </CardHeader>
              <CardContent>
                {state.error ? (
                  <p className="text-sm text-red-600" role="alert">
                    {errorMessage(state.error, t)}
                  </p>
                ) : (
                  <Output
                    value={state.output}
                    busy={state.busy}
                    placeholder={t("core.noData")}
                  />
                )}
                <div className="mt-4 flex flex-wrap gap-2">
                  <Button
                    variant="outline"
                    onClick={() => void state.run("status")}
                    disabled={!state.ready || state.busy}
                  >
                    <ShieldCheck className="h-4 w-4" />
                    {t("core.checkStatus")}
                  </Button>
                  {domain &&
                    ["config", "access_logs", "error_logs", "ssl_status"].map(
                      (action) => (
                        <Button
                          key={action}
                          size="sm"
                          variant="outline"
                          onClick={() => void state.run(action, { domain })}
                          disabled={!state.ready || state.busy}
                        >
                          {action === "config"
                            ? t("core.viewConfiguration")
                            : action === "access_logs"
                              ? t("core.accessLogs")
                              : action === "error_logs"
                                ? t("core.errorLogs")
                                : t("core.sslStatus")}
                        </Button>
                      ),
                    )}
                  {domain && (
                    <Button
                      variant="destructive"
                      onClick={() => setPending("delete")}
                      disabled={!state.ready || state.busy}
                    >
                      {t("core.delete")}
                    </Button>
                  )}
                </div>
              </CardContent>
            </Card>
            <WebsiteSslCard output={state.output} />
            <Dialog
              open={Boolean(pending)}
              onOpenChange={(open) => !open && setPending(null)}
            >
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{t("core.confirmAction")}</DialogTitle>
                  <DialogDescription>
                    {t("core.websiteConfirmDescription")}
                  </DialogDescription>
                </DialogHeader>
                <div className="flex justify-end gap-2">
                  <Button variant="outline" onClick={() => setPending(null)}>
                    {t("common.cancel")}
                  </Button>
                  <Button
                    variant={pending === "delete" ? "destructive" : "default"}
                    onClick={() => {
                      void state.run(pending || "delete", {
                        domain,
                        confirm: true,
                      });
                      setPending(null);
                    }}
                  >
                    {t("common.confirm")}
                  </Button>
                </div>
              </DialogContent>
            </Dialog>
          </>
        );
      }}
    </Shell>
  );
}

export function DatabasePage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  return (
    <Shell
      area="database"
      title={t("nav.database.label")}
      description={t("core.databaseStatusDescription")}
      preferredHostId={hostId}
      capability="database"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
    >
      {(state) => {
        useEffect(() => {
          if (state.ready && state.hostId && !state.output)
            void state.run("status");
        }, [state.hostId, state.output, state.ready, state.run]);
        return (
          <Card>
            <CardHeader>
              <div className="flex items-center justify-between">
                <div>
                  <CardTitle>{t("core.database")}</CardTitle>
                  <CardDescription>
                    {t("core.databaseReadOnlyDescription")}
                  </CardDescription>
                </div>
                <Button
                  variant="outline"
                  onClick={() => void state.run("status")}
                  disabled={!state.ready || state.busy}
                >
                  <RefreshCw className="h-4 w-4" />
                  {t("core.refreshData")}
                </Button>
              </div>
            </CardHeader>
            <CardContent>
              <Output
                value={state.output}
                busy={state.busy}
                placeholder={t("core.noData")}
              />
            </CardContent>
          </Card>
        );
      }}
    </Shell>
  );
}

export function SecurityPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  return (
    <Shell
      area="security"
      title={t("core.securityTitle")}
      description={t("core.securityDescription")}
      preferredHostId={hostId}
      capability="monitoring"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
    >
      {(state) => {
        useEffect(() => {
          if (state.ready && state.hostId && !state.output)
            void state.run("scan");
        }, [state.hostId, state.output, state.ready, state.run]);
        return (
          <Card>
            <CardHeader>
              <div className="flex items-center justify-between">
                <CardTitle>{t("core.realData")}</CardTitle>
                <Button
                  variant="outline"
                  onClick={() => void state.run("scan")}
                  disabled={!state.ready || state.busy}
                >
                  <RefreshCw className="h-4 w-4" />
                  {t("core.refreshData")}
                </Button>
              </div>
            </CardHeader>
            <CardContent>
              <Output
                value={state.output}
                busy={state.busy}
                placeholder={t("core.noData")}
              />
            </CardContent>
          </Card>
        );
      }}
    </Shell>
  );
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
export { actionLabel, statusLabel, statusVariant };

export function ProductCronPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [name, setName] = useState("");
  const [schedule, setSchedule] = useState("0 2 * * *");
  const [command, setCommand] = useState("echo health-check");
  const [scope, setScope] = useState("user");
  const [pending, setPending] = useState<
    "create" | "update" | "run" | "delete" | "enable" | "disable" | null
  >(null);
  const scheduleValid = cronExpressionValid(schedule);
  return (
    <Shell
      area="cron"
      title={t("nav.cron.label")}
      description={t("core.cronDescription")}
      preferredHostId={hostId}
      capability="cron"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
      initialAction="list"
    >
      {(state) => {
        async function submit(
          action: "create" | "update" | "delete" | "run" | "enable" | "disable",
        ) {
          const ok = await state.run(action, {
            name,
            schedule,
            command,
            scope,
            user: scope === "system" ? "root" : "",
            confirm: true,
          });
          if (ok) toast(t("core.operationSuccess"));
          setPending(null);
        }
        function request(action: typeof pending) {
          if (action) setPending(action);
        }
        function onSubmit(event: FormEvent) {
          event.preventDefault();
          request("create");
        }
        return (
          <>
            <Card>
              <CardHeader>
                <CardTitle>
                  {t("core.create")} / {t("core.editEntry")}
                </CardTitle>
                <CardDescription>
                  {t("core.cronSummary", {
                    summary: cronSummary(schedule, language),
                  })}{" "}
                  {t(scheduleValid ? "core.cronValid" : "core.cronInvalid")}{" "}
                  {t("core.cronAuditHint")}
                </CardDescription>
              </CardHeader>
              <CardContent>
                <form className="grid gap-3 md:grid-cols-5" onSubmit={onSubmit}>
                  <input
                    required
                    value={name}
                    onChange={(event) => setName(event.target.value)}
                    placeholder={t("core.taskName")}
                    className="h-10 rounded-md border bg-background px-3 text-sm"
                  />
                  <input
                    required
                    value={schedule}
                    onChange={(event) => setSchedule(event.target.value)}
                    placeholder="0 2 * * *"
                    className="h-10 rounded-md border bg-background px-3 font-mono text-sm"
                  />
                  {!scheduleValid && (
                    <p
                      className="text-sm text-red-600 md:col-span-5"
                      role="alert"
                    >
                      {t("core.cronInvalid")}
                    </p>
                  )}
                  <input
                    required
                    value={command}
                    onChange={(event) => setCommand(event.target.value)}
                    placeholder="echo health-check"
                    className="h-10 rounded-md border bg-background px-3 font-mono text-sm"
                  />
                  <select
                    value={scope}
                    onChange={(event) => setScope(event.target.value)}
                    className="h-10 rounded-md border bg-background px-3 text-sm"
                  >
                    <option value="user">{t("core.userScope")}</option>
                    <option value="system">{t("core.systemScope")}</option>
                  </select>
                  <Button
                    type="submit"
                    disabled={!state.ready || state.busy || !scheduleValid}
                  >
                    {t("core.create")}
                  </Button>
                </form>
                <div className="mt-3 flex flex-wrap gap-2">
                  <Button
                    variant="outline"
                    onClick={() => request("update")}
                    disabled={
                      !state.ready || state.busy || !name || !scheduleValid
                    }
                  >
                    {t("core.update")}
                  </Button>
                  <Button
                    variant="outline"
                    onClick={() => request("enable")}
                    disabled={!state.ready || state.busy || !name}
                  >
                  {t("core.enable")}
                  </Button>
                  <Button
                    variant="outline"
                    onClick={() => request("disable")}
                    disabled={!state.ready || state.busy || !name}
                  >
                    {t("core.disable")}
                  </Button>
                  <Button
                    variant="outline"
                    onClick={() => request("run")}
                    disabled={!state.ready || state.busy || !name}
                  >
                    {t("core.runNow")}
                  </Button>
                  <Button
                    variant="destructive"
                    onClick={() => request("delete")}
                    disabled={!state.ready || state.busy || !name}
                  >
                    <Trash2 className="h-4 w-4" />
                    {t("core.delete")}
                  </Button>
                </div>
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <div className="flex items-center justify-between">
                  <div>
                    <CardTitle>{t("core.list")}</CardTitle>
                    <CardDescription>
                      {t("core.cronDataDescription")}
                    </CardDescription>
                  </div>
                  <div className="flex gap-2">
                    <Button
                      variant="outline"
                      onClick={() => void state.run("list")}
                      disabled={!state.ready || state.busy}
                    >
                      {t("core.refreshData")}
                    </Button>
                    <Button
                      variant="outline"
                      onClick={() => void state.run("logs")}
                      disabled={!state.ready || state.busy}
                    >
                      {t("core.serviceLogs")}
                    </Button>
                  </div>
                </div>
              </CardHeader>
              <CardContent>
                {state.error ? (
                  <p className="text-sm text-red-600">
                    {errorMessage(state.error, t)}
                  </p>
                ) : (
                  <Output
                    value={state.output}
                    busy={state.busy}
                    placeholder={t("core.noData")}
                  />
                )}
              </CardContent>
            </Card>
            <Dialog
              open={Boolean(pending)}
              onOpenChange={(open) => !open && setPending(null)}
            >
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{t("core.confirmAction")}</DialogTitle>
                  <DialogDescription>
                    {t("core.cronConfirmDescription", {
                      action: pending || "",
                    })}
                  </DialogDescription>
                </DialogHeader>
                <div className="flex justify-end gap-2">
                  <Button variant="outline" onClick={() => setPending(null)}>
                    {t("common.cancel")}
                  </Button>
                  <Button
                    variant={
                      pending === "delete" || pending === "disable"
                        ? "destructive"
                        : "default"
                    }
                    onClick={() => pending && void submit(pending)}
                  >
                    {t("common.confirm")}
                  </Button>
                </div>
              </DialogContent>
            </Dialog>
          </>
        );
      }}
    </Shell>
  );
}

export function cronExpressionValid(value: string) {
  const fields = value.trim().split(/\s+/);
  return (
    fields.length === 5 &&
    fields.every((field) => /^[0-9A-Za-z*/?,\-]+$/.test(field))
  );
}

export function cronSummary(
  value: string,
  language: "zh-CN" | "en-US" = "zh-CN",
) {
  const fields = value.trim().split(/\s+/);
  if (!cronExpressionValid(value))
    return language === "en-US"
      ? "Cannot parse; you can still edit it"
      : "无法解析，仍可编辑";
  if (
    fields[0] === "0" &&
    /^\d{1,2}$/.test(fields[1]) &&
    fields[2] === "*" &&
    fields[3] === "*" &&
    fields[4] === "*"
  )
    return language === "en-US"
      ? `Daily at ${fields[1].padStart(2, "0")}:00`
      : `每天 ${fields[1].padStart(2, "0")}:00`;
  if (fields.every((field) => field === "*"))
    return language === "en-US" ? "Every minute" : "每分钟";
  return language === "en-US" ? `Cron: ${value}` : `Cron：${value}`;
}

export type WebsiteSslStatus = {
  state: "normal" | "expiring" | "expired" | "missing" | "unknown";
  issuer?: string;
  domains?: string[];
  issuedAt?: string;
  expiresAt?: string;
  daysRemaining?: number;
};

export function parseWebsiteSslStatus(
  output: string,
  now = new Date(),
): WebsiteSslStatus {
  const lines = output.split(/\r?\n/).map((line) => line.trim());
  const findValue = (keys: string[]) => {
    const line = lines.find((item) =>
      keys.some((key) => new RegExp(`^${key}\\s*[:=]`, "i").test(item)),
    );
    return line?.replace(/^[^:=]+\s*[:=]\s*/, "").trim() || undefined;
  };
  const expiresAt = findValue(["notAfter", "expires", "expiresAt", "expiry"]);
  const issuedAt = findValue(["notBefore", "issued", "issuedAt"]);
  const issuer = findValue(["issuer"]);
  const subject = findValue(["subject", "domains", "domain"]);
  const expiry = expiresAt ? new Date(expiresAt) : undefined;
  const hasCertificate = Boolean(
    issuer ||
    issuedAt ||
    expiresAt ||
    subject ||
    /certificate|ssl|tls/i.test(output),
  );
  if (!output.trim() || !hasCertificate || /unavailable/i.test(output))
    return { state: "unknown" };
  if (/not configured|missing/i.test(output)) return { state: "missing" };
  if (!expiry || Number.isNaN(expiry.getTime()))
    return {
      state: "normal",
      issuer,
      domains: subject?.split(/[,\s]+/).filter(Boolean),
      issuedAt,
      expiresAt,
    };
  const daysRemaining = Math.ceil(
    (expiry.getTime() - now.getTime()) / 86_400_000,
  );
  return {
    state:
      daysRemaining < 0
        ? "expired"
        : daysRemaining <= 30
          ? "expiring"
          : "normal",
    issuer,
    domains: subject?.split(/[,\s]+/).filter(Boolean),
    issuedAt,
    expiresAt,
    daysRemaining,
  };
}

function WebsiteSslCard({ output }: { output: string }) {
  const { t } = useI18n();
  const status = parseWebsiteSslStatus(output);
  const stateLabel = {
    normal: t("core.sslNormal"),
    expiring: t("core.sslExpiring"),
    expired: t("core.sslExpired"),
    missing: t("core.sslMissing"),
    unknown: t("core.sslUnknown"),
  }[status.state];
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("core.sslStatus")}</CardTitle>
        <CardDescription>{t("core.sslReadOnlyBoundary")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-2 text-sm md:grid-cols-2">
        <p>
          <strong>{t("core.status")}:</strong> {stateLabel}
        </p>
        <p>
          <strong>{t("core.sslDaysRemaining")}:</strong>{" "}
          {status.daysRemaining ?? "—"}
        </p>
        <p>
          <strong>{t("core.sslIssuer")}:</strong> {status.issuer || "—"}
        </p>
        <p>
          <strong>{t("core.sslDomains")}:</strong>{" "}
          {status.domains?.join(", ") || "—"}
        </p>
        <p>
          <strong>{t("core.sslIssuedAt")}:</strong>{" "}
          {formatTimestamp(status.issuedAt)}
        </p>
        <p>
          <strong>{t("core.sslExpiresAt")}:</strong>{" "}
          {formatTimestamp(status.expiresAt)}
        </p>
      </CardContent>
    </Card>
  );
}

export function ProductWebsitePage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [domain, setDomain] = useState("");
  const [root, setRoot] = useState("/var/www/example");
  const [proxy, setProxy] = useState("");
  const [port, setPort] = useState("");
  const [pending, setPending] = useState<string | null>(null);
  return (
    <Shell
      area="website"
      title={t("nav.websites.label")}
      description={t("core.websiteDescription")}
      preferredHostId={hostId}
      capability="website"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
      initialAction="list"
    >
      {(state) => {
        async function mutate(action: string) {
          const request: JsonRecord = {
            domain,
            root,
            proxy,
            confirm: true,
          };
          if (action === "create" || action === "update") {
            if (port.trim()) request.port = Number(port);
          }
          const ok = await state.run(action, request);
          if (ok) toast(t("core.operationSuccess"));
          setPending(null);
        }
        return (
          <>
            <Card>
              <CardHeader>
                <CardTitle>
                  {t("core.create")} / {t("core.editWebsite")}
                </CardTitle>
                <CardDescription>
                  {t("core.websiteSecurityDescription")}
                  {root.startsWith("/home/") && <span className="mt-2 block">{t("core.websiteHomeAccessDescription")}</span>}
                </CardDescription>
              </CardHeader>
              <CardContent className="grid gap-3 md:grid-cols-5">
                <input
                  required
                  value={domain}
                  onChange={(event) => setDomain(event.target.value)}
                  placeholder="example.com"
                  className="h-10 rounded-md border bg-background px-3 text-sm"
                />
                <input
                  value={root}
                  onChange={(event) => setRoot(event.target.value)}
                  placeholder="/var/www/example"
                  className="h-10 rounded-md border bg-background px-3 text-sm"
                />
                <input
                  value={proxy}
                  onChange={(event) => setProxy(event.target.value)}
                  placeholder={t("core.optionalProxy")}
                  className="h-10 rounded-md border bg-background px-3 text-sm"
                />
                <input
                  type="number"
                  min={1}
                  max={65535}
                  step={1}
                  value={port}
                  onChange={(event) => setPort(event.target.value)}
                  placeholder={t("core.websitePortPlaceholder")}
                  aria-label={t("core.websitePortLabel")}
                  className="h-10 rounded-md border bg-background px-3 text-sm"
                />
                <div className="flex flex-wrap gap-2">
                  <Button
                    onClick={() => setPending("create")}
                    disabled={!state.ready || !domain || state.busy || (port.trim() !== "" && (!Number.isInteger(Number(port)) || Number(port) < 1 || Number(port) > 65535))}
                  >
                    {t("core.create")}
                  </Button>
                  <Button
                    variant="outline"
                    onClick={() => setPending("update")}
                    disabled={!state.ready || !domain || state.busy || (port.trim() !== "" && (!Number.isInteger(Number(port)) || Number(port) < 1 || Number(port) > 65535))}
                  >
                    {t("core.update")}
                  </Button>
                </div>
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <div className="flex items-center justify-between">
                  <div>
                    <CardTitle>{t("core.list")}</CardTitle>
                    <CardDescription>
                      {t("core.websiteListDescription")}
                    </CardDescription>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <Button
                      variant="outline"
                      onClick={() => void state.run("list")}
                      disabled={!state.ready || state.busy}
                    >
                      {t("core.refreshData")}
                    </Button>
                    <Button
                      variant="outline"
                      onClick={() => void state.run("status")}
                      disabled={!state.ready || state.busy}
                    >
                      {t("core.checkConfiguration")}
                    </Button>
                  </div>
                </div>
              </CardHeader>
              <CardContent>
                {state.error ? (
                  <p className="text-sm text-red-600" role="alert">
                    {errorMessage(state.error, t)}
                  </p>
                ) : (
                  <Output
                    value={state.output}
                    busy={state.busy}
                    placeholder={t("core.noData")}
                  />
                )}
                <div className="mt-4 flex flex-wrap gap-2">
                  {["config", "access_logs", "error_logs", "ssl_status"].map(
                    (action) => (
                      <Button
                        key={action}
                        size="sm"
                        variant="outline"
                        onClick={() => void state.run(action, { domain })}
                        disabled={!state.ready || state.busy || !domain}
                      >
                        {action === "config"
                          ? t("core.viewConfiguration")
                          : action === "access_logs"
                            ? t("core.accessLogs")
                            : action === "error_logs"
                              ? t("core.errorLogs")
                              : t("core.sslStatus")}
                      </Button>
                    ),
                  )}
                  {["enable", "disable", "delete"].map((action) => (
                    <Button
                      key={action}
                      size="sm"
                      variant={action === "delete" ? "destructive" : "outline"}
                      onClick={() => setPending(action)}
                      disabled={!state.ready || state.busy || !domain}
                    >
                      {action === "enable"
                        ? t("core.enableSite")
                        : action === "disable"
                          ? t("core.disableSite")
                          : t("core.delete")}
                    </Button>
                  ))}
                </div>
              </CardContent>
            </Card>
            <WebsiteSslCard output={state.output} />
            <Dialog
              open={Boolean(pending)}
              onOpenChange={(open) => !open && setPending(null)}
            >
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{t("core.confirmAction")}</DialogTitle>
                  <DialogDescription>
                    {t("core.websiteConfirmDescription")}
                  </DialogDescription>
                </DialogHeader>
                <div className="flex justify-end gap-2">
                  <Button variant="outline" onClick={() => setPending(null)}>
                    {t("common.cancel")}
                  </Button>
                  <Button
                    variant={pending === "delete" ? "destructive" : "default"}
                    onClick={() => void mutate(pending || "create")}
                  >
                    {t("common.confirm")}
                  </Button>
                </div>
              </DialogContent>
            </Dialog>
          </>
        );
      }}
    </Shell>
  );
}
