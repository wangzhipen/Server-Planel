import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import "@/i18n/pages/setup-reminder";

/* Kept apart from the wizard page so the overview and the app shell can ask
 * for the wizard's state without loading the settings pages. */

export type OnboardingState = "pending" | "skipped" | "done";

export const onboardingApi = {
  get: () => v8Api.call<{ success: boolean; state: OnboardingState; updatedAt?: string; updatedBy?: string }>("GET", "/api/v8/onboarding"),
  set: (state: OnboardingState) => v8Api.call<{ success: boolean; state: OnboardingState }>("PUT", "/api/v8/onboarding", { state }),
};

/** The wizard's state, one request however many cards ask for it. */
export function useOnboardingState(enabled = true) {
  return useV8Query((signal) => v8Api.call<{ success: boolean; state: OnboardingState }>("GET", "/api/v8/onboarding", undefined, { signal }), [], { passSignal: true, dedupKey: "onboarding", enabled });
}

/** A reminder on the overview while an administrator has not finished or
 * skipped the wizard. */
export function SetupReminder({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const state = useOnboardingState();
  const pending = state.data?.state === "pending";
  if (!pending) return null;
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-lg border border-primary/30 bg-primary/5 p-3 text-sm">
      <span className="min-w-0 flex-1">{t("setupReminder.thePanelSFirst")}</span>
      <Button size="sm" onClick={() => onNavigate("/setup")}>{t("setupReminder.continueSetup")}</Button>
    </div>
  );
}
