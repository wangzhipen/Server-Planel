// Temporary accounts: an expiry after which the panel disables the account
// and ends its sessions (checked every minute and at sign-in).
import "@/i18n/pages/user-expiry";
import { useEffect, useState } from "react";
import { Clock } from "lucide-react";
import { userAdminApi, type ManagedUser } from "@/api/account";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";

/** The value a datetime-local input takes for a moment, in local time. */
export function localInputValue(iso: string) {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${at.getFullYear()}-${pad(at.getMonth() + 1)}-${pad(at.getDate())}T${pad(at.getHours())}:${pad(at.getMinutes())}`;
}

/** RFC 3339 for a datetime-local value, or "" when it isn't in the future. */
export function expiryFromInput(value: string, now = Date.now()) {
  const at = new Date(value);
  if (!value || Number.isNaN(at.getTime()) || at.getTime() <= now) return "";
  return at.toISOString().replace(/\.\d{3}Z$/, "Z");
}

export function ExpiryBadge({ user }: { user: Pick<ManagedUser, "expiresAt"> }) {
  const { t } = useI18n();
  if (!user.expiresAt) return null;
  const expired = new Date(user.expiresAt).getTime() <= Date.now();
  return <Badge variant={expired ? "secondary" : "warning"}><Clock className="mr-1 h-3 w-3" />{expired ? t("userExpiry.expired") : t("userExpiry.until", { t: formatTimestamp(user.expiresAt) })}</Badge>;
}

export function TemporaryAccount({ user, busy, run }: { user: ManagedUser; busy: boolean; run: (action: () => Promise<unknown>, done: string) => Promise<unknown> | void }) {
  const { t } = useI18n();
  const [value, setValue] = useState(user.expiresAt ? localInputValue(user.expiresAt) : "");
  const [problem, setProblem] = useState("");
  useEffect(() => setValue(user.expiresAt ? localInputValue(user.expiresAt) : ""), [user.id, user.expiresAt]);
  if (user.role === "admin") return null;
  const quick = (days: number) => setValue(localInputValue(new Date(Date.now() + days * 86400_000).toISOString()));
  const save = () => {
    const expiresAt = expiryFromInput(value);
    if (!expiresAt) { setProblem(t("userExpiry.pick")); return; }
    setProblem("");
    void run(() => userAdminApi.profile(user.id, { expiresAt }), t("userExpiry.saved"));
  };
  return (
    <div className="space-y-2 rounded-lg border p-4">
      <p className="flex items-center gap-2 font-medium"><Clock className="h-4 w-4" />{t("userExpiry.title")}</p>
      <p className="text-xs text-muted-foreground">{t("userExpiry.hint")}</p>
      <div className="flex flex-wrap items-center gap-2">
        <Input className="w-auto" type="datetime-local" disabled={busy} aria-label={t("userExpiry.label")} value={value} onChange={(event) => setValue(event.target.value)} />
        {[1, 7, 30].map((days) => <Button key={days} type="button" size="sm" variant="ghost" disabled={busy} onClick={() => quick(days)}>{t(`userExpiry.quick${days}`)}</Button>)}
        <Button type="button" variant="outline" disabled={busy || !value} onClick={save}>{user.expiresAt ? t("userExpiry.extend") : t("userExpiry.save")}</Button>
        {user.expiresAt && <Button type="button" variant="ghost" disabled={busy} onClick={() => void run(() => userAdminApi.profile(user.id, { expiresAt: "" }), t("userExpiry.cleared"))}>{t("userExpiry.clear")}</Button>}
      </div>
      {problem && <p role="alert" className="text-xs text-destructive">{problem}</p>}
    </div>
  );
}
