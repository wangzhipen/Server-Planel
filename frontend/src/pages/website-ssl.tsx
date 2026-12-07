import { useV8Query } from "@/hooks/use-v8-query";
import { useWorkbenchVisible } from "@/layouts/workbench-context";
import { uiLocale } from "@/lib/formatters";
import { useCallback, useEffect, useRef, useState } from "react";
import { AlertTriangle, CheckCircle2, Copy, FileUp, Globe, Loader2, Lock, LockOpen, RefreshCw, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { CopyCertDialog, DnsAccountsDialog, kindLabel, useDnsAccounts } from "@/pages/website-ssl-extras";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import "@/i18n/pages/website-ssl";

export type SiteCert = {
  id: string;
  hostId: string;
  domain: string;
  names: string[];
  source?: "letsencrypt" | "upload" | "copy";
  state: "issuing" | "active" | "failed";
  step?: string;
  issuer?: string;
  notBefore?: string;
  notAfter?: string;
  forceHttps: boolean;
  hsts: boolean;
  autoRenew: boolean;
  lastError?: string;
  lastAttempt?: string;
  renewedAt?: string;
  warnings?: string[];
  dnsAccount?: string;
  wildcard?: boolean;
  copyOf?: string;
  copiedTo?: string[];
};

type SiteState = { state: "enabled" | "disabled" | "missing"; nginxVersion?: string; nginxMissing?: boolean; names: string[]; port: number; https: boolean; certNotAfter?: string; certIssuer?: string };

type Options = { forceHttps: boolean; hsts: boolean; autoRenew: boolean };

// The server reports the step by its Chinese name.
const STEPS: [string, string][] = [["准备", "Prepare"], ["生成密钥", "Key"], ["验证域名", "Validate"], ["安装证书", "Install"]];
const DNS_STEPS: [string, string][] = [["准备", "Prepare"], ["生成密钥", "Key"], ["验证域名", "Validate"], ["等待 DNS 记录生效", "DNS record"], ["安装证书", "Install"]];

export function daysLeft(value?: string) {
  if (!value) return undefined;
  const at = new Date(value).getTime();
  return Number.isNaN(at) ? undefined : Math.floor((at - Date.now()) / 86_400_000);
}

function dateText(value?: string) {
  if (!value) return "—";
  const at = new Date(value);
  return Number.isNaN(at.getTime()) ? "—" : at.toLocaleDateString(uiLocale());
}

/** Certificates of one host, refreshed on demand and while any is issuing. */
// One empty list for "nothing yet", so callers that sync the list in an
// effect do not see a new array on every render (and loop).
const noCerts: SiteCert[] = [];

export function useSiteCerts(hostId?: string) {
  const visible = useWorkbenchVisible();
  const query = useV8Query(`site-certs:${hostId || "none"}`, async (signal) => {
    if (!hostId) return [] as SiteCert[];
    const response = await v8Api.call<{ success: boolean; certs: SiteCert[] }>("GET", `/api/v8/site-ssl/certs?hostId=${encodeURIComponent(hostId)}`, undefined, { signal });
    if (!response.success) throw new Error("certificate list request failed");
    return response.certs || [];
  }, [hostId], { enabled: Boolean(hostId), passSignal: true, retry: 0 });
  const certs = query.data ?? noCerts;
  const issuing = certs.some((cert) => cert.state === "issuing");
  useEffect(() => {
    if (!issuing || !visible) return;
    const timer = window.setInterval(query.reload, 3000);
    return () => window.clearInterval(timer);
  }, [issuing, visible, query.reload]);
  return { certs, reload: query.reload, error: query.error };
}

/** Compact HTTPS state for the website list. */
export function SiteCertBadge({ cert }: { cert?: SiteCert }) {
  const { t } = useI18n();
  if (!cert) return null;
  if (cert.state === "issuing") return <Badge variant="outline"><Loader2 className="h-3 w-3 animate-spin" />{t("websiteSsl.issuing")}</Badge>;
  if (!cert.notAfter) return <Badge variant="danger">{t("websiteSsl.certificateFailed")}</Badge>;
  const days = daysLeft(cert.notAfter) ?? 0;
  if (days < 0) return <Badge variant="danger"><Lock className="h-3 w-3" />{t("websiteSsl.expired")}</Badge>;
  const warn = days <= 14 || Boolean(cert.lastError);
  return <Badge variant={warn ? "warning" : "success"} title={cert.lastError || undefined}><Lock className="h-3 w-3" />HTTPS · {t("websiteSsl.d", { n: days })}</Badge>;
}

function Toggle({ checked, onChange, label, hint, disabled }: { checked: boolean; onChange: (value: boolean) => void; label: string; hint: string; disabled?: boolean }) {
  return (
    <label className={cn("flex items-start gap-3 rounded-lg border p-3 text-sm", disabled ? "opacity-60" : "cursor-pointer hover:bg-muted/40")}>
      <Checkbox className="mt-0.5" checked={checked} disabled={disabled} onChange={(event) => onChange(event.target.checked)} />
      <span><span className="font-medium">{label}</span><span className="mt-0.5 block text-xs text-muted-foreground">{hint}</span></span>
    </label>
  );
}

async function readFileText(file: File | undefined) {
  if (!file) return "";
  if (file.size > 64 * 1024) throw new Error("file too large");
  return file.text();
}

export function SiteSslDialog({ hostId, domain, open, onOpenChange, onChanged }: { hostId: string; domain: string; open: boolean; onOpenChange: (open: boolean) => void; onChanged?: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [site, setSite] = useState<SiteState | null>(null);
  const [cert, setCert] = useState<SiteCert | null>(null);
  const [loadError, setLoadError] = useState("");
  const [options, setOptions] = useState<Options>({ forceHttps: true, hsts: false, autoRenew: true });
  const [mode, setMode] = useState<"acme" | "upload">("acme");
  const [upload, setUpload] = useState({ cert: "", key: "" });
  const [busy, setBusy] = useState("");
  // "" validates over HTTP on port 80; otherwise the DNS account to use.
  const [validation, setValidation] = useState("");
  const [wildcard, setWildcard] = useState(false);
  const [dnsOpen, setDnsOpen] = useState(false);
  const [copyOpen, setCopyOpen] = useState(false);
  const accounts = useDnsAccounts(open);
  const loaded = useRef(false);

  const inspect = useCallback(async () => {
    setLoadError("");
    try {
      const response = await v8Api.call<{ success: boolean; site: SiteState; cert?: SiteCert }>("POST", "/api/v8/site-ssl/inspect", { hostId, domain });
      setSite(response.site);
      setCert(response.cert || null);
      if (response.cert && !loaded.current) {
        setOptions({ forceHttps: response.cert.forceHttps, hsts: response.cert.hsts, autoRenew: response.cert.autoRenew });
        if (response.cert.source === "upload") setMode("upload");
        setValidation(response.cert.dnsAccount || "");
        setWildcard(Boolean(response.cert.wildcard));
      }
      loaded.current = true;
    } catch (error) {
      setLoadError(errorMessage(error, t));
    }
  }, [hostId, domain, t]);

  useEffect(() => {
    if (!open) return;
    loaded.current = false;
    setSite(null);
    setCert(null);
    setUpload({ cert: "", key: "" });
    void inspect();
  }, [open, inspect]);

  const issuing = cert?.state === "issuing";
  useEffect(() => {
    if (!open || !issuing) return;
    let cancelled = false;
    const controller = new AbortController();
    const timer = window.setInterval(async () => {
      try {
        const response = await v8Api.call<{ success: boolean; certs: SiteCert[] }>("GET", `/api/v8/site-ssl/certs?hostId=${encodeURIComponent(hostId)}`, undefined, { signal: controller.signal });
        if (cancelled) return;
        const next = (response.certs || []).find((item) => item.domain === domain);
        if (!next) return;
        setCert(next);
        if (next.state !== "issuing") {
          if (next.state === "active" && !next.lastError) toast(t("websiteSsl.certificateIssuedHttpsOn"), domain);
          else toast(t("websiteSsl.certificateRequestFailed"), next.lastError || "");
          void inspect();
          onChanged?.();
        }
      } catch {
        // keep polling
      }
    }, 2500);
    return () => {
      cancelled = true;
      controller.abort();
      window.clearInterval(timer);
    };
  }, [open, issuing, hostId, domain, inspect, onChanged, toast, tx]);

  async function act(name: string, run: () => Promise<unknown>, done?: string) {
    setBusy(name);
    try {
      await run();
      if (done) toast(done, domain);
      await inspect();
      onChanged?.();
    } catch (error) {
      toast(t("websiteSsl.actionFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  const request = () => act("request", async () => {
    const response = await v8Api.call<{ cert: SiteCert }>("POST", "/api/v8/site-ssl/request", { hostId, domain, ...options, dnsAccount: validation, wildcard: Boolean(validation) && wildcard });
    setCert(response.cert);
  });
  const renew = () => cert && act("request", async () => {
    const response = await v8Api.call<{ cert: SiteCert }>("POST", "/api/v8/site-ssl/renew", { id: cert.id });
    setCert(response.cert);
  });
  const sendUpload = () => act("upload", () => v8Api.call("POST", "/api/v8/site-ssl/upload", { hostId, domain, cert: upload.cert, key: upload.key, forceHttps: options.forceHttps, hsts: options.hsts }).then(() => setUpload({ cert: "", key: "" })), t("websiteSsl.certificateInstalledHttpsOn"));
  const saveOptions = (next: Options) => {
    setOptions(next);
    if (cert?.notAfter && !issuing) void act("options", () => v8Api.call("POST", "/api/v8/site-ssl/options", { id: cert.id, ...next }), t("websiteSsl.settingsApplied"));
  };
  const remove = async () => {
    if (!cert) return;
    if (!await confirm(t("websiteSsl.theSiteWillOnly"), { title: t("websiteSsl.turnOffHttps"), confirmLabel: t("websiteSsl.turnOff"), destructive: true })) return;
    await act("remove", () => v8Api.call("POST", "/api/v8/site-ssl/remove", { id: cert.id }), t("websiteSsl.httpsTurnedOff"));
    setCert(null);
  };

  const days = daysLeft(cert?.notAfter);
  const blocked = !site ? "" : site.nginxMissing ? t("websiteSsl.nginxIsNotInstalled") : site.state !== "enabled" ? t("websiteSsl.theSiteIsDisabled") : site.port === 443 ? t("websiteSsl.theSiteListensOn") : "";
  const acmeBlocked = blocked || (site && site.port !== 80 && !validation ? t("websiteSsl.letSEncryptValidates", { port: site.port }) : "");
  const steps = cert?.dnsAccount ? DNS_STEPS : STEPS;
  const stepIndex = cert?.step ? steps.findIndex(([zh]) => zh === cert.step) : -1;
  // A renewal keeps its validation; changing it means a new request.
  const validationChanged = Boolean(cert?.source === "letsencrypt" && ((cert.dnsAccount || "") !== validation || Boolean(cert.wildcard) !== (Boolean(validation) && wildcard)));

  return (
    <Dialog open={open} onOpenChange={(value) => !busy && onOpenChange(value)}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><ShieldCheck className="h-5 w-5" />{t("websiteSsl.httpsCertificate")} · {domain}</DialogTitle>
          <DialogDescription>{t("websiteSsl.getAFreeLet")}</DialogDescription>
        </DialogHeader>
        {loadError ? <p className="rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm text-destructive">{loadError}</p> : !site ? <div className="flex items-center gap-2 py-8 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("websiteSsl.readingTheSiteAnd")}</div> : (
          <div className="space-y-4">
            {issuing ? (
              <div className="rounded-xl border bg-muted/30 p-4">
                <p className="flex items-center gap-2 text-sm font-medium"><Loader2 className="h-4 w-4 animate-spin" />{t("websiteSsl.requestingTheCertificateUsually")}</p>
                <ol className={cn("mt-3 grid grid-cols-2 gap-2 text-xs", steps.length > 4 ? "sm:grid-cols-5" : "sm:grid-cols-4")}>
                  {steps.map(([step, stepEn], index) => <li key={step} className={cn("rounded-md border px-2 py-1.5 text-center", index < stepIndex ? "border-success/40 bg-success/10 text-success" : index === stepIndex ? "border-primary bg-primary/10 font-medium" : "text-muted-foreground")}>{tx(step, stepEn)}</li>)}
                </ol>
              </div>
            ) : cert?.notAfter ? (
              <div className={cn("rounded-xl border p-4", (days ?? 0) < 0 ? "border-destructive/40 bg-destructive/5" : (days ?? 0) <= 14 ? "border-warning/40 bg-warning/10" : "border-success/40 bg-success/5")}>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p className="flex items-center gap-2 font-medium"><CheckCircle2 className="h-4 w-4 text-success" />{site.https ? t("websiteSsl.httpsIsOn") : t("websiteSsl.certificateRecordedButThe")}</p>
                  <Badge variant="secondary">{cert.source === "upload" ? t("websiteSsl.uploaded") : cert.source === "copy" ? t("websiteSsl.copied") : cert.wildcard ? t("websiteSsl.letSEncryptWildcard") : "Let's Encrypt"}</Badge>
                </div>
                <dl className="mt-3 grid gap-x-6 gap-y-1.5 text-sm sm:grid-cols-2">
                  <div className="flex gap-2"><dt className="text-muted-foreground">{t("websiteSsl.expires")}</dt><dd className="num">{dateText(cert.notAfter)}（{(days ?? 0) < 0 ? t("websiteSsl.expired2") : t("websiteSsl.daysLeft", { n: days ?? 0 })}）</dd></div>
                  <div className="flex gap-2"><dt className="text-muted-foreground">{t("websiteSsl.issuer")}</dt><dd>{cert.issuer || "—"}</dd></div>
                  <div className="flex gap-2 sm:col-span-2"><dt className="shrink-0 text-muted-foreground">{t("websiteSsl.names")}</dt><dd className="break-all font-mono text-xs leading-5">{cert.names.join(", ")}</dd></div>
                  {cert.source === "copy" && <div className="flex gap-2 sm:col-span-2"><dt className="text-muted-foreground">{t("websiteSsl.source")}</dt><dd>{t("websiteSsl.copyOfUpdatedWhen", { id: cert.copyOf || "" })}</dd></div>}
                  {(cert.copiedTo?.length ?? 0) > 0 && <div className="flex gap-2 sm:col-span-2"><dt className="text-muted-foreground">{t("websiteSsl.copies")}</dt><dd className="break-all font-mono text-xs leading-5">{cert.copiedTo?.join(", ")}</dd></div>}
                  {cert.source === "letsencrypt" && <div className="flex gap-2 sm:col-span-2"><dt className="text-muted-foreground">{t("websiteSsl.renewal")}</dt><dd>{cert.autoRenew ? t("websiteSsl.renews30DaysBefore") : t("websiteSsl.automaticRenewalIsOff")}</dd></div>}
                </dl>
              </div>
            ) : (
              <div className="flex items-center gap-2 rounded-xl border border-dashed p-4 text-sm text-muted-foreground"><LockOpen className="h-4 w-4" />{t("websiteSsl.httpsIsNotEnabled")}</div>
            )}
            {!issuing && cert?.lastError && <p className="flex gap-2 rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm text-destructive"><AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />{cert.lastError}</p>}
            {!issuing && (cert?.warnings || []).map((warning) => <p key={warning} className="flex gap-2 rounded-lg border border-warning/40 bg-warning/10 p-3 text-sm"><AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />{warning}</p>)}
            {blocked && <p className="rounded-lg border border-warning/40 bg-warning/10 p-3 text-sm">{blocked}</p>}

            <div className="grid gap-2 sm:grid-cols-3">
              <Toggle checked={options.forceHttps} onChange={(value) => saveOptions({ ...options, forceHttps: value })} disabled={Boolean(busy) || issuing} label={t("websiteSsl.forceHttps")} hint={t("websiteSsl.redirectHttpToHttps")} />
              <Toggle checked={options.hsts} onChange={(value) => saveOptions({ ...options, hsts: value })} disabled={Boolean(busy) || issuing} label="HSTS" hint={t("websiteSsl.browsersUseHttpsOnly")} />
              <Toggle checked={options.autoRenew && mode === "acme"} onChange={(value) => saveOptions({ ...options, autoRenew: value })} disabled={Boolean(busy) || issuing || mode === "upload" || cert?.source === "upload"} label={t("websiteSsl.autoRenew")} hint={t("websiteSsl.letSEncryptOnly")} />
            </div>

            <div className="grid grid-cols-2 gap-2">
              {(["acme", "upload"] as const).map((item) => (
                <PlainButton key={item} type="button" onClick={() => setMode(item)} disabled={issuing} className={cn("rounded-xl border p-3 text-left text-sm transition-colors", mode === item ? "border-primary bg-primary/5" : "hover:bg-muted/50")}>
                  <p className="font-medium">{item === "acme" ? t("websiteSsl.freeLetSEncrypt") : t("websiteSsl.uploadACertificate")}</p>
                  <p className="mt-0.5 text-xs text-muted-foreground">{item === "acme" ? t("websiteSsl.n90DaysRenewedAutomatically") : t("websiteSsl.commercialOrOtherSource")}</p>
                </PlainButton>
              ))}
            </div>

            {mode === "acme" ? (
              <div className="space-y-3 rounded-xl border p-4 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-xs text-muted-foreground">{t("websiteSsl.validation")}</span>
                  <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={validation} onChange={(event) => setValidation(event.target.value)} disabled={Boolean(busy) || issuing} aria-label={t("websiteSsl.validation")}>
                    <option value="">{t("websiteSsl.httpSiteOnPort")}</option>
                    {(accounts.data ?? []).map((account) => <option key={account.id} value={account.id}>{t("websiteSsl.dns")}{account.name}（{kindLabel(account.kind)}）</option>)}
                  </Select>
                  {validation && <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={wildcard} onChange={(event) => setWildcard(event.target.checked)} disabled={Boolean(busy) || issuing} />{t("websiteSsl.alsoCover", { d: domain.replace(/^www\./, "") })}</label>}
                  <Button size="sm" variant="ghost" className="h-8 px-2 text-xs" onClick={() => setDnsOpen(true)}><Globe className="h-3.5 w-3.5" />{t("websiteSsl.dnsAccounts")}</Button>
                </div>
                <ul className="list-disc space-y-1 pl-5 text-xs text-muted-foreground">
                  {validation ? <>
                    <li>{t("websiteSsl.validationAddsAnAcme")}</li>
                    <li>{t("websiteSsl.theDomainMustBe")}</li>
                  </> : <>
                    <li>{t("websiteSsl.mustResolveToThis", { names: (site.names.length ? site.names : [domain]).join(listSep()) })}</li>
                    <li>{t("websiteSsl.theCloudSecurityGroup")}</li>
                    <li>{t("websiteSsl.reachabilityIsCheckedFirst")}</li>
                  </>}
                  <li>{t("websiteSsl.requestingMeansYouAccept")}</li>
                </ul>
                {acmeBlocked && <p className="text-xs text-destructive">{acmeBlocked}</p>}
                <div className="flex justify-end">
                  {cert?.source === "letsencrypt" && cert.notAfter && !validationChanged ? (
                    <Button onClick={() => void renew()} disabled={Boolean(busy) || issuing || Boolean(acmeBlocked)}>{busy === "request" ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{t("websiteSsl.renewNow")}</Button>
                  ) : (
                    <Button onClick={() => void request()} disabled={Boolean(busy) || issuing || Boolean(acmeBlocked)}>{busy === "request" || issuing ? <Loader2 className="h-4 w-4 animate-spin" /> : <Lock className="h-4 w-4" />}{cert?.notAfter ? t("websiteSsl.switchToLetS") : t("websiteSsl.requestAndEnableHttps")}</Button>
                  )}
                </div>
              </div>
            ) : (
              <div className="space-y-3 rounded-xl border p-4 text-sm">
                {([["cert", t("websiteSsl.certificateWithChain"), "-----BEGIN CERTIFICATE-----", ".pem,.crt,.cer"], ["key", t("websiteSsl.privateKey"), "-----BEGIN PRIVATE KEY-----", ".key,.pem"]] as const).map(([field, label, placeholder, accept]) => (
                  <label key={field} className="block space-y-1.5">
                    <span className="flex items-center justify-between text-muted-foreground">{label}
                      <span className="inline-flex cursor-pointer items-center gap-1 text-xs text-primary hover:underline"><FileUp className="h-3.5 w-3.5" />{t("websiteSsl.fromFile")}<Input type="file" accept={accept} className="hidden" onChange={async (event) => { try { const text = await readFileText(event.target.files?.[0]); setUpload((current) => ({ ...current, [field]: text })); } catch { toast(t("websiteSsl.cannotReadTheFile"), t("websiteSsl.chooseAPemFile")); } event.target.value = ""; }} /></span>
                    </span>
                    <Textarea value={upload[field]} onChange={(event) => setUpload({ ...upload, [field]: event.target.value })} placeholder={placeholder} spellCheck={false} autoComplete="off" className="h-28 w-full resize-y rounded-lg border bg-background p-2 font-mono text-xs" />
                  </label>
                ))}
                <p className="text-xs text-muted-foreground">{t("websiteSsl.thePairTheDomain")}</p>
                <div className="flex justify-end">
                  <Button onClick={() => void sendUpload()} disabled={Boolean(busy) || issuing || Boolean(blocked) || !upload.cert.includes("BEGIN CERTIFICATE") || !upload.key.includes("PRIVATE KEY")}>{busy === "upload" ? <Loader2 className="h-4 w-4 animate-spin" /> : <FileUp className="h-4 w-4" />}{t("websiteSsl.install")}</Button>
                </div>
              </div>
            )}

            {cert && !issuing && (
              <div className="flex items-center justify-between border-t pt-3">
                <div className="flex gap-1">
                  <Button variant="ghost" size="sm" onClick={() => void inspect()} disabled={Boolean(busy)}><RefreshCw className="h-4 w-4" />{t("websiteSsl.reCheck")}</Button>
                  {cert.notAfter && cert.source !== "copy" && <Button variant="ghost" size="sm" onClick={() => setCopyOpen(true)} disabled={Boolean(busy)}><Copy className="h-4 w-4" />{t("websiteSsl.deployToOtherSites")}</Button>}
                </div>
                <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive" onClick={() => void remove()} disabled={Boolean(busy)}>{busy === "remove" && <Loader2 className="h-4 w-4 animate-spin" />}{t("websiteSsl.turnOffHttps")}</Button>
              </div>
            )}
          </div>
        )}
        {confirmDialog}
        <DnsAccountsDialog open={dnsOpen} onOpenChange={setDnsOpen} onChanged={() => accounts.reload()} />
        {copyOpen && cert && <CopyCertDialog cert={cert} open onOpenChange={setCopyOpen} onDone={() => void inspect()} />}
      </DialogContent>
    </Dialog>
  );
}
