// The deployment page's cards: plan, catalog, task and log.
import { englishServerMessage } from "@/errors/server-messages";
import { CheckCircle2, Loader2, PackageCheck, RefreshCw, RotateCcw, Server } from "lucide-react";
import type { V8DeploymentPlanResult, V8DeploymentTask } from "@/api/v8";
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Progress } from "@/components/ui/progress";
import { formatTimestamp } from "@/lib/formatters";
import { PlainButton } from "@/components/ui/plain-button";
import { deploymentError, Info, List, StatusBadge, stepLabel } from "@/pages/deployments/shared";
import { deploymentProgressAvailable, statusValue } from "@/pages/deployments/normalize";

export function PlanCard({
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

export function CatalogCard({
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

export function TaskCard({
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

export function LogCard({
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
