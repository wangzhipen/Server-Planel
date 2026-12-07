import { LoadingState } from "@/components/ui/states";
import { useEffect, useState } from "react";
import { CheckCircle2, Loader2, ShieldCheck } from "lucide-react";
import { securityApi, type SecurityPolicy } from "@/api/account";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { Checkbox } from "@/components/ui/checkbox";
import { Textarea } from "@/components/ui/textarea";
import "@/i18n/pages/security-settings";
import "@/i18n/pages/users-extra";
import { SSOSettingsSection } from "@/pages/sso-settings";
import { FeatureOffCard } from "@/components/feature-off-card";
import { usePanelModules } from "@/lib/panel-modules";
import "@/i18n/pages/pages-security-settings";

const field = "h-10 w-full rounded-md border bg-background px-3 text-sm";

function NumberField({ label, hint, value, min, max, onChange }: { label: string; hint: string; value: number; min: number; max: number; onChange: (value: number) => void }) {
  return (
    <label className="space-y-1 text-sm">
      <span className="text-muted-foreground">{label}</span>
      <Input className={`w-auto ${field}`} type="number" min={min} max={max} value={Number.isFinite(value) ? value : ""} onChange={(event) => onChange(Number(event.target.value))} />
      <span className="block text-xs text-muted-foreground">{hint}</span>
    </label>
  );
}

