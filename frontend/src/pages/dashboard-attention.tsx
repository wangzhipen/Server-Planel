import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { useEffect, useState } from "react";
import { Bot, ChevronRight, Cog, Flame, ShieldCheck, User } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import "@/i18n/pages/duty";
import { useV8Query } from "@/hooks/use-v8-query";
import { cn } from "@/lib/utils";
import { formatTimestamp } from "@/lib/formatters";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { PlainButton } from "@/components/ui/plain-button";
import { ChangeAnswer } from "@/pages/host-change-answer";
import { stateSubject } from "@/pages/change-text";
import { bilingualText } from "@/pages/task-format";
import "@/i18n/pages/trial";

// Trial items (design O1) revert and keep through the trials API.
// K8s releases (design KA4) keep by promoting and revert the same way.
const isTrial = (item: { kind: string }) => item.kind.startsWith("trial_") || item.kind.startsWith("k8s_release_");
const keepable = new Set(["trial_watching", "trial_undecided", "k8s_release_watching", "k8s_release_undecided"]);

export type AttentionSummary = { count: number; worst?: { title: string; path: string; tone: "danger" | "warning" } };

export type DutyItem = { key: string; group: string; kind: string; level?: string; title: string; params?: Record<string, string>; ref: { type: string; id?: string; hostId?: string; path?: string }; actor: string; at: string; actions: string[]; undo?: { method: string; path: string } };
type DutyGroup = { group: string; items: DutyItem[]; total: number; more: number };
export type DutyFeed = { groups: DutyGroup[]; streak: number; defaultOpen: string; unread: string[]; readOnly: boolean };

const VISIBLE_ROWS = 5;
const ACTOR_ICON: Record<string, typeof User> = { person: User, ai: Bot, policy: ShieldCheck, system: Cog };
const LEVEL_TONE: Record<string, string> = { critical: "bg-destructive/10 text-destructive", warning: "bg-warning/10 text-warning" };
type T = (key: string, values?: Record<string, string | number>) => string;

/** dutyTitle words an item from its kind and facts (the server's title is
 * a fallback for kinds this page does not know). */
export function dutyTitle(item: DutyItem, t: T) {
  const params: Record<string, string> = { ...(item.params || {}) };
  // Panel alerts are titled in both languages ("审计日志完整性校验失败 /
  // Audit log integrity check failed"): keep the reader's half.
  if (params.title) params.title = bilingualText(params.title);
  if (params.outcome) params.outcome = t(`duty.outcome_${params.outcome}`);
  // Changes: the category and the entry in words, not the raw key.
  if (params.category && params.key && item.kind.startsWith("change_")) {
    const more = Number(params.count || 1) - 1;
    const category = t(`changes.cat_${params.category}`);
    params.what = `${category === `changes.cat_${params.category}` ? params.category : category} ${stateSubject(params.category, params.key, t)}${more > 0 ? ` +${more}` : ""}`;
  }
  const key = `duty.k_${item.kind}`;
  const text = t(key, params);
  return text === key ? bilingualText(item.title) : text;
}

/** The duty card (design D): what needs you, what the panel handled for you
 * in the last day and what it is watching, worked out by the server from
 * alerts, fixes, backups, certificates, servers, channels, probes, security
 * and the AI's changes. Sits where "needs attention" was. */
