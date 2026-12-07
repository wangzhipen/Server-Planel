// The notifications page: the feed with filters, dismissing and reading.
import { ErrorNotice } from "@/components/error-notice";
import { readDismissed, writeDismissed } from "@/lib/notification-storage";
import { PageBarActions } from "@/components/page-bar-actions";
import { AskAIButton } from "@/components/ask-ai-button";
import { askPrompts } from "@/lib/ask-prompts";
import { Suspense, lazy, useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, Bell, Check, CheckCircle2, Loader2, RotateCcw, Trash2, RefreshCw, Send, Server, XCircle } from "lucide-react";

const OpsDigestCard = lazy(() => import("@/components/ops-digest-card").then((m) => ({ default: m.OpsDigestCard })));
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { withNotificationReadState } from "@/lib/notification-read-state";
import { inboxChanged, onInboxChanged } from "@/lib/inbox";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { PlainButton } from "@/components/ui/plain-button";
import { loadNotificationFeed, requireSuccess } from "@/pages/notifications/feed";
import { bilingualText } from "@/pages/task-format";
import { openAppPath } from "@/lib/app-navigate";
import "@/i18n/pages/usability-fixes";
import "@/i18n/pages/notifications-page";
import { translate } from "@/i18n";

export function NotificationsPage({
  onNavigate,
}: {
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const session = useV8Query("current-session", (signal) => v8Api.getCurrentSession({ signal }), []);
  const userId = String(session.data?.user?.id || "");

  const snapshot = useV8Query((signal) => loadNotificationFeed(signal, t), [], { passSignal: true, dedupKey: "notifications" });
  useEffect(() => onInboxChanged(() => snapshot.reload()), [snapshot.reload]);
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
  // Removed notifications stay hidden on this device until their source
  // reports a new problem (a new id) or the user restores them.
  const [hidden, setHidden] = useState<{ userId: string; ids: Set<string> }>({ userId: "", ids: new Set() });
  const dismissed = hidden.userId === userId ? hidden.ids : new Set<string>();
  useEffect(() => {
    mutationVersion.current++;
    setHidden({ userId, ids: readDismissed(userId) });
    setMutationError(null); setMutatingNotificationId(null); setMarkingAllRead(false);
  }, [userId]);
  const dismiss = (ids: string[]) => { if (!userId) return; const next = new Set([...dismissed, ...ids]); writeDismissed(userId, next); setHidden({ userId, ids: next }); inboxChanged(); };
  const restore = () => { writeDismissed(userId, new Set()); setHidden({ userId, ids: new Set() }); inboxChanged(); };
  const hiddenCount = alerts.filter((alert) => dismissed.has(alert.id)).length;
  const shown = alerts.filter((alert) => !dismissed.has(alert.id));
  const readShown = shown.filter((alert) => readIds.has(alert.id));
  const unreadCount = shown.filter((alert) => !readIds.has(alert.id)).length;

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
      inboxChanged();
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
      inboxChanged();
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
        <PageBarActions>
          {/* Where messages go (email, DingTalk, SMS, phone, Telegram…) is set in Settings. */}
          <Button variant="outline" onClick={() => openAppPath("/settings/notifications")}>
            <Send className="h-4 w-4" />
            {t("usabilityFixes.channels")}
          </Button>
          <Button variant="outline" onClick={snapshot.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </PageBarActions>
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
          {(unreadCount > 0 || readShown.length > 0 || hiddenCount > 0) && (
            <div className="mb-3 flex flex-wrap items-center justify-end gap-1">
              {hiddenCount > 0 && <Button variant="ghost" size="sm" className="mr-auto text-muted-foreground" onClick={restore}><RotateCcw className="h-3.5 w-3.5" />{translate("notificationsPage.restoreRemoved", { count: hiddenCount })}</Button>}
              {readShown.length > 0 && <Button variant="ghost" size="sm" onClick={() => dismiss(readShown.map((alert) => alert.id))}><Trash2 className="h-3.5 w-3.5" />{translate("notificationsPage.clearRead")}</Button>}
              {unreadCount > 0 && <Button variant="ghost" size="sm" disabled={markingAllRead || mutatingNotificationId !== null} onClick={() => void markAllRead()}>
                {t("notifications.markAllRead")}
              </Button>}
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
            <ErrorNotice error={snapshot.error} onRetry={snapshot.reload} compact />
          ) : shown.length === 0 ? (
            <div className="flex items-center gap-3 py-5 text-sm text-emerald-700 dark:text-emerald-300">
              <CheckCircle2 className="h-5 w-5" />
              {t("notifications.empty")}
            </div>
          ) : (
            <div className="space-y-3">
              {shown.map((alert) => {
                const isRead = readIds.has(alert.id);
                const isMutating = mutatingNotificationId === alert.id;
                return (
                  <div
                    key={alert.id}
                    className={`flex min-h-14 items-center gap-1 rounded-lg border p-2 sm:gap-2 ${isRead ? "opacity-70" : ""}`}
                  >
                    <PlainButton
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
                          {bilingualText(alert.title)}
                        </span>
                        <span className="block truncate text-xs text-muted-foreground">
                          {bilingualText(alert.detail)}
                        </span>
                      </span>
                      <Badge
                        variant={
                          alert.severity === "info" ? "secondary" : alert.severity
                        }
                      >
                        {t("notifications.view")}
                      </Badge>
                    </PlainButton>
                    <AskAIButton compact prompt={() => askPrompts.alert(`${alert.title}\n${alert.detail}`)} />
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      className="max-sm:w-9 max-sm:px-0"
                      disabled={isMutating || markingAllRead}
                      aria-label={t(
                        isRead
                          ? "notifications.markUnread"
                          : "notifications.markRead",
                      )}
                      title={t(isRead ? "notifications.markUnread" : "notifications.markRead")}
                      onClick={() =>
                        void (isRead ? markUnread(alert.id) : markRead(alert.id))
                      }
                    >
                      {isRead ? <RotateCcw className="h-4 w-4 sm:hidden" /> : <Check className="h-4 w-4 sm:hidden" />}
                      <span className="max-sm:hidden">{t(
                        isRead
                          ? "notifications.markUnread"
                          : "notifications.markRead",
                      )}</span>
                    </Button>
                    <Button type="button" size="icon" variant="ghost" className="h-9 w-9 shrink-0 text-muted-foreground hover:text-destructive" aria-label={translate("notificationsPage.removeThisNotification")} title={translate("notificationsPage.remove")} onClick={() => dismiss([alert.id])}>
                      <Trash2 className="h-4 w-4" />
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
      {session.data?.user?.role === "admin" && (
        <Suspense fallback={null}>
          <OpsDigestCard />
        </Suspense>
      )}
    </div>
  );
}

export { readDismissed } from "@/lib/notification-storage";
