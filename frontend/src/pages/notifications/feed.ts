// The notification feed: alerts, tasks and events gathered into one list.
// The header's inbox bell reads it without loading the page.
import { v8Api } from "@/api/v8";
import { localize, useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { formatTimestamp } from "@/lib/formatters";
import { taskTitle } from "@/pages/task-format";
import "@/i18n/pages/feed";
import { translate } from "@/i18n";

export type NotificationItem = {
  id: string;
  title: string;
  detail: string;
  severity: "danger" | "warning" | "info";
  path: string;
};

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function text(value: unknown, fallback = "—") {
  return value === undefined || value === null || value === ""
    ? fallback
    : String(value);
}

function stableID(value: unknown): string | undefined {
  if (typeof value === "string" || typeof value === "number") {
    const normalized = String(value).trim();
    return normalized ? normalized : undefined;
  }
  return undefined;
}

function isFailure(value: unknown) {
  return /fail|error|dead|offline|cancel|interrupted/i.test(
    String(value || ""),
  );
}

export function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

/** loadNotificationFeed reads what went wrong lately (failed tasks,
 * deployments and backups, unhealthy apps) with the user's read state. The
 * notifications page and the bell share it. */
export async function loadNotificationFeed(signal: AbortSignal | undefined, t: ReturnType<typeof useI18n>["t"]) {
  const [tasks, deployments, backups, applications, readState] = await Promise.allSettled([
    v8Api
      .listTasks({ signal })
      .then((response) =>
        requireSuccess(response, t("notifications.sourceFailed")),
      ),
    v8Api
      .listDeployments({ signal })
      .then((response) =>
        requireSuccess(response, t("notifications.sourceFailed")),
      ),
    v8Api
      .listBackupArtifacts({ signal })
      .then((response) =>
        requireSuccess(response, t("notifications.sourceFailed")),
      ),
    v8Api
      .listAppInstances({ signal })
      .then((response) => requireSuccess(response, t("notifications.sourceFailed"))),
    v8Api
      .getNotificationReadState({ signal })
      .then((response) => requireSuccess(response, t("notifications.sourceFailed"))),
  ]);
  const alerts: NotificationItem[] = [];
  // listHosts is a configuration inventory and does not expose live state.
  // Do not infer an outage from enabled=false; live health belongs to the
  // dashboard/monitor contracts and is intentionally not duplicated here.
  if (tasks.status === "fulfilled")
    for (const task of tasks.value.tasks) {
      const data = record(task);
      const status = data.status ?? data.state;
      const id = stableID(data.id ?? data.ID);
      if (isFailure(status) && id)
        alerts.push({
          id: `task:${id}`,
          title: /interrupt/i.test(String(status)) ? translate("feed.taskInterrupted") : t("notifications.taskFailed"),
          detail: [taskTitle(text(data.name ?? data.title ?? data.id)), data.message ? text(data.message) : "", formatTimestamp(data.createdAt)].filter((part) => part && part !== "—").join(" · "),
          severity: "danger",
          path: "/tasks",
        });
    }
  if (deployments.status === "fulfilled")
    for (const task of deployments.value.tasks) {
      const data = record(task);
      const status = data.status ?? data.state ?? data.phase;
      const id = stableID(data.id ?? data.ID);
      if (isFailure(status) && id)
        alerts.push({
          id: `deployment:${id}`,
          title: t("notifications.deploymentFailed"),
          detail: `${text(data.deploymentName ?? data.name ?? data.project ?? data.id)} · ${statusLabel(text(status), t)}`,
          severity: "danger",
          path: "/deployments",
        });
    }
  if (backups.status === "fulfilled")
    for (const backup of backups.value.artifacts) {
      const data = record(backup);
      const status = data.status ?? data.state;
      const id = stableID(data.id ?? data.ID);
      if (isFailure(status) && id)
        alerts.push({
          id: `backup:${id}`,
          title: t("notifications.backupFailed"),
          detail: `${text(data.name ?? data.id)} · ${statusLabel(text(status), t)}`,
          severity: "danger",
          path: "/backups",
        });
    }
  if (applications.status === "fulfilled")
    for (const application of applications.value.instances) {
      const id = stableID(application.id);
      if (id && (isFailure(application.status) || /degraded|unhealthy/i.test(String(application.health?.status || ""))))
        alerts.push({
          id: `application:${id}`,
          title: t("notifications.applicationUnhealthy"),
          detail: `${application.name} · ${statusLabel(text(application.status), t)}`,
          severity: "danger",
          path: `/apps/instances/${encodeURIComponent(id)}`,
        });
    }
  const sourceErrors = [tasks, deployments, backups, applications, readState]
    .filter((result) => result.status === "rejected")
    .map((result) =>
      result.status === "rejected" ? result.reason : undefined,
    );
  return { alerts, sourceErrors, readIds: readState.status === "fulfilled" ? readState.value.readIds : [] };
}
