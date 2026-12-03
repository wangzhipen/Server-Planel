import { useEffect, useState, type ReactNode } from "react";
import { CheckCircle2, KeyRound, Loader2, Plus, Trash2 } from "lucide-react";
import { ssoApi, type SSOConfig, type SSOGroupRole, type SSOTestResult } from "@/api/sso";
import type { Role } from "@/api/account";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { LoadingState } from "@/components/ui/states";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import "@/i18n/pages/sso-settings";

const roles: Role[] = ["admin", "member", "user", "readonly", "auditor"];

function messageOf(err: unknown) {
  return String((err as { message?: string })?.message || err);
}

function Toggle({ checked, onChange, children }: { checked: boolean; onChange: (value: boolean) => void; children: ReactNode }) {
  return <label className="flex items-center gap-2 text-sm"><Checkbox checked={checked} onChange={(e) => onChange(e.target.checked)} />{children}</label>;
}

function TestOutcome({ result }: { result: SSOTestResult | null }) {
  const { t } = useI18n();
  if (!result) return null;
  return (
    <div role="status" className={`rounded-md border p-3 text-sm ${result.ok ? "border-emerald-500/40" : "border-destructive/40 text-destructive"}`}>
      <p className="font-medium">{result.ok ? t("ssoSettings.testOk") : t("ssoSettings.testFailed")}</p>
      <p className="break-all text-muted-foreground">{result.message}</p>
      {result.username && <p>{t("ssoSettings.username")}: <code>{result.username}</code>{result.name ? ` · ${result.name}` : ""}{result.email ? ` · ${result.email}` : ""}</p>}
      {result.ok && result.username && <p>{t("ssoSettings.role")}: <b>{result.role || t("ssoSettings.roleNone")}</b></p>}
      {result.groups && result.groups.length > 0 && <p className="break-all text-xs text-muted-foreground">{t("ssoSettings.groups")}: {result.groups.slice(0, 20).join("; ")}{result.groups.length > 20 ? " …" : ""}</p>}
    </div>
  );
}

