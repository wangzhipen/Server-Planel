import "@/i18n/pages/trial";
import { useI18n } from "@/i18n";
import { Checkbox } from "@/components/ui/checkbox";
import { Select } from "@/components/ui/select";

// The trial checkbox (design O1) for saves that can be watched and put back.
export type TrialChoice = { on: boolean; minutes: number };

export const trialDefault: TrialChoice = { on: true, minutes: 10 };

export type TrialRecord = { id: string; state: string; endsAt: string; verdictReason?: string };

// trialPayload is the request's optional "trial" field.
export function trialPayload(choice: TrialChoice, takesEffect: boolean): { minutes: number } | undefined {
  return choice.on && takesEffect ? { minutes: choice.minutes } : undefined;
}

export function TrialOption({ value, onChange, takesEffect }: { value: TrialChoice; onChange: (next: TrialChoice) => void; takesEffect: boolean }) {
  const { t } = useI18n();
  return (
    <span className="flex flex-wrap items-center gap-2 text-sm" title={takesEffect ? t("trial.hint") : t("trial.needsApply")}>
      <label className="flex items-center gap-2">
        <Checkbox checked={value.on && takesEffect} disabled={!takesEffect} onChange={(event) => onChange({ ...value, on: event.target.checked })} />
        {t("trial.option", { minutes: value.minutes })}
      </label>
      {value.on && takesEffect && (
        <Select className="h-7 w-auto rounded-md border bg-background px-2 text-xs" aria-label={t("trial.minutes")} value={String(value.minutes)} onChange={(event) => onChange({ ...value, minutes: Number(event.target.value) })}>
          {[10, 30, 60].map((minutes) => <option key={minutes} value={minutes}>{minutes}</option>)}
        </Select>
      )}
    </span>
  );
}

// trialLine reports a trial the save opened ("" when none).
export function useTrialLine() {
  const { t } = useI18n();
  return (trial: TrialRecord | null | undefined, minutes: number) => {
    if (!trial) return "";
    if (trial.state === "reverted" || trial.state === "revert_failed") return trial.verdictReason || t("trial.reverted");
    return t("trial.started", { minutes });
  };
}
