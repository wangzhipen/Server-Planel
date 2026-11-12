import { PageBarActions } from "@/components/page-bar-actions";
import { englishServerMessage } from "@/errors/server-messages";
import { useEffect, useState } from "react";
import {
  AlertTriangle,
  CheckCircle2,
  ClipboardList,
  Cloud,
  Loader2,
  PackageCheck,
  RefreshCw,
  RotateCcw,
  Server,
  ShieldCheck,
} from "lucide-react";
import {
  v8Api,
  type V8DeploymentPlanResult,
  type V8DeploymentTask,
  type V8DeploymentTaskList,
} from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { useAppStore } from "@/stores/app-store";
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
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
import { Progress } from "@/components/ui/progress";
import { formatTimestamp } from "@/lib/formatters";
import { normalizeTaskProgress } from "@/lib/task-progress";
import { GitDeploySection } from "@/pages/git-deploy";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

export function deploymentResponseSucceeded(response: Record<string, unknown>) {
  return (
    response.success === true &&
    Boolean(response.task || response.deployment || response.environment)
  );
}

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function stringValue(value: unknown, fallback = "") {
  return value === undefined || value === null ? fallback : String(value);
}

function numberValue(value: unknown, fallback = 0) {
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function booleanValue(value: unknown, fallback = false) {
  return typeof value === "boolean" ? value : fallback;
}

function statusValue(value: unknown) {
  return String(value || "unknown").toLowerCase();
}

function deploymentProgressAvailable(task: V8DeploymentTask) {
  return (task as V8DeploymentTask & { progressAvailable?: unknown })
    .progressAvailable !== false;
}

function stringArray(value: unknown) {
  return Array.isArray(value) ? value.map((item) => String(item)) : [];
}

function normalizeStep(value: unknown) {
  const item = record(value);
  return {
    action: stringValue(item.action),
    executor: stringValue(item.executor),
    id: stringValue(item.id),
    order: numberValue(item.order),
    payload: record(item.payload),
    result: stringValue(item.result),
    status: stringValue(item.status, "unknown"),
    target: stringValue(item.target),
    type: stringValue(item.type),
  };
}

/** Normalize runtime compatibility payloads before they reach JSX. */
export function normalizeDeploymentTask(
  value: unknown,
): V8DeploymentTask & { progressAvailable: boolean } {
  const data = record(value);
  const normalizedProgress = normalizeTaskProgress(data.progress);
  const preState = record(data.preState);
  const packageState = record(preState.package);
  const serviceState = record(preState.service);
  const composeState = record(preState.compose);
  const containers = Array.isArray(preState.containers)
    ? preState.containers.map((entry) => {
        const item = record(entry);
        return {
          id: stringValue(item.id),
          name: stringValue(item.name),
          status: stringValue(item.status, "unknown"),
        };
      })
    : [];
  return {
    appliedSteps: Array.isArray(data.appliedSteps)
      ? data.appliedSteps.map(normalizeStep)
      : [],
    attempt: numberValue(data.attempt),
    createdAt: stringValue(data.createdAt),
    deploymentId: stringValue(data.deploymentId),
    deploymentName: stringValue(data.deploymentName, "—"),
    error: stringValue(data.error),
    hostId: stringValue(data.hostId),
    id: stringValue(data.id),
    phase: stringValue(data.phase, "unknown"),
    preState: {
      compose: {
        existed: booleanValue(composeState.existed),
        file: stringValue(composeState.file),
        installed: booleanValue(composeState.installed),
        known: booleanValue(composeState.known),
        project: stringValue(composeState.project),
        version: stringValue(composeState.version),
        workspaceExisted: booleanValue(composeState.workspaceExisted),
      },
      configuration: stringArray(preState.configuration),
      containers,
      deploymentType: stringValue(preState.deploymentType),
      directoriesCreated: stringArray(preState.directoriesCreated),
      filesCreated: stringArray(preState.filesCreated),
      package: {
        existed: booleanValue(packageState.existed),
        known: booleanValue(packageState.known),
        version: stringValue(packageState.version),
      },
      ports: Array.isArray(preState.ports)
        ? preState.ports.map((port) => numberValue(port))
        : [],
      service: {
        enabled: booleanValue(serviceState.enabled),
        existed: booleanValue(serviceState.existed),
        known: booleanValue(serviceState.known),
        running: booleanValue(serviceState.running),
      },
    },
    // Keep the contract's numeric field for compatibility while exposing
    // whether the backend actually supplied a finite progress value. The UI
    // uses this marker to avoid presenting a fabricated 0% state.
    progress: normalizedProgress ?? 0,
    progressAvailable: normalizedProgress !== undefined,
    recoveryState: stringValue(data.recoveryState),
    retryOf: stringValue(data.retryOf),
    rollbackAvailable: booleanValue(data.rollbackAvailable),
    rollbackSteps: Array.isArray(data.rollbackSteps)
      ? data.rollbackSteps.map(normalizeStep)
      : [],
    status: stringValue(data.status, "unknown"),
    updatedAt: stringValue(data.updatedAt),
  };
}

function normalizeTaskList(response: V8DeploymentTaskList, message: string) {
  if (response.success !== true) throw new Error(message);
  return {
    ...response,
    tasks: Array.isArray(response.tasks)
      ? response.tasks.map(normalizeDeploymentTask)
      : [],
  };
}

function normalizeTaskResult<T extends { success?: boolean; task?: unknown }>(
  response: T,
  message: string,
) {
  if (
    response.success !== true ||
    !response.task ||
    typeof response.task !== "object"
  )
    throw new Error(message);
  return {
    ...response,
    task: normalizeDeploymentTask(response.task),
  };
}

function normalizePlan(result: V8DeploymentPlanResult) {
  const data = record(result as unknown);
  const deployment = record(data.deployment);
  const environment = record(data.environment);
  const prerequisites = record(data.prerequisites);
  return {
    ...result,
    deployment: {
      ...record(result.deployment),
      name: stringValue(deployment.name, "—"),
    },
    environment: {
      ...record(result.environment),
      os: stringValue(environment.os, "—"),
      osVersion: stringValue(environment.osVersion),
      packageManager: stringValue(environment.packageManager, "—"),
      dockerInstalled: booleanValue(environment.dockerInstalled),
    },
    prerequisites: {
      ...record(result.prerequisites),
      available: booleanValue(prerequisites.available),
      installable: stringArray(prerequisites.installable),
      reason: stringValue(prerequisites.reason),
    },
    steps: stringArray(data.steps),
    warnings: stringArray(data.warnings),
  } as V8DeploymentPlanResult;
}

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
  useEffect(() => {
    if (!selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, selectedHostId, setSelectedHostId]);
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

function PlanCard({
  plan,
  t,
  onConfirm,
}: {
  plan: V8DeploymentPlanResult;
  t: ReturnType<typeof useI18n>["t"];
  onConfirm: () => void;
}) {
  return (
    <div className="space-y-4 rounded-xl border border-primary/30 bg-primary/5 p-4">
      <div className="flex items-start justify-between gap-3">
        <div>
          <p className="font-medium">
            {t("deployments.planTitle")}: {plan.deployment.name}
          </p>
          <p className="mt-1 text-xs text-muted-foreground">
            {t("deployments.target")}: {plan.environment.os} ·{" "}
            {plan.environment.packageManager}
          </p>
        </div>
        <Badge variant={plan.warnings.length ? "warning" : "success"}>
          {plan.warnings.length ? t("status.warning") : t("status.success")}
        </Badge>
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <Info
          label={t("deployments.os")}
          value={plan.environment.os + " " + plan.environment.osVersion}
        />
        <Info
          label={t("deployments.packageManager")}
          value={plan.environment.packageManager}
        />
        <Info
          label={t("deployments.dockerRequired")}
          value={
            plan.environment.dockerInstalled
              ? t("deployments.dockerInstalled")
              : t("deployments.dockerMissing")
          }
        />
        <Info
          label={t("deployments.prerequisite")}
          value={
            plan.prerequisites.available
              ? t("status.success")
              : plan.prerequisites.installable.length
                ? t("deployments.prerequisiteInstallable")
                : plan.prerequisites.reason
          }
        />
      </div>
      <List label={t("deployments.steps")} values={plan.steps} />
      {plan.warnings.length ? (
        <List
          label={t("deployments.warnings")}
          values={plan.warnings}
          warning
        />
      ) : (
        <p className="text-xs text-emerald-700 dark:text-emerald-300">
          {t("deployments.noWarnings")}
        </p>
      )}
      <Button onClick={onConfirm}>
        <CheckCircle2 className="h-4 w-4" />
        {t("deployments.confirm")}
      </Button>
    </div>
  );
}

function CatalogCard({
  catalog,
  loading,
  error,
  t,
}: {
  catalog: {
    id: string;
    name: string;
    version: string;
    description: string;
    install: { mode: string };
    rollback: { mode: string };
  }[];
  loading: boolean;
  error?: Error;
  t: ReturnType<typeof useI18n>["t"];
}) {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <PackageCheck className="h-4 w-4 text-primary" />
          {t("deployments.catalog")}
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        {loading ? (
          <Loader2 className="mx-auto h-5 w-5 animate-spin text-muted-foreground" />
        ) : error ? (
          <p className="text-sm text-red-600">{errorMessage(error, t)}</p>
        ) : (
          catalog.map((item) => (
            <div key={item.id} className="rounded-lg border p-3">
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <p className="font-medium">{localize(item.name, englishServerMessage(item.name) || item.name)}</p>
                  <p className="mt-1 text-xs text-muted-foreground">
                    {item.id} · {item.version}
                  </p>
                </div>
                <Badge variant="outline">{item.install.mode}</Badge>
              </div>
              <p className="mt-2 text-sm text-muted-foreground">
                {localize(item.description, englishServerMessage(item.description) || item.description)}
              </p>
              <p className="mt-2 text-xs text-muted-foreground">
                {t("deployments.rollback")}: {item.rollback.mode}
              </p>
            </div>
          ))
        )}
        {!loading && !error && !catalog.length && (
          <p className="py-8 text-center text-sm text-muted-foreground">
            {t("common.noData")}
          </p>
        )}
      </CardContent>
    </Card>
  );
}

function TaskCard({
  tasks,
  hostNames,
  loading,
  selectedId,
  onSelect,
  onRefresh,
  error,
  t,
}: {
  tasks: V8DeploymentTask[];
  hostNames: Map<string, string>;
  loading: boolean;
  selectedId?: string;
  onSelect: (id: string) => void;
  onRefresh: () => void;
  error?: Error;
  t: ReturnType<typeof useI18n>["t"];
}) {
  return (
    <Card>
      <CardHeader>
        <div className="flex items-center justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2">
              <Server className="h-4 w-4 text-primary" />
              {t("deployments.tasks")}
            </CardTitle>
            <CardDescription>{t("deployments.progress")}</CardDescription>
          </div>
          <Button
            size="icon"
            variant="ghost"
            onClick={onRefresh}
            aria-label={t("common.refresh")}
          >
            <RefreshCw className="h-4 w-4" />
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-2">
        {loading && (
          <Loader2 className="mx-auto h-5 w-5 animate-spin text-muted-foreground" />
        )}
        {!loading && error ? (
          <p className="text-sm text-red-600">{errorMessage(error, t)}</p>
        ) : (
          tasks.map((task) => (
            <PlainButton
              type="button"
              key={task.id}
              onClick={() => onSelect(task.id)}
              className={`w-full rounded-lg border p-3 text-left transition-colors hover:bg-accent ${selectedId === task.id ? "border-primary bg-accent/60" : ""}`}
            >
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <p className="truncate text-sm font-medium">
                    {task.deploymentName}
                  </p>
                  <p className="mt-1 text-xs text-muted-foreground">
                    {hostNames.get(task.hostId) || task.hostId} · {t("deployments.phase")}:{" "}
                    {statusLabel(task.phase, t)}
                  </p>
                </div>
                <StatusBadge status={task.status} t={t} />
              </div>
              <Progress value={deploymentProgressAvailable(task) ? task.progress : undefined} className="mt-3" />
              <div className="mt-2 flex justify-between gap-3 text-xs text-muted-foreground">
                <span>{deploymentProgressAvailable(task) ? `${task.progress}%` : localize("等待后端进度", "Waiting for progress")}</span>
                <span className="truncate">
                  {deploymentError(task.error, t)}
                </span>
              </div>
            </PlainButton>
          ))
        )}
        {!loading && !error && !tasks.length && (
          <p className="py-8 text-center text-sm text-muted-foreground">
            {t("deployments.noTasks")}
          </p>
        )}
      </CardContent>
    </Card>
  );
}

function LogCard({
  task,
  logs,
  loading,
  error,
  onRollback,
  onCancel,
  onRetry,
  t,
}: {
  task?: V8DeploymentTask;
  logs: {
    id: string;
    phase: string;
    message: string;
    level: string;
    createdAt: string;
  }[];
  loading: boolean;
  error?: Error;
  onRollback: () => void;
  onCancel: () => void;
  onRetry: () => void;
  t: ReturnType<typeof useI18n>["t"];
}) {
  const active =
    task &&
    ["pending", "checking", "installing", "deploying", "health_check"].includes(
      statusValue(task.status),
    );
  const retryable =
    task && ["failed", "cancelled"].includes(statusValue(task.status));
  return (
    <Card>
      <CardHeader>
        <div className="flex items-start justify-between gap-3">
          <div>
            <CardTitle>{t("deployments.logs")}</CardTitle>
            <CardDescription>
              {task ? task.deploymentName : t("deployments.noTasks")}
            </CardDescription>
          </div>
          <div className="flex flex-wrap justify-end gap-2">
            {active && (
              <Button variant="outline" size="sm" onClick={onCancel}>
                <RotateCcw className="h-4 w-4" />
                {t("deployments.cancel")}
              </Button>
            )}
            {retryable && (
              <Button variant="outline" size="sm" onClick={onRetry}>
                <RefreshCw className="h-4 w-4" />
                {t("deployments.retry")}
              </Button>
            )}
            {task?.rollbackAvailable && (
              <Button variant="destructive" size="sm" onClick={onRollback}>
                <RotateCcw className="h-4 w-4" />
                {t("deployments.rollback")}
              </Button>
            )}
          </div>
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        {loading ? (
          <Loader2 className="mx-auto h-5 w-5 animate-spin text-muted-foreground" />
        ) : error ? (
          <p className="text-sm text-red-600">{errorMessage(error, t)}</p>
        ) : !logs.length ? (
          <p className="py-8 text-center text-sm text-muted-foreground">
            {t("deployments.noLogs")}
          </p>
        ) : (
          <div className="max-h-72 space-y-2 overflow-auto">
            {logs.map((item) => (
              <div
                key={item.id}
                className="rounded-lg border bg-muted/20 p-3 text-sm"
              >
                <div className="flex items-center justify-between gap-3 text-xs text-muted-foreground">
                  <span>
                    {statusLabel(item.phase, t)} · {statusLabel(item.level, t)}
                  </span>
                  <span>{formatTimestamp(item.createdAt)}</span>
                </div>
                <p className="mt-1 break-words">{item.message}</p>
              </div>
            ))}
          </div>
        )}
        {task && <TaskStateDetails task={task} t={t} />}
      </CardContent>
    </Card>
  );
}

function TaskStateDetails({
  task,
  t,
}: {
  task: V8DeploymentTask;
  t: ReturnType<typeof useI18n>["t"];
}) {
  const unknown = t("deployments.unknownState");
  const preStateValues = [
    `${t("deployments.package")}: ${task.preState.package.known ? (task.preState.package.existed ? t("deployments.existed") : t("deployments.newState")) : unknown}`,
    `${t("deployments.service")}: ${task.preState.service.known ? (task.preState.service.running ? t("status.running") : t("status.stopped")) : unknown}`,
    `${t("deployments.compose")}: ${task.preState.compose.known ? (task.preState.compose.existed ? t("deployments.existed") : t("deployments.newState")) : unknown}`,
  ];
  const appliedValues = task.appliedSteps.map(
    (step) => `${stepLabel(step.type, t)} · ${statusLabel(step.status, t)}`,
  );
  const rollbackValues = task.rollbackSteps.map(
    (step) => `${stepLabel(step.type, t)} · ${statusLabel(step.status, t)}`,
  );
  return (
    <div className="grid gap-4 border-t pt-4 md:grid-cols-3">
      <StateList title={t("deployments.preState")} values={preStateValues} />
      <StateList
        title={t("deployments.appliedSteps")}
        values={appliedValues}
        empty={t("deployments.noSteps")}
      />
      <StateList
        title={t("deployments.rollbackSteps")}
        values={rollbackValues}
        empty={t("deployments.noSteps")}
      />
    </div>
  );
}

function StateList({
  title,
  values,
  empty,
}: {
  title: string;
  values: string[];
  empty?: string;
}) {
  return (
    <div>
      <p className="mb-2 text-xs font-medium text-muted-foreground">{title}</p>
      {values.length ? (
        <ul className="space-y-1 text-xs">
          {values.map((value, index) => (
            <li
              key={`${value}-${index}`}
              className="rounded-md bg-muted/40 px-2 py-1"
            >
              {value}
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-xs text-muted-foreground">{empty || "—"}</p>
      )}
    </div>
  );
}
function stepLabel(value: string, t: ReturnType<typeof useI18n>["t"]) {
  const key = value.toLowerCase();
  if (key === "package_installed") return t("deployments.packageInstalled");
  if (key === "compose_created") return t("deployments.filesCreated");
  if (key === "compose_started") return t("deployments.composeStarted");
  if (key === "service_state") return t("deployments.serviceState");
  return t("deployments.safeStep");
}
function deploymentError(value: unknown, t: ReturnType<typeof useI18n>["t"]) {
  const safeValue = String(value || "");
  const lower = safeValue.toLowerCase();
  if (lower.includes("health check") || lower.includes("health probe"))
    return t("deployments.healthCheckFailed");
  if (lower.includes("rollback failed") || lower.includes("恢复失败"))
    return t("deployments.rollbackFailed");
  if (lower.includes("agent")) return t("errors.agent");
  return safeValue;
}

function Info({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg border p-3">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className="mt-1 text-sm font-medium">{value || "—"}</p>
    </div>
  );
}
function List({
  label,
  values,
  warning = false,
}: {
  label: string;
  values: string[];
  warning?: boolean;
}) {
  return (
    <div>
      <p className="mb-2 text-xs font-medium text-muted-foreground">{label}</p>
      <ul
        className={`space-y-1 text-sm ${warning ? "text-amber-700 dark:text-amber-300" : ""}`}
      >
        {values.map((value) => (
          <li key={value} className="flex gap-2">
            <span>•</span>
            <span>{value}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}
function StatusBadge({
  status,
  t,
}: {
  status: string;
  t: ReturnType<typeof useI18n>["t"];
}) {
  const value = statusValue(status);
  const variant =
    value === "completed"
      ? "success"
      : value === "failed"
        ? "danger"
        : value === "rollback" || value === "cancelled"
          ? "warning"
          : "outline";
  return <Badge variant={variant}>{statusLabel(status, t)}</Badge>;
}
