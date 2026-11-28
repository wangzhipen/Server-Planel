// One installed app: its state, actions, logs, backups and upgrades.
import { hostDisplayName } from "@/lib/host-name";
import { useEffect, useRef, useState } from "react";
import { ArchiveRestore, ArrowLeft, Copy, Download, Loader2, Play, RefreshCw, RotateCw, Square, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { errorMessage, responseError } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, localize } from "@/i18n";
import { useToast } from "@/components/ui/toast";
import { normalizeTaskProgress } from "@/lib/task-progress";
import { formatTimestamp } from "@/lib/formatters";
import { dockerFailure } from "@/pages/docker-failures";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { RadioGroup } from "@/components/ui/radio-group";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Progress } from "@/components/ui/progress";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { appActionText, ErrorState, Info, LoadingState, Metric, operationLabel, record, statusLabel, statusVariant, text } from "@/pages/apps/shared";
import { ConfigurationCard } from "@/pages/apps/configuration-card";
import { Input } from "@/components/ui/input";

export function InstanceView({
  id,
  onNavigate,
}: {
  id: string;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [actionBusy, setActionBusy] = useState("");
  const actionLock = useRef(false);
  const [actionError, setActionError] = useState("");
  const [logQuery, setLogQuery] = useState("");
  const [uninstallOpen, setUninstallOpen] = useState(false);
  const [deleteData, setDeleteData] = useState(false);
  const [pendingAction, setPendingAction] = useState("");
  const instance = useV8Query(
    (signal) => v8Api.getAppInstance(id, { signal }),
    [id],
    { passSignal: true, dedupKey: `app-instance:${id}` },
  );
  const item = instance.data?.instance;
  const task = useV8Query(
    (signal) =>
      item?.deploymentTaskId
        ? v8Api.getDeployment(item.deploymentTaskId, { signal })
        : Promise.resolve(undefined),
    [item?.deploymentTaskId],
    {
      enabled: Boolean(item?.deploymentTaskId),
      passSignal: true,
      dedupKey: item?.deploymentTaskId
        ? `app-task:${item.deploymentTaskId}`
        : undefined,
    },
  );
  const template = useV8Query(
    (signal) =>
      item?.templateId
        ? v8Api.getAppTemplate(item.templateId, { signal })
        : Promise.resolve(undefined),
    [item?.templateId],
    {
      enabled: Boolean(item?.templateId),
      passSignal: true,
      dedupKey: item?.templateId
        ? `app-instance-template:${item.templateId}`
        : undefined,
    },
  );
  const logs = useV8Query(
    (signal) => v8Api.getAppLogs(id, { signal, query: "?tail=500" }),
    [id],
    { passSignal: true, dedupKey: `app-logs:${id}` },
  );
  const history = useV8Query(
    (signal) => v8Api.listAppDeployments(id, { signal }),
    [id],
    { passSignal: true, dedupKey: `app-deployments:${id}` },
  );
  const latestAction = history.data?.deployments?.find((entry) =>
    ["start", "stop", "restart", "uninstall", "uninstall_delete_data"].includes(text(record(entry).operation)),
  );
  const actionTaskId = text(record(latestAction).taskId);
  const actionTask = useV8Query(
    (signal) =>
      actionTaskId
        ? v8Api.getTask(actionTaskId, { signal })
        : Promise.resolve(undefined),
    [actionTaskId],
    {
      enabled: Boolean(actionTaskId),
      passSignal: true,
      dedupKey: actionTaskId ? `app-action-task:${actionTaskId}` : undefined,
    },
  );
  const actionTaskStatus = text(actionTask.data?.task?.status).toLowerCase();
  const actionTaskPending = ["pending", "queued", "running", "paused", "cancelling"].includes(
    actionTaskStatus,
  );
  const settledAction = actionTaskStatus && !actionTaskPending ? `${actionTaskId}:${actionTaskStatus}` : "";
  useEffect(() => {
    if (!settledAction) return;
    void instance.reload();
    void history.reload();
  }, [settledAction]);
  const instanceHosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], {
    passSignal: true,
    dedupKey: "hosts-list",
  });
  const installTaskStatus = text(task.data?.task?.status).toLowerCase();
  const installTaskPending = [
    "pending",
    "queued",
    "checking",
    "running",
    "paused",
    "rollback",
    "cancelling",
  ].includes(installTaskStatus);
  useEffect(() => {
    if (!item) return;
    const instancePending = ["installing", "updating", "rolling_back", "uninstalling"].includes(
      item.status,
    );
    if (!instancePending && !installTaskPending && !actionTaskPending) return;
    const timer = window.setInterval(() => {
      void instance.reload();
      if (item.deploymentTaskId) void task.reload();
      if (actionTaskId) void actionTask.reload();
      void history.reload();
    }, 3000);
    return () => window.clearInterval(timer);
  }, [item?.status, item?.deploymentTaskId, actionTaskId, installTaskPending, actionTaskPending]);
  async function action(value: string) {
    if (!item || actionLock.current || actionTaskPending || installTaskPending) return;
    actionLock.current = true;
    setActionError("");
    setActionBusy(value);
    try {
      const response = await v8Api.appAction(id, {
        action: value,
        confirm: true,
      });
      if (response.success !== true) throw responseError(response, t);
      toast(t("common.actionSubmitted"), t("apps.actions"));
      await instance.reload();
      await history.reload();
    } catch (error) {
      setActionError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.actions"),
      );
      await instance.reload();
    } finally {
      actionLock.current = false;
      setActionBusy("");
    }
  }
  async function uninstall() {
    if (!item || actionLock.current || actionTaskPending || installTaskPending) return;
    actionLock.current = true;
    setActionError("");
    setActionBusy("uninstall");
    try {
      const response = await v8Api.uninstallApp(id, {
        confirm: true,
        deleteData,
        deleteDataConfirm: deleteData,
      });
      if (response.success !== true) throw responseError(response, t);
      setUninstallOpen(false);
      setDeleteData(false);
      toast(t("common.actionSubmitted"), t("apps.uninstall"));
      await instance.reload();
    } catch (error) {
      setActionError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.uninstall"),
      );
    } finally {
      actionLock.current = false;
      setActionBusy("");
    }
  }
  async function rollback() {
    if (!item || actionLock.current || actionTaskPending || installTaskPending) return;
    actionLock.current = true;
    setActionError("");
    setActionBusy("rollback");
    try {
      const response = await v8Api.rollbackApp(id, { confirm: true });
      if (response.success !== true) throw responseError(response, t);
      toast(t("common.actionSubmitted"), t("apps.rollback"));
      await instance.reload();
    } catch (error) {
      setActionError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.rollback"),
      );
    } finally {
      actionLock.current = false;
      setActionBusy("");
    }
  }
  async function upgrade() {
    if (!item || actionLock.current || actionTaskPending || installTaskPending) return;
    actionLock.current = true;
    setActionError("");
    setActionBusy("upgrade");
    try {
      const response = await v8Api.upgradeApp(id, { confirm: true });
      if (response.success !== true) throw responseError(response, t);
      toast(t("common.actionSubmitted"), t("apps.upgrade"));
      await instance.reload();
    } catch (error) {
      setActionError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.upgrade"),
      );
    } finally {
      actionLock.current = false;
      setActionBusy("");
    }
  }
  async function confirmPendingAction() {
    const value = pendingAction;
    setPendingAction("");
    if (value === "rollback") await rollback();
    else if (value === "upgrade") await upgrade();
    else if (value) await action(value);
  }
  function download() {
    const blob = new Blob([(logs.data?.logs || []).join("\n")], {
      type: "text/plain;charset=utf-8",
    });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = `${item?.name || "app"}-logs.txt`;
    anchor.click();
    URL.revokeObjectURL(url);
  }
  if (instance.loading) return <LoadingState />;
  if (instance.error || !item)
    return (
      <ErrorState
        message={instance.error ? errorMessage(instance.error, t) : t("common.notFound")}
        onRetry={() => instance.reload()}
      />
    );
  const filteredLogs = (logs.data?.logs || []).filter((line) =>
    line.toLowerCase().includes(logQuery.toLowerCase()),
  );
  const progress = normalizeTaskProgress(task.data?.task?.progress);
  const removed = item.status === "removed";
  const dataDeleted = (history.data?.deployments || []).some((entry) => text(record(entry).operation) === "uninstall_delete_data" && ["success", "completed"].includes(text(record(entry).status)));
  const hostName = hostDisplayName(item.hostId, instanceHosts.data?.hosts, t);
  // Nothing can be started or stopped while it is still being put in place.
  const busyStatus = ["installing", "updating", "rolling_back", "uninstalling"].includes(item.status);
  const actionTaskError = actionTaskStatus === "failed" ? text(actionTask.data?.task?.errorMessage) || text(actionTask.data?.task?.message) : "";
  return (
    <main className="space-y-5">
      <PageHeader
        item
        title={item.name}
        description={t("apps.instanceDescription")}
        actions={
          <Button variant="ghost" onClick={() => onNavigate("/apps/installed")}>
            <ArrowLeft className="h-4 w-4" />
            {t("apps.installed")}
          </Button>
        }
      />
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Metric
          label={t("apps.status")}
          value={statusLabel(item.status, t)}
          variant={statusVariant(item.status)}
        />
        <Metric
          label={t("apps.healthStatus")}
          value={statusLabel(text(item.health?.status, "unknown"), t)}
          variant={statusVariant(text(item.health?.status, "unknown"))}
        />
        <Metric label={t("apps.host")} value={hostName} />
        <Metric label={t("common.version")} value={item.templateVersion} />
      </div>
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <CardTitle>{t("apps.actions")}</CardTitle>
              {removed && <CardDescription>{dataDeleted ? localize("应用和数据都已删除。", "The app and its data are gone.") : localize("应用已卸载，数据还保留在主机上。", "The app is uninstalled. Its data is still on the host.")}</CardDescription>}
            </div>
            <div className="flex flex-wrap gap-2">
              {!removed && <>
              <Button
                size="sm"
                disabled={Boolean(actionBusy) || actionTaskPending || busyStatus || item.status === "running"}
                onClick={() => setPendingAction("start")}
              >
                <Play className="h-4 w-4" />
                {t("apps.start")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={Boolean(actionBusy) || actionTaskPending || busyStatus || item.status === "stopped"}
                onClick={() => setPendingAction("restart")}
              >
                <RotateCw className="h-4 w-4" />
                {t("apps.restart")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={Boolean(actionBusy) || actionTaskPending || busyStatus || item.status === "stopped"}
                onClick={() => setPendingAction("stop")}
              >
                <Square className="h-4 w-4" />
                {t("apps.stop")}
              </Button>
              {text(
                template.data?.template.versions?.[0] &&
                  record(template.data.template.versions[0]).version,
              ) !== item.templateVersion && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={Boolean(actionBusy) || actionTaskPending}
                  onClick={() => setPendingAction("upgrade")}
                >
                  <RefreshCw className="h-4 w-4" />
                  {t("apps.upgrade")}
                </Button>
              )}
              {item.status === "failed" && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={Boolean(actionBusy) || actionTaskPending}
                  onClick={() => setPendingAction("rollback")}
                >
                  <RotateCw className="h-4 w-4" />
                  {t("apps.rollback")}
                </Button>
              )}
              </>}
              {!(removed && dataDeleted) && (
                <Button
                  size="sm"
                  variant="destructive"
                  disabled={Boolean(actionBusy) || actionTaskPending}
                  onClick={() => { setDeleteData(removed); setUninstallOpen(true); }}
                >
                  <Trash2 className="h-4 w-4" />
                  {removed ? localize("删除保留的数据", "Delete the kept data") : t("apps.uninstall")}
                </Button>
              )}
              {!removed && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={Boolean(actionBusy) || actionTaskPending}
                  onClick={() => onNavigate(`/backups?applicationInstanceId=${encodeURIComponent(item.id)}`)}
                >
                  <ArchiveRestore className="h-4 w-4" />
                  {t("nav.backups.label")}
                </Button>
              )}
            </div>
          </div>
        </CardHeader>
        <CardContent>
          {task.data?.task && (installTaskPending || installTaskStatus === "failed") && (
            <div className="space-y-2">
              <div className="flex justify-between text-sm">
                <span>{t("apps.deploymentTask")}</span>
                <span>
                  {progress === undefined
                    ? t("apps.progressUnavailable")
                    : `${progress}%`}
                </span>
              </div>
              <Progress value={progress} />
            </div>
          )}
          {actionTask.data?.task && (actionTaskPending || actionTaskStatus === "failed") && (
            <div className="space-y-2 rounded-md border p-3">
              <div className="text-sm">
                {operationLabel(text(record(latestAction).operation))} · {statusLabel(actionTaskStatus, t)}
              </div>
              {Number.isFinite(Number(actionTask.data.task.progress)) && (
                <Progress value={normalizeTaskProgress(actionTask.data.task.progress)} />
              )}
              {actionTaskError && <p className="text-sm text-destructive">{dockerFailure(actionTaskError)}</p>}
            </div>
          )}
        </CardContent>
      </Card>
      {!removed && <ConfigurationCard instance={item} onUpdated={() => instance.reload()} />}
      <div className="grid gap-5 xl:grid-cols-2">
        <Card>
          <CardHeader>
            <div className="flex items-center justify-between gap-2">
              <div>
                <CardTitle>{t("apps.logs")}</CardTitle>
              </div>
              <div className="flex gap-1">
                <Button size="sm" variant="ghost" onClick={() => logs.reload()}>
                  <RefreshCw className="h-4 w-4" />
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() =>
                    copyToClipboard(filteredLogs.join("\n"))
                  }
                >
                  <Copy className="h-4 w-4" />
                </Button>
                <Button size="sm" variant="ghost" onClick={download}>
                  <Download className="h-4 w-4" />
                </Button>
              </div>
            </div>
          </CardHeader>
          <CardContent className="space-y-3">
            <Input
              value={logQuery}
              onChange={(event) => setLogQuery(event.target.value)}
              placeholder={t("common.search")}
              className="h-9 w-full rounded-md border bg-background px-3 text-sm"
            />
            {logs.error ? (
              <p className="text-sm text-muted-foreground">
                {errorMessage(logs.error, t)}
              </p>
            ) : (
              <pre className="max-h-80 overflow-auto rounded-lg border bg-muted/40 p-3 text-xs leading-5 text-foreground">
                {filteredLogs.join("\n") || t("common.noData")}
              </pre>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>{t("apps.history")}</CardTitle>
          </CardHeader>
          <CardContent className="space-y-2">
            {history.data?.deployments?.length ? (
              history.data.deployments.map((entry, index) => {
                const value = record(entry);
                return (
                  <div
                    key={text(value.id, String(index))}
                    className="flex items-center justify-between gap-3 rounded-md border p-3 text-sm"
                  >
                    <span>
                      {operationLabel(text(value.operation))} ·{" "}
                      {statusLabel(text(value.status), t)}
                    </span>
                    <span className="text-xs text-muted-foreground">
                      {formatTimestamp(value.createdAt)}
                    </span>
                  </div>
                );
              })
            ) : (
              <p className="text-sm text-muted-foreground">
                {t("common.noData")}
              </p>
            )}
          </CardContent>
        </Card>
      </div>
      <Dialog
        open={Boolean(pendingAction)}
        onOpenChange={(open) => !open && setPendingAction("")}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>{appActionText(pendingAction, item.name)}</DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingAction("")}>
              {t("common.cancel")}
            </Button>
            <Button
              disabled={Boolean(actionBusy)}
              onClick={() => void confirmPendingAction()}
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      {actionError && <p role="alert" className="text-sm text-destructive">{actionError}{localize("。先刷新原实例和关联任务，核对是否已执行；不要重复提交结果不明的操作。", ". Refresh the instance and its tasks to see whether it ran; do not resubmit an operation with an unknown result.")}</p>}
      <Dialog open={uninstallOpen} onOpenChange={setUninstallOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{removed ? localize("删除保留的数据", "Delete the kept data") : t("apps.uninstallConfirm")}</DialogTitle>
            <DialogDescription>{removed ? t("apps.deleteDataWarning") : localize("容器会被删除，占用的端口会释放。", "The containers are removed and their ports are freed.")}</DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-sm">
            <Info label={t("apps.instance")} value={item.name} />
            <Info label={t("apps.host")} value={hostName} />
            {!removed && <>
            <RadioGroup
              label={localize("应用数据", "The app's data")}
              value={deleteData ? "delete" : "keep"}
              onValueChange={(value) => setDeleteData(value === "delete")}
              options={[
                { value: "keep", label: t("apps.retainData") },
                { value: "delete", label: <span className="font-medium text-destructive">{t("apps.deleteData")}</span>, description: t("apps.deleteDataWarning") },
              ]}
            />
            </>}
          </div>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setUninstallOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              disabled={Boolean(actionBusy)}
              onClick={uninstall}
            >
              {actionBusy === "uninstall" ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : null}
              {removed ? localize("删除数据", "Delete data") : t("apps.uninstall")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </main>
  );
}