/** Settings → Security → single sign-on: OIDC, LDAP and the account mapping. */
export function SSOSettingsSection() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [config, setConfig] = useState<SSOConfig | null>(null);
  const [supported, setSupported] = useState(true);
  const [callbackUrl, setCallbackUrl] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [testing, setTesting] = useState<"" | "oidc" | "ldap">("");
  const [oidcResult, setOidcResult] = useState<SSOTestResult | null>(null);
  const [ldapResult, setLdapResult] = useState<SSOTestResult | null>(null);
  const [testUser, setTestUser] = useState("");
  const [testPassword, setTestPassword] = useState("");

  useEffect(() => {
    ssoApi.get().then((value) => {
      setConfig(value.config);
      setSupported(value.supported);
      setCallbackUrl(value.callbackUrl);
    }, (err) => setError(messageOf(err)));
  }, []);

  if (!config) return error ? <p className="text-sm text-destructive">{error}</p> : <LoadingState />;
  const oidc = config.oidc, ldap = config.ldap, mapping = config.mapping;
  const setOIDC = (patch: Partial<SSOConfig["oidc"]>) => setConfig((c) => (c ? { ...c, oidc: { ...c.oidc, ...patch } } : c));
  const setLDAP = (patch: Partial<SSOConfig["ldap"]>) => setConfig((c) => (c ? { ...c, ldap: { ...c.ldap, ...patch } } : c));
  const setMapping = (patch: Partial<SSOConfig["mapping"]>) => setConfig((c) => (c ? { ...c, mapping: { ...c.mapping, ...patch } } : c));
  const setRule = (index: number, patch: Partial<SSOGroupRole>) => setMapping({ groupRoles: mapping.groupRoles.map((rule, i) => (i === index ? { ...rule, ...patch } : rule)) });

  async function save() {
    if (!config) return;
    setBusy(true);
    try {
      const result = await ssoApi.save(config);
      setConfig(result.config);
      toast(t("ssoSettings.saved"));
    } catch (err) {
      toast(t("ssoSettings.saveFailed"), messageOf(err));
    } finally {
      setBusy(false);
    }
  }

  async function test(kind: "oidc" | "ldap") {
    if (!config) return;
    setTesting(kind);
    (kind === "oidc" ? setOidcResult : setLdapResult)(null);
    try {
      const response = await ssoApi.test(kind, config, kind === "ldap" ? testUser : "", kind === "ldap" ? testPassword : "");
      (kind === "oidc" ? setOidcResult : setLdapResult)(response.result);
    } catch (err) {
      (kind === "oidc" ? setOidcResult : setLdapResult)({ ok: false, message: messageOf(err) });
    } finally {
      setTesting("");
    }
  }

  return (
    <div className="space-y-6">
      {!supported && <p className="rounded-md border border-destructive/40 p-3 text-sm text-destructive">{t("ssoSettings.unsupported")}</p>}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><KeyRound className="h-4 w-4" />{t("ssoSettings.oidcTitle")}</CardTitle>
          <CardDescription>{t("ssoSettings.oidcDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <div className="md:col-span-2"><Toggle checked={oidc.enabled} onChange={(v) => setOIDC({ enabled: v })}>{t("ssoSettings.oidcEnable")}</Toggle></div>
          <Field label={t("ssoSettings.buttonLabel")} hint={t("ssoSettings.buttonLabelHint")}><Input value={oidc.displayName} maxLength={40} onChange={(e) => setOIDC({ displayName: e.target.value })} /></Field>
          <Field label="Issuer URL" hint={t("ssoSettings.issuerHint")}><Input className="font-mono" value={oidc.issuer} onChange={(e) => setOIDC({ issuer: e.target.value.trim() })} placeholder="https://" /></Field>
          <Field label="Client ID"><Input className="font-mono" value={oidc.clientId} onChange={(e) => setOIDC({ clientId: e.target.value.trim() })} /></Field>
          <Field label="Client secret" hint={oidc.clientSecretSet ? t("ssoSettings.secretStored") : t("ssoSettings.secretPublic")}>
            <Input type="password" autoComplete="new-password" value={oidc.clientSecret || ""} onChange={(e) => setOIDC({ clientSecret: e.target.value, clearClientSecret: false })} placeholder={oidc.clientSecretSet ? "••••••••" : ""} />
          </Field>
          {oidc.clientSecretSet && <div className="md:col-span-2"><Toggle checked={Boolean(oidc.clearClientSecret)} onChange={(v) => setOIDC({ clearClientSecret: v, clientSecret: "" })}>{t("ssoSettings.secretClear")}</Toggle></div>}
          <Field label={t("ssoSettings.callbackLabel")} hint={t("ssoSettings.callbackHint")} className="md:col-span-2">
            <Input className="font-mono" readOnly value={callbackUrl} onFocus={(e) => e.target.select()} />
          </Field>
          <Field label="Scopes"><Input className="font-mono" value={oidc.scopes.join(" ")} onChange={(e) => setOIDC({ scopes: e.target.value.split(/\s+/).filter(Boolean) })} /></Field>
          <Field label={t("ssoSettings.usernameClaim")} hint="preferred_username"><Input className="font-mono" value={oidc.usernameClaim} onChange={(e) => setOIDC({ usernameClaim: e.target.value.trim() })} /></Field>
          <Field label={t("ssoSettings.groupsClaim")} hint={t("ssoSettings.groupsClaimHint")}><Input className="font-mono" value={oidc.groupsClaim} onChange={(e) => setOIDC({ groupsClaim: e.target.value.trim() })} /></Field>
          <Field label={t("ssoSettings.emailNameClaims")}><div className="flex gap-2"><Input className="font-mono" value={oidc.emailClaim} onChange={(e) => setOIDC({ emailClaim: e.target.value.trim() })} /><Input className="font-mono" value={oidc.nameClaim} onChange={(e) => setOIDC({ nameClaim: e.target.value.trim() })} /></div></Field>
          <div className="space-y-2 md:col-span-2">
            <Button variant="outline" onClick={() => void test("oidc")} disabled={testing !== "" || !oidc.issuer}>{testing === "oidc" && <Loader2 className="h-4 w-4 animate-spin" />}{t("ssoSettings.testIssuer")}</Button>
            <TestOutcome result={oidcResult} />
          </div>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("ssoSettings.ldapTitle")}</CardTitle>
          <CardDescription>{t("ssoSettings.ldapDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <div className="md:col-span-2"><Toggle checked={ldap.enabled} onChange={(v) => setLDAP({ enabled: v })}>{t("ssoSettings.ldapEnable")}</Toggle></div>
          <Field label={t("ssoSettings.serverUrl")} hint="ldaps://ldap.example.com:636"><Input className="font-mono" value={ldap.url} onChange={(e) => setLDAP({ url: e.target.value.trim() })} placeholder="ldaps://" /></Field>
          <div className="flex items-end pb-2"><Toggle checked={ldap.startTls} onChange={(v) => setLDAP({ startTls: v })}>{t("ssoSettings.startTls")}</Toggle></div>
          <Field label="Bind DN" hint={t("ssoSettings.bindDnHint")}><Input className="font-mono" value={ldap.bindDn} onChange={(e) => setLDAP({ bindDn: e.target.value })} placeholder="cn=panel,ou=services,dc=example,dc=com" /></Field>
          <Field label={t("ssoSettings.bindPassword")} hint={ldap.bindPasswordSet ? t("ssoSettings.secretStored") : ""}>
            <Input type="password" autoComplete="new-password" value={ldap.bindPassword || ""} onChange={(e) => setLDAP({ bindPassword: e.target.value, clearBindPassword: false })} placeholder={ldap.bindPasswordSet ? "••••••••" : ""} />
          </Field>
          <Field label="Base DN"><Input className="font-mono" value={ldap.baseDn} onChange={(e) => setLDAP({ baseDn: e.target.value })} placeholder="ou=people,dc=example,dc=com" /></Field>
          <Field label={t("ssoSettings.userFilter")} hint={t("ssoSettings.userFilterHint")}><Input className="font-mono" value={ldap.userFilter} onChange={(e) => setLDAP({ userFilter: e.target.value })} /></Field>
          <Field label={t("ssoSettings.attributes")}><div className="flex gap-2"><Input className="font-mono" value={ldap.usernameAttribute} onChange={(e) => setLDAP({ usernameAttribute: e.target.value.trim() })} /><Input className="font-mono" value={ldap.emailAttribute} onChange={(e) => setLDAP({ emailAttribute: e.target.value.trim() })} /><Input className="font-mono" value={ldap.nameAttribute} onChange={(e) => setLDAP({ nameAttribute: e.target.value.trim() })} /></div></Field>
          <Field label={t("ssoSettings.idAttribute")} hint={t("ssoSettings.idAttributeHint")}><Input className="font-mono" value={ldap.idAttribute} onChange={(e) => setLDAP({ idAttribute: e.target.value.trim() })} /></Field>
          <Field label={t("ssoSettings.groupAttribute")} hint={t("ssoSettings.groupAttributeHint")}><Input className="font-mono" value={ldap.groupAttribute} onChange={(e) => setLDAP({ groupAttribute: e.target.value.trim() })} /></Field>
          <Field label={t("ssoSettings.groupFilter")} hint={t("ssoSettings.groupFilterHint")}><Input className="font-mono" value={ldap.groupFilter} onChange={(e) => setLDAP({ groupFilter: e.target.value })} /></Field>
          <Field label={t("ssoSettings.groupBaseDn")}><Input className="font-mono" value={ldap.groupBaseDn} onChange={(e) => setLDAP({ groupBaseDn: e.target.value })} /></Field>
          <Field label={t("ssoSettings.caCert")} className="md:col-span-2"><Textarea className="min-h-20 w-full rounded-md border bg-background p-2 font-mono text-xs" value={ldap.caCert} onChange={(e) => setLDAP({ caCert: e.target.value })} placeholder="-----BEGIN CERTIFICATE-----" /></Field>
          <div className="grid gap-2 md:col-span-2 md:grid-cols-3">
            <Input value={testUser} onChange={(e) => setTestUser(e.target.value)} placeholder={t("ssoSettings.testUserPlaceholder")} aria-label={t("ssoSettings.testUser")} autoComplete="off" />
            <Input type="password" value={testPassword} onChange={(e) => setTestPassword(e.target.value)} placeholder={t("ssoSettings.testPassword")} aria-label={t("ssoSettings.testPassword")} autoComplete="new-password" />
            <Button variant="outline" onClick={() => void test("ldap")} disabled={testing !== "" || !ldap.url || !ldap.baseDn}>{testing === "ldap" && <Loader2 className="h-4 w-4 animate-spin" />}{testUser ? t("ssoSettings.testSignIn") : t("ssoSettings.testConnection")}</Button>
          </div>
          <div className="md:col-span-2"><TestOutcome result={ldapResult} /></div>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("ssoSettings.mappingTitle")}</CardTitle>
          <CardDescription>{t("ssoSettings.mappingDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="grid gap-2 md:grid-cols-2">
            <Toggle checked={mapping.autoCreate} onChange={(v) => setMapping({ autoCreate: v })}>{t("ssoSettings.autoCreate")}</Toggle>
            <Toggle checked={mapping.syncRole} onChange={(v) => setMapping({ syncRole: v })}>{t("ssoSettings.syncRole")}</Toggle>
            <Toggle checked={mapping.linkExisting} onChange={(v) => setMapping({ linkExisting: v })}>{t("ssoSettings.linkExisting")}</Toggle>
          </div>
          <Field label={t("ssoSettings.defaultRole")}>
            <Select value={mapping.defaultRole} onChange={(e) => setMapping({ defaultRole: e.target.value as SSOConfig["mapping"]["defaultRole"] })}>
              <option value="">{t("ssoSettings.refuse")}</option>
              {roles.filter((role) => role !== "admin").map((role) => <option key={role} value={role}>{role}</option>)}
            </Select>
          </Field>
          <div className="space-y-2">
            {mapping.groupRoles.map((rule, index) => (
              <div key={index} className="flex gap-2">
                <Input className="font-mono" value={rule.group} onChange={(e) => setRule(index, { group: e.target.value })} placeholder={t("ssoSettings.groupPlaceholder")} aria-label={t("ssoSettings.group")} />
                <Select className="w-40" value={rule.role} onChange={(e) => setRule(index, { role: e.target.value as Role })} aria-label={t("ssoSettings.roleLabel")}>
                  {roles.map((role) => <option key={role} value={role}>{role}</option>)}
                </Select>
                <Button variant="outline" size="icon" aria-label={t("ssoSettings.removeRule")} onClick={() => setMapping({ groupRoles: mapping.groupRoles.filter((_, i) => i !== index) })}><Trash2 className="h-4 w-4" /></Button>
              </div>
            ))}
            <Button variant="outline" onClick={() => setMapping({ groupRoles: [...mapping.groupRoles, { group: "", role: "member" }] })}><Plus className="h-4 w-4" />{t("ssoSettings.addRule")}</Button>
          </div>
          <p className="text-xs text-muted-foreground">{t("ssoSettings.deprovisionNote")}</p>
        </CardContent>
      </Card>
      <div className="flex justify-end"><Button onClick={() => void save()} disabled={busy || !supported}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{t("ssoSettings.save")}</Button></div>
    </div>
  );
}
