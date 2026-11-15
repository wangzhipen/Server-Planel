// Settings → My account → Email: the current address, whether it is
// verified, and changing it through a verification link (account plan A2).
import { useState, type FormEvent } from "react";
import { Loader2, Mail } from "lucide-react";
import { accountApi, type AccountProfile } from "@/api/account";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import "@/i18n/pages/account-email";

export function EmailCard({ profile, onChanged }: { profile: AccountProfile; onChanged: () => void }) {
  const { t, language } = useI18n();
  const [email, setEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const canVerify = profile.systemMail !== false;
  // An address set by an administrator, never verified: offer its link.
  const resendCurrent = Boolean(profile.email && !profile.emailVerified && !profile.pendingEmail);

  async function send(address: string) {
    setBusy(true);
    setMessage(null);
    try {
      const result = await accountApi.changeEmail(address, language);
      setMessage({ ok: true, text: t("accountEmail.sent", { email: result.pendingEmail }) });
      setEmail("");
      onChanged();
    } catch (error) {
      setMessage({ ok: false, text: errorMessage(error, t) });
    } finally {
      setBusy(false);
    }
  }

  async function cancel() {
    setBusy(true);
    setMessage(null);
    try {
      await accountApi.cancelEmailChange();
      setMessage({ ok: true, text: t("accountEmail.cancelled") });
      onChanged();
    } catch (error) {
      setMessage({ ok: false, text: errorMessage(error, t) });
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Mail className="h-4 w-4" />{t("accountEmail.title")}</CardTitle>
        <CardDescription>{t("accountEmail.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span className="text-muted-foreground">{t("accountEmail.current")}</span>
          <span className="font-medium">{profile.email || t("accountEmail.none")}</span>
          {profile.email && (profile.emailVerified
            ? <Badge variant="success">{t("accountEmail.verified")}</Badge>
            : <Badge variant="warning">{t("accountEmail.unverified")}</Badge>)}
        </div>
        {profile.email && !profile.emailVerified && <p className="text-sm text-muted-foreground">{t("accountEmail.unverifiedHint")}</p>}
        {profile.pendingEmail && (
          <div className="flex flex-wrap items-center gap-3 rounded-md border bg-muted/40 px-3 py-2 text-sm">
            <span>{t("accountEmail.pending", { email: profile.pendingEmail, time: profile.pendingEmailExpiresAt ? formatTimestamp(profile.pendingEmailExpiresAt) : "" })}</span>
            <Button type="button" size="sm" variant="outline" disabled={busy || !canVerify} onClick={() => void send(profile.pendingEmail || "")}>{t("accountEmail.resend")}</Button>
            <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => void cancel()}>{t("accountEmail.cancel")}</Button>
          </div>
        )}
        {!canVerify && <p className="text-sm text-warning">{t(profile.role === "admin" ? "accountEmail.noMailAdmin" : "accountEmail.noMail")}</p>}
        <form className="flex flex-wrap items-end gap-3 md:max-w-xl" onSubmit={(event: FormEvent) => { event.preventDefault(); void send(email.trim()); }}>
          <Field className="min-w-[240px] flex-1" label={t("accountEmail.newEmail")}>
            <Input type="email" maxLength={254} required value={email} disabled={!canVerify} onChange={(event) => setEmail(event.target.value)} />
          </Field>
          <Button type="submit" disabled={busy || !canVerify || !email.trim()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("accountEmail.send")}</Button>
          {resendCurrent && canVerify && <Button type="button" variant="outline" disabled={busy} onClick={() => void send(profile.email)}>{t("accountEmail.resend")}</Button>}
        </form>
        {message && <p role="status" className={`text-sm ${message.ok ? "text-success" : "text-destructive"}`}>{message.text}</p>}
      </CardContent>
    </Card>
  );
}
