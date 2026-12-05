import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";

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
  const { tx } = useI18n();
  const state = useOnboardingState();
  const pending = state.data?.state === "pending";
  if (!pending) return null;
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-lg border border-primary/30 bg-primary/5 p-3 text-sm">
      <span className="min-w-0 flex-1">{tx("面板还没有完成首次设置：账号安全、HTTPS、第一台主机、通知渠道和备份。", "The panel's first-time setup is not finished: account security, HTTPS, first host, notifications and backup.")}</span>
      <Button size="sm" onClick={() => onNavigate("/setup")}>{tx("继续设置", "Continue setup")}</Button>
    </div>
  );
}
