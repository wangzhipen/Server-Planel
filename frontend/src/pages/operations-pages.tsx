import { ErrorNotice } from "@/components/error-notice";
import { PageBarActions } from "@/components/page-bar-actions";
import { listenScope, normalizePortRow, parseNetworkStatus, portConflicts, portHolders, portUse, primaryAddress, publishedContainerPorts, sortPorts, type PortUse } from "@/lib/host-network";
import { openAppPath } from "@/lib/app-navigate";
import { useRemembered } from "@/lib/remembered";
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
  BarChart3,
  FolderOpen,
  Lock,
  Gauge,
  MoreHorizontal,
  Power,
  Radar,
  ScrollText,
  FileText,
  ListTree,
  Loader2,
  Plus,
  Play,
  RefreshCw,
  Search,
  ShieldCheck,
  Square,
  Trash2,
} from "lucide-react";
import { WebsiteAccessDialog, WebsiteStatsDialog, type SiteAccess } from "@/pages/website-access";
import { v8Api, type V8Host, type V8HostOperationRequest } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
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
import { Pager, useClientPage } from "@/components/ui/pager";
import { Textarea } from "@/components/ui/textarea";
import { FirewallPanel, NetworkToolsPanel } from "./network-tools";
import { localize, useI18n } from "@/i18n";
import { actionLabel, statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { formatTimestamp } from "@/lib/formatters";
import { SiteSpeedDialog, SiteTamperDialog } from "@/pages/security-site";
import { SiteCertBadge, SiteSslDialog, useSiteCerts, type SiteCert } from "@/pages/website-ssl";
import { CertOverviewDialog } from "@/pages/website-ssl-extras";
import { SiteSettingsDialog } from "@/pages/website-settings";
import { SiteBackupDialog, ensureSiteBackup } from "@/pages/website-backup";
import { MenuItem, MenuSeparator, Popover } from "@/components/ui/popover";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { DnsView, InterfacesView, RawOutput, RoutesView, TableFilter } from "@/pages/network-views";
import { ProcessDetailDialog, ProcessTree } from "@/pages/process-detail";
import { PortReach } from "@/pages/port-reach";
import { DnsCompare, FirewallHits, NetworkTrends, SpeedTest } from "@/pages/network-depth";

type JsonRecord = Record<string, unknown>;
export type ReadyProps = {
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

type ProcessRow = {
  pid: number;
  user: string;
  name?: string;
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
      name: text(item.name ?? item.Name ?? item.command ?? item.Command),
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

const kernelThreadName = /^(kworker|ksoftirqd|migration|watchdog|rcu_|kthreadd|bioset|kblockd|kswapd|khugepaged|kintegrityd|kdevtmpfs|netns|khungtaskd|writeback|md$|edac-poller|watchdogd|kauditd|kthrotld|ata_sff|scsi_|jbd2|ext4-|xfs|kcompactd|ksmd|crypto|kaluad|irq\/|cpuhp|idle_inject|oom_reaper|lru-add-drain|deferwq|devfreq|ipv6_addrconf|kstrp|charger|zswap|ttm|nvme|blkcg|tpm_|mm_percpu|slub_flush|inet_frag|rpciod|xprtiod|nfsiod)/;

/** Kernel threads have no command line ("[kworker/0:1]") and no memory. */
export function isKernelThread(row: { name?: string; command: string; user: string; memory: string }) {
  if (row.command.startsWith("[") && row.command.endsWith("]")) return true;
  return row.user === "root" && Number(row.memory) === 0 && (row.command === row.name || !row.name) && kernelThreadName.test(row.command);
}

export function formatUptime(seconds: number, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  if (!seconds) return "—";
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days) return tx("{d} 天 {h} 小时", "{d}d {h}h", { d: days, h: hours });
  if (hours) return tx("{h} 小时 {m} 分", "{h}h {m}m", { h: hours, m: minutes });
  return tx("{m} 分钟", "{m} min", { m: Math.max(1, minutes) });
}

export function ProcessesPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t, tx } = useI18n();
  const [query, setQuery] = useRemembered("processes.query", "");
  const [selected, setSelected] = useState<ProcessRow | null>(null);
  const [sort, setSort] = useRemembered<"cpu" | "memory">("processes.sort", "cpu");
  const [showKernel, setShowKernel] = useRemembered("processes.kernel", false);
  const [showAll, setShowAll] = useRemembered("processes.all", false);
  const [treeView, setTreeView] = useRemembered("processes.tree", false);
  const [detailPid, setDetailPid] = useState<number | null>(null);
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
        const allRows = processRows(state.result, query).sort(
          (left, right) => Number(right[sort]) - Number(left[sort]),
        );
        const kernelCount = allRows.filter(isKernelThread).length;
        const filtered = showKernel ? allRows : allRows.filter((row) => !isKernelThread(row));
        const rows = showAll || query ? filtered : filtered.slice(0, 150);
        // Detail, tree and turning a process into a service read /proc, so Linux only.
        const linuxHost = Boolean(state.hostId) && !/windows/i.test(state.host?.os || "");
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
                        placeholder={tx("搜索进程名、命令、用户、PID", "Search name, command, user, PID")}
                        aria-label={t("core.search")}
                        className="h-9 w-56 rounded-md border bg-background pl-8 pr-3 text-sm"
                      />
                    </div>
                    {kernelCount > 0 && <label className="flex h-9 cursor-pointer items-center gap-2 rounded-md border px-3 text-sm text-muted-foreground"><input type="checkbox" checked={showKernel} onChange={(event) => setShowKernel(event.target.checked)} />{tx("显示内核线程（{n}）", "Kernel threads ({n})", { n: kernelCount })}</label>}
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
                    {linuxHost && <Button size="sm" variant={treeView ? "default" : "outline"} onClick={() => setTreeView(!treeView)} disabled={!state.ready} title={tx("按父子关系显示进程", "Show processes by parent")}><ListTree className="h-4 w-4" />{tx("进程树", "Tree")}</Button>}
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
                {treeView && linuxHost && state.ready && state.hostId ? (
                  <ProcessTree hostId={state.hostId} onOpen={setDetailPid} />
                ) : state.error ? (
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
                        <TableHead>{tx("已运行", "Uptime")}</TableHead>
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
                          <TableCell className="max-w-[28rem]">
                            <p className="truncate font-medium" title={row.command}>{row.name || row.command}</p>
                            {row.name && row.command !== row.name && <p className="truncate font-mono text-xs text-muted-foreground" title={row.command}>{row.command}</p>}
                          </TableCell>
                          <TableCell>{row.cpu}%</TableCell>
                          <TableCell>{row.memory}%</TableCell>
                          <TableCell className="whitespace-nowrap" title={row.startTime && row.startTime !== "-" ? tx("启动于 {time}", "Started {time}", { time: formatTimestamp(row.startTime) === "—" ? row.startTime : formatTimestamp(row.startTime) }) : undefined}>
                            {formatUptime(row.elapsedSeconds, tx)}
                          </TableCell>
                          <TableCell className="whitespace-nowrap text-right">
                            {linuxHost && <Button size="sm" variant="ghost" onClick={() => setDetailPid(Number(row.pid))} disabled={!state.ready}>{tx("详情", "Details")}</Button>}
                            <Button
                              size="sm"
                              variant="ghost"
                              className="text-destructive hover:text-destructive"
                              onClick={() => setSelected(row)}
                              disabled={!state.ready || Number(row.pid) < 2}
                              disabledReason={Number(row.pid) < 2 ? tx("系统的第一个进程不能结束", "The system's first process cannot be ended") : undefined}
                            >
                              {tx("结束", "End")}
                            </Button>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                ) : processRows(state.result, "").length ? (
                  <p className="py-10 text-center text-sm text-muted-foreground">{tx("没有匹配的进程", "No matching processes")}</p>
                ) : (
                  <Output
                    value={state.output}
                    busy={state.busy}
                    placeholder={t("core.noData")}
                  />
                )}
                {!(treeView && linuxHost) && rows.length < filtered.length && <div className="pt-3 text-center"><Button size="sm" variant="outline" onClick={() => setShowAll(true)}>{tx("显示全部 {n} 个进程", "Show all {n} processes", { n: filtered.length })}</Button></div>}
              </CardContent>
            </Card>
            {detailPid !== null && state.hostId && <ProcessDetailDialog hostId={state.hostId} pid={detailPid} onClose={() => setDetailPid(null)} onOpen={setDetailPid} />}
            <Dialog
              open={Boolean(selected)}
              onOpenChange={(open) => !open && setSelected(null)}
            >
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{t("core.confirmAction")}</DialogTitle>
                  <DialogDescription>
                    {tx("向进程 {name}（PID {pid}）发送结束信号（SIGTERM）。如果它是系统或面板依赖的服务，结束后相关功能会中断。", "Send SIGTERM to {name} (PID {pid}). If it is a system service or something the panel relies on, those features stop.", { name: selected?.name || selected?.command || "", pid: selected?.pid || "—" })}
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

const portStateLabels: Record<string, [string, string]> = {
  LISTEN: ["监听中", "Listening"],
  UNCONN: ["监听中", "Listening"],
  ESTAB: ["已连接", "Established"],
  ESTABLISHED: ["已连接", "Established"],
  "TIME-WAIT": ["等待关闭", "Time wait"],
  TIME_WAIT: ["等待关闭", "Time wait"],
  "CLOSE-WAIT": ["待关闭", "Close wait"],
  CLOSE_WAIT: ["待关闭", "Close wait"],
  "SYN-SENT": ["连接中", "Connecting"],
  "SYN-RECV": ["连接中", "Connecting"],
  "FIN-WAIT-1": ["关闭中", "Closing"],
  "FIN-WAIT-2": ["关闭中", "Closing"],
};

function portStateLabel(state: string, tx: (zh: string, en: string) => string) {
  const label = portStateLabels[state.toUpperCase()];
  return label ? tx(label[0], label[1]) : state || "—";
}

// Services that should normally only be reached locally or through a
// firewall rule; listening on every interface is worth a look.
const sensitivePorts: Record<string, string> = {
  "21": "FTP", "23": "Telnet", "111": "rpcbind", "445": "SMB", "1433": "SQL Server", "2375": "Docker API", "2379": "etcd", "3306": "MySQL", "3389": "RDP", "5432": "PostgreSQL", "5601": "Kibana", "5900": "VNC", "5984": "CouchDB", "6379": "Redis", "8086": "InfluxDB", "9000": "MinIO/PHP-FPM", "9090": "Prometheus", "9200": "Elasticsearch", "11211": "Memcached", "15672": "RabbitMQ", "27017": "MongoDB", "50070": "HDFS",
};

export function exposedSensitive(row: { address: string; port: string | number }) {
  return listenScope(row.address) === "all" ? sensitivePorts[String(row.port)] || "" : "";
}

function ScopeBadge({ address }: { address: string }) {
  const { tx } = useI18n();
  const scope = listenScope(address);
  const label = scope === "local" ? tx("仅本机", "Local only") : scope === "all" ? tx("所有网卡", "All interfaces") : tx("指定地址", "Specific address");
  const tone = scope === "local" ? "bg-muted text-muted-foreground" : scope === "all" ? "bg-warning/10 text-warning" : "bg-primary/10 text-primary";
  return <span className={`inline-flex rounded-full px-2 py-0.5 text-xs ${tone}`}>{label}</span>;
}

type PortRow = ReturnType<typeof normalizePortRow>;

/** Listening ports or connections as a table; shared by the ports and network pages. */
export function PortTable({ rows, connections, published, onProcess }: { rows: PortRow[]; connections: boolean; published?: Map<string, string>; onProcess?: (pid: number) => void }) {
  const { tx } = useI18n();
  const useLabel = (use: PortUse) => use.kind === "container" ? <button type="button" onClick={() => openAppPath("/docker")} className="text-primary hover:underline">{tx("容器", "Container")}{use.name ? ` ${use.name}` : ""}</button> : use.kind === "site" ? <button type="button" onClick={() => openAppPath("/websites")} className="text-primary hover:underline">{tx("网站服务", "Web server")}</button> : <span>{tx("面板组件", "Panel component")}</span>;
  const { page, pager } = useClientPage(rows, 100, connections);
  return (
    <>
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{tx("协议", "Protocol")}</TableHead>
          <TableHead>{tx("本地地址", "Local address")}</TableHead>
          <TableHead>{tx("端口", "Port")}</TableHead>
          {!connections && <TableHead>{tx("访问范围", "Reachable from")}</TableHead>}
          {published && <TableHead>{tx("用途", "Used by")}</TableHead>}
          {connections && <TableHead>{tx("远端地址", "Remote address")}</TableHead>}
          <TableHead>{tx("状态", "State")}</TableHead>
          <TableHead>{tx("进程", "Process")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {page.map((row, index) => (
          <TableRow key={`${row.protocol}-${row.address}-${row.port}-${row.remoteAddress}-${row.remotePort}-${index}`}>
            <TableCell className="text-xs font-medium">{row.protocol}</TableCell>
            <TableCell className="font-mono text-[13px]">{row.address || "*"}</TableCell>
            <TableCell className="font-mono text-[13px] font-semibold">{row.port || "—"}</TableCell>
            {!connections && <TableCell><ScopeBadge address={row.address} />{exposedSensitive(row) && <span className="ml-1 inline-flex rounded-full bg-destructive/10 px-2 py-0.5 text-xs text-destructive" title={tx("{name} 通常不应直接对外开放", "{name} usually should not be exposed", { name: exposedSensitive(row) })}>{tx("注意", "Check")}</span>}</TableCell>}
            {published && <TableCell className="text-xs">{(() => { const use = portUse(row, published); return use ? useLabel(use) : <span className="text-muted-foreground">—</span>; })()}</TableCell>}
            {connections && <TableCell className="font-mono text-[13px]">{row.remoteAddress ? `${row.remoteAddress}:${row.remotePort || "*"}` : "—"}</TableCell>}
            <TableCell className="text-xs">{portStateLabel(row.state, tx)}</TableCell>
            <TableCell className="text-[13px]">{row.process ? <span>{onProcess && row.pid ? <button type="button" className="text-primary hover:underline" title={tx("查看进程详情", "Process details")} onClick={() => onProcess(row.pid)}>{row.process}</button> : row.process}<span className="ml-1 text-xs text-muted-foreground">PID {row.pid || "—"}</span></span> : <span className="text-xs text-muted-foreground">{tx("未知", "Unknown")}</span>}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
    <Pager {...pager} />
    </>
  );
}

/** The network page's port tabs: filter, exposure warning and the table. */
function NetworkPorts({ result, output, connections }: { result: Record<string, unknown>; output: string; connections: boolean }) {
  const { tx } = useI18n();
  const [query, setQuery] = useState("");
  const needle = query.trim().toLowerCase();
  const all = structuredRows(result.ports ?? result.Ports).map(normalizePortRow);
  const scoped = connections ? all.filter((row) => !["LISTEN", "UNCONN"].includes(row.state.toUpperCase())) : all.filter((row) => ["LISTEN", "UNCONN"].includes(row.state.toUpperCase()));
  const rows = sortPorts(scoped).filter((row) => !needle || `${row.protocol} ${row.address} ${row.port} ${row.process} ${row.pid} ${row.remoteAddress}`.toLowerCase().includes(needle));
  const risky = connections ? [] : [...new Set(scoped.map((row) => exposedSensitive(row) ? `${exposedSensitive(row)} (${row.port})` : "").filter(Boolean))];
  if (!all.length) return <RawOutput output={output} />;
  const established = scoped.filter((row) => row.state.toUpperCase() === "ESTABLISHED").length;
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-xs text-muted-foreground">{connections ? tx("共 {n} 条连接，其中 {e} 条已建立", "{n} connections, {e} established", { n: scoped.length, e: established }) : tx("共 {n} 个监听端口，其中 {o} 个对所有网卡开放", "{n} listening ports, {o} open on every interface", { n: scoped.length, o: scoped.filter((row) => listenScope(row.address) === "all").length })}</p>
        <TableFilter value={query} onChange={setQuery} placeholder={tx("搜索端口、地址或进程", "Search port, address or process")} />
      </div>
      {risky.length > 0 && <p role="note" className="rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{tx("这些服务监听在所有网卡上：{list}。如果没有用防火墙或云安全组限制来源，外网也能访问。", "These listen on every interface: {list}. Unless a firewall or security group limits the source, they are reachable from the Internet.", { list: risky.join("、") })}</p>}
      {rows.length ? <PortTable rows={rows} connections={connections} /> : <p className="py-6 text-center text-sm text-muted-foreground">{tx("没有匹配的条目", "Nothing matches")}</p>}
      <RawOutput output={output} />
    </div>
  );
}

export function PortsPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t, tx } = useI18n();
  const [query, setQuery] = useRemembered("ports.query", "");
  return (
    <Shell
      area="ports"
      title={t("nav.ports.label")}
      description={tx("本机正在监听的端口与对应进程；绑定具体 IP 的服务排在最前。", "Ports this host listens on and their processes; services bound to a specific IP come first.")}
      preferredHostId={hostId}
      capability="network"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
      initialAction="list"
    >
      {(state) => {
        const connections = state.lastAction === "connections";
        const needle = query.trim().toLowerCase();
        const all = structuredRows(state.result.ports ?? state.result.Ports).map(normalizePortRow);
        const scoped = connections ? all.filter((row) => !["LISTEN", "UNCONN"].includes(row.state.toUpperCase())) : all.filter((row) => ["LISTEN", "UNCONN"].includes(row.state.toUpperCase()));
        const rows = sortPorts(scoped).filter((row) => !needle || `${row.protocol} ${row.address} ${row.port} ${row.process} ${row.pid} ${row.remoteAddress}`.toLowerCase().includes(needle));
        const risky = connections ? [] : [...new Set(scoped.map((row) => exposedSensitive(row) ? `${exposedSensitive(row)} (${row.port})` : "").filter(Boolean))];
        return (
          <Card>
            <CardHeader>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <CardTitle>{connections ? tx("当前连接", "Connections") : tx("监听端口", "Listening ports")}</CardTitle>
                  <CardDescription>{tx("共 {count} 条", "{count} entries", { count: rows.length })}</CardDescription>
                </div>
                <div className="flex flex-wrap gap-2">
                  <input
                    value={query}
                    onChange={(event) => setQuery(event.target.value)}
                    placeholder={tx("搜索端口、地址或进程", "Search port, address or process")}
                    className="h-9 w-52 rounded-lg border bg-background px-3 text-sm"
                  />
                  <div role="group" className="flex gap-0.5 rounded-lg bg-muted p-0.5">
                    <button type="button" aria-pressed={!connections} disabled={!state.ready || state.busy} onClick={() => void state.run("list")} className={`h-8 rounded-md px-3 text-xs ${!connections ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}>{tx("监听端口", "Listening")}</button>
                    <button type="button" aria-pressed={connections} disabled={!state.ready || state.busy} onClick={() => void state.run("connections")} className={`h-8 rounded-md px-3 text-xs ${connections ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}>{tx("当前连接", "Connections")}</button>
                  </div>
                  <Button variant="outline" size="sm" onClick={() => void state.run(connections ? "connections" : "list")} disabled={!state.ready || state.busy}>
                    <RefreshCw className={`h-4 w-4 ${state.busy ? "animate-spin" : ""}`} />
                    {t("common.refresh")}
                  </Button>
                </div>
              </div>
            </CardHeader>
            <CardContent className="space-y-3">
              {risky.length > 0 && <p role="note" className="rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{tx("这些服务监听在所有网卡上：{list}。如果没有用防火墙或云安全组限制来源，外网也能访问，建议改为只监听 127.0.0.1 或限制来源 IP。", "These listen on every interface: {list}. Unless a firewall or cloud security group limits who can connect, they are reachable from the Internet; bind them to 127.0.0.1 or restrict the source.", { list: risky.join("、") })}</p>}
              {state.error ? (
                <p className="text-sm text-destructive">{errorMessage(state.error, t)}</p>
              ) : state.busy && !all.length ? (
                <Busy />
              ) : rows.length || (!connections && all.length) ? (
                connections ? <PortTable rows={rows} connections /> : <ListeningPorts hostId={state.hostId} address={state.host?.address || ""} linux={Boolean(state.hostId) && !/windows/i.test(state.host?.os || "")} rows={rows} all={scoped} />
              ) : (
                <Output value={all.length ? "" : state.output} busy={state.busy} placeholder={t("core.noData")} />
              )}
            </CardContent>
          </Card>
        );
      }}
    </Shell>
  );
}

/** Listening ports with what each is for, port clashes, a free-port check and process details. */
function ListeningPorts({ hostId, address, linux, rows, all }: { hostId?: string; address: string; linux: boolean; rows: PortRow[]; all: PortRow[] }) {
  const { tx } = useI18n();
  const [detailPid, setDetailPid] = useState<number | null>(null);
  const [check, setCheck] = useState("");
  // Containers are optional: a host without Docker just shows no container uses.
  const docker = useV8Query((signal) => hostId ? v8Api.getDockerSnapshot(hostId, { signal }).catch(() => undefined) : Promise.resolve(undefined), [hostId], { passSignal: true });
  const published = publishedContainerPorts(docker.data?.containers || []);
  const conflicts = portConflicts(all);
  const checkPort = Number(check);
  const validCheck = /^\d+$/.test(check.trim()) && checkPort > 0 && checkPort < 65536;
  const holders = validCheck ? portHolders(all, checkPort) : [];
  const tcpHolders = holders.filter((row) => /tcp/i.test(row.protocol));
  return (
    <div className="space-y-3">
      {conflicts.length > 0 && <p role="note" className="rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{tx("这些端口有不同的程序同时监听：{list}。通常只有一个能收到连接，或其中一个已顶替另一个，请确认是否配置冲突。", "Different programs listen on these ports: {list}. Usually only one gets the connections, or one has taken the other's place; check for a configuration clash.", { list: conflicts.map((item) => `${item.protocol} ${item.port}（${item.processes.join(" / ")}）`).join("、") })}</p>}
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <label className="flex items-center gap-2"><span className="text-xs text-muted-foreground">{tx("端口是否空闲", "Is a port free")}</span><input value={check} onChange={(event) => setCheck(event.target.value.replace(/[^\d]/g, "").slice(0, 5))} inputMode="numeric" placeholder="8080" aria-label={tx("要检查的端口", "Port to check")} className="h-8 w-24 rounded-md border bg-background px-2 font-mono text-sm" /></label>
        {validCheck && (holders.length
          ? <span className="text-warning">{tx("已被占用：{list}", "In use by {list}", { list: [...new Set(holders.map((row) => `${row.process || tx("未知进程", "unknown")}${row.pid ? ` (PID ${row.pid})` : ""} ${row.protocol} ${row.address || "*"}`))].join("、") })}</span>
          : <span className="text-success">{tx("空闲，没有程序监听 {port}", "Free: nothing listens on {port}", { port: String(checkPort) })}</span>)}
        {check && !validCheck && <span className="text-xs text-muted-foreground">{tx("端口为 1–65535", "Ports run from 1 to 65535")}</span>}
      </div>
      {hostId && validCheck && tcpHolders.length > 0 && <PortReach hostId={hostId} address={address} port={checkPort} localOnly={tcpHolders.every((row) => listenScope(row.address || "") === "local")} />}
      {rows.length ? <PortTable rows={rows} connections={false} published={published} onProcess={linux ? setDetailPid : undefined} /> : <p className="py-6 text-center text-sm text-muted-foreground">{tx("没有匹配的条目", "Nothing matches")}</p>}
      {detailPid !== null && hostId && <ProcessDetailDialog hostId={hostId} pid={detailPid} onClose={() => setDetailPid(null)} onOpen={setDetailPid} />}
    </div>
  );
}

const interfaceKindLabels: Record<string, [string, string]> = {
  physical: ["物理网卡", "Ethernet"],
  wireless: ["无线网卡", "Wireless"],
  docker: ["Docker 网桥", "Docker bridge"],
  virtual: ["虚拟网卡", "Virtual"],
  loopback: ["本地回环", "Loopback"],
  other: ["其他", "Other"],
};

function NetworkOverview({ output }: { output: string }) {
  const { tx } = useI18n();
  const status = parseNetworkStatus(output);
  const primary = primaryAddress(status);
  if (!status.interfaces.length) return <Output value={output} busy={false} placeholder={tx("暂无数据", "No data")} />;
  return (
    <div className="space-y-4">
      <div className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(180px,1fr))]">
        <div className="rounded-xl border border-border/70 bg-muted/30 p-3"><p className="text-xs text-muted-foreground">{tx("主机地址", "Host address")}</p><p className="mt-1 font-mono text-sm font-semibold">{primary || "—"}</p></div>
        <div className="rounded-xl border border-border/70 bg-muted/30 p-3"><p className="text-xs text-muted-foreground">{tx("默认网关", "Default gateway")}</p><p className="mt-1 font-mono text-sm font-semibold">{status.gateway ? `${status.gateway.via}` : "—"}</p>{status.gateway && <p className="text-xs text-muted-foreground">{tx("经由 {dev}", "via {dev}", { dev: status.gateway.dev })}</p>}</div>
        <div className="rounded-xl border border-border/70 bg-muted/30 p-3"><p className="text-xs text-muted-foreground">{tx("DNS 服务器", "DNS servers")}</p><p className="mt-1 font-mono text-sm font-semibold">{status.dns.join("、") || "—"}</p></div>
        <div className="rounded-xl border border-border/70 bg-muted/30 p-3"><p className="text-xs text-muted-foreground">{tx("网卡", "Interfaces")}</p><p className="mt-1 text-sm font-semibold">{tx("{up} 个已连接 / 共 {total} 个", "{up} up of {total}", { up: status.interfaces.filter((item) => item.state === "up").length, total: status.interfaces.length })}</p></div>
      </div>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{tx("网卡名称", "Interface")}</TableHead>
            <TableHead>{tx("类型", "Type")}</TableHead>
            <TableHead>{tx("状态", "State")}</TableHead>
            <TableHead>{tx("IPv4 地址", "IPv4")}</TableHead>
            <TableHead>{tx("IPv6 地址", "IPv6")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {status.interfaces.map((item) => {
            const kind = interfaceKindLabels[item.kind];
            return (
              <TableRow key={item.name}>
                <TableCell className="font-mono text-[13px] font-semibold">{item.name}{item.name === status.gateway?.dev && <span className="ml-2 rounded-full bg-primary/10 px-2 py-0.5 font-sans text-[11px] font-normal text-primary">{tx("默认出口", "Default route")}</span>}</TableCell>
                <TableCell className="text-[13px]">{tx(kind[0], kind[1])}</TableCell>
                <TableCell><span className="inline-flex items-center gap-1.5 text-[13px]"><span className={`h-2 w-2 rounded-full ${item.state === "up" ? "bg-success" : item.state === "down" ? "bg-muted-foreground/40" : "bg-warning"}`} />{item.state === "up" ? tx("已连接", "Up") : item.state === "down" ? tx("未连接", "Down") : tx("未知", "Unknown")}</span></TableCell>
                <TableCell className="font-mono text-[13px]">{item.ipv4.length ? item.ipv4.map((value) => <div key={value}>{value}</div>) : <span className="text-muted-foreground">—</span>}</TableCell>
                <TableCell className="max-w-[260px] font-mono text-xs text-muted-foreground">{item.ipv6.length ? item.ipv6.map((value) => <div key={value} className="truncate" title={value}>{value}</div>) : "—"}</TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
      <details className="rounded-lg border border-border/70 p-3 text-sm">
        <summary className="cursor-pointer text-muted-foreground">{tx("查看原始输出", "Raw output")}</summary>
        <Output value={output} busy={false} placeholder="" />
      </details>
    </div>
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
                  <CardTitle>{networkActionLabel(state.lastAction || actions[0], tx) || t(titleKey)}</CardTitle>
                  <CardDescription>
                    {tx("网卡、地址、路由与 DNS", "Interfaces, addresses, routes and DNS")}
                  </CardDescription>
                </div>
                <div className="flex gap-2">
                  {actions.map((action) => (
                    <Button
                      key={action}
                      size="sm"
                      variant={
                        (state.lastAction || actions[0]) === action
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
              {state.error ? (
                <p className="text-sm text-destructive">{errorMessage(state.error, t)}</p>
              ) : area === "network" && !state.busy && state.output ? (
                <NetworkActionView action={state.lastAction || actions[0]} output={state.output} result={state.result} />
              ) : (
                <Output
                  value={state.output}
                  busy={state.busy}
                  placeholder={t("core.noData")}
                />
              )}
            </CardContent>
          </Card>
          {area === "network" ? <>
            <NetworkToolsPanel hostId={state.hostId} enabled={state.ready} />
            <FirewallPanel hostId={state.hostId} enabled={state.ready} />
            {state.hostId && state.ready && <NetworkTrends hostId={state.hostId} />}
            {/* Counters, resolver comparison and speed tests run Linux tools on the host. */}
            {state.hostId && state.ready && !/windows/i.test(state.host?.os || "") && <>
              <FirewallHits hostId={state.hostId} />
              <DnsCompare hostId={state.hostId} />
              <SpeedTest hostId={state.hostId} />
            </>}
          </> : null}
          </>
        );
      }}
    </Shell>
  );
}

/** Each network tab as a structured view; the raw text stays one click away. */
function NetworkActionView({ action, output, result }: { action: string; output: string; result: Record<string, unknown> }) {
  if (action === "status") return <NetworkOverview output={output} />;
  if (action === "interfaces") return <InterfacesView output={output} />;
  if (action === "routes") return <RoutesView output={output} />;
  if (action === "dns") return <DnsView output={output} />;
  if (action === "ports" || action === "connections") return <NetworkPorts result={result} output={output} connections={action === "connections"} />;
  return <RawOutput output={output} />;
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

export type CronEntry = { name: string; schedule: string; command: string; enabled: boolean };

/** Splits `crontab -l` output into panel-managed tasks (tagged
 * "# panel:<name>", optionally disabled) and every other line. */
export function parseCronList(output: string) {
  const tasks: CronEntry[] = [];
  const other: string[] = [];
  for (const raw of output.split("\n")) {
    const line = raw.trimEnd();
    if (!line.trim()) continue;
    const match = /^(#\s)?(\S+\s+\S+\s+\S+\s+\S+\s+\S+)\s+(.*?)\s+# panel:([A-Za-z0-9_.@:-]+)( disabled)?$/.exec(line);
    if (match) {
      tasks.push({ name: match[4], schedule: match[2], command: match[3].replace(/\\%/g, "%"), enabled: !match[1] && !match[5] });
    } else {
      other.push(line);
    }
  }
  return { tasks, other };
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

export type ManagedSite = {
  domain: string;
  enabled: boolean;
  port: number;
  root: string;
  proxy: string;
  file: string;
  /** "<cluster id> <namespace>/<ingress>" when the K8s module published it. */
  k8s?: string;
  /** "php" for a PHP-FPM site. */
  kind?: string;
} & SiteAccess;

/** Parses the website "list" operation: tab-separated "site" rows plus one
 * "nginx" row (installed|missing, systemd state). */
export function parseWebsiteList(output: string): { sites: ManagedSite[]; nginx?: { installed: boolean; state: string; foreign?: string }; iis: boolean } {
  const sites: ManagedSite[] = [];
  let nginx: { installed: boolean; state: string; foreign?: string } | undefined;
  let iis = false;
  for (const line of output.replace(/\r/g, "").split("\n")) {
    const fields = line.split("\t");
    if (fields[0] === "site" && fields.length >= 7) {
      const domain = fields[1].trim().split(/\s+/)[0] || fields[6].replace(/^server-panel-|\.conf(\.disabled)?$/g, "");
      sites.push({
        domain, enabled: fields[2] === "1", port: Number(fields[3]) || 80, root: fields[4].trim(), proxy: fields[5].trim(), file: fields[6].trim(), k8s: (fields[7] || "").trim() || undefined,
        kind: (fields[8] || "").trim() || undefined, authUser: (fields[9] || "").trim() || undefined,
        allow: (fields[10] || "").split(",").map((value) => value.trim()).filter(Boolean), rateLimit: Number(fields[11]) || undefined,
      });
    } else if (fields[0] === "nginx" && fields.length >= 3) {
      // "foreign": an nginx another tool (e.g. BaoTa) runs and manages.
      nginx = fields[1] === "foreign" ? { installed: false, state: fields[2].trim(), foreign: (fields[3] || "").trim() || "nginx" } : { installed: fields[1] === "installed", state: fields[2].trim() };
    } else if (fields[0] === "iis") {
      iis = true; // Windows: IIS runs and usually holds port 80
    }
  }
  sites.sort((a, b) => a.domain.localeCompare(b.domain));
  return { sites, nginx, iis };
}

/** A server block the panel did not create, read from `nginx -T`. */
export type ExistingSite = { names: string[]; listen: string[]; root: string; proxy: string; file: string };

/** Reads the server blocks out of the "T<TAB>"-tagged `nginx -T` lines of
 * the website list, skipping the panel's own server-panel-* files. */
export function parseExistingSites(output: string): ExistingSite[] {
  const sites: ExistingSite[] = [];
  let file = "";
  let depth = 0;
  let current: (ExistingSite & { depth: number }) | null = null;
  for (const raw of output.replace(/\r/g, "").split("\n")) {
    if (!raw.startsWith("T\t")) continue;
    const line = raw.slice(2);
    const marker = /^# configuration file (.+):$/.exec(line.trim());
    if (marker) { file = marker[1]; depth = 0; current = null; continue; }
    const text = line.replace(/#.*$/, "").trim();
    if (!text) continue;
    if (!current && /^server\s*\{/.test(text) && !/\/server-panel-[^/]*$/.test(file)) {
      current = { names: [], listen: [], root: "", proxy: "", file, depth };
    }
    if (current && depth === current.depth + 1) {
      const directive = /^(listen|server_name|root)\s+([^;]+);/.exec(text);
      if (directive?.[1] === "listen") current.listen.push(directive[2].trim().split(/\s+/)[0]);
      if (directive?.[1] === "server_name") current.names.push(...directive[2].trim().split(/\s+/).filter((name) => name !== "_" && name !== '""'));
      if (directive?.[1] === "root" && !current.root) current.root = directive[2].trim();
    }
    if (current && !current.proxy) {
      const proxy = /proxy_pass\s+([^;]+);/.exec(text);
      if (proxy) current.proxy = proxy[1].trim();
    }
    if (current && !current.root && depth > current.depth + 1) {
      const root = /^root\s+([^;]+);/.exec(text);
      if (root) current.root = root[1].trim();
    }
    for (const char of text) {
      if (char === "{") depth += 1;
      if (char === "}") {
        depth -= 1;
        if (current && depth === current.depth) {
          const { depth: _depth, ...site } = current;
          if (!site.listen.length) site.listen.push("80");
          sites.push(site);
          current = null;
        }
      }
    }
  }
  return sites;
}

const domainPattern = /^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*$/;

type SiteDraft = { domain: string; mode: "static" | "php" | "proxy"; root: string; rootTouched: boolean; proxy: string; port: string; backup: boolean };

/** base is where new sites go: /var/www/ on Linux, C:/www/ on Windows. */
function draftFor(site?: ManagedSite, base = "/var/www/"): SiteDraft {
  if (!site) return { domain: "", mode: "static", root: base, rootTouched: false, proxy: "http://127.0.0.1:3000", port: "80", backup: true };
  return { domain: site.domain, mode: site.proxy ? "proxy" : site.kind === "php" ? "php" : "static", root: site.root || `${base}${site.domain}`, rootTouched: true, proxy: site.proxy || "http://127.0.0.1:3000", port: String(site.port || 80), backup: false };
}

function draftError(draft: SiteDraft, tx: (zh: string, en: string) => string, windows = false) {
  if (!domainPattern.test(draft.domain.trim())) return tx("请输入有效域名，例如 example.com", "Enter a valid domain, e.g. example.com");
  const port = Number(draft.port);
  if (!Number.isInteger(port) || port < 1 || port > 65535) return tx("端口需在 1-65535 之间", "Port must be 1-65535");
  if (windows && draft.mode === "static" && !/^[A-Za-z]:\/[A-Za-z0-9._\-/]+$/.test(draft.root.trim())) return tx("根目录需为盘符路径，例如 C:/www/example.com，只能包含字母、数字和 . _ - /", "Root must be a drive path such as C:/www/example.com, of letters, digits and . _ - /");
  if (!windows && draft.mode !== "proxy" && !/^\/[A-Za-z0-9._\-/]+$/.test(draft.root.trim())) return tx("根目录需为绝对路径，只能包含字母、数字和 . _ - /", "Root must be an absolute path of letters, digits and . _ - /");
  if (draft.mode === "proxy" && !/^https?:\/\/[A-Za-z0-9._\-:/?=&]+$/.test(draft.proxy.trim())) return tx("代理地址需以 http:// 或 https:// 开头", "Proxy target must start with http:// or https://");
  return "";
}

export function ProductWebsitePage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [editing, setEditing] = useState<{ site?: ManagedSite; draft: SiteDraft } | null>(null);
  const [viewer, setViewer] = useState<{ title: string; output: string; loading: boolean } | null>(null);
  const [pending, setPending] = useState<{ site: ManagedSite; action: "enable" | "disable" | "delete" } | null>(null);
  const [care, setCare] = useState<{ site: ManagedSite; kind: "speed" | "tamper" } | null>(null);
  const [sslSite, setSslSite] = useState<ManagedSite | null>(null);
  const [settingsSite, setSettingsSite] = useState<ManagedSite | null>(null);
  const [backupSite, setBackupSite] = useState<ManagedSite | null>(null);
  const [accessSite, setAccessSite] = useState<ManagedSite | null>(null);
  const [statsSite, setStatsSite] = useState<ManagedSite | null>(null);
  const [menuSite, setMenuSite] = useState("");
  const [certs, setCerts] = useState<SiteCert[]>([]);
  const [certTick, setCertTick] = useState(0);
  const [certOverview, setCertOverview] = useState(false);
  const [saving, setSaving] = useState(false);
  const [query, setQuery] = useRemembered("websites.query", "");
  return (
    <Shell
      area="website"
      title={t("nav.websites.label")}
      description={tx("用 Nginx 托管静态网站或反向代理到本机服务，一键申请免费 HTTPS 证书并自动续期。", "Host static sites or reverse-proxy local services with Nginx, with free HTTPS certificates renewed automatically.")}
      preferredHostId={hostId}
      capability="website"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
      initialAction="list"
    >
      {(state) => {
        const listed = state.lastAction === "list" ? parseWebsiteList(state.output) : { sites: [] as ManagedSite[], nginx: undefined, iis: false };
        // Windows hosts run sites on the Agent-managed nginx for Windows.
        const windowsHost = /windows/i.test(String((state.capabilities.data as { system?: { os?: string } } | undefined)?.system?.os ?? ""));
        const rootBase = windowsHost ? "C:/www/" : "/var/www/";
        const needle = query.trim().toLowerCase();
        const sites = listed.sites.filter((site) => !needle || `${site.domain} ${site.root} ${site.proxy}`.toLowerCase().includes(needle));
        async function call(action: string, extra: JsonRecord) {
          const response = await v8Api.runHostOperation(state.hostId, "website", { area: "website", action, ...extra } as V8HostOperationRequest);
          const result = record(response.result);
          if (!operationResponseSucceeded(response as unknown as JsonRecord, "website", action)) {
            const failure = String(result.error || result.output || (response as unknown as JsonRecord).message || "").trim();
            throw new Error(websiteFailure(failure, tx) || t("core.operationFailed"));
          }
          return String(result.output ?? "");
        }
        async function save() {
          if (!editing) return;
          const error = draftError(editing.draft, tx, windowsHost);
          if (error) { toast(tx("请检查输入", "Check the form"), error); return; }
          setSaving(true);
          try {
            const draft = editing.draft;
            await call(editing.site ? "update" : "create", {
              domain: draft.domain.trim().toLowerCase(),
              root: draft.mode !== "proxy" ? draft.root.trim() : rootBase + draft.domain.trim().toLowerCase(),
              proxy: draft.mode === "proxy" ? draft.proxy.trim() : "",
              kind: draft.mode === "php" ? "php" : undefined,
              port: Number(draft.port),
              confirm: true,
            });
            toast(editing.site ? tx("网站已更新", "Site updated") : tx("网站已创建", "Site created"), draft.domain);
            // The site exists now: a backup that cannot be set up is
            // reported, never a reason to call the creation failed.
            if (!editing.site && draft.backup && draft.mode !== "proxy") {
              const domain = draft.domain.trim().toLowerCase();
              try {
                if (await ensureSiteBackup(state.hostId, domain, draft.root.trim(), tx) === "created") toast(tx("已开启每日备份", "Daily backup on"), tx("网站目录每天备份一次，保留 7 份；可在网站的「备份」里修改。", "The site folder is backed up daily, 7 copies kept; change it under the site's Backup."));
              } catch (error) {
                toast(tx("网站已创建，但每日备份没有开启", "Site created, but the daily backup is not on"), errorMessage(error, t));
              }
            }
            setEditing(null);
            void state.run("list");
          } catch (error) {
            toast(tx("保存失败", "Save failed"), errorMessage(error, t));
          } finally {
            setSaving(false);
          }
        }
        async function show(site: ManagedSite, action: "config" | "access_logs" | "error_logs") {
          const titles = { config: tx("配置文件", "Configuration"), access_logs: tx("访问日志", "Access log"), error_logs: tx("错误日志", "Error log") };
          setViewer({ title: `${site.domain} · ${titles[action]}`, output: "", loading: true });
          try {
            const output = await call(action, { domain: site.domain });
            setViewer({ title: `${site.domain} · ${titles[action]}`, output: output.trim() || tx("（暂无内容）", "(empty)"), loading: false });
          } catch (error) {
            setViewer({ title: `${site.domain} · ${titles[action]}`, output: errorMessage(error, t), loading: false });
          }
        }
        async function confirmPending() {
          if (!pending) return;
          setSaving(true);
          try {
            await call(pending.action, { domain: pending.site.domain, confirm: true });
            toast(pending.action === "delete" ? tx("网站已删除", "Site deleted") : pending.action === "enable" ? tx("网站已启用", "Site enabled") : tx("网站已停用", "Site disabled"), pending.site.domain);
            setPending(null);
            void state.run("list");
          } catch (error) {
            toast(tx("操作失败", "Action failed"), errorMessage(error, t));
          } finally {
            setSaving(false);
          }
        }
        async function installNginx() {
          setSaving(true);
          try {
            const output = await call("install", { confirm: true });
            toast(tx("Nginx 已安装并启动", "nginx installed and started"), output.trim());
            void state.run("list");
          } catch (error) {
            toast(tx("安装失败", "Install failed"), errorMessage(error, t));
          } finally {
            setSaving(false);
          }
        }
        const certFor = (site: ManagedSite) => certs.find((cert) => cert.domain === site.domain);
        const nginxForeign = listed.nginx?.foreign;
        const nginxMissing = listed.nginx && !listed.nginx.installed;
        const nginxStopped = listed.nginx?.installed && listed.nginx.state !== "active";
        return (
          <>
            {!windowsHost && <SiteCertsSync hostId={state.hostId} tick={certTick} listed={state.output} onCerts={setCerts} />}
            <CertOverviewDialog open={certOverview} onOpenChange={(open) => { setCertOverview(open); if (!open) setCertTick((value) => value + 1); }} />
            {nginxForeign ? <div role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{tx("这台主机已有另一套 Nginx 在运行（{path}），通常由宝塔等其他面板管理。为避免端口冲突和改坏现有网站，本面板不会接管它，也请不要再安装第二个 Nginx；请继续在原管理工具中维护这些网站。", "Another nginx is already running on this host ({path}), usually managed by another panel such as BaoTa. To avoid port conflicts and breaking existing sites, this panel will not take it over; don't install a second nginx, and keep managing these sites in the original tool.", { path: nginxForeign })}</div>
              : nginxMissing && (windowsHost
                ? <div role="status" className="flex flex-wrap items-center gap-3 rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm"><span className="min-w-0 flex-1">{tx("Windows 主机的网站运行在面板托管的 Nginx for Windows 上（安装到 ProgramData\ServerPanel\nginx，开机由 Agent 自动拉起，并自动放行防火墙）。安装后即可创建静态网站和反向代理。", "Sites on Windows run on a panel-managed nginx for Windows (installed in ProgramData\ServerPanel\nginx, started by the Agent at boot, allowed through the firewall). Install it to create static sites and reverse proxies.")}</span><Button size="sm" onClick={() => void installNginx()} disabled={saving || !state.ready}>{saving ? <RefreshCw className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{tx("安装 Nginx", "Install nginx")}</Button></div>
                : <div role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{tx("这台主机还没有安装 Nginx。请先到「软件清单」安装 Nginx，再创建网站。", "Nginx is not installed on this host. Install it from Software first.")}</div>)}
            {listed.iis && <div role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{tx("这台主机的 IIS（W3SVC）正在运行，通常占用 80/443 端口。请给面板网站使用其他端口，或在「服务管理」中停止 IIS 后再使用 80 端口。", "IIS (W3SVC) is running on this host and usually holds ports 80/443. Use other ports for panel sites, or stop IIS in Services before using port 80.")}</div>}
            {windowsHost && !nginxMissing && <p className="text-xs text-muted-foreground">{tx("Windows 主机支持网站创建、编辑、启停、配置与日志；一键 HTTPS、站点设置、测速和防篡改目前仅支持 Linux 主机。", "On Windows, sites can be created, edited, enabled, disabled and inspected; one-click HTTPS, site settings, speed tuning and tamper protection are Linux-only for now.")}</p>}
            {nginxStopped && <div role="status" className="rounded-xl border border-border/70 bg-muted/40 p-3 text-sm text-muted-foreground">{tx("Nginx 当前未运行，创建或更新网站时会自动启动。", "Nginx is not running; creating or updating a site starts it.")}</div>}
            <Card>
              <CardHeader>
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <CardTitle>{tx("网站列表", "Sites")}</CardTitle>
                    <CardDescription>{tx("共 {count} 个网站", "{count} sites", { count: listed.sites.length })}</CardDescription>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={tx("搜索域名或目录", "Search domain or path")} className="h-9 w-48 rounded-lg border bg-background px-3 text-sm" />
                    <Button variant="outline" size="sm" onClick={() => void state.run("list")} disabled={!state.ready || state.busy}><RefreshCw className={`h-4 w-4 ${state.busy ? "animate-spin" : ""}`} />{t("common.refresh")}</Button>
                    {!windowsHost && <Button variant="outline" size="sm" onClick={() => setCertOverview(true)}><ShieldCheck className="h-4 w-4" />{tx("证书总览", "All certificates")}</Button>}
                    <Button size="sm" onClick={() => setEditing({ draft: draftFor(undefined, rootBase) })} disabled={!state.ready || Boolean(nginxMissing)}><Plus className="h-4 w-4" />{tx("创建网站", "New site")}</Button>
                  </div>
                </div>
              </CardHeader>
              <CardContent>
                {state.error ? (
                  <p className="text-sm text-destructive" role="alert">{errorMessage(state.error, t)}</p>
                ) : state.busy && !listed.sites.length ? (
                  <Busy />
                ) : sites.length ? (
                  <ul className="divide-y rounded-xl border">
                    {sites.map((site) => (
                      <li key={site.file} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-3 py-2.5">
                        <div className="min-w-0 flex-1 basis-56">
                          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                            <span className="truncate font-medium">{site.domain}</span>
                            <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground"><span className={`h-2 w-2 rounded-full ${site.enabled ? "bg-success" : "bg-muted-foreground/40"}`} />{site.enabled ? tx("运行中", "Enabled") : tx("已停用", "Disabled")}</span>
                            <Badge variant="secondary">{site.proxy ? tx("反向代理", "Reverse proxy") : site.kind === "php" ? "PHP" : tx("静态网站", "Static site")}</Badge>
                            {site.authUser ? <Badge variant="outline">{tx("密码保护", "Password")}</Badge> : null}
                            {site.allow?.length ? <Badge variant="outline">{tx("IP 白名单", "Allowlist")}</Badge> : null}
                            {site.rateLimit ? <Badge variant="outline">{tx("限流 {n}/s", "Limit {n}/s", { n: site.rateLimit })}</Badge> : null}
                            {site.k8s ? <Badge variant="outline" title={tx("由 K8s 模块发布：{ref}", "Published by the K8s module: {ref}", { ref: site.k8s.split(" ")[1] || "" })}>{tx("来自 K8s", "From K8s")}</Badge> : null}
                            <span className="num text-xs text-muted-foreground">:{site.port}</span>
                            <SiteCertBadge cert={certFor(site)} />
                          </div>
                          <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground" title={site.proxy || site.root}>{site.proxy ? `→ ${site.proxy}` : site.root || "—"}</p>
                        </div>
                        <div className="flex flex-wrap justify-end gap-1">
                          <Button size="sm" variant="ghost" onClick={() => setEditing({ site, draft: draftFor(site, rootBase) })} disabled={!state.ready || Boolean(site.k8s)} title={site.k8s ? tx("这个站点由 K8s 模块管理，请在 K8s 的网络页修改", "Managed by the K8s module; change it on the K8s network page") : undefined}>{tx("编辑", "Edit")}</Button>
                          {state.hostId && !windowsHost ? <Button size="sm" variant="ghost" onClick={() => setSslSite(site)}>HTTPS</Button> : null}
                          {state.hostId && !windowsHost ? <Button size="sm" variant="ghost" onClick={() => setSettingsSite(site)} disabled={!site.enabled} title={!site.enabled ? tx("请先启用网站", "Enable the site first") : undefined}>{tx("设置", "Settings")}</Button> : null}
                          {state.hostId && !site.proxy && site.root ? <Button size="sm" variant="ghost" onClick={() => setBackupSite(site)}>{tx("备份", "Backup")}</Button> : null}
                          <Popover open={menuSite === site.file} onOpenChange={(open) => setMenuSite(open ? site.file : "")} trigger={<Button size="sm" variant="ghost" aria-label={tx("更多操作", "More actions")} onClick={() => setMenuSite(menuSite === site.file ? "" : site.file)}><MoreHorizontal className="h-4 w-4" /></Button>}>
                            {!site.proxy && state.hostId && <MenuItem icon={<FolderOpen />} onSelect={() => { setMenuSite(""); window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/hosts/${encodeURIComponent(state.hostId)}/files?path=${encodeURIComponent(site.root)}` } })); }}>{tx("打开网站目录", "Open site folder")}</MenuItem>}
                            <MenuItem icon={<FileText />} onSelect={() => { setMenuSite(""); void show(site, "config"); }}>{tx("查看配置文件", "View config")}</MenuItem>
                            <MenuItem icon={<ScrollText />} onSelect={() => { setMenuSite(""); void show(site, "access_logs"); }}>{tx("访问日志", "Access log")}</MenuItem>
                            <MenuItem icon={<ScrollText />} onSelect={() => { setMenuSite(""); void show(site, "error_logs"); }}>{tx("错误日志", "Error log")}</MenuItem>
                            {state.hostId && !windowsHost && <MenuItem icon={<BarChart3 />} onSelect={() => { setMenuSite(""); setStatsSite(site); }}>{tx("访问统计", "Traffic")}</MenuItem>}
                            {state.hostId && !windowsHost && !site.k8s && <MenuItem icon={<Lock />} onSelect={() => { setMenuSite(""); setAccessSite(site); }}>{tx("访问控制", "Access control")}</MenuItem>}
                            <MenuSeparator />
                            {state.hostId && !windowsHost && <MenuItem icon={<Gauge />} onSelect={() => { setMenuSite(""); setCare({ site, kind: "speed" }); }}>{tx("测速与优化", "Speed and tuning")}</MenuItem>}
                            {state.hostId && !windowsHost && <MenuItem icon={<ShieldCheck />} onSelect={() => { setMenuSite(""); setCare({ site, kind: "tamper" }); }}>{tx("防篡改", "Tamper protection")}</MenuItem>}
                            <MenuItem icon={<Radar />} onSelect={() => { setMenuSite(""); const port = Number(site.port); const url = port === 443 || certFor(site)?.notAfter ? `https://${site.domain}/` : port === 80 || !port ? `http://${site.domain}/` : `http://${site.domain}:${port}/`; window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/probe?add=${encodeURIComponent(url)}&site=${encodeURIComponent(site.domain)}` } })); }}>{tx("添加拨测", "Add a probe")}</MenuItem>
                            <MenuSeparator />
                            <MenuItem icon={<Power />} onSelect={() => { setMenuSite(""); setPending({ site, action: site.enabled ? "disable" : "enable" }); }}>{site.enabled ? tx("停用网站", "Disable site") : tx("启用网站", "Enable site")}</MenuItem>
                            {!site.k8s && <MenuItem icon={<Trash2 />} destructive onSelect={() => { setMenuSite(""); setPending({ site, action: "delete" }); }}>{tx("删除网站", "Delete site")}</MenuItem>}
                          </Popover>
                        </div>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <div className="grid place-items-center gap-2 py-10 text-center text-sm text-muted-foreground">
                    <p>{listed.sites.length ? tx("没有匹配的网站", "No matching sites") : tx("还没有网站", "No sites yet")}</p>
                    {!listed.sites.length && !nginxMissing && <Button size="sm" variant="outline" onClick={() => setEditing({ draft: draftFor(undefined, rootBase) })} disabled={!state.ready}><Plus className="h-4 w-4" />{tx("创建第一个网站", "Create your first site")}</Button>}
                  </div>
                )}
                {state.lastAction === "list" && (() => {
                  const existing = parseExistingSites(state.output);
                  if (!existing.length) return null;
                  return (
                    <div className="mt-5 space-y-2">
                      <div>
                        <p className="text-sm font-medium">{tx("服务器上已有的站点（{n}）", "Sites already on this server ({n})", { n: existing.length })}</p>
                        <p className="text-xs text-muted-foreground">{tx("这些站点不是面板创建的，从 Nginx 当前生效的配置中读取。可以在文件管理中打开配置文件修改，改完在服务页重新加载 Nginx。", "Not created by the panel; read from Nginx's live configuration. Open the config file in Files to change it, then reload Nginx on the Services page.")}</p>
                      </div>
                      <ul className="divide-y rounded-lg border">
                        {existing.map((site, index) => (
                          <li key={`${site.file}:${index}`} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-3 py-3 text-sm">
                            <div className="min-w-0 flex-1 basis-72">
                              <div className="flex flex-wrap items-center gap-2">
                                <span className="font-medium">{site.names[0] || tx("（默认站点）", "(default site)")}</span>
                                {site.names.slice(1).map((name) => <Badge key={name} variant="secondary">{name}</Badge>)}
                                <span className="text-xs text-muted-foreground">:{site.listen.join(", :")}</span>
                              </div>
                              <p className="mt-1 break-all text-xs text-muted-foreground">{site.proxy ? tx("反向代理 → {p}", "Proxy → {p}", { p: site.proxy }) : site.root ? tx("目录 {r}", "Root {r}", { r: site.root }) : tx("无根目录或代理", "No root or proxy")}</p>
                              <p className="break-all font-mono text-[11px] text-muted-foreground">{site.file}</p>
                            </div>
                            <Button size="sm" variant="ghost" onClick={() => { window.location.href = `/app/files?hostId=${encodeURIComponent(state.hostId)}&path=${encodeURIComponent(site.file.replace(/\/[^/]*$/, "") || "/")}`; }}>{tx("打开配置目录", "Open config folder")}</Button>
                          </li>
                        ))}
                      </ul>
                    </div>
                  );
                })()}
              </CardContent>
            </Card>

            <Dialog open={Boolean(editing)} onOpenChange={(open) => !open && !saving && setEditing(null)}>
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{editing?.site ? tx("编辑网站", "Edit site") : tx("创建网站", "New site")}</DialogTitle>
                  <DialogDescription>{tx("保存前会用 nginx -t 校验配置，失败时自动回滚。", "The config is checked with nginx -t and rolled back if it fails.")}</DialogDescription>
                </DialogHeader>
                {editing && (() => {
                  const draft = editing.draft;
                  const update = (patch: Partial<SiteDraft>) => setEditing({ ...editing, draft: { ...draft, ...patch } });
                  const error = draftError(draft, tx, windowsHost);
                  return (
                    <div className="space-y-3">
                      <label className="block space-y-1.5 text-sm">
                        <span className="text-muted-foreground">{tx("域名", "Domain")}</span>
                        <input autoFocus={!editing.site} disabled={Boolean(editing.site)} value={draft.domain} onChange={(event) => { const domain = event.target.value.trim(); update({ domain, root: draft.rootTouched ? draft.root : `${rootBase}${domain}` }); }} placeholder="example.com" className="h-10 w-full rounded-lg border bg-background px-3 text-sm disabled:opacity-60" />
                      </label>
                      <div className={`grid gap-2 ${windowsHost ? "grid-cols-2" : "grid-cols-1 sm:grid-cols-3"}`}>
                        {(windowsHost ? (["static", "proxy"] as const) : (["static", "php", "proxy"] as const)).map((mode) => (
                          <button key={mode} type="button" onClick={() => update({ mode })} className={`rounded-xl border p-3 text-left text-sm transition-colors ${draft.mode === mode ? "border-primary bg-primary/5" : "hover:bg-muted/50"}`}>
                            <p className="font-medium">{mode === "static" ? tx("静态网站", "Static site") : mode === "php" ? tx("PHP 网站", "PHP site") : tx("反向代理", "Reverse proxy")}</p>
                            <p className="mt-0.5 text-xs text-muted-foreground">{mode === "static" ? tx("直接托管目录里的网页文件", "Serve files from a directory") : mode === "php" ? tx("经 PHP-FPM 运行，需先在软件里安装 PHP", "Runs through PHP-FPM; install PHP from Software first") : tx("转发到本机或内网的服务", "Forward to a local service")}</p>
                          </button>
                        ))}
                      </div>
                      {draft.mode !== "proxy" ? (
                        <label className="block space-y-1.5 text-sm">
                          <span className="text-muted-foreground">{tx("网站根目录（不存在会自动创建）", "Site root (created if missing)")}</span>
                          <input value={draft.root} onChange={(event) => update({ root: event.target.value, rootTouched: true })} className="h-10 w-full rounded-lg border bg-background px-3 font-mono text-sm" />
                        </label>
                      ) : (
                        <label className="block space-y-1.5 text-sm">
                          <span className="text-muted-foreground">{tx("代理目标", "Proxy target")}</span>
                          <input value={draft.proxy} onChange={(event) => update({ proxy: event.target.value })} placeholder="http://127.0.0.1:3000" className="h-10 w-full rounded-lg border bg-background px-3 font-mono text-sm" />
                        </label>
                      )}
                      <label className="block space-y-1.5 text-sm">
                        <span className="block text-muted-foreground">{tx("监听端口", "Listen port")}</span>
                        <input type="number" min={1} max={65535} value={draft.port} onChange={(event) => update({ port: event.target.value })} className="h-10 w-32 rounded-lg border bg-background px-3 text-sm" />
                      </label>
                      {!editing.site && draft.mode !== "proxy" && <label className="flex items-start gap-2 text-sm">
                        <Checkbox className="mt-0.5" checked={draft.backup} onChange={(event) => update({ backup: event.target.checked })} />
                        <span>{tx("每天备份网站目录（推荐）", "Back up the site folder daily (recommended)")}<span className="block text-xs text-muted-foreground">{tx("保存到备份中心，保留 7 份；可在备份中心推送到异地。", "Kept in the backup center, 7 copies; it can be pushed off-site from there.")}</span></span>
                      </label>}
                      {draft.domain && error && <p className="text-xs text-destructive">{error}</p>}
                      <div className="flex justify-end gap-2 pt-1">
                        <Button variant="outline" onClick={() => setEditing(null)} disabled={saving}>{t("common.cancel")}</Button>
                        <Button onClick={() => void save()} disabled={saving || Boolean(error)}>{saving && <Loader2 className="h-4 w-4 animate-spin" />}{editing.site ? tx("保存", "Save") : tx("创建", "Create")}</Button>
                      </div>
                    </div>
                  );
                })()}
              </DialogContent>
            </Dialog>

            <Dialog open={Boolean(viewer)} onOpenChange={(open) => !open && setViewer(null)}>
              <DialogContent className="max-w-3xl">
                <DialogHeader>
                  <DialogTitle>{viewer?.title}</DialogTitle>
                  <DialogDescription>{tx("只读查看，最近 100 行", "Read-only, last 100 lines")}</DialogDescription>
                </DialogHeader>
                <Output value={viewer?.output || ""} busy={Boolean(viewer?.loading)} placeholder="" />
              </DialogContent>
            </Dialog>

            {accessSite && state.hostId ? <WebsiteAccessDialog hostId={state.hostId} domain={accessSite.domain} access={accessSite} onClose={() => setAccessSite(null)} onSaved={() => { setAccessSite(null); void state.run("list"); }} /> : null}
            {statsSite && state.hostId ? <WebsiteStatsDialog hostId={state.hostId} domain={statsSite.domain} onClose={() => setStatsSite(null)} /> : null}
            {backupSite && state.hostId ? <SiteBackupDialog hostId={state.hostId} domain={backupSite.domain} root={backupSite.root} open onOpenChange={(open) => { if (!open) setBackupSite(null); }} /> : null}
            {settingsSite && state.hostId ? <SiteSettingsDialog hostId={state.hostId} domain={settingsSite.domain} open onOpenChange={(open) => { if (!open) setSettingsSite(null); }} onSaved={() => setCertTick((value) => value + 1)} /> : null}
            {sslSite && state.hostId ? <SiteSslDialog hostId={state.hostId} domain={sslSite.domain} open onOpenChange={(open) => { if (!open) { setSslSite(null); setCertTick((value) => value + 1); } }} onChanged={() => setCertTick((value) => value + 1)} /> : null}
            {care && state.hostId && care.kind === "speed" ? <SiteSpeedDialog hostId={state.hostId} site={care.site} open onOpenChange={(open) => !open && setCare(null)} /> : null}
            {care && state.hostId && care.kind === "tamper" ? <SiteTamperDialog hostId={state.hostId} site={care.site} open onOpenChange={(open) => !open && setCare(null)} /> : null}
            <Dialog open={Boolean(pending)} onOpenChange={(open) => !open && !saving && setPending(null)}>
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{pending?.action === "delete" ? tx("删除网站", "Delete site") : pending?.action === "enable" ? tx("启用网站", "Enable site") : tx("停用网站", "Disable site")}</DialogTitle>
                  <DialogDescription>
                    {pending?.action === "delete"
                      ? tx("将删除 {domain} 的 Nginx 配置并重载 Nginx；网站目录里的文件会保留。", "Removes the Nginx config for {domain} and reloads Nginx; files in the site directory are kept.", { domain: pending?.site.domain || "" })
                      : tx("将{action} {domain} 并重载 Nginx。", "This will {action} {domain} and reload Nginx.", { domain: pending?.site.domain || "", action: pending?.action === "enable" ? tx("启用", "enable") : tx("停用", "disable") })}
                  </DialogDescription>
                </DialogHeader>
                <div className="flex justify-end gap-2">
                  <Button variant="outline" onClick={() => setPending(null)} disabled={saving}>{t("common.cancel")}</Button>
                  <Button variant={pending?.action === "delete" ? "destructive" : "default"} onClick={() => void confirmPending()} disabled={saving}>{saving && <Loader2 className="h-4 w-4 animate-spin" />}{t("common.confirm")}</Button>
                </div>
              </DialogContent>
            </Dialog>
          </>
        );
      }}
    </Shell>
  );
}

/** Keeps the page's certificate list in step with the selected host. */
function SiteCertsSync({ hostId, tick, listed, onCerts }: { hostId?: string; tick: number; listed: string; onCerts: (certs: SiteCert[]) => void }) {
  const { certs, reload, error } = useSiteCerts(hostId);
  useEffect(() => { onCerts(certs); }, [certs, onCerts]);
  useEffect(() => { void reload(); }, [tick, listed, reload]);
  return error ? <ErrorNotice error={error} onRetry={reload} /> : null;
}

function websiteFailure(message: string, tx: (zh: string, en: string) => string) {
  const value = message.toLowerCase();
  if (value.includes("nginx is not installed")) return tx("这台主机没有安装 Nginx，请先到软件清单安装。", "Nginx is not installed; install it from Software first.");
  if (value.includes("nginx: [emerg]") || value.includes("test failed")) return tx("Nginx 配置校验失败，已自动回滚：", "Nginx rejected the config and it was rolled back: ") + message.split("\n").find((line) => line.includes("[emerg]"))?.trim();
  if (value.includes("symlink")) return tx("根目录包含符号链接或非法路径。", "The root contains a symlink or an unexpected path.");
  return message.split("\n").filter(Boolean).slice(-3).join(" ");
}
