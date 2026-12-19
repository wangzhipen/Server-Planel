// The deployments page: catalog, plan, run and follow a deployment.
import { PageBarActions } from "@/components/page-bar-actions";
import { useEffect, useState } from "react";
import { CheckCircle2, ClipboardList, Cloud, RefreshCw, RotateCcw, ShieldCheck } from "lucide-react";
import { v8Api, type V8DeploymentPlanResult, type V8DeploymentTaskList } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useAppStore } from "@/stores/app-store";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { GitDeploySection } from "@/pages/git-deploy";
import { SecretStoresSection } from "@/pages/secret-stores";
import { Select } from "@/components/ui/select";
import { normalizePlan, normalizeTaskList, normalizeTaskResult, statusValue } from "@/pages/deployments/normalize";
import { CatalogCard, LogCard, PlanCard, TaskCard } from "@/pages/deployments/cards";
import { useDefaultHost } from "@/lib/use-default-host";
import "@/i18n/pages/shared-deployments";

export function DeploymentsPage() {
  const { t } = useI18n();
  const { toast } = useToast();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const catalog = useV8Query(
    (signal) =>
      v8Api.listDeploymentCatalog({ signal }).then((response) => {
        if (response.success !== true)
          throw new Error(t("core.operationFailed"));
        // app-* manifests belong to the application center's instances.
        return { ...response, deployments: response.deployments.filter((item) => !item.id.startsWith("app-")) };
      }),
    [t],
    { passSignal: true, dedupKey: "deployment-catalog" },
  );
  const hosts = useV8Query(
    (signal) =>
      v8Api.listHosts({ signal }).then((response) => {
        if (response.success !== true)
          throw new Error(t("core.operationFailed"));
        return response;
      }),
    [t],
    {
      passSignal: true,
      dedupKey: "hosts-list",
    },
  );
  const tasks = useV8Query<V8DeploymentTaskList>(
    (signal) =>
      v8Api
        .listDeployments({ signal })
        .then((response) =>
          normalizeTaskList(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "deployment-tasks" },
  );
  const [deploymentId, setDeploymentId] = useState("");
  const [plan, setPlan] = useState<V8DeploymentPlanResult>();
  const [selectedTaskId, setSelectedTaskId] = useState("");
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [rollbackOpen, setRollbackOpen] = useState(false);
  const [taskActionConfirm, setTaskActionConfirm] = useState<
    "cancel" | "retry" | null
  >(null);
  const selectedTask =
    tasks.data?.tasks.find((item) => item.id === selectedTaskId) ||
    tasks.data?.tasks[0];
  const logs = useV8Query(
    (signal) =>
      selectedTask
        ? v8Api
            .getDeploymentLogs(selectedTask.id, { signal })
            .then((response) => {
              if (response.success !== true)
                throw new Error(t("core.operationFailed"));
              return {
                ...response,
                logs: Array.isArray(response.logs) ? response.logs : [],
              };
            })
        : Promise.resolve(undefined),
    [selectedTask?.id, t],
    {
      enabled: Boolean(selectedTask),
      passSignal: true,
      dedupKey: selectedTask ? `deployment-logs:${selectedTask.id}` : undefined,
    },
  );
  const taskIsActive = Boolean(
    selectedTask &&
    [
      "pending",
      "checking",
      "installing",
      "deploying",
      "health_check",
      "starting",
      "running",
    ].includes(statusValue(selectedTask.status)),
  );

  useEffect(() => {
    if (!deploymentId && catalog.data?.deployments[0])
      setDeploymentId(catalog.data.deployments[0].id);
  }, [catalog.data, deploymentId]);
  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  useEffect(() => {
    if (!selectedHostId && fallbackHost)
      setSelectedHostId(fallbackHost.id, { syncUrl: false });
  }, [fallbackHost, hosts.data, selectedHostId, setSelectedHostId]);
  useEffect(() => {
    if (!selectedTaskId && tasks.data?.tasks[0])
      setSelectedTaskId(tasks.data.tasks[0].id);
    if (
      selectedTaskId &&
      tasks.data &&
      !tasks.data.tasks.some((item) => item.id === selectedTaskId)
    )
      setSelectedTaskId(tasks.data.tasks[0]?.id || "");
  }, [selectedTaskId, tasks.data]);

  useTaskPolling({
    enabled: Boolean(selectedTask && taskIsActive),
    intervalMs: 3000,
    onPoll: () => {
      tasks.reload();
      logs.reload();
    },
  });

  async function generatePlan() {
    if (!deploymentId || !selectedHostId) return;
    try {
      const result = await v8Api.planDeployment({
        deploymentId,
        hostId: selectedHostId,
      });
      if (result.success !== true)
        throw new Error(
          t("deployments.dataUnavailable", {
            message: t("core.operationFailed"),
          }),
        );
      setPlan(normalizePlan(result));
    } catch (error) {
      toast(
        t("deployments.dataUnavailable", { message: errorMessage(error, t) }),
      );
    }
  }

  async function createAndStart() {
    if (!deploymentId || !selectedHostId) return;
    try {
      const created = await v8Api.createDeployment({
        deploymentId,
        hostId: selectedHostId,
        confirm: true,
      });
      const createdTask = normalizeTaskResult(
        created,
        t("core.operationFailed"),
      );
      setSelectedTaskId(createdTask.task.id);
      setConfirmOpen(false);
      toast(t("deployments.taskCreated"), createdTask.task.deploymentName);
      try {
        normalizeTaskResult(
          await v8Api.startDeployment(createdTask.task.id),
          t("core.operationFailed"),
        );
        tasks.reload();
        toast(t("deployments.taskStarted"));
      } catch (startError) {
        tasks.reload();
        toast(
          t("deployments.taskCreatedStartFailed"),
          errorMessage(startError, t),
        );
      }
    } catch (error) {
      toast(
        t("deployments.dataUnavailable", { message: errorMessage(error, t) }),
      );
    }
  }

  async function rollback() {
    if (!selectedTask) return;
    try {
      const result = await v8Api.rollbackDeployment(selectedTask.id, {
        confirm: true,
      });
      normalizeTaskResult(result, t("core.operationFailed"));
      setRollbackOpen(false);
      tasks.reload();
      logs.reload();
      toast(t("deployments.rolledBack"));
    } catch (error) {
      toast(
        t("deployments.dataUnavailable", { message: errorMessage(error, t) }),
      );
    }
  }

  async function cancelTask() {
    if (!selectedTask) return;
    try {
      const result = await v8Api.cancelDeployment(selectedTask.id);
      normalizeTaskResult(result, t("core.operationFailed"));
      tasks.reload();
      logs.reload();
      toast(t("deployments.cancelled"));
    } catch (error) {
      toast(
        t("deployments.dataUnavailable", { message: errorMessage(error, t) }),
      );
    }
  }

  async function retryTask() {
    if (!selectedTask) return;
    try {
      const result = await v8Api.retryDeployment(selectedTask.id);
      const retried = normalizeTaskResult(result, t("core.operationFailed"));
      setSelectedTaskId(retried.task.id);
      tasks.reload();
      toast(t("deployments.retried"));
    } catch (error) {
      toast(
        t("deployments.dataUnavailable", { message: errorMessage(error, t) }),
      );
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("deployments.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("deployments.description")}
          </p>
        </div>
        <PageBarActions>
          <Button
            variant="outline"
            onClick={() => {
              catalog.reload();
              hosts.reload();
              tasks.reload();
            }}
          >
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </PageBarActions>
      </div>
      {(catalog.error || hosts.error || tasks.error) && (
        <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30">
          <CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">
            {t("deployments.dataUnavailable", {
              message: errorMessage(
                catalog.error || hosts.error || tasks.error,
                t,
              ),
            })}
          </CardContent>
        </Card>
      )}
      <section className="grid gap-6 xl:grid-cols-[1.1fr_.9fr]">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Cloud className="h-4 w-4 text-primary" />
              {t("deployments.assistant")}
            </CardTitle>
            <CardDescription>
              {t("deployments.assistantDescription")}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-5">
            <div className="grid gap-4 sm:grid-cols-2">
              <label className="space-y-2 text-sm">
                <span className="text-muted-foreground">
                  {t("deployments.chooseApplication")}
                </span>
                <Select
                  value={deploymentId}
                  onChange={(event) => {
                    setDeploymentId(event.target.value);
                    setPlan(undefined);
                  }}
                  className="h-10 w-full rounded-md border bg-background px-3"
                >
                  {catalog.data?.deployments.map((item) => (
                    <option key={item.id} value={item.id}>
                      {item.name} · {item.version}
                    </option>
                  ))}
                </Select>
              </label>
              <label className="space-y-2 text-sm">
                <span className="text-muted-foreground">
                  {t("deployments.chooseHost")}
                </span>
                <Select
                  value={selectedHostId || ""}
                  onChange={(event) => setSelectedHostId(event.target.value)}
                  className="h-10 w-full rounded-md border bg-background px-3"
                >
                  <option value="">{t("common.chooseHost")}</option>
                  {hosts.data?.hosts.map((host) => (
                    <option key={host.id} value={host.id}>
                      {host.name || host.address}
                    </option>
                  ))}
                </Select>
              </label>
            </div>
            <div className="rounded-lg border bg-muted/30 p-4 text-sm text-muted-foreground">
              <div className="flex items-center gap-2 text-foreground">
                <ShieldCheck className="h-4 w-4 text-emerald-600" />
                {t("deployments.safeBoundary")}
              </div>
            </div>
            <Button
              onClick={generatePlan}
              disabled={
                !deploymentId ||
                !selectedHostId ||
                catalog.loading ||
                hosts.loading
              }
            >
              <ClipboardList className="h-4 w-4" />
              {t("deployments.plan")}
            </Button>
            {plan && (
              <PlanCard
                plan={plan}
                t={t}
                onConfirm={() => setConfirmOpen(true)}
              />
            )}
          </CardContent>
        </Card>
        <CatalogCard
          catalog={catalog.data?.deployments || []}
          loading={catalog.loading}
          error={catalog.error}
          t={t}
        />
      </section>
      <section className="grid gap-6 xl:grid-cols-[1.1fr_.9fr]">
        <TaskCard
          tasks={tasks.data?.tasks || []}
          hostNames={new Map((hosts.data?.hosts || []).map((host) => [host.id, host.name || host.address]))}
          loading={tasks.loading}
          error={tasks.error}
          selectedId={selectedTask?.id}
          onSelect={setSelectedTaskId}
          onRefresh={tasks.reload}
          t={t}
        />
        <LogCard
          task={selectedTask}
          logs={logs.data?.logs || []}
          loading={logs.loading}
          error={logs.error}
          onRollback={() => setRollbackOpen(true)}
          onCancel={() => setTaskActionConfirm("cancel")}
          onRetry={() => setTaskActionConfirm("retry")}
          t={t}
        />
      </section>
      <GitDeploySection hosts={hosts.data?.hosts ?? []} />
      <SecretStoresSection />
      <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("deployments.confirmTitle")}</DialogTitle>
            <DialogDescription>
              {t("deployments.confirmDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setConfirmOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button onClick={createAndStart}>
              <CheckCircle2 className="h-4 w-4" />
              {t("deployments.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      <Dialog open={rollbackOpen} onOpenChange={setRollbackOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("deployments.rollbackTitle")}</DialogTitle>
            <DialogDescription>
              {t("deployments.rollbackDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setRollbackOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button variant="destructive" onClick={rollback}>
              <RotateCcw className="h-4 w-4" />
              {t("deployments.rollback")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(taskActionConfirm)}
        onOpenChange={(open) => !open && setTaskActionConfirm(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {taskActionConfirm === "cancel"
                ? t("deployments.cancel")
                : t("deployments.retry")}
            </DialogTitle>
            <DialogDescription>
              {taskActionConfirm === "cancel"
                ? t("deployments.cancelConfirm")
                : t("deployments.retryConfirm")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button
              variant="outline"
              onClick={() => setTaskActionConfirm(null)}
            >
              {t("common.cancel")}
            </Button>
            <Button
              variant={
                taskActionConfirm === "cancel" ? "destructive" : "default"
              }
              onClick={() => {
                const action = taskActionConfirm;
                setTaskActionConfirm(null);
                if (action === "cancel") void cancelTask();
                else if (action === "retry") void retryTask();
              }}
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
