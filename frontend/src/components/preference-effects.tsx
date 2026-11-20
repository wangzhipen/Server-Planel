import { useEffect, useRef, useState } from "react";
import { v8Api } from "@/api/v8";
import { useToast } from "@/components/ui/toast";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, listSep } from "@/i18n";
import { desktopPost, isDesktop } from "@/lib/desktop";
import { inQuietHours, loadPreferences, usePreferences } from "@/lib/preferences";
import { useNativeEvent } from "@/desktop/native";

/** A firing alert as the monitoring API returns it. */
export type FiringAlert = { ID: string; RuleID?: string; HostID?: string; RuleName?: string; HostName?: string; Metric?: string; Severity?: string; CurrentValue?: number; Threshold?: number; MountPoint?: string };

/** Firing alerts, refreshed every minute (the bell's count and desktop alerts). Undefined until first read. */
export function useFiringAlerts() {
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const timer = window.setInterval(() => setTick((value) => value + 1), 60_000);
    return () => window.clearInterval(timer);
  }, []);
  const alerts = useV8Query(
    (signal) => v8Api.listMonitoringAlerts({ signal, query: "?state=firing" }).then((response) => (((response as unknown) as { alerts?: FiringAlert[] }).alerts || []).filter((item) => item && item.ID)),
    [],
    { passSignal: true, refresh: tick, dedupKey: "firing-alerts", retry: 0 },
  );
  return alerts.data;
}

/** The alert center's key for a monitoring alert, to acknowledge it there. */
export function monitorAlertKey(item: FiringAlert): string {
  return item.RuleID && item.HostID ? `${item.RuleID}:${item.HostID}:${item.MountPoint || ""}` : "";
}

/** Acknowledges the alert center's firing event for a monitoring alert. */
export async function acknowledgeMonitorAlert(key: string): Promise<boolean> {
  const hostId = key.split(":")[1] || "";
  const query = new URLSearchParams({ source: "monitor", state: "firing", limit: "200" });
  if (hostId) query.set("hostId", hostId);
  const list = await v8Api.call<{ events?: Array<{ id: string; key: string }> }>("GET", `/api/v8/alert-center/events?${query}`);
  const event = (list.events || []).find((item) => item.key === key);
  if (!event) return false;
  await v8Api.call("POST", `/api/v8/alert-center/events/${encodeURIComponent(event.id)}/ack`);
  return true;
}

const activityKey = "server-panel-last-activity";

function beep() {
  try {
    const Context = window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    if (!Context) return;
    const context = new Context();
    const oscillator = context.createOscillator();
    const gain = context.createGain();
    oscillator.frequency.value = 880;
    gain.gain.setValueAtTime(0.0001, context.currentTime);
    gain.gain.exponentialRampToValueAtTime(0.15, context.currentTime + 0.02);
    gain.gain.exponentialRampToValueAtTime(0.0001, context.currentTime + 0.35);
    oscillator.connect(gain).connect(context.destination);
    oscillator.start();
    oscillator.stop(context.currentTime + 0.4);
    oscillator.onended = () => void context.close();
  } catch {
    /* Sound is best effort. */
  }
}

/**
 * Behaviour behind the per-browser preferences: the page opened after
 * sign-in, signing out after inactivity, and desktop notifications for new
 * alerts. Mounted once in the workbench header.
 */
