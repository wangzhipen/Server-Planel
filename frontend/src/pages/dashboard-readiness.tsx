// 上线检查 on the overview: the four things an administrator still has to do
// before the panel is safe to rely on, each read from the live setting and
// linked to the page that fixes it. Hidden once all four are done, or for a
// week with "Remind me in 7 days".
import { useState } from "react";
import { Circle, ShieldCheck } from "lucide-react";
import { accountApi } from "@/api/account";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import type { PanelHTTPS } from "@/pages/system/panel-https";
import { useV8Query } from "@/hooks/use-v8-query";
import "@/i18n/pages/readiness";

export type ReadinessKey = "cert" | "offsite" | "channel" | "mfa" | "agents";

export const READINESS_PATHS: Record<ReadinessKey, string> = {
  cert: "/settings/system",
  offsite: "/backups/storage",
  channel: "/settings/notifications",
  mfa: "/settings/account",
  agents: "/hosts",
};

const SNOOZE_KEY = "dashboard.readiness.snoozedUntil";
const WEEK = 7 * 24 * 60 * 60 * 1000;

function snoozed(now = Date.now()) {
  try {
    const until = Number(window.localStorage.getItem(SNOOZE_KEY) || 0);
    return until > now;
  } catch {
    return false;
  }
}

/** The items still open, in the order they matter. A check that could not
 * be read counts as done, so a failed request never nags. */
export function openReadiness(state: Partial<Record<ReadinessKey, boolean>>): ReadinessKey[] {
  return (["cert", "offsite", "channel", "mfa", "agents"] as ReadinessKey[]).filter((key) => state[key] === false);
}

/** Online Agents that can be upgraded to the panel's version; undefined
 * when the list could not be read. */
export function outdatedAgents(value: unknown): number | undefined {
  const hosts = (value as { hosts?: Array<{ mode?: string; upgradable?: boolean }> } | undefined)?.hosts;
  if (!Array.isArray(hosts)) return undefined;
  return hosts.filter((row) => row.mode === "agent" && row.upgradable).length;
}

export function DashboardReadiness({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const [hidden, setHidden] = useState(snoozed);
  // Shared keys: the overview's other cards ask for the same profile and
  // channels, and one request serves them all.
  const enabled = !hidden;
  const https = useV8Query((signal) => v8Api.call<{ https?: PanelHTTPS }>("GET", "/api/v8/settings/https", undefined, { signal }), [], { passSignal: true, dedupKey: "panel-https", enabled });
  const offsite = useV8Query((signal) => v8Api.call<{ targets?: unknown[] }>("GET", "/api/v8/backups/offsite/targets", undefined, { signal }), [], { passSignal: true, dedupKey: "backup-offsite-targets", enabled });
  const channels = useV8Query((signal) => v8Api.call<{ channels?: { enabled?: boolean }[] }>("GET", "/api/v8/notifications/channels", undefined, { signal }), [], { passSignal: true, dedupKey: "notification-channels", enabled });
  const profile = useV8Query((signal) => accountApi.profile({ signal }), [], { passSignal: true, dedupKey: "account-profile", enabled });
  const agents = useV8Query((signal) => v8Api.getSecurityAgents({ signal }), [], { passSignal: true, dedupKey: "agent-versions", enabled });
  const behind = outdatedAgents(agents.data);
  const state: Partial<Record<ReadinessKey, boolean>> = {
    cert: https.data?.https?.certificate ? !https.data.https.certificate.selfSigned : undefined,
    offsite: offsite.data ? (offsite.data.targets?.length ?? 0) > 0 : undefined,
    channel: channels.data ? (channels.data.channels || []).some((c) => c.enabled !== false) : undefined,
    mfa: profile.data?.profile ? Boolean(profile.data.profile.mfaEnabled) : undefined,
    agents: behind === undefined ? undefined : behind === 0,
  };

  const open = openReadiness(state);
  if (hidden || open.length === 0) return null;
  const snooze = () => {
    try { window.localStorage.setItem(SNOOZE_KEY, String(Date.now() + WEEK)); } catch { /* the card just comes back next visit */ }
    setHidden(true);
  };

  return (
    <section aria-labelledby="readiness-title" className="rounded-xl border border-warning/40 bg-warning/5 p-4">
      <div className="flex flex-wrap items-start gap-3">
        <div className="grid h-9 w-9 shrink-0 place-items-center rounded-lg bg-warning/15 text-warning"><ShieldCheck className="h-4 w-4" /></div>
        <div className="min-w-0 flex-1">
          <h2 id="readiness-title" className="font-semibold">{t("readiness.title")}</h2>
          <p className="text-sm text-muted-foreground">{t("readiness.description", { n: open.length })}</p>
        </div>
        <Button size="sm" variant="ghost" onClick={snooze}>{t("readiness.later")}</Button>
      </div>
      <ul className="mt-3 grid gap-2 md:grid-cols-2">
        {open.map((key) => (
          <li key={key} className="flex items-start gap-3 rounded-lg border bg-card px-3 py-2.5">
            <Circle className="mt-0.5 h-4 w-4 shrink-0 text-warning" />
            <div className="min-w-0 flex-1">
              <p className="text-sm font-medium">{t(`readiness.${key}`)}</p>
              <p className="text-xs text-muted-foreground">{t(`readiness.${key}Body`, { n: behind ?? 0 })}</p>
            </div>
            <Button size="sm" variant="outline" className="shrink-0" onClick={() => onNavigate(READINESS_PATHS[key])}>{t("readiness.go")}</Button>
          </li>
        ))}
      </ul>
    </section>
  );
}
