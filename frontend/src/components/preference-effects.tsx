import { useEffect, useRef, useState } from "react";
import { v8Api } from "@/api/v8";
import { useToast } from "@/components/ui/toast";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, listSep } from "@/i18n";
import { desktopPost, isDesktop } from "@/lib/desktop";
import { inQuietHours, loadPreferences, usePreferences } from "@/lib/preferences";
import { useNativeEvent } from "@/desktop/native";
import "@/i18n/pages/preference-effects";

/** A firing alert across all Alert Center sources (monitor, probe, k8s, security, etc.). */
export type FiringAlert = { ID: string; RuleID?: string; HostID?: string; RuleName?: string; HostName?: string; Metric?: string; Severity?: string; CurrentValue?: number; Threshold?: number; MountPoint?: string; Text?: string };

export function useFiringAlerts() {
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const timer = window.setInterval(() => setTick((v) => v + 1), 60_000);
    return () => window.clearInterval(timer);
  }, []);
  const alerts = useV8Query(
    (signal) =>
      v8Api
        .call<{ events?: Array<{ id: string; hostId?: string; title?: string; text?: string; source?: string; level?: string; state?: string; ackBy?: string; silenced?: string }> }>("GET", "/api/v8/alert-center/events?state=firing&topLevel=1&limit=100", undefined, { signal })
        .then((r) => (r.events || []).filter((i) => i?.id && i.state === "firing" && !i.ackBy && !i.silenced).map((i): FiringAlert => ({ ID: i.id, HostID: i.hostId, RuleName: i.title || i.source || i.id, Metric: i.source, Severity: i.level || "warning", Text: i.text }))),
    [],
    { passSignal: true, refresh: tick, dedupKey: "firing-alerts", retry: 0 },
  );
  return alerts.data;
}

export function monitorAlertKey(item: FiringAlert): string {
  return item.ID.startsWith("alert-") ? item.ID : (item.RuleID && item.HostID ? `${item.RuleID}:${item.HostID}:${item.MountPoint || ""}` : "");
}

export async function acknowledgeMonitorAlert(id: string): Promise<boolean> {
  await v8Api.call("POST", `/api/v8/alert-center/events/${encodeURIComponent(id)}/ack`);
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
  const { t, tx } = useI18n();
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
        toast(t("preferenceEffects.signingOutSoon"), t("preferenceEffects.youHaveBeenInactive"));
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
      desktopPost({ t: "notify", title: t("preferenceEffects.newAlerts", { n: fresh.length }), body: names, severity: worst, path: "/alerts", tag: "alerts:many" });
      return;
    }
    for (const item of fresh.slice(0, 3)) {
      const title = t("preferenceEffects.alert") + (item.RuleName || item.Metric || "");
      const body = (item.Text || item.HostName || "").slice(0, 140);
      const path = `/alerts?event=${encodeURIComponent(item.ID)}`;
      if (isDesktop()) {
        desktopPost({ t: "notify", title, body, severity: item.Severity || "warning", path, tag: `alert:${item.ID}`, ack: item.ID });
        continue;
      }
      const notice = new Notification(title, { body, tag: `server-panel-alert-${item.ID}` });
      notice.onclick = () => { window.focus(); onNavigate(path); notice.close(); };
    }
  }, [alerts]); // eslint-disable-line react-hooks/exhaustive-deps

  const criticalCount = alerts ? alerts.filter((item) => item.Severity === "critical").length : 0;
  useEffect(() => { if (alerts) desktopPost({ t: "alerts", count: alerts.length, critical: criticalCount }); }, [alerts?.length, criticalCount]); // eslint-disable-line react-hooks/exhaustive-deps
  // "Acknowledge" on a notification card: the card has no session, this page does.
  useNativeEvent("alertAck", (event) => {
    const key = typeof event.key === "string" ? event.key : "";
    if (!key) return;
    void acknowledgeMonitorAlert(key).then(
      (done) => toast(done ? t("preferenceEffects.alertAcknowledgedNoMore") : t("preferenceEffects.thisAlertHasAlready")),
      () => toast(t("preferenceEffects.couldNotAcknowledgeThe")),
    );
  });

  return null;
}

export function HeaderPreferenceEffects({ onNavigate }: { onNavigate: (path: string) => void }) {
  const alerts = useFiringAlerts();
  return <PreferenceEffects alerts={alerts} onNavigate={onNavigate} />;
}