export function PreferenceEffects({ alerts, onNavigate }: { alerts?: FiringAlert[]; onNavigate: (path: string) => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [preferences] = usePreferences();

  // Landing page: only right after a sign-in, never on later navigation.
  useEffect(() => {
    const landing = loadPreferences().landing;
    if (!landing) return;
    try {
      const referrer = document.referrer ? new URL(document.referrer) : null;
      if (referrer && referrer.origin === window.location.origin && referrer.pathname === "/login") onNavigate(landing.startsWith("/") ? landing : `/${landing}`);
    } catch {
      /* An unreadable referrer just keeps the default page. */
    }
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  // Idle sign-out. Activity in any tab of this panel counts.
  const warned = useRef(false);
  useEffect(() => {
    const limit = preferences.idleLogoutMinutes;
    if (!limit) return;
    let last = Date.now();
    const mark = () => {
      const now = Date.now();
      if (now - last < 5000) return;
      last = now;
      warned.current = false;
      try { window.localStorage.setItem(activityKey, String(now)); } catch { /* optional */ }
    };
    mark();
    const events = ["mousemove", "keydown", "pointerdown", "wheel", "touchstart"] as const;
    events.forEach((name) => window.addEventListener(name, mark, { passive: true }));
    const timer = window.setInterval(() => {
      let shared = last;
      try { shared = Math.max(last, Number(window.localStorage.getItem(activityKey)) || 0); } catch { /* optional */ }
      const idle = Date.now() - shared;
      if (idle >= limit * 60_000) {
        window.clearInterval(timer);
        void fetch("/logout", { method: "POST", credentials: "same-origin" }).finally(() => window.location.assign("/login"));
      } else if (!warned.current && limit > 1 && idle >= (limit - 1) * 60_000) {
        warned.current = true;
        toast(tx("即将自动退出", "Signing out soon"), tx("你已经较长时间没有操作，1 分钟后将自动退出登录。移动鼠标或按任意键可继续使用。", "You have been inactive for a while; you will be signed out in a minute. Move the mouse or press a key to stay."));
      }
    }, 15_000);
    return () => {
      window.clearInterval(timer);
      events.forEach((name) => window.removeEventListener(name, mark));
    };
  }, [preferences.idleLogoutMinutes, toast, tx]);

  // Desktop notifications for alerts that start firing while the panel is open.
  // ID → the key a card acknowledges it by, for the alerts firing last read.
  const seen = useRef<Map<string, string> | null>(null);
  useEffect(() => {
    // Not read yet is not "nothing firing", or everything would look new.
    if (!alerts) return;
    const ids = new Map(alerts.map((item) => [item.ID, monitorAlertKey(item)] as const));
    const previous = seen.current;
    seen.current = ids;
    if (!previous) return; // the first read only learns what is already firing
    // An alert that stopped firing takes its card back (C-02), so nobody
    // acknowledges an alert that is already over.
    if (isDesktop()) for (const [id, key] of previous) if (!ids.has(id) && key) desktopPost({ t: "alertGone", id: key });
    let fresh = alerts.filter((item) => !previous.has(item.ID));
    // The client has its own switch for notifications, in its settings.
    if (!fresh.length || (!preferences.desktopAlerts && !isDesktop())) return;
    // Quiet hours hold back everything but, if the person wants, critical alerts.
    if (inQuietHours(preferences)) {
      fresh = preferences.quietLetCritical ? fresh.filter((item) => item.Severity === "critical") : [];
      if (!fresh.length) return;
    }
    if (preferences.alertSound) beep();
    if (!isDesktop() && (typeof Notification === "undefined" || Notification.permission !== "granted")) return;
    if (isDesktop() && fresh.length > 1) {
      const names = fresh.slice(0, 3).map((item) => [item.HostName, item.RuleName || item.Metric].filter(Boolean).join(" ")).join(listSep());
      const worst = fresh.some((item) => item.Severity === "critical") ? "critical" : "warning";
      desktopPost({ t: "notify", title: tx("{n} 条新告警", "{n} new alerts", { n: fresh.length }), body: names, severity: worst, path: "/alerts", tag: "alerts:many" });
      return;
    }
    for (const item of fresh.slice(0, 3)) {
      const value = typeof item.CurrentValue === "number" ? Math.round(item.CurrentValue * 10) / 10 : "";
      const title = tx("告警：", "Alert: ") + (item.RuleName || item.Metric || "");
      const body = [item.HostName, item.MountPoint, item.Metric && `${item.Metric} ${value}`, typeof item.Threshold === "number" ? tx(`阈值 ${item.Threshold}`, `threshold ${item.Threshold}`) : ""].filter(Boolean).join(" · ");
      if (isDesktop()) {
        desktopPost({ t: "notify", title, body, severity: item.Severity || "warning", path: "/alerts", tag: `alert:${[item.RuleName || item.Metric, item.HostName, item.MountPoint].filter(Boolean).join("|") || item.ID}`, ack: monitorAlertKey(item) });
        continue;
      }
      const notice = new Notification(title, {
        body,
        tag: `server-panel-alert-${item.ID}`,
      });
      notice.onclick = () => {
        window.focus();
        onNavigate("/monitor");
        notice.close();
      };
    }
  }, [alerts]); // eslint-disable-line react-hooks/exhaustive-deps

  const criticalCount = alerts ? alerts.filter((item) => item.Severity === "critical").length : 0;
  useEffect(() => { if (alerts) desktopPost({ t: "alerts", count: alerts.length, critical: criticalCount }); }, [alerts?.length, criticalCount]); // eslint-disable-line react-hooks/exhaustive-deps
  // "Acknowledge" on a notification card: the card has no session, this page does.
  useNativeEvent("alertAck", (event) => {
    const key = typeof event.key === "string" ? event.key : "";
    if (!key) return;
    void acknowledgeMonitorAlert(key).then(
      (done) => toast(done ? tx("告警已确认，不再重复提醒", "Alert acknowledged; no more reminders") : tx("这条告警已经恢复或被处理", "This alert has already resolved or been handled")),
      () => toast(tx("确认告警失败", "Could not acknowledge the alert")),
    );
  });

  return null;
}