export function DashboardAttention({ onNavigate, onSummary }: { onNavigate: (path: string) => void; onSummary?: (summary: AttentionSummary) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [version, setVersion] = useState(0);
  const feed = useV8Query<DutyFeed>((signal) => v8Api.call("GET", "/api/v8/dashboard/duty", undefined, { signal }), [version], { passSignal: true, dedupKey: `dashboard-duty-${version}` });
  const [open, setOpen] = useState<string | null>(null);
  const [showAll, setShowAll] = useState(false);
  const [busy, setBusy] = useState("");
  const data = feed.data;
  const decide = data?.groups.find((group) => group.group === "decide");
  const first = decide?.items[0];
  useEffect(() => {
    if (!data) return;
    onSummary?.({ count: decide?.total || 0, worst: first && { title: dutyTitle(first, t), path: first.ref.path || "/", tone: first.level === "critical" ? "danger" : "warning" } });
  }, [data, decide?.total, first?.key, onSummary]); // eslint-disable-line react-hooks/exhaustive-deps

  if (feed.error && !data) {
    return <section aria-label={t("duty.title")} className="min-w-0 rounded-2xl border border-warning/40 bg-warning/5 p-4 text-sm">{errorMessage(feed.error, t)}</section>;
  }
  if (!data) return <div className="h-40 animate-pulse rounded-2xl bg-muted/60" />;
  const current = open || data.defaultOpen || "decide";
  const group = data.groups.find((item) => item.group === current) || data.groups[0];
  const rows = showAll ? group.items : group.items.slice(0, VISIBLE_ROWS);

  const act = async (item: DutyItem, action: string) => {
    setBusy(`${item.key}:${action}`);
    try {
      if (action === "undo" && item.undo) {
        await v8Api.call(item.undo.method as "POST", item.undo.path, {});
        toast(t(isTrial(item) ? "trial.revertedNow" : "duty.undone"), dutyTitle(item, t));
      } else if (action === "keep" && item.ref.id) {
        const path = item.kind.startsWith("k8s_release_") && item.undo ? item.undo.path.replace(/\/revert$/, "/promote") : `/api/v8/trials/${encodeURIComponent(item.ref.id)}/keep`;
        await v8Api.call("POST", path, {});
        toast(t("trial.keptNow"), dutyTitle(item, t));
      } else {
        await v8Api.call("POST", `/api/v8/dashboard/duty/${encodeURIComponent(item.key)}/${action}`, {});
        toast(t(action === "snooze" ? "duty.snoozed" : "duty.dismissed"), dutyTitle(item, t));
      }
      setVersion((value) => value + 1);
    } catch (error) {
      toast(t(action === "undo" ? "duty.undoFailed" : "duty.actionFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };

  return (
    <section aria-label={t("duty.title")} className="min-w-0 rounded-2xl border border-border/70 bg-card p-4 shadow-elev1">
      <div className="mb-2 flex flex-wrap items-center gap-x-2 gap-y-1">
        <h2 className="!text-base font-semibold">{t("duty.title")}</h2>
        {data.streak > 0 && <span className="inline-flex items-center gap-1 text-xs text-success"><Flame className="h-3.5 w-3.5" />{t("duty.streak", { n: data.streak })}</span>}
        <PlainButton type="button" className="ml-auto text-body-sm text-primary hover:underline" onClick={() => onNavigate("/audit")}>{t("duty.allActivity")}</PlainButton>
      </div>
      <TabBar aria-label={t("duty.title")} className="mb-1 flex w-full">
        {data.groups.map((item) => (
          <TabBarItem key={item.group} active={item.group === group.group} onClick={() => { setOpen(item.group); setShowAll(false); }} className="min-w-0 flex-1 shrink px-2 text-xs">
            <span className="truncate">{t(`duty.group_${item.group}`)}</span>
            <span className={cn("num rounded-full px-1.5", item.group === "decide" && item.total ? "bg-destructive/10 text-destructive" : "bg-background/60")}>{item.total}</span>
          </TabBarItem>
        ))}
      </TabBar>
      <ul role="tabpanel" className="divide-y divide-border/60">
        {rows.map((item) => {
          const Icon = ACTOR_ICON[item.actor] || Cog;
          const canUndo = !data.readOnly && item.actions.includes("undo") && Boolean(item.undo);
          const canKeep = !data.readOnly && canUndo && keepable.has(item.kind);
          const canAnswer = !data.readOnly && item.actions.includes("confirm") && Boolean(item.ref.hostId && item.ref.id);
          const canHide = !data.readOnly && item.group === "decide" && !canAnswer;
          return (
            <li key={item.key} className="flex flex-wrap items-center gap-2 py-2">
              <PlainButton type="button" onClick={() => onNavigate(item.ref.path || "/")} className="group flex min-w-0 flex-1 items-center gap-3 text-left">
                <span title={t(`duty.actor_${item.actor}`)} className={cn("grid h-8 w-8 shrink-0 place-items-center rounded-lg", LEVEL_TONE[item.level || ""] || "bg-muted text-muted-foreground")}><Icon className="h-4 w-4" /></span>
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm font-medium group-hover:text-primary">{dutyTitle(item, t)}</span>
                  <span title={item.params?.reason || undefined} className="block truncate text-xs text-muted-foreground">{t(`duty.actor_${item.actor}`)} · {formatTimestamp(item.at)}{item.params?.error || item.params?.reason ? ` · ${bilingualText(item.params.error || item.params.reason)}` : ""}</span>
                </span>
                {!canUndo && !canHide && !canAnswer && !canKeep && <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground" />}
              </PlainButton>
              {canUndo && <PlainButton type="button" disabled={Boolean(busy)} className="shrink-0 text-xs text-primary hover:underline disabled:opacity-50" onClick={() => void act(item, "undo")}>{t(isTrial(item) ? "trial.revert" : "duty.undo")}</PlainButton>}
              {canKeep && <PlainButton type="button" disabled={Boolean(busy)} className="shrink-0 text-xs text-primary hover:underline disabled:opacity-50" onClick={() => void act(item, "keep")}>{t("trial.keep")}</PlainButton>}
              {canHide && <PlainButton type="button" disabled={Boolean(busy)} className="shrink-0 text-xs text-muted-foreground hover:text-foreground disabled:opacity-50" onClick={() => void act(item, "snooze")}>{t("duty.snooze")}</PlainButton>}
              {canHide && <PlainButton type="button" disabled={Boolean(busy)} className="shrink-0 text-xs text-muted-foreground hover:text-foreground disabled:opacity-50" onClick={() => void act(item, "dismiss")}>{t("duty.dismiss")}</PlainButton>}
              {canAnswer && <ChangeAnswer compact hostId={item.ref.hostId!} changeId={item.ref.id!} onDone={() => setVersion((value) => value + 1)} />}
            </li>
          );
        })}
        {!group.items.length && <li className="py-6 text-center text-sm text-muted-foreground">{t(group.group === "decide" ? "duty.emptyDecide" : group.group === "handled" ? "duty.emptyHandled" : "duty.emptyWatching")}</li>}
      </ul>
      {group.total > VISIBLE_ROWS && <PlainButton type="button" className="pt-2 text-xs text-primary hover:underline" onClick={() => setShowAll((value) => !value)}>{showAll ? t("duty.fewer") : t("duty.more", { n: group.total - VISIBLE_ROWS })}</PlainButton>}
      {data.unread.length > 0 && <p role="note" className="mt-2 rounded-lg bg-warning/10 px-3 py-2 text-xs text-warning">{t("duty.unread", { names: data.unread.map((name) => t(`duty.source_${name}`)).join(t("duty.listSeparator")) })}</p>}
    </section>
  );
}
