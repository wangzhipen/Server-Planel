// File transfers between hosts: the list, starting one and its details.
import { hostDisplayName } from "@/lib/host-name";
import { PageBarActions } from "@/components/page-bar-actions";
import { useMemo, useState, type FormEvent } from "react";
import { ArrowLeftRight, Loader2, RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { formatBytes } from "@/lib/formatters";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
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
                        <TableCell className="whitespace-nowrap font-mono text-xs" title={id}>
                          {id.slice(0, 8)}
                        </TableCell>
                        <TableCell className="max-w-72 truncate" title={`${hostLabel(value(item, "sourceHostId"))}:${value(item, "sourcePath")} → ${hostLabel(value(item, "destinationHostId"))}:${value(item, "destinationPath")}`}>
                          <span className="font-medium">{hostLabel(value(item, "sourceHostId"))}</span>:{value(item, "sourcePath")} →{" "}
                          <span className="font-medium">{hostLabel(value(item, "destinationHostId"))}</span>:{value(item, "destinationPath")}
                        </TableCell>
                        <TableCell className="whitespace-nowrap tabular-nums">{progress}</TableCell>
                        <TableCell className="whitespace-nowrap">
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
