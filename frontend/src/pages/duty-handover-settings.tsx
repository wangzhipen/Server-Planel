import "@/i18n/pages/duty";
import { useI18n } from "@/i18n";
import { Checkbox } from "@/components/ui/checkbox";

export type HandoverSettings = { enabled: boolean; sendEmpty: boolean };

/** The daily handover (design D) goes out at the brief's hour to the brief's
 * channels, as its own message; the brief stays as it is. */
export function HandoverSettingsBlock({ value, disabled, onChange }: { value?: HandoverSettings; disabled?: boolean; onChange: (next: HandoverSettings) => void }) {
  const { t } = useI18n();
  const current = value || { enabled: false, sendEmpty: false };
  return (
    <div className="space-y-1.5 border-t pt-3">
      <p className="text-sm font-medium">{t("duty.handover")}</p>
      <p className="text-xs text-muted-foreground">{t("duty.handoverHint")}</p>
      <label className="flex items-center gap-2 text-sm"><Checkbox checked={current.enabled} disabled={disabled} onChange={(event) => onChange({ ...current, enabled: event.target.checked })} />{t("duty.handoverEnabled")}</label>
      <label className="flex items-center gap-2 text-sm"><Checkbox checked={current.sendEmpty} disabled={disabled || !current.enabled} onChange={(event) => onChange({ ...current, sendEmpty: event.target.checked })} />{t("duty.handoverSendEmpty")}</label>
    </div>
  );
}
