// The panel's HTTPS certificate, including ACME.
import { LoadingState } from "@/components/ui/states";
import { useEffect, useState } from "react";
import { Loader2, Lock, ShieldAlert, Trash2, Upload } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useDnsAccounts } from "@/pages/website-ssl-extras";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { Textarea } from "@/components/ui/textarea";
import { text } from "@/pages/system/shared";
import { Info } from "@/pages/system/system-section";
import { Field } from "@/components/ui/field";
import "@/i18n/pages/panel-https";

/* ---------------- Panel HTTPS ---------------- */

export interface PanelCertificate { source: string; subject: string; names: string[]; notAfter: string; fingerprint: string; selfSigned: boolean }

export interface PanelHTTPS {
  url: string; port: number; secure: boolean; needsPinning: boolean; plainAgents: number;
  certificate: PanelCertificate; settings: { redirectBrowsers: boolean; blockAgentHttp: boolean; acmeDomain?: string; acmeAccount?: string }; agents: Record<string, string>;
  acme?: { available: boolean; domain: string; dnsAccount: string; issuing: boolean; lastError: string; lastAttempt?: string };
}

export const httpsApi = {
  get: () => v8Api.call<{ success: boolean; https: PanelHTTPS }>("GET", "/api/v8/settings/https"),
  save: (body: { redirectBrowsers?: boolean; blockAgentHttp?: boolean; force?: boolean }) => v8Api.call<{ success: boolean; https: PanelHTTPS }>("PUT", "/api/v8/settings/https", body),
  setCertificate: (certificate: string, privateKey: string) => v8Api.call<{ success: boolean; https: PanelHTTPS }>("POST", "/api/v8/settings/https/certificate", { certificate, privateKey }),
  clearCertificate: () => v8Api.call<{ success: boolean; https: PanelHTTPS }>("DELETE", "/api/v8/settings/https/certificate"),
  requestACME: (domain: string, dnsAccount: string) => v8Api.call<{ success: boolean; https: PanelHTTPS }>("POST", "/api/v8/settings/https/acme", { domain, dnsAccount }),
  stopACME: () => v8Api.call<{ success: boolean; https: PanelHTTPS }>("DELETE", "/api/v8/settings/https/acme"),
};

export function PanelHTTPSCard() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [state, setState] = useState<PanelHTTPS | null>(null);
  const [unavailable, setUnavailable] = useState("");
  const [busy, setBusy] = useState("");
  const [certificate, setCertificate] = useState("");
  const [privateKey, setPrivateKey] = useState("");
  useEffect(() => { httpsApi.get().then((r) => setState(r.https)).catch((e) => setUnavailable(text(e))); }, []);
  async function act(name: string, action: () => Promise<void>) {
    setBusy(name);
    try { await action(); } catch (e) { toast(t("panelHttps.operationFailed"), text(e)); } finally { setBusy(""); }
  }
  const sourceLabel = (source: string) => source === "custom" && state?.settings.acmeDomain ? "Let's Encrypt" : source === "custom" ? t("panelHttps.customCertificate") : source === "installation" ? t("panelHttps.installationCertificate") : t("panelHttps.generatedByThePanel");
  const agents = state ? Object.values(state.agents || {}) : [];
  const secureAgents = agents.filter((value) => value === "https").length;
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Lock className="h-4 w-4" />{t("panelHttps.panelAccessAndHttps")}</CardTitle>
        <CardDescription>{t("panelHttps.thePanelAlsoServes")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {unavailable && <p className="text-sm text-muted-foreground">{unavailable}</p>}
        {!state && !unavailable && <LoadingState className="py-4" />}
        {state && <>
          {!state.secure && <div className="flex flex-wrap items-center gap-3 rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-sm">
            <ShieldAlert className="h-4 w-4 text-amber-600" />
            <span>{t("panelHttps.youAreOnPlain")}</span>
            <a className="font-medium text-primary underline" href={state.url + window.location.pathname}>{t("panelHttps.openOverHttps")}</a>
          </div>}
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <Info label={t("panelHttps.httpsAddress")} value={state.url} mono />
            <Info label={t("panelHttps.certificateSource")} value={sourceLabel(state.certificate.source) + (state.certificate.selfSigned ? t("panelHttps.selfSigned") : "")} />
            <Info label={t("panelHttps.certificateExpires")} value={formatTimestamp(state.certificate.notAfter)} />
            <Info label={t("panelHttps.namesInTheCertificate")} value={(state.certificate.names || []).join(", ")} mono />
            <Info label={t("panelHttps.fingerprintSha256")} value={state.certificate.fingerprint} mono />
            <Info label={t("panelHttps.agentTransportLast10")} value={t("panelHttps.httpsPlainHttp", { s: secureAgents, p: state.plainAgents })} />
          </div>
          {state.certificate.selfSigned && <p className="text-xs text-muted-foreground">{t("panelHttps.browsersWarnAboutA")}</p>}
          <div className="space-y-2">
            <label className="flex items-center gap-2 text-sm"><Checkbox checked={state.settings.redirectBrowsers} disabled={busy !== ""} onChange={(e) => {
              const redirect = e.target.checked;
              void act("redirect", async () => setState((await httpsApi.save({ redirectBrowsers: redirect })).https));
            }} />{t("panelHttps.redirectBrowsersFromHttp")}</label>
            <label className="flex items-center gap-2 text-sm"><Checkbox checked={state.settings.blockAgentHttp} disabled={busy !== ""} onChange={(e) => {
              const block = e.target.checked;
              void act("block", async () => {
                if (block && state.plainAgents > 0) {
                  if (!(await confirm(t("panelHttps.agentsStillUsePlain", { n: state.plainAgents }), { destructive: true }))) return;
                  setState((await httpsApi.save({ blockAgentHttp: true, force: true })).https);
                  return;
                }
                setState((await httpsApi.save({ blockAgentHttp: block })).https);
              });
            }} />{t("panelHttps.refusePlainHttpAgent")}</label>
          </div>
          <PanelACME state={state} busy={busy} act={act} setState={setState} />
          <details className="rounded-lg border p-3">
            <summary className="cursor-pointer text-sm font-medium">{t("panelHttps.useYourOwnCertificate")}</summary>
            <div className="mt-3 grid gap-3 md:grid-cols-2">
              <Field label={t("panelHttps.certificatePemWithChain")}><Textarea className="h-32 w-full rounded-md border bg-background p-2 font-mono text-xs" value={certificate} onChange={(e) => setCertificate(e.target.value)} placeholder="-----BEGIN CERTIFICATE-----" /></Field>
              <Field label={t("panelHttps.privateKeyPem")}><Textarea className="h-32 w-full rounded-md border bg-background p-2 font-mono text-xs" value={privateKey} onChange={(e) => setPrivateKey(e.target.value)} placeholder="-----BEGIN PRIVATE KEY-----" autoComplete="off" spellCheck={false} /></Field>
              <div className="flex flex-wrap gap-2 md:col-span-2">
                <Button disabled={busy !== "" || !certificate.trim() || !privateKey.trim()} onClick={() => void act("cert", async () => { setState((await httpsApi.setCertificate(certificate, privateKey)).https); setCertificate(""); setPrivateKey(""); toast(t("panelHttps.certificateInUse")); })}>{busy === "cert" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Upload className="h-4 w-4" />}{t("panelHttps.uploadAndUse")}</Button>
                {state.certificate.source === "custom" && <Button variant="outline" disabled={busy !== ""} onClick={() => void act("clear", async () => {
                  if (!(await confirm(t("panelHttps.removeTheCustomCertificate"), { destructive: true }))) return;
                  setState((await httpsApi.clearCertificate()).https);
                })}><Trash2 className="h-4 w-4" />{t("panelHttps.backToTheDefault")}</Button>}
              </div>
              <p className="text-xs text-muted-foreground md:col-span-2">{t("panelHttps.theCertificateMustCover")}</p>
            </div>
          </details>
        </>}
      </CardContent>
    </Card>
  );
}

