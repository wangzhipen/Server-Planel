// After a sign-in with a recovery code the server leaves, for a few
// minutes, a cookie with how many codes are left (internal/web
// recoveryNoticeCookie). This reads it once, clears it and says so.
import { useEffect, useState } from "react";
import { LifeBuoy } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { RECOVERY_CODES_LOW } from "@/pages/recovery-codes";
import "@/i18n/pages/recovery-codes";

export const RECOVERY_NOTICE_COOKIE = "sp_recovery_left";

/** The count the cookie carries, or null when there is none (or it is garbled). */
export function readRecoveryNotice(cookie: string): number | null {
  for (const part of cookie.split(";")) {
    const [name, value] = part.trim().split("=");
    if (name === RECOVERY_NOTICE_COOKIE && /^\d{1,2}$/.test(value || "")) return Number(value);
  }
  return null;
}

export function RecoveryNotice({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [low, setLow] = useState<number | null>(null);
  useEffect(() => {
    const left = readRecoveryNotice(document.cookie);
    if (left === null) return;
    document.cookie = `${RECOVERY_NOTICE_COOKIE}=; Max-Age=0; Path=/; SameSite=Strict`;
    if (left > RECOVERY_CODES_LOW) toast(t("recoveryCodes.noticeUsed", { count: left }));
    else setLow(left);
  }, [t, toast]);
  if (low === null) return null;
  return (
    <Dialog open onOpenChange={(open) => { if (!open) setLow(null); }}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><LifeBuoy className="h-4 w-4 text-warning" />{t("recoveryCodes.title")}</DialogTitle>
          <DialogDescription>{low > 0 ? `${t("recoveryCodes.noticeUsed", { count: low })} ${t("recoveryCodes.low")}` : t("recoveryCodes.noticeUsedNone")}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={() => setLow(null)}>{t("recoveryCodes.noticeLater")}</Button>
          <Button onClick={() => { setLow(null); onNavigate("/settings/account"); }}>{t("recoveryCodes.noticeGo")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
