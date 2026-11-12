// Reading deployment tasks, plans and results from the server.
import type { V8DeploymentPlanResult, V8DeploymentTask, V8DeploymentTaskList } from "@/api/v8";
import { normalizeTaskProgress } from "@/lib/task-progress";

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

export function statusValue(value: unknown) {
  return String(value || "unknown").toLowerCase();
}

export function deploymentProgressAvailable(task: V8DeploymentTask) {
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

export function normalizeTaskList(response: V8DeploymentTaskList, message: string) {
  if (response.success !== true) throw new Error(message);
  return {
    ...response,
    tasks: Array.isArray(response.tasks)
      ? response.tasks.map(normalizeDeploymentTask)
      : [],
  };
}

export function normalizeTaskResult<T extends { success?: boolean; task?: unknown }>(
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

export function normalizePlan(result: V8DeploymentPlanResult) {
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
