import { useEffect, useRef, useState } from "react";
import { v8Api } from "@/api/v8";
import { useToast } from "@/components/ui/toast";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { desktopPost, isDesktop } from "@/lib/desktop";
import { inQuietHours, loadPreferences, usePreferences } from "@/lib/preferences";

/** A firing alert as the monitoring API returns it. */
export type FiringAlert = { ID: string; HostID?: string; RuleName?: string; HostName?: string; Metric?: string; Severity?: string; CurrentValue?: number; Threshold?: number; MountPoint?: string };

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
  const seen = useRef<Set<string> | null>(null);
  useEffect(() => {
    // Not read yet is not "nothing firing", or everything would look new.
    if (!alerts) return;
    const ids = new Set(alerts.map((item) => item.ID));
    const previous = seen.current;
    seen.current = ids;
    if (!previous) return; // the first read only learns what is already firing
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
      const names = fresh.slice(0, 3).map((item) => [item.HostName, item.RuleName || item.Metric].filter(Boolean).join(" ")).join("、");
      const worst = fresh.some((item) => item.Severity === "critical") ? "critical" : "warning";
      desktopPost({ t: "notify", title: tx("{n} 条新告警", "{n} new alerts", { n: fresh.length }), body: names, severity: worst, path: "/alerts", tag: "alerts:many" });
      return;
    }
    for (const item of fresh.slice(0, 3)) {
      const value = typeof item.CurrentValue === "number" ? Math.round(item.CurrentValue * 10) / 10 : "";
      const title = tx("告警：", "Alert: ") + (item.RuleName || item.Metric || "");
      const body = [item.HostName, item.MountPoint, item.Metric && `${item.Metric} ${value}`, typeof item.Threshold === "number" ? tx(`阈值 ${item.Threshold}`, `threshold ${item.Threshold}`) : ""].filter(Boolean).join(" · ");
      if (isDesktop()) {
        desktopPost({ t: "notify", title, body, severity: item.Severity || "warning", path: "/alerts", tag: `alert:${[item.RuleName || item.Metric, item.HostName, item.MountPoint].filter(Boolean).join("|") || item.ID}` });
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

  useEffect(() => { if (alerts) desktopPost({ t: "alerts", count: alerts.length }); }, [alerts?.length]); // eslint-disable-line react-hooks/exhaustive-deps

  return null;
}
