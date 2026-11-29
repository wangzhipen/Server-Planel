// Trust ladder (design T): each fix category's record, the step up it
// supports and its history, shown inside the automatic-fix settings.
import { ErrorNotice } from "@/components/error-notice";
import { EmptyState } from "@/components/ui/states";
import "@/i18n/pages/trust-ladder";
import { HostLink } from "@/components/host-link";
import { useState, type ReactNode } from "react";
import { ArrowUpCircle, ShieldAlert } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { PlainButton } from "@/components/ui/plain-button";
import { DetailDrawer } from "@/components/detail-drawer";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";

export type Suggestion = { to: string; rule: "manual" | "dryrun" | "streak" | "host"; hosts: string[]; addHosts?: string[]; count: number; verified: number; maxMinutes: number; days: number; agreement?: number };
export type LadderEntry = { id: string; category: string; from: string; to: string; reason: string; by: string; hosts: string[]; at: string };
export type Breakdown = { id: string; runs: number; verified: number; problems: number };
export type CategoryTrack = { category: string; mode: string; risk: string; hosts: string[]; runs: number; verified: number; unresolved: number; failed: number; undone: number; cancelled: number; medianMinutes: number; dryRuns: number; followed: number; agreement: number; suggestion?: Suggestion; demoted?: LadderEntry; runbooks: Breakdown[]; byHost: Breakdown[] };
export type Run = { id: string; eventId: string; runbookId: string; hostId: string; mode: string; outcome: string; by: string; startedAt: string; finishedAt?: string; note?: string; followedBy?: string };
export type LadderSettings = { suggest?: boolean; manualRuns?: number; manualDays?: number; dryRuns?: number; dryRunDays?: number; agreement?: number; manualStreak?: number; hostStreak?: number };

/** useLadder reads every category's record; reload after a change. */
export function useLadder() {
  const [version, setVersion] = useState(0);
  const result = useV8Query<{ categories?: CategoryTrack[] }>((signal) => v8Api.call("GET", "/api/v8/ai/remedy/track", undefined, { signal }), [version], { passSignal: true });
  const tracks: Record<string, CategoryTrack> = {};
  for (const item of result.data?.categories || []) tracks[item.category] = item;
  return { tracks, reload: () => setVersion((value) => value + 1) };
}
/** LadderLine: the one-sentence record next to a category's mode. Nothing without a record. */
type Translate = (key: string, values?: Record<string, string | number>) => string;

/** recordText is a category's record in one sentence; "" without a record. */
export function recordText(t: Translate, track?: CategoryTrack) {
  if (!track || (track.runs === 0 && track.dryRuns === 0)) return "";
  const parts: string[] = [];
  if (track.runs > 0) {
    parts.push(t("ladder.record", { runs: track.runs, outcome: track.verified === track.runs ? t("ladder.allRecovered") : t("ladder.someRecovered", { verified: track.verified }) }));
    if (track.medianMinutes > 0) parts.push(t("ladder.medianMinutes", { n: track.medianMinutes }));
  }
  if (track.dryRuns > 0) parts.push(t("ladder.dryRecord", { n: track.dryRuns }) + (track.agreement >= 0 ? ` · ${t("ladder.agreement", { n: track.agreement })}` : ""));
  return parts.join(" · ");
}

/** LadderLine: the one-sentence record next to a category's mode. Nothing without a record. */
export function LadderLine({ track }: { track?: CategoryTrack }) {
  const { t } = useI18n();
  const text = recordText(t, track);
  return text ? <p className="text-xs text-muted-foreground">{text}</p> : null;
}

export function suggestionText(t: Translate, suggestion: Suggestion, hostName: (id?: string) => string) {
  const hosts = (suggestion.addHosts?.length ? suggestion.addHosts : suggestion.hosts).map((id) => hostName(id)).join(t("ladder.listSep"));
  switch (suggestion.rule) {
    case "manual": return t("ladder.suggestManual", { days: suggestion.days, count: suggestion.count, verified: suggestion.verified, minutes: suggestion.maxMinutes });
    case "dryrun": return t("ladder.suggestDryRun", { count: suggestion.count, days: suggestion.days, agreement: suggestion.agreement || 0 });
    case "streak": return t("ladder.suggestStreak", { count: suggestion.count, minutes: suggestion.maxMinutes });
    default: return t("ladder.suggestHost", { hosts, count: suggestion.count });
  }
}

