// Two-factor recovery codes (account plan A6): the one-time display of a new
// set, the count and "make new codes" inside the two-factor card, and the
// overview reminder when few are left.
import { useState } from "react";
import { Check, Copy, Download, KeyRound, LifeBuoy } from "lucide-react";
import { accountApi, type AccountProfile } from "@/api/account";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { useConfirm } from "@/components/confirm-dialog";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { save } from "@/lib/chart-export";
import { copyText } from "@/lib/clipboard";
import "@/i18n/pages/recovery-codes";

/** How few codes left make the panel ask for a new set (auth.RecoveryCodesLow). */
export const RECOVERY_CODES_LOW = 3;

/** The text file a set is saved as. */
export function recoveryCodesFile(codes: string[], header: string, note: string): string {
  return [header, "", ...codes, "", note, ""].join("\r\n");
}

/** A fresh set, shown once: copy, download, and a tick before it closes. */
export function RecoveryCodesShow({ codes, username, onDone }: { codes: string[]; username: string; onDone: () => void }) {
  const { t } = useI18n();
  const [saved, setSaved] = useState(false);
  const [copied, setCopied] = useState(false);
  const file = () => recoveryCodesFile(codes, t("recoveryCodes.fileHeader", { user: username }), t("recoveryCodes.fileNote"));
  return (
    <div className="space-y-3 rounded-lg border border-primary/30 bg-primary/5 p-4" role="region" aria-labelledby="recovery-codes-title">
      <h3 id="recovery-codes-title" className="flex items-center gap-2 font-semibold"><KeyRound className="h-4 w-4" />{t("recoveryCodes.showTitle")}</h3>
      <p className="text-sm text-muted-foreground">{t("recoveryCodes.showBody")}</p>
      <ol className="grid grid-cols-2 gap-x-6 gap-y-1.5 rounded-md bg-background p-3 font-mono text-sm sm:max-w-md">
        {codes.map((code) => <li key={code} className="tabular-nums">{code}</li>)}
      </ol>
      <div className="flex flex-wrap gap-2">
        <Button size="sm" variant="outline" onClick={() => { void copyText(file()).then(() => setCopied(true)); }}>{copied ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}{copied ? t("recoveryCodes.copied") : t("recoveryCodes.copy")}</Button>
        <Button size="sm" variant="outline" onClick={() => save(new Blob([file()], { type: "text/plain;charset=utf-8" }), `server-panel-recovery-codes-${username || "account"}.txt`)}><Download className="h-4 w-4" />{t("recoveryCodes.download")}</Button>
      </div>
      <label className="flex items-center gap-2 text-sm">
        <Checkbox checked={saved} onChange={(event) => setSaved(event.target.checked)} />
        {t("recoveryCodes.saved")}
      </label>
      <Button size="sm" disabled={!saved} onClick={onDone}>{t("recoveryCodes.done")}</Button>
    </div>
  );
}

/** Inside the two-factor card once it is on: how many are left, and a new set. */
export function RecoveryCodesSection({ profile, onChanged }: { profile: AccountProfile; onChanged: () => void }) {
  const { t } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const [codes, setCodes] = useState<string[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const left = profile.recoveryCodesLeft;

  async function regenerate() {
    if (!(await confirm(t("recoveryCodes.regenerateConfirmBody"), { title: t("recoveryCodes.regenerateConfirmTitle"), confirmLabel: t("recoveryCodes.regenerateConfirm") }))) return;
    setBusy(true);
    setError("");
    try {
      const result = await accountApi.mfaRecoveryCodes();
      setCodes(result.recoveryCodes);
    } catch (failure) {
      setError(errorMessage(failure, t));
    } finally {
      setBusy(false);
    }
  }

  if (codes) return <RecoveryCodesShow codes={codes} username={profile.username} onDone={() => { setCodes(null); onChanged(); }} />;
  return (
    <div className="space-y-2 border-t pt-4">
      {confirmDialog}
      <p className="flex items-center gap-2 text-sm font-medium"><LifeBuoy className="h-4 w-4" />{t("recoveryCodes.title")}
        {left !== undefined && <span className={left <= RECOVERY_CODES_LOW ? "font-normal text-warning" : "font-normal text-muted-foreground"}>· {left > 0 ? t("recoveryCodes.left", { count: left }) : t("recoveryCodes.none")}</span>}
      </p>
      <p className="text-sm text-muted-foreground">{t("recoveryCodes.description")}</p>
      {left !== undefined && left <= RECOVERY_CODES_LOW && <p className="text-sm text-warning">{t("recoveryCodes.low")}</p>}
      <Button size="sm" variant="outline" disabled={busy} onClick={() => void regenerate()}>{t("recoveryCodes.regenerate")}</Button>
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    </div>
  );
}

const lowDismissKey = "server-panel-recovery-low-dismissed";

/** The overview's note when few codes are left; "Got it" hides it until one more is used. */
export function RecoveryCodesLowNote({ left, onNavigate }: { left: number; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const [hiddenAt, setHiddenAt] = useState(() => { try { return window.localStorage.getItem(lowDismissKey) || ""; } catch { return ""; } });
  if (left > RECOVERY_CODES_LOW || hiddenAt === String(left)) return null;
  return (
    <div role="note" className="flex flex-wrap items-center gap-3 rounded-xl border border-warning/40 bg-warning/10 px-4 py-3 text-sm">
      <LifeBuoy className="h-4 w-4 shrink-0 text-warning" />
      <span className="min-w-0 flex-1">{left > 0 ? t("recoveryCodes.noticeLow", { count: left }) : t("recoveryCodes.noticeUsedNone")}</span>
      <Button size="sm" onClick={() => onNavigate("/settings/account")}>{t("recoveryCodes.noticeGo")}</Button>
      <Button size="sm" variant="ghost" onClick={() => { setHiddenAt(String(left)); try { window.localStorage.setItem(lowDismissKey, String(left)); } catch { /* preference only */ } }}>{t("recoveryCodes.noticeLater")}</Button>
    </div>
  );
}
