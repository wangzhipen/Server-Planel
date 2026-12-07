import { useEffect, useState } from "react";
import { Loader2, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-privacy";

export type AIPrivacy = { redact: boolean; maskAddresses: boolean };

export const aiPrivacyApi = {
  get: () => v8Api.call<{ success: boolean; privacy: AIPrivacy }>("GET", "/api/v8/ai/privacy"),
  save: (privacy: AIPrivacy) => v8Api.call<{ success: boolean; privacy: AIPrivacy }>("PUT", "/api/v8/ai/privacy", privacy),
};

/** What leaves the panel for the model, and what is masked first
 * (delivery plan 2.6). */
export function AIPrivacyCard() {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [value, setValue] = useState<AIPrivacy | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    aiPrivacyApi.get().then((r) => setValue(r.privacy)).catch((error) => toast(t("aiPrivacy.couldNotLoadThe"), errorMessage(error, t)));
  }, [t, toast, tx]);
  async function save(next: AIPrivacy) {
    const previous = value;
    setValue(next);
    setBusy(true);
    try {
      setValue((await aiPrivacyApi.save(next)).privacy);
      toast(t("aiPrivacy.saved"));
    } catch (error) {
      setValue(previous);
      toast(t("aiPrivacy.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4" />{t("aiPrivacy.dataSentToThe")}</CardTitle>
        <CardDescription>{t("aiPrivacy.whileTheAssistantWorks")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {!value ? <Loader2 className="h-4 w-4 animate-spin" /> : <>
          <label className="flex items-start gap-2"><Checkbox className="mt-0.5" checked={value.redact} disabled={busy} onChange={(event) => void save({ ...value, redact: event.target.checked })} /><span>{t("aiPrivacy.hidePasswordsKeysAnd")}<span className="block text-xs text-muted-foreground">{t("aiPrivacy.suchAsPasswordApi")}</span></span></label>
          <label className="flex items-start gap-2"><Checkbox className="mt-0.5" checked={value.maskAddresses} disabled={busy} onChange={(event) => void save({ ...value, maskAddresses: event.target.checked })} /><span>{t("aiPrivacy.alsoHideIpAddresses")}<span className="block text-xs text-muted-foreground">{t("aiPrivacy.eachAddressBecomesA")}</span></span></label>
          {!value.redact && <p className="rounded-md border border-warning/40 bg-warning/10 p-2 text-xs">{t("aiPrivacy.hidingIsOffPasswords")}</p>}
        </>}
      </CardContent>
    </Card>
  );
}