/** LadderHints: the demotion notice and the step-up suggestion under a category; nothing when there is neither. */
export function LadderHints({ track, name, hostName, onEvidence, onStepped }: { track?: CategoryTrack; name: string; hostName: (id?: string) => string; onEvidence: () => void; onStepped: (settings: unknown) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  if (!track) return null;
  const suggestion = track.suggestion;
  async function step() {
    if (!suggestion || !track) return;
    setBusy(true);
    try {
      const response = await v8Api.call<{ settings: unknown }>("POST", "/api/v8/ai/remedy/ladder", { category: track.category, to: suggestion.to, hosts: suggestion.hosts });
      toast(t("ladder.promoted"), t("ladder.promotedHint"));
      onStepped(response.settings);
    } catch (error) {
      toast(t("ladder.stepFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      {track.demoted && (
        <p className="flex items-start gap-1.5 text-xs text-warning"><ShieldAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />{t("ladder.demoted", { time: formatTimestamp(track.demoted.at), reason: t(`ladder.reason_${track.demoted.reason}`) })}</p>
      )}
      {suggestion && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-primary/30 bg-primary/5 px-3 py-2" aria-label={name}>
          <ArrowUpCircle className="h-4 w-4 shrink-0 text-primary" />
          <div className="min-w-0 flex-1 basis-64 text-xs">
            <p>{suggestionText(t, suggestion, hostName)}</p>
            {suggestion.hosts.length > 0 && <p className="text-muted-foreground">{t("ladder.suggestHosts", { hosts: suggestion.hosts.map((id) => hostName(id)).join(t("ladder.listSep")) })}</p>}
          </div>
          <Button size="sm" variant="ghost" onClick={onEvidence}>{t("ladder.evidence")}</Button>
          <Button size="sm" loading={busy} onClick={() => void step()}>{t("ladder.promote")}</Button>
        </div>
      )}
    </>
  );
}

/** LadderName: the category name, opening its record. */
export function LadderName({ name, onOpen }: { name: string; onOpen: () => void }) {
  return <PlainButton className="text-left text-sm font-medium hover:underline" onClick={onOpen}>{name}</PlainButton>;
}

/** LadderDrawer: a category's fixes, level changes and per-host record. */
export function LadderDrawer({ category, name, onClose, hostName }: { category: string | null; name: string; onClose: () => void; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const [tab, setTab] = useState("runs");
  const result = useV8Query<{ categories?: CategoryTrack[]; runs?: Run[]; ladder?: LadderEntry[] }>((signal) => category ? v8Api.call("GET", `/api/v8/ai/remedy/track?category=${encodeURIComponent(category)}`, undefined, { signal }) : Promise.resolve({}), [category], { passSignal: true });
  const track = result.data?.categories?.[0];
  const runs = result.data?.runs || [];
  const ladder = result.data?.ladder || [];
  const who = (by: string) => by === "policy" ? t("ladder.policy") : by === "aiops-auto" ? t("ladder.mode_auto") : by;
  // Every row is its own grid, so the columns need fixed widths to line up.
  const row = "grid grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_6rem_7rem] max-sm:grid-cols-[auto_minmax(0,1fr)_auto_auto] items-center justify-items-start gap-2 px-3 py-2 text-sm";
  const countRow = "grid grid-cols-[minmax(0,1fr)_4.5rem_4.5rem_7rem] max-sm:grid-cols-[minmax(0,1fr)_3rem_3rem_4rem] items-center gap-2 px-3 py-2 text-sm text-right [&>:first-child]:text-left";
  return (
    <DetailDrawer open={category !== null} onClose={onClose} title={t("ladder.drawerTitle", { name })} subtitle={t("ladder.drawerSubtitle")} status={track ? <Badge variant={track.mode === "auto" ? "warning" : "secondary"}>{t(`ladder.modeName_${track.mode}`)}</Badge> : undefined} tab={tab} onTabChange={setTab} size="lg"
      tabs={[
        {
          key: "runs", label: t("ladder.tabRuns"), badge: runs.length ? <span className="num text-xs text-muted-foreground">{runs.length}</span> : undefined,
          content: result.error ? <ErrorNotice error={result.error} onRetry={result.reload} compact /> : runs.length === 0 ? <EmptyState title={t("ladder.noRuns")} className="py-6" /> : (
            <ul className="divide-y rounded-xl border">
              <li className={`${row} text-xs text-muted-foreground max-sm:hidden`}><span>{t("ladder.colTime")}</span><span>{t("ladder.colHost")}</span><span>{t("ladder.colMode")}</span><span>{t("ladder.colOutcome")}</span></li>
              {runs.map((item) => (
                <li key={item.id} className={row}>
                  <span className="min-w-0">
                    <a className="whitespace-nowrap hover:underline" href={`/alerts?event=${encodeURIComponent(item.eventId)}`} title={t("ladder.openAlert")}>{formatTimestamp(item.startedAt)}</a>
                    {item.followedBy && <span className="block text-xs text-muted-foreground">{t("ladder.followed", { outcome: t(`ladder.outcome_${item.followedBy}`) })}</span>}
                  </span>
                  <HostLink hostId={item.hostId} name={hostName(item.hostId)} />
                  <Badge variant="secondary">{t(`ladder.mode_${item.mode}`)}</Badge>
                  <Badge variant={item.outcome === "verified" ? "success" : ["failed", "unresolved", "undone"].includes(item.outcome) ? "danger" : "secondary"}>{t(`ladder.outcome_${item.outcome}`)}</Badge>
                </li>
              ))}
            </ul>
          ),
        },
        {
          key: "ladder", label: t("ladder.tabLadder"),
          content: ladder.length === 0 ? <EmptyState title={t("ladder.noLadder")} className="py-6" /> : (
            <ul className="divide-y rounded-xl border">
              {ladder.map((entry) => (
                <li key={entry.id} className="space-y-0.5 px-3 py-2 text-sm">
                  <p className="flex flex-wrap items-center gap-2"><span className="font-medium">{t(`ladder.modeName_${entry.from}`)} → {t(`ladder.modeName_${entry.to}`)}</span><span className="text-xs text-muted-foreground">{formatTimestamp(entry.at)} · {who(entry.by)}</span></p>
                  <p className="text-xs text-muted-foreground">{t(`ladder.reason_${entry.reason}`)}{entry.hosts.length > 0 && ` · ${t("ladder.scopeHosts", { hosts: entry.hosts.map((id) => hostName(id)).join(t("ladder.listSep")) })}`}</p>
                </li>
              ))}
            </ul>
          ),
        },
        {
          key: "hosts", label: t("ladder.tabHosts"),
          content: !track || track.byHost.length === 0 ? <EmptyState title={t("ladder.noRuns")} className="py-6" /> : (
            <ul className="divide-y rounded-xl border">
              <li className={`${countRow} text-xs text-muted-foreground`}><span>{t("ladder.colHost")}</span><span>{t("ladder.colRuns")}</span><span>{t("ladder.colVerified")}</span><span>{t("ladder.colProblems")}</span></li>
              {track.byHost.map((item) => <li key={item.id} className={countRow}><HostLink hostId={item.id} name={hostName(item.id)} /><span className="num">{item.runs}</span><span className="num">{item.verified}</span><span className="num">{item.problems}</span></li>)}
            </ul>
          ),
        },
      ]}
    />
  );
}

/** LadderScope: where a category runs by itself when it has its own host list. */
export function LadderScope({ hosts, own, hostName }: { hosts?: string[]; own: boolean; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  if (!own) return null;
  return <p className="text-xs text-muted-foreground">{t("ladder.scopeHosts", { hosts: (hosts || []).map((id) => hostName(id)).join(t("ladder.listSep")) || "—" })}</p>;
}

/** LadderSettingsBlock: the usage profile and the step-up thresholds. */
export function LadderSettingsBlock({ profile, value, onProfile, onChange }: { profile: string; value: LadderSettings; onProfile: (profile: string) => void; onChange: (value: LadderSettings) => void }) {
  const { t } = useI18n();
  const number = (key: keyof LadderSettings, min: number, max: number, label: string) => (
    <Input type="number" aria-label={label} min={min} max={max} className="h-8 w-16" value={Number(value[key] || 0)} onChange={(event) => onChange({ ...value, [key]: Math.min(max, Math.max(min, Number(event.target.value) || min)) })} />
  );
  const fill = (text: string, slots: Record<string, ReactNode>) => {
    // Splits a sentence with {slots} into text and inputs, in either language's order.
    return text.split(/(\{\w+\})/).map((part, index) => {
      const key = part.match(/^\{(\w+)\}$/)?.[1];
      return key && slots[key] ? <span key={index}>{slots[key]}</span> : <span key={index}>{part}</span>;
    });
  };
  const raw = (key: string) => t(key, { n: "{n}", days: "{days}", percent: "{percent}" });
  return (
    <div className="space-y-2 rounded-lg border px-3 py-2.5">
      <label className="flex flex-wrap items-center gap-2 text-sm">
        {t("ladder.profile")}
        <Select className="h-8 w-auto" value={profile} onChange={(event) => onProfile(event.target.value)}>
          {["personal", "studio", "business"].map((item) => <option key={item} value={item}>{t(`ladder.profile_${item}`)}</option>)}
        </Select>
      </label>
      <p className="text-xs text-muted-foreground">{t("ladder.profileHint")}</p>
      <details className="text-sm">
        <summary className="cursor-pointer text-muted-foreground">{t("ladder.ladderSettings")}</summary>
        <div className="mt-2 space-y-2">
          <label className="flex items-center gap-2"><Checkbox checked={value.suggest !== false} onChange={(event) => onChange({ ...value, suggest: event.target.checked })} />{t("ladder.showSuggestions")}</label>
          <p className="flex flex-wrap items-center gap-1.5">{fill(raw("ladder.manualRuns"), { n: number("manualRuns", 1, 50, t("ladder.count")), days: number("manualDays", 1, 90, t("ladder.days")) })}</p>
          <p className="flex flex-wrap items-center gap-1.5">{fill(raw("ladder.dryRuns"), { n: number("dryRuns", 1, 100, t("ladder.count")), days: number("dryRunDays", 1, 90, t("ladder.days")), percent: number("agreement", 50, 100, t("ladder.percent")) })}</p>
          <p className="flex flex-wrap items-center gap-1.5">{fill(raw("ladder.manualStreak"), { n: number("manualStreak", 1, 50, t("ladder.count")) })}</p>
          <p className="flex flex-wrap items-center gap-1.5">{fill(raw("ladder.hostStreak"), { n: number("hostStreak", 1, 50, t("ladder.count")) })}</p>
        </div>
      </details>
    </div>
  );
}