/** Let's Encrypt for the panel itself, proved through a DNS account and renewed 30 days before expiry. */
function PanelACME({ state, busy, act, setState }: { state: PanelHTTPS; busy: string; act: (name: string, action: () => Promise<void>) => Promise<void>; setState: (value: PanelHTTPS) => void }) {
  const { t } = useI18n();
  const acme = state.acme;
  const accounts = useDnsAccounts(Boolean(acme?.available));
  const [domain, setDomain] = useState(acme?.domain || "");
  const [account, setAccount] = useState(acme?.dnsAccount || "");
  const issuing = Boolean(acme?.issuing);
  // While a request runs, look again every few seconds.
  useEffect(() => {
    if (!issuing) return undefined;
    const timer = window.setInterval(() => { httpsApi.get().then((r) => setState(r.https)).catch(() => undefined); }, 4000);
    return () => window.clearInterval(timer);
  }, [issuing]);
  if (!acme?.available) return null;
  const list = accounts.data ?? [];
  return (
    <details className="rounded-lg border p-3" open={Boolean(acme.domain) || issuing || Boolean(acme.lastError)}>
      <summary className="cursor-pointer text-sm font-medium">{t("panelHttps.getATrustedCertificate")}</summary>
      <div className="mt-3 space-y-3">
        <p className="text-xs text-muted-foreground">{t("panelHttps.thePanelSDomain")}</p>
        <div className="grid gap-3 md:grid-cols-2">
          <Field label={t("panelHttps.panelDomain")}><Input value={domain} onChange={(e) => setDomain(e.target.value)} placeholder="panel.example.com" className="font-mono" disabled={issuing} /></Field>
          <Field label={t("panelHttps.dnsAccount")}><Select value={account} onChange={(e) => setAccount(e.target.value)} disabled={issuing}>
              <option value="">{list.length ? t("panelHttps.chooseAnAccount") : t("panelHttps.noDnsAccountYet")}</option>
              {list.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
            </Select></Field>
        </div>
        {acme.lastError && !issuing && <p className="rounded-md border border-destructive/40 bg-destructive/10 p-2 text-xs text-destructive">{t("panelHttps.theLastRequestFailed")}{acme.lastError}</p>}
        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={busy !== "" || issuing || !domain.trim() || !account} onClick={() => void act("acme", async () => setState((await httpsApi.requestACME(domain.trim(), account)).https))}>
            {issuing ? <Loader2 className="h-4 w-4 animate-spin" /> : <Lock className="h-4 w-4" />}{issuing ? t("panelHttps.requesting13Minutes") : acme.domain ? t("panelHttps.requestAgain") : t("panelHttps.requestAndUse")}
          </Button>
          {acme.domain && !issuing && <Button variant="outline" disabled={busy !== ""} onClick={() => void act("acme-stop", async () => setState((await httpsApi.stopACME()).https))}>{t("panelHttps.stopRenewing")}</Button>}
          {acme.domain && <span className="text-xs text-muted-foreground">{t("panelHttps.renewing", { d: acme.domain })}</span>}
        </div>
      </div>
    </details>
  );
}
