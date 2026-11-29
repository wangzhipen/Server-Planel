// File transfers between hosts: the list, starting one and its details.
import { hostDisplayName } from "@/lib/host-name";
import { PageBarActions } from "@/components/page-bar-actions";
import { useMemo, useState, type FormEvent } from "react";
import { ArrowLeftRight, Loader2, RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { formatBytes } from "@/lib/formatters";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DataTable } from "@/components/data-table";
import { DetailDrawer } from "@/components/detail-drawer";
import { QueryState } from "@/components/ui/states";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Detail, requireSuccess, type Row, rows, taskIsActive, value, variant } from "@/pages/control/shared";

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
  const hostLabel = (id: string) => hostDisplayName(id, hosts.data?.hosts, t);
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
        <PageBarActions>
          <Select
            aria-label={t("core.transferStatusFilter")}
            value={statusFilter}
            onChange={(event) => setStatusFilter(event.target.value)}
            className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
          >
            <option value="all">{t("core.allStatuses")}</option>
            <option value="queued">{t("core.queued")}</option>
            <option value="running">{t("core.running")}</option>
            <option value="paused">{t("core.paused")}</option>
            <option value="interrupted">{t("core.interrupted")}</option>
            <option value="success">{t("core.succeeded")}</option>
            <option value="failed">{t("core.failed")}</option>
            <option value="cancelled">{t("core.cancelledStatus")}</option>
          </Select>
          <Button variant="outline" onClick={transfers.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </PageBarActions>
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
            <Select
              required
              aria-label={t("core.sourceHost")}
              value={sourceHostId}
              onChange={(event) => setSourceHostId(event.target.value)}
              className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("core.sourceHost")}</option>
              {hosts.data?.hosts.map((host) => (
                <option key={host.id} value={host.id}>
                  {host.name || host.address}
                </option>
              ))}
            </Select>
            <Select
              required
              aria-label={t("core.destinationHost")}
              value={destinationHostId}
              onChange={(event) => setDestinationHostId(event.target.value)}
              className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("core.destinationHost")}</option>
              {hosts.data?.hosts.map((host) => (
                <option key={host.id} value={host.id}>
                  {host.name || host.address}
                </option>
              ))}
            </Select>
            <Input
              required
              value={sourcePath}
              onChange={(event) => setSourcePath(event.target.value)}
              placeholder={t("core.sourcePath")}
              className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
            />
            <Input
              required
              value={destinationPath}
              onChange={(event) => setDestinationPath(event.target.value)}
              placeholder={t("core.destinationPath")}
              className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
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
      <Card>
        <CardHeader>
          <CardTitle>{t("core.list")}</CardTitle>
          <CardDescription>{t("core.transferListDescription")}</CardDescription>
        </CardHeader>
        <CardContent>
          <DataTable
            id="transfers"
            rows={filteredTasks}
            rowKey={(item) => value(item, "id")}
            loading={transfers.loading && !filteredTasks.length}
            error={filteredTasks.length ? undefined : transfers.error}
            onRetry={transfers.reload}
            emptyTitle={t("core.noMatchingTransfers")}
            onRowClick={(item) => setSelectedId(value(item, "id"))}
            activeKey={selectedId}
            columns={[
              { key: "task", header: t("core.task"), width: 100, value: (item) => value(item, "id"), cell: (item) => <span className="font-mono text-xs" title={value(item, "id")}>{value(item, "id").slice(0, 8)}</span> },
              { key: "route", header: t("core.sourceToDestination"), required: true, width: 380, value: (item) => `${hostLabel(value(item, "sourceHostId"))}:${value(item, "sourcePath")} → ${hostLabel(value(item, "destinationHostId"))}:${value(item, "destinationPath")}`, cell: (item) => <span className="block truncate" title={`${hostLabel(value(item, "sourceHostId"))}:${value(item, "sourcePath")} → ${hostLabel(value(item, "destinationHostId"))}:${value(item, "destinationPath")}`}><span className="font-medium">{hostLabel(value(item, "sourceHostId"))}</span>:{value(item, "sourcePath")} →{" "}
                          <span className="font-medium">{hostLabel(value(item, "destinationHostId"))}</span>:{value(item, "destinationPath")}</span> },
              { key: "progress", header: t("core.progress"), width: 100, value: (item) => transferPercent(item) ?? -1, cell: (item) => { const percent = transferPercent(item); return <span className="tabular-nums">{percent === undefined ? "—" : `${percent}%`}</span>; } },
              { key: "status", header: t("common.status"), width: 110, value: (item) => value(item, "status").toLowerCase(), cell: (item) => { const status = value(item, "status").toLowerCase(); return <Badge variant={variant(status)}>{statusLabel(status, t)}</Badge>; } },
              { key: "actions", header: t("core.actions"), required: true, align: "right", width: 180, cell: (item) => { const id = value(item, "id"); const status = value(item, "status").toLowerCase(); return <div className="flex justify-end gap-1">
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
                          </div>; } },
            ]}
          />
        </CardContent>
      </Card>
      <DetailDrawer open={Boolean(selectedId)} onClose={() => setSelectedId("")} title={t("core.transferDetails")} subtitle={<span className="font-mono text-xs">{selectedId}</span>}>
        {selectedId && (
          <QueryState loading={detail.loading} error={detail.error} onRetry={detail.reload} empty={!selectedTask} emptyTitle={t("core.taskNotFound")}>
            {selectedTask && <TransferDetails task={selectedTask} hostLabel={hostLabel} />}
          </QueryState>
        )}
      </DetailDrawer>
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

function transferPercent(item: Row) {
  const total = Number(item.totalBytes || item.size || 0);
  const done = Number(item.transferredBytes || item.transferred || 0);
  return total > 0 ? Math.min(100, Math.round((done * 100) / total)) : undefined;
}

function TransferDetails({ task, hostLabel }: { task: Row; hostLabel: (id: string) => string }) {
  const { t } = useI18n();
  const total = Number(task.totalBytes || task.size || 0);
  const done = Number(task.transferredBytes || task.transferred || 0);
  const progress =
    total > 0 ? Math.min(100, Math.round((done * 100) / total)) : undefined;
  return (
    <div className="space-y-4 text-sm">
      <div className="grid gap-3 sm:grid-cols-2">
        <Detail label={t("common.status")} value={statusLabel(value(task, "status"), t)} />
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
        <Detail label={t("core.updatedAt")} value={formatTimestamp(value(task, "updatedAt"))} />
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
          {hostLabel(value(task, "sourceHostId"))}：{value(task, "sourcePath")}
        </p>
        <p className="mt-1">
          {hostLabel(value(task, "destinationHostId"))}：{value(task, "destinationPath")}
        </p>
      </div>
    </div>
  );
}
