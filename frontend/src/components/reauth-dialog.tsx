// The identity check the server asks for before sensitive actions
// (REAUTH_REQUIRED). Loaded on the first prompt by components/reauth-host,
// which hands its opener to the API client.
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { accountApi } from "@/api/account";
import { ssoReauthURL } from "@/api/sso";
import { v8Api } from "@/api/v8";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import type { ReauthOpener } from "@/components/reauth-host";
import "@/i18n/pages/reauth";

export function ReauthDialog({ onReady }: { onReady: (open: ReauthOpener | null) => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [needCode, setNeedCode] = useState(false);
  // "oidc": no panel password (the code alone, or a new sign-in at the
  // provider); "ldap": the directory password.
  const [source, setSource] = useState<string>("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const resolver = useRef<((ok: boolean) => void) | null>(null);

  useEffect(() => {
    onReady(() => new Promise<boolean>((resolve) => {
      resolver.current = resolve;
      setPassword("");
      setCode("");
      setError("");
      setOpen(true);
      setSource("");
      accountApi.profile().then((value) => {
        setNeedCode(Boolean(value.profile.mfaEnabled));
        setSource(value.profile.authSource || "");
      }, () => setNeedCode(false));
    }));
    return () => {
      onReady(null);
      resolver.current?.(false);
    };
  }, [onReady]);

  const finish = (ok: boolean) => {
    setOpen(false);
    resolver.current?.(ok);
    resolver.current = null;
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await v8Api.call("POST", "/api/v8/account/reauth", { password, code: code.replace(/\s/g, "") });
      finish(true);
    } catch (failure) {
      if ((failure as { status?: number })?.status === 409) {
        // SSO_REAUTH: an SSO account without panel two-factor.
        setSource("oidc");
        setNeedCode(false);
      }
      setError(errorMessage(failure, t));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(value) => { if (!value && !busy) finish(false); }}>
      <DialogContent>
        <form onSubmit={submit} className="space-y-4">
          <DialogHeader>
            <DialogTitle>{t("reauth.title")}</DialogTitle>
            <DialogDescription>{t("reauth.description")}</DialogDescription>
          </DialogHeader>
          {source === "oidc" && !needCode && (
            <div className="space-y-2 text-sm">
              <p>{t("reauth.ssoLead")}</p>
              <Button type="button" onClick={() => window.location.assign(ssoReauthURL(window.location.pathname + window.location.search + window.location.hash))}>{t("reauth.ssoButton")}</Button>
            </div>
          )}
          {source !== "oidc" && (
            <Field label={source === "ldap" ? t("reauth.directoryPassword") : t("reauth.password")}>
              <Input type="password" autoComplete="current-password" autoFocus required value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
          )}
          {needCode && (
            <Field label={t("reauth.code")} hint={t("reauth.codeHint")}>
              <Input className="font-mono" autoComplete="one-time-code" autoCapitalize="off" spellCheck={false} maxLength={16} required value={code} onChange={(e) => setCode(e.target.value)} />
            </Field>
          )}
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={() => finish(false)}>{t("reauth.cancel")}</Button>
            <Button type="submit" disabled={busy || (source !== "oidc" && !password) || (source === "oidc" && !needCode) || (needCode && !code.trim())}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("reauth.confirm")}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
