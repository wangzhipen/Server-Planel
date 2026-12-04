import { hostDisplayName } from "@/lib/host-name";
import { notificationStorageKey } from "@/lib/notification-storage";
import { useEffect, useMemo, useRef, useState } from "react";
import { Bell, BellRing, CheckCheck, ChevronRight, Inbox, Loader2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { inboxChanged, onInboxChanged } from "@/lib/inbox";
import { cn } from "@/lib/utils";
import { bilingualText } from "@/pages/task-format";
import { loadNotificationFeed, type NotificationItem } from "@/pages/notifications/feed";
import { readDismissed, writeDismissed } from "@/lib/notification-storage";
import { PlainButton } from "@/components/ui/plain-button";
import { InboxWaiting, loadWaiting, OPEN_INBOX_EVENT, type WaitingAction } from "@/components/inbox-waiting";
import "@/i18n/pages/inspection-fixes";
import "@/i18n/pages/pending";
import { loadRollouts, pendingItems, runPendingAct, type PendingItem, type RolloutTask } from "@/lib/pending";

type InboxAlert = { id: string; state: string; title: string; level: string; source: string; hostId?: string; lastAt: string; count?: number; ackBy?: string };

const levelDot: Record<string, string> = { critical: "bg-destructive", warning: "bg-warning", info: "bg-muted-foreground/50" };



function lastUnreadCount(userId: string) {
  if (!userId) return 0;
  try {
    return Number(window.sessionStorage.getItem(notificationStorageKey(userId, "unread"))) || 0;
  } catch {
    return 0;
  }
}

/** InboxBell: the header bell. It opens in place with the alerts nobody has
 * acknowledged and the notifications not yet read; an item leads to its
 * page, and one click clears them all. */
export function InboxBell({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  // A notification about a waiting AI change links to ?waiting=<id>: the
  // bell opens on it, wherever the link lands.
  const [linked] = useState(() => { try { return new URLSearchParams(window.location.search).get("waiting") || ""; } catch { return ""; } });
  const [open, setOpen] = useState(Boolean(linked));
  useEffect(() => {
    const show = () => setOpen(true);
    window.addEventListener(OPEN_INBOX_EVENT, show);
    return () => window.removeEventListener(OPEN_INBOX_EVENT, show);
  }, []);
  const [tick, setTick] = useState(0);
  const [clearing, setClearing] = useState(false);
  const session = useV8Query("current-session", (signal) => v8Api.getCurrentSession({ signal }), []);
  const userId = String(session.data?.user?.id || "");
  const [hidden, setHidden] = useState<{userId: string; ids: Set<string>}>({userId:"", ids:new Set()});
  const dismissed = hidden.userId === userId ? hidden.ids : new Set<string>();
  useEffect(() => { setHidden({userId, ids: readDismissed(userId)}); }, [userId]);
  const root = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    const timer = window.setInterval(() => setTick((value) => value + 1), 60_000);
    const stop = onInboxChanged(() => { setHidden({userId, ids: readDismissed(userId)}); setTick((value) => value + 1); });
    return () => { window.clearInterval(timer); stop(); };
  }, [userId]);
  const alerts = useV8Query<InboxAlert[]>(
    (signal) => v8Api.call<{ events?: InboxAlert[] }>("GET", "/api/v8/alert-center/events?state=firing&topLevel=1&limit=50", undefined, { signal }).then((response) => (response.events || []).filter((event) => event.state === "firing" && !event.ackBy)),
    [],
    { passSignal: true, refresh: tick, dedupKey: "inbox-alerts", retry: 0 },
  );
  // The notification sources are five requests: they wait until the page has
  // loaded its own data (or the bell is opened) so they never queue ahead of it.
  const [settled, setSettled] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setSettled(true), 6000);
    return () => window.clearTimeout(timer);
  }, []);
  const feed = useV8Query((signal) => loadNotificationFeed(signal, t), [], { passSignal: true, refresh: tick, dedupKey: "notifications", retry: 0, enabled: settled || open });
  // An external AI's action waits here, and expires if nobody sees it.
  const approvals = useV8Query<number>(
    (signal) => v8Api.call<{ approvals?: Array<{ status?: string }> }>("GET", "/api/v8/mcp/approvals", undefined, { signal }).then((response) => (response.approvals || []).filter((item) => item.status === "pending").length).catch(() => 0),
    [],
    { passSignal: true, refresh: tick, dedupKey: "inbox-mcp-approvals", retry: 0, enabled: (settled || open) && session.data?.user?.role === "admin" },
  );
  const waitingApprovals = approvals.data || 0;
  // Agent rollouts still running, or stopped with hosts left (plan C-11).
  const rollouts = useV8Query<RolloutTask[]>(
    (signal) => loadRollouts(signal).catch(() => []),
    [],
    { passSignal: true, refresh: tick, dedupKey: "inbox-rollouts", retry: 0, enabled: (settled || open) && session.data?.user?.role === "admin" },
  );
  const rolloutItems = pendingItems({ alerts: [], waiting: [], approvals: [], rollouts: rollouts.data || [] }, t);
  const [acting, setActing] = useState("");
  const actRollout = async (item: PendingItem) => {
    const act = item.acts.includes("retry") ? "retry" : "cancel";
    setActing(item.id);
    try {
      const result = await runPendingAct(item, act, t);
      toast(result.text);
    } catch (error) {
      toast(t("pending.actFailed"), errorMessage(error, t));
    } finally {
      setActing("");
      inboxChanged();
    }
  };
  const waiting = useV8Query<WaitingAction[]>((signal) => loadWaiting(signal).catch(() => []), [], { passSignal: true, refresh: tick, dedupKey: "inbox-ai-waiting", retry: 0, enabled: settled || open });
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list", enabled: Boolean(waiting.data?.length) });
  const hostName = (id?: string) => hostDisplayName(id, hosts.data?.hosts, t);
  const waitingItems = waiting.data || [];
  const unacked = alerts.data || [];
  const unread = useMemo(() => {
    const read = new Set(feed.data?.readIds || []);
    return (feed.data?.alerts || []).filter((item) => !read.has(item.id) && !dismissed.has(item.id));
  }, [feed.data, dismissed]);
  // The feed loads a few seconds after the page. Until then the last known
  // count stands in, so the badge does not jump on every page load.
  useEffect(() => {
    if (!feed.data || !userId) return;
    try {
      window.sessionStorage.setItem(notificationStorageKey(userId, "unread"), String(unread.length));
    } catch {
      /* the badge only starts from zero */
    }
  }, [feed.data, unread.length, userId]);
  const total = waitingItems.length + unacked.length + waitingApprovals + rolloutItems.length + (feed.data ? unread.length : lastUnreadCount(userId));
  // What the number counts; shown as the tooltip and at the top of the list.
  const scope = total ? t("inspectionFixes.scopeBell", { n: total, alerts: unacked.length, waiting: waitingItems.length + waitingApprovals, unread: feed.data ? unread.length : lastUnreadCount(userId) }) : undefined;

  // Close on a click outside or Escape; open again loads the latest.
  useEffect(() => {
    if (!open) return;
    const away = (event: PointerEvent) => { if (root.current && !root.current.contains(event.target as Node)) setOpen(false); };
    const escape = (event: KeyboardEvent) => { if (event.key === "Escape") setOpen(false); };
    document.addEventListener("pointerdown", away);
    document.addEventListener("keydown", escape);
    return () => { document.removeEventListener("pointerdown", away); document.removeEventListener("keydown", escape); };
  }, [open]);
  const toggle = () => { if (!open) setTick((value) => value + 1); setOpen((value) => !value); };
  const go = (path: string) => { setOpen(false); onNavigate(path); };
  const openNotification = async (item: NotificationItem) => {
    go(item.path);
    try {
      await v8Api.markNotificationRead({ notificationId: item.id });
      inboxChanged();
    } catch {
      // Reading it is a convenience; the page still opens.
    }
  };
  const dismissNotification = (id: string) => {
    const next = new Set(dismissed).add(id);
    writeDismissed(userId, next);
    setHidden({ userId, ids: next });
    inboxChanged();
  };
  const ackAlert = (id: string) => {
    void v8Api.call("POST", `/api/v8/alert-center/events/${encodeURIComponent(id)}/ack`).then(inboxChanged, () => undefined);
  };
  const clearAll = async () => {
    setClearing(true);
    try {
      const [acked] = await Promise.all([
        unacked.length ? v8Api.call<{ acknowledged?: number }>("POST", "/api/v8/alert-center/events/ack-all") : Promise.resolve({ acknowledged: 0 }),
        unread.length ? v8Api.markAllNotificationsRead({ notificationIds: [...(feed.data?.readIds || []), ...unread.map((item) => item.id)] }) : Promise.resolve(null),
      ]);
      inboxChanged();
      toast(tx("已全部清除", "All cleared"), acked.acknowledged ? tx("{n} 条告警已确认，仍在告警中心里跟踪到恢复", "{n} alerts acknowledged; the alert center keeps tracking them until they clear", { n: acked.acknowledged }) : tx("通知已全部标为已读", "Every notification is marked read"));
    } catch (error) {
      toast(tx("清除失败", "Could not clear"), errorMessage(error, t));
    } finally {
      setClearing(false);
    }
  };
  const ago = (value: string) => {
    const minutes = Math.max(0, Math.round((Date.now() - new Date(value).getTime()) / 60000));
    if (minutes < 1) return tx("刚刚", "just now");
    if (minutes < 60) return tx("{n} 分钟前", "{n} min ago", { n: minutes });
    if (minutes < 1440) return tx("{n} 小时前", "{n} h ago", { n: Math.round(minutes / 60) });
    return tx("{n} 天前", "{n} d ago", { n: Math.round(minutes / 1440) });
  };
  const loading = (alerts.loading && !alerts.data) || (feed.loading && !feed.data);

  return (
    <div ref={root} className="relative">
      <Button
        variant="ghost"
        size="icon"
        className="relative"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={total ? tx("通知（{n} 条待处理）", "Notifications ({n} to look at)", { n: total }) : t("header.notifications")}
        title={scope}
        onClick={toggle}
      >
        {unacked.length ? <BellRing className="h-4 w-4" /> : <Bell className="h-4 w-4" />}
        {total > 0 && <span className={cn("absolute right-1 top-1 grid h-4 min-w-4 place-items-center rounded-full px-1 text-micro font-semibold leading-none", unacked.some((alert) => alert.level === "critical") || unread.length ? "bg-destructive text-destructive-foreground" : "bg-warning text-white")}>{total > 99 ? "99+" : total}</span>}
      </Button>
      {open && (
        <div role="dialog" aria-label={tx("通知", "Notifications")} className="fixed inset-x-2 top-14 z-50 overflow-hidden rounded-2xl border bg-card shadow-xl sm:absolute sm:inset-x-auto sm:right-0 sm:top-full sm:mt-2 sm:w-[24rem]">
          <div className="flex items-center gap-2 border-b px-4 py-3">
            <p className="flex-1 text-sm font-semibold">{tx("通知", "Notifications")}{total > 0 && <span className="ml-1.5 text-xs font-normal text-muted-foreground">{tx("{n} 条待处理", "{n} to look at", { n: total })}</span>}</p>
            <Button size="sm" variant="ghost" className="h-7 text-xs" disabled={!total || clearing} onClick={() => void clearAll()}>{clearing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <CheckCheck className="h-3.5 w-3.5" />}{tx("全部清除", "Clear all")}</Button>
          </div>
          {scope && <p className="border-b px-4 py-2 text-xs text-muted-foreground">{scope}</p>}
          <div className="max-h-[min(70vh,28rem)] overflow-y-auto">
            {loading ? (
              <div className="space-y-2 p-4">{Array.from({ length: 3 }, (_, index) => <div key={index} className="h-10 animate-pulse rounded-lg bg-muted/60" />)}</div>
            ) : !total ? (
              <div className="flex flex-col items-center gap-2 px-4 py-10 text-center text-sm text-muted-foreground"><Inbox className="h-7 w-7 opacity-40" />{tx("都处理完了，没有需要你看的。", "All done. Nothing needs you.")}</div>
            ) : (
              <>
                <InboxWaiting items={waitingItems} hostName={hostName} highlight={linked} onChanged={() => setTick((value) => value + 1)} onOpen={() => setOpen(false)} />
                {waitingApprovals > 0 && (
                  <PlainButton type="button" className="flex w-full items-center gap-3 border-b px-4 py-2.5 text-left text-sm hover:bg-muted/40" onClick={() => go("/mcp")}>
                    <span className="h-2 w-2 shrink-0 rounded-full bg-warning" aria-hidden />
                    <span className="min-w-0 flex-1">{tx("{n} 个外部 AI 操作等你批准", "{n} external AI actions need your approval", { n: waitingApprovals })}</span>
                    <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground" />
                  </PlainButton>
                )}
                {rolloutItems.length > 0 && (
                  <section>
                    <p className="bg-muted/30 px-4 py-1.5 text-micro font-medium text-muted-foreground">{t("pending.rollouts", { n: rolloutItems.length })}</p>
                    <ul className="divide-y">
                      {rolloutItems.map((item) => {
                        const stopped = item.acts.includes("retry");
                        return (
                          <li key={item.id} className="flex items-start gap-3 px-4 py-2.5 hover:bg-muted/40">
                            <span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", stopped ? "bg-warning" : "bg-primary")} aria-hidden />
                            <PlainButton type="button" className="min-w-0 flex-1 text-left" onClick={() => go(item.path)}>
                              <span className="block text-sm">{item.title}</span>
                              <span className="block text-xs text-muted-foreground">{t(stopped ? "pending.rolloutStoppedHint" : "pending.rolloutRunningHint")}</span>
                            </PlainButton>
                            <Button size="sm" variant={stopped ? "default" : "outline"} className="h-7 shrink-0 text-xs" disabled={acting === item.id} onClick={() => void actRollout(item)}>
                              {acting === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}{t(stopped ? "pending.retry" : "pending.cancel")}
                            </Button>
                          </li>
                        );
                      })}
                    </ul>
                  </section>
                )}
                {unacked.length > 0 && (
                  <section>
                    <p className="bg-muted/30 px-4 py-1.5 text-micro font-medium text-muted-foreground">{tx("告警 · {n}", "Alerts · {n}", { n: unacked.length })}</p>
                    <ul className="divide-y">
                      {unacked.slice(0, 8).map((alert) => (
                        <li key={alert.id} className="flex items-start gap-1 hover:bg-muted/40">
                          <PlainButton type="button" className="flex min-w-0 flex-1 items-start gap-3 px-4 py-2.5 text-left" onClick={() => go(`/alerts?event=${encodeURIComponent(alert.id)}`)}>
                            <span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", levelDot[alert.level] || levelDot.info)} aria-hidden />
                            <span className="min-w-0 flex-1"><span className="line-clamp-2 text-sm">{bilingualText(alert.title)}</span><span className="block text-xs text-muted-foreground">{ago(alert.lastAt)}{alert.count && alert.count > 1 ? tx(" · {n} 次", " · {n} times", { n: alert.count }) : ""}</span></span>
                            <ChevronRight className="mt-1 h-4 w-4 shrink-0 text-muted-foreground" />
                          </PlainButton>
                          <PlainButton type="button" className="mr-1 mt-1.5 px-2 py-1 text-xs text-muted-foreground hover:text-foreground" title={tx("确认", "Acknowledge")} onClick={() => ackAlert(alert.id)}>✓</PlainButton>
                        </li>
                      ))}
                      {unacked.length > 8 && <li><PlainButton type="button" className="w-full px-4 py-2 text-left text-xs text-primary hover:underline" onClick={() => go("/alerts")}>{tx("另外 {n} 条告警", "{n} more alerts", { n: unacked.length - 8 })}</PlainButton></li>}
                    </ul>
                  </section>
                )}
                {unread.length > 0 && (
                  <section>
                    <p className="bg-muted/30 px-4 py-1.5 text-micro font-medium text-muted-foreground">{tx("通知 · {n}", "Notifications · {n}", { n: unread.length })}</p>
                    <ul className="divide-y">
                      {unread.slice(0, 8).map((item) => (
                        <li key={item.id} className="flex items-start gap-1 hover:bg-muted/40">
                          <PlainButton type="button" className="flex min-w-0 flex-1 items-start gap-3 px-4 py-2.5 text-left" onClick={() => void openNotification(item)}>
                            <span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", item.severity === "danger" ? "bg-destructive" : item.severity === "warning" ? "bg-warning" : "bg-muted-foreground/50")} aria-hidden />
                            <span className="min-w-0 flex-1"><span className="block truncate text-sm">{bilingualText(item.title)}</span><span className="block truncate text-xs text-muted-foreground">{bilingualText(item.detail)}</span></span>
                            <ChevronRight className="mt-1 h-4 w-4 shrink-0 text-muted-foreground" />
                          </PlainButton>
                          <PlainButton type="button" className="mr-1 mt-1.5 px-2 py-1 text-sm text-muted-foreground hover:text-destructive" title={tx("删除", "Delete")} onClick={() => dismissNotification(item.id)}>×</PlainButton>
                        </li>
                      ))}
                      {unread.length > 8 && <li><PlainButton type="button" className="w-full px-4 py-2 text-left text-xs text-primary hover:underline" onClick={() => go("/notifications")}>{tx("另外 {n} 条通知", "{n} more notifications", { n: unread.length - 8 })}</PlainButton></li>}
                    </ul>
                  </section>
                )}
              </>
            )}
          </div>
          <div className="grid grid-cols-2 border-t text-xs">
            <PlainButton type="button" className="px-4 py-2.5 text-muted-foreground hover:bg-muted/40 hover:text-foreground" onClick={() => go("/alerts")}>{tx("告警中心", "Alert center")}</PlainButton>
            <PlainButton type="button" className="border-l px-4 py-2.5 text-muted-foreground hover:bg-muted/40 hover:text-foreground" onClick={() => go("/notifications")}>{tx("全部通知", "All notifications")}</PlainButton>
          </div>
        </div>
      )}
    </div>
  );
}
