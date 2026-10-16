import { AskAIButton } from "@/components/ask-ai-button";
import { askPrompts } from "@/lib/ask-ai";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle,
  Bell,
  CheckCircle2,
  Loader2,
  RefreshCw,
  Server,
  XCircle,
} from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { formatTimestamp } from "@/lib/formatters";
import { taskTitle } from "@/pages/task-format";
import { errorMessage } from "@/errors";
import { withNotificationReadState } from "@/lib/notification-read-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";

type NotificationItem = {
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

function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function NotificationsPage({
  onNavigate,
}: {
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const snapshot = useV8Query(
    async (signal) => {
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
              title: /interrupt/i.test(String(status)) ? localize("任务中断", "Task interrupted") : t("notifications.taskFailed"),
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
              detail: `${text(data.name ?? data.project ?? data.id)} · ${statusLabel(text(status), t)}`,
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
    },
    [],
    { passSignal: true, dedupKey: "notifications" },
  );
  const alerts = useMemo(() => snapshot.data?.alerts || [], [snapshot.data]);
  const [readIds, setReadIds] = useState<Set<string>>(new Set());
  const [mutationError, setMutationError] = useState<unknown>(null);
  const [mutatingNotificationId, setMutatingNotificationId] = useState<string | null>(null);
  const [markingAllRead, setMarkingAllRead] = useState(false);
  const mutationVersion = useRef(0);
  useEffect(() => {
    if (snapshot.data) {
      mutationVersion.current += 1;
      setReadIds(new Set(snapshot.data.readIds));
    }
  }, [snapshot.data]);
  const unreadCount = alerts.filter((alert) => !readIds.has(alert.id)).length;

  const setNotificationRead = async (notificationId: string, isRead: boolean) => {
    setMutationError(null);
    setMutatingNotificationId(notificationId);
    const version = ++mutationVersion.current;
    const previous = readIds;
    setReadIds((current) =>
      withNotificationReadState(current, notificationId, isRead),
    );
    try {
      const response = isRead
        ? await v8Api.markNotificationRead({ notificationId })
        : await v8Api.markNotificationUnread(notificationId);
      requireSuccess(response, t("notifications.sourceFailed"));
      if (mutationVersion.current === version) {
        setReadIds(new Set(response.readIds));
        return true;
      }
      return false;
    } catch (error) {
      if (mutationVersion.current === version) setReadIds(previous);
      if (mutationVersion.current === version) setMutationError(error);
      return false;
    } finally {
      if (mutationVersion.current === version) setMutatingNotificationId(null);
    }
  };

  const markRead = (notificationId: string) =>
    setNotificationRead(notificationId, true);
  const markUnread = (notificationId: string) =>
    setNotificationRead(notificationId, false);

  const markAllRead = async () => {
    setMutationError(null);
    setMarkingAllRead(true);
    const version = ++mutationVersion.current;
    const previous = readIds;
    setReadIds(new Set(alerts.map((alert) => alert.id)));
    try {
      const response = await v8Api.markAllNotificationsRead({ notificationIds: alerts.map((alert) => alert.id) });
      requireSuccess(response, t("notifications.sourceFailed"));
      if (mutationVersion.current === version) setReadIds(new Set(response.readIds));
    } catch (error) {
      if (mutationVersion.current === version) setReadIds(previous);
      if (mutationVersion.current === version) setMutationError(error);
    } finally {
      if (mutationVersion.current === version) setMarkingAllRead(false);
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("notifications.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("notifications.description")}
          </p>
        </div>
        <Button variant="outline" onClick={snapshot.reload}>
          <RefreshCw className="h-4 w-4" />
          {t("common.refresh")}
        </Button>
      </div>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Bell className="h-5 w-5" />
            {t("notifications.currentTitle")}
            <Badge variant={unreadCount ? "warning" : "secondary"} className="ml-auto">
              {unreadCount ? `${unreadCount} ${t("notifications.unread")}` : t("notifications.allRead")}
            </Badge>
          </CardTitle>
          <CardDescription>
            {t("notifications.currentDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent>
          {alerts.length > 0 && unreadCount > 0 && (
            <div className="mb-3 flex justify-end">
              <Button variant="ghost" size="sm" disabled={markingAllRead || mutatingNotificationId !== null} onClick={() => void markAllRead()}>
                {t("notifications.markAllRead")}
              </Button>
            </div>
          )}
          {snapshot.loading ? (
            <div className="flex justify-center py-8">
              <Loader2
                aria-label={t("core.loading")}
                className="h-6 w-6 animate-spin"
              />
            </div>
          ) : snapshot.error ? (
            <p className="text-sm text-red-600">
              {errorMessage(snapshot.error, t)}
            </p>
          ) : alerts.length === 0 ? (
            <div className="flex items-center gap-3 py-5 text-sm text-emerald-700 dark:text-emerald-300">
              <CheckCircle2 className="h-5 w-5" />
              {t("notifications.empty")}
            </div>
          ) : (
            <div className="space-y-3">
              {alerts.map((alert) => {
                const isRead = readIds.has(alert.id);
                const isMutating = mutatingNotificationId === alert.id;
                return (
                  <div
                    key={alert.id}
                    className={`flex min-h-14 items-center gap-2 rounded-lg border p-2 ${isRead ? "opacity-70" : ""}`}
                  >
                    <button
                      type="button"
                      onClick={() => {
                        void (async () => {
                          if (await markRead(alert.id)) onNavigate(alert.path);
                        })();
                      }}
                      disabled={isMutating || markingAllRead}
                      className="flex min-w-0 flex-1 items-center gap-3 rounded-md p-1 text-left hover:bg-muted disabled:cursor-wait"
                    >
                      <span
                        className={
                          alert.severity === "danger"
                            ? "text-red-600"
                            : "text-amber-600"
                        }
                      >
                        {alert.severity === "danger" ? (
                          <XCircle className="h-5 w-5" />
                        ) : (
                          <AlertTriangle className="h-5 w-5" />
                        )}
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="block text-sm font-medium">
                          {alert.title}
                        </span>
                        <span className="block truncate text-xs text-muted-foreground">
                          {alert.detail}
                        </span>
                      </span>
                      <Badge
                        variant={
                          alert.severity === "info" ? "secondary" : alert.severity
                        }
                      >
                        {t("notifications.view")}
                      </Badge>
                    </button>
                    <AskAIButton compact prompt={() => askPrompts.alert(`${alert.title}\n${alert.detail}`)} />
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      disabled={isMutating || markingAllRead}
                      aria-label={t(
                        isRead
                          ? "notifications.markUnread"
                          : "notifications.markRead",
                      )}
                      onClick={() =>
                        void (isRead ? markUnread(alert.id) : markRead(alert.id))
                      }
                    >
                      {t(
                        isRead
                          ? "notifications.markUnread"
                          : "notifications.markRead",
                      )}
                    </Button>
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>
      {!snapshot.loading && snapshot.data?.sourceErrors.length ? (
        <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30">
          <CardContent className="flex items-start gap-3 pt-5 text-sm text-amber-800 dark:text-amber-200">
            <Server className="mt-0.5 h-4 w-4 shrink-0" />
            <span>
              {t("notifications.partialData")}{" "}
              {snapshot.data.sourceErrors.map((error, index) => (
                <span key={index} className="block text-xs">
                  {errorMessage(error, t)}
                </span>
              ))}
            </span>
          </CardContent>
        </Card>
      ) : null}
      {mutationError ? (
        <p className="text-sm text-red-600">{errorMessage(mutationError, t)}</p>
      ) : null}
    </div>
  );
}