/** Settings → Security: sign-in and password policy enforced by the server. */
export function SecuritySection() {
  const { t } = useI18n();
  const { toast } = useToast();
  const panelModules = usePanelModules();
  const [policy, setPolicy] = useState<SecurityPolicy | null>(null);
  const [networks, setNetworks] = useState("");
  const [clientAddress, setClientAddress] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    securityApi
      .get()
      .then((result) => {
        setPolicy(result.policy);
        setNetworks((result.policy.allowedNetworks || []).join("\n"));
        setClientAddress(result.clientAddress);
      })
      .catch((err) => setError(String((err as { message?: string })?.message || err)));
  }, []);
  if (!policy) return error ? <p className="text-sm text-destructive">{error}</p> : <LoadingState />;
  const set = <K extends keyof SecurityPolicy>(key: K, value: SecurityPolicy[K]) => setPolicy((current) => (current ? { ...current, [key]: value } : current));
  async function save() {
    if (!policy) return;
    setBusy(true);
    try {
      const allowedNetworks = networks.split(/[\s,，]+/).map((item) => item.trim()).filter(Boolean);
      const result = await securityApi.save({ ...policy, allowedNetworks });
      setPolicy(result.policy);
      setNetworks((result.policy.allowedNetworks || []).join("\n"));
      toast(t("pagesSecuritySettings.securityPolicySavedAnd"));
    } catch (err) {
      toast(t("pagesSecuritySettings.saveFailed"), String((err as { message?: string })?.message || err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4" />{t("pagesSecuritySettings.passwordPolicy")}</CardTitle>
          <CardDescription>{t("pagesSecuritySettings.appliesToNewUsers")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <NumberField label={t("pagesSecuritySettings.minimumLength")} hint={t("pagesSecuritySettings.n8128Characters")} value={policy.passwordMinLength} min={8} max={128} onChange={(v) => set("passwordMinLength", v)} />
          <NumberField label={t("pagesSecuritySettings.passwordLifetimeDays")} hint={t("pagesSecuritySettings.n0NeverAfterExpiry")} value={policy.passwordExpiryDays} min={0} max={3650} onChange={(v) => set("passwordExpiryDays", v)} />
          <label className="flex items-center gap-2 text-sm md:col-span-2"><Checkbox checked={policy.passwordRequireMixed} onChange={(e) => set("passwordRequireMixed", e.target.checked)} />{t("pagesSecuritySettings.requireBothLettersAnd")}</label>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("pagesSecuritySettings.signInProtection")}</CardTitle>
          <CardDescription>{t("pagesSecuritySettings.repeatedFailuresLockThe")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-3">
          <NumberField label={t("pagesSecuritySettings.lockAfterFailures")} hint={t("pagesSecuritySettings.n0NeverLock")} value={policy.maxFailedLogins} min={0} max={100} onChange={(v) => set("maxFailedLogins", v)} />
          <NumberField label={t("pagesSecuritySettings.lockDurationMinutes")} hint="1–1440" value={policy.lockoutMinutes} min={1} max={1440} onChange={(v) => set("lockoutMinutes", v)} />
          <NumberField label={t("pagesSecuritySettings.sessionLifetimeMinutes")} hint={t("pagesSecuritySettings.howLongWithoutActivity")} value={policy.sessionTimeoutMinutes} min={5} max={43200} onChange={(v) => set("sessionTimeoutMinutes", v)} />
          <NumberField label={t("usersExtra.maxSessionsLabel")} hint={t("usersExtra.maxSessionsHint")} value={policy.maxSessionsPerUser || 0} min={0} max={100} onChange={(v) => set("maxSessionsPerUser", v)} />
          <label className="flex items-center gap-2 text-sm md:col-span-3"><Checkbox checked={policy.requireMfaForAdmins} onChange={(e) => set("requireMfaForAdmins", e.target.checked)} />{t("pagesSecuritySettings.administratorsMustUseTwo")}</label>
          <label className="flex items-center gap-2 text-sm md:col-span-3"><Checkbox checked={Boolean(policy.adminEmailResetDisabled)} onChange={(e) => set("adminEmailResetDisabled", e.target.checked)} />{t("securitySettings.adminEmailReset")}</label>
          <label className="flex items-center gap-2 text-sm md:col-span-3"><Checkbox checked={Boolean(policy.passkeySignInDisabled)} onChange={(e) => set("passkeySignInDisabled", e.target.checked)} />{t("securitySettings.passkeySignIn")}</label>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("pagesSecuritySettings.signInAddressAllowlist")}</CardTitle>
          <CardDescription>
            {t("pagesSecuritySettings.oneIpOrCidr")}
            {clientAddress && <> {t("pagesSecuritySettings.yourCurrentAddressIs")} <code className="rounded bg-muted px-1">{clientAddress}</code>{t("pagesSecuritySettings.itMustBeIncluded")}</>}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <Textarea className="min-h-28 w-full rounded-md border bg-background p-3 font-mono text-sm" value={networks} onChange={(e) => setNetworks(e.target.value)} placeholder={"10.0.0.0/8\n203.0.113.7"} aria-label={t("pagesSecuritySettings.allowedAddresses")} />
          <p className="mt-2 text-xs text-muted-foreground">{t("pagesSecuritySettings.addressesOutsideTheList")} <code className="rounded bg-muted px-1">sudo /opt/server-panel/current/server-panel-admin allow-all-addresses</code></p>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("pagesSecuritySettings.secureEntrance")}</CardTitle>
          <CardDescription>{t("pagesSecuritySettings.onceSetTheSign")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-2">
          <Input className="font-mono" value={policy.entrancePath || ""} onChange={(e) => set("entrancePath", e.target.value.trim())} placeholder="/ops-7f3k2" aria-label={t("pagesSecuritySettings.secureEntrancePath")} />
          <p className="text-xs text-muted-foreground">{t("pagesSecuritySettings.startsWithThen6")} <code className="rounded bg-muted px-1">{window.location.origin}{policy.entrancePath || "/…"}</code></p>
        </CardContent>
      </Card>
      <div className="flex justify-end"><Button onClick={() => void save()} disabled={busy}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{t("pagesSecuritySettings.saveSecurityPolicy")}</Button></div>
      {panelModules.ready && (panelModules.modules.sso ? <SSOSettingsSection /> : <FeatureOffCard feature="sso" />)}
    </div>
  );
}
