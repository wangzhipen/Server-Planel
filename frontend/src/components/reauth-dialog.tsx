// The identity check the server asks for before sensitive actions
// (REAUTH_REQUIRED). The generated API client calls
// window.serverPanelReauth and sends the request again when it resolves true.
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { accountApi } from "@/api/account";
import { v8Api } from "@/api/v8";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import "@/i18n/pages/reauth";

declare global {
  interface Window {
    serverPanelReauth?: () => Promise<boolean>;
  }
}

/** reauthRequest shares one pending prompt between concurrent requests. */
export function reauthRequest(open: () => Promise<boolean>) {
  let pending: Promise<boolean> | null = null;
  return () => {
    if (!pending) pending = open().finally(() => { pending = null; });
    return pending;
  };
}

export function ReauthDialog() {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [needCode, setNeedCode] = useState(false);
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const resolver = useRef<((ok: boolean) => void) | null>(null);

  useEffect(() => {
    window.serverPanelReauth = reauthRequest(() => new Promise<boolean>((resolve) => {
      resolver.current = resolve;
      setPassword("");
      setCode("");
      setError("");
      setOpen(true);
      accountApi.profile().then((value) => setNeedCode(Boolean(value.profile.mfaEnabled)), () => setNeedCode(false));
    }));
    return () => {
      delete window.serverPanelReauth;
      resolver.current?.(false);
    };
  }, []);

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
          <Field label={t("reauth.password")} error={error || undefined}>
            <Input type="password" autoComplete="current-password" autoFocus required value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          {needCode && (
            <Field label={t("reauth.code")} hint={t("reauth.codeHint")}>
              <Input className="font-mono" inputMode="numeric" autoComplete="one-time-code" maxLength={7} required value={code} onChange={(e) => setCode(e.target.value)} />
            </Field>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={() => finish(false)}>{t("reauth.cancel")}</Button>
            <Button type="submit" disabled={busy || !password}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("reauth.confirm")}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
