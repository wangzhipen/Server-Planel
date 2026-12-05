// The getting-started checklist on the overview: the basics for this
// person's role, ticked off as they are used (or found already done, such
// as a verified email). Hidden for good with "Don't show again"; the user
// menu's "Getting started" brings it back with the tour.
import { useEffect, useRef, useState } from "react";
import { CheckCircle2, Circle, Compass, Sparkles, X } from "lucide-react";
import { accountApi, type AccountProfile } from "@/api/account";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { PlainButton } from "@/components/ui/plain-button";
import { draftForAI } from "@/lib/ask-ai";
import { Progress } from "@/components/ui/progress";
import { useI18n } from "@/i18n";
import { openHelp } from "@/lib/help-open";
import { guideApi, onGuideChanged, openCommandPalette, openGuideTour, type GuideState, type GuideStep } from "@/lib/guide";
import { useOnboardingState } from "@/pages/setup-reminder";
import { useV8Query } from "@/hooks/use-v8-query";
import { cn } from "@/lib/utils";
import "@/i18n/pages/guide";

type Item = { id: GuideStep; done: boolean; action: () => void; blocked?: boolean };

/** The steps for a role, in the order they make sense. */
export function guideStepsFor(role: string, mail: boolean): GuideStep[] {
  const security: GuideStep[] = mail ? ["email", "mfa"] : ["mfa"];
  if (role === "admin") return ["tour", "setup", "addHost", "host", "members", ...security, "palette", "ai"];
  if (role === "readonly") return ["tour", "host", "palette", "alerts", ...security, "help"];
  return ["tour", "host", "palette", "alerts", "ai", ...security, "help"];
}

export function GettingStarted({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const [guide, setGuide] = useState<GuideState | null>(null);
  const profileQuery = useV8Query((signal) => accountApi.profile({ signal }), [], { passSignal: true, dedupKey: "account-profile" });
  const profile: AccountProfile | null = profileQuery.data?.profile ?? null;
  const reloadProfile = useRef(profileQuery.reload);
  reloadProfile.current = profileQuery.reload;
  const [hostCount, setHostCount] = useState<number | null>(null);

  useEffect(() => {
    let live = true;
    const load = () => {
      guideApi.get().then((state) => { if (live) setGuide(state); }).catch(() => undefined);
    };
    load();
    v8Api.listHosts().then((result) => { if (live) setHostCount(Array.isArray(result.hosts) ? result.hosts.length : 0); }).catch(() => undefined);
    const off = onGuideChanged(() => { load(); reloadProfile.current(); });
    return () => { live = false; off(); };
  }, []);
  const onboarding = useOnboardingState(profile?.role === "admin");
  const setupDone = onboarding.data ? onboarding.data.state !== "pending" : true;

  if (!guide || !profile || guide.dismissed) return null;
  // Accounts from before the guide only see it once they open it.
  if (!guide.newcomer && !guide.tourDone) return null;

  const marked = new Set(guide.done);
  const hasHosts = (hostCount ?? 0) > 0;
  const derived: Partial<Record<GuideStep, boolean>> = {
    email: Boolean(profile.emailVerified),
    mfa: profile.mfaEnabled,
    setup: setupDone,
    addHost: hasHosts,
  };
  const actions: Record<GuideStep, () => void> = {
    tour: openGuideTour,
    setup: () => onNavigate("/setup"),
    addHost: () => onNavigate("/hosts"),
    host: () => onNavigate("/hosts"),
    members: () => onNavigate("/users"),
    email: () => onNavigate("/settings/account"),
    mfa: () => onNavigate("/settings/account"),
    palette: openCommandPalette,
    alerts: () => onNavigate("/alerts"),
    ai: () => onNavigate("/ai"),
    help: () => openHelp({ doc: "overview", anchor: "dashboard" }),
  };
  const items: Item[] = guideStepsFor(profile.role, profile.systemMail !== false).map((id) => ({
    id,
    done: marked.has(id) || Boolean(derived[id]),
    action: actions[id],
    blocked: id === "host" && profile.role !== "admin" && hostCount === 0,
  }));
  const doneCount = items.filter((item) => item.done).length;
  const allDone = doneCount === items.length;
  const hide = () => {
    setGuide({ ...guide, dismissed: true });
    guideApi.save({ dismissed: true }).catch(() => undefined);
  };
  const stepText = (id: GuideStep, part: "title" | "body") => t(id === "host" && part === "body" && profile.role === "readonly" ? "guide.list.steps.host.readonly" : `guide.list.steps.${id}.${part}`);

  return (
    <section aria-labelledby="getting-started-title" className="rounded-xl border bg-card p-4 shadow-elev1">
      <div className="flex flex-wrap items-start gap-3">
        <div className="grid h-9 w-9 shrink-0 place-items-center rounded-lg bg-primary/12 text-primary"><Compass className="h-4 w-4" /></div>
        <div className="min-w-0 flex-1">
          <h2 id="getting-started-title" className="font-semibold">{t("guide.list.title")}</h2>
          <p className="text-sm text-muted-foreground">{allDone ? t("guide.list.allDone") : t("guide.list.description")}</p>
        </div>
        {allDone
          ? <Button size="sm" variant="outline" onClick={hide}>{t("guide.list.close")}</Button>
          : <Button size="icon" variant="ghost" className="h-8 w-8" aria-label={t("guide.list.hide")} title={t("guide.list.hide")} onClick={hide}><X className="h-4 w-4" /></Button>}
      </div>
      <div className="mt-3 flex items-center gap-3">
        <Progress value={(doneCount / items.length) * 100} className="flex-1" />
        <span className="shrink-0 text-xs text-muted-foreground">{t("guide.list.progress", { done: doneCount, total: items.length })}</span>
      </div>
      {!allDone && (
        <>
          {profile.role !== "admin" && hostCount === 0 && <p className="mt-3 rounded-md border border-warning/30 bg-warning/10 px-3 py-2 text-sm">{t("guide.list.noHosts")}</p>}
          <ol className="mt-3 grid gap-2 md:grid-cols-2">
            {items.map((item) => (
              <li key={item.id} className={cn("flex items-start gap-3 rounded-lg border px-3 py-2.5", item.done && "bg-muted/40")}>
                {item.done ? <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-success" /> : <Circle className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" />}
                <div className="min-w-0 flex-1">
                  <p className={cn("text-sm font-medium", item.done && "text-muted-foreground line-through")}>{stepText(item.id, "title")}</p>
                  {!item.done && <p className="text-xs text-muted-foreground">{stepText(item.id, "body")}</p>}
                </div>
                {!item.done && !item.blocked && <Button size="sm" variant="outline" className="shrink-0" onClick={item.action}>{t("guide.list.go")}</Button>}
              </li>
            ))}
          </ol>
          <div className="mt-3 flex flex-wrap gap-2 text-sm">
            <Button size="sm" variant="ghost" onClick={openGuideTour}>{t("guide.list.replay")}</Button>
            <Button size="sm" variant="ghost" onClick={hide}>{t("guide.list.hide")}</Button>
          </div>
        </>
      )}
      {hasHosts && profile.role !== "readonly" && (
        <PlainButton type="button" onClick={() => draftForAI(t("guide.list.launchPrompt"))} className="mt-3 flex items-center gap-2 text-sm text-primary hover:underline">
          <Sparkles className="h-4 w-4" />{t("guide.list.launch")}
        </PlainButton>
      )}
    </section>
  );
}
