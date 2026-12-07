import { LoadingState } from "@/components/ui/states";
import { LogOut, ShieldAlert } from "lucide-react";
import { MFACard, PasswordChangeCard, useAccountProfile } from "@/pages/account-settings";
import { useI18n } from "@/i18n";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/restricted-account";

export type Restriction = "" | "password" | "mfa";

/** The page an account sees while it must change its password or enable
 * two-factor authentication; loaded only in that state. */
export default function RestrictedAccount({ restricted, onDone }: { restricted: Restriction; onDone: () => void }) {
  const { t } = useI18n();
  const account = useAccountProfile();
  return (
    <main className="min-h-screen bg-background px-4 py-10">
      <div className="mx-auto max-w-2xl space-y-6">
        <div className="flex items-start justify-between gap-4">
          <div>
            <p className="flex items-center gap-2 text-xl font-semibold"><ShieldAlert className="h-5 w-5 text-amber-500" />{t("restrictedAccount.oneStepBeforeYou")}</p>
            <p className="mt-1 text-sm text-muted-foreground">{account.profile?.username}</p>
          </div>
          <form method="post" action="/logout"><PlainButton className="inline-flex h-9 items-center gap-1 rounded-md border px-3 text-sm hover:bg-muted" type="submit"><LogOut className="h-4 w-4" />{t("restrictedAccount.signOut")}</PlainButton></form>
        </div>
        {account.loading && !account.profile && <LoadingState className="py-4" />}
        {restricted === "password" && <PasswordChangeCard forced policy={account.policy} onChanged={onDone} />}
        {restricted === "mfa" && account.profile && <MFACard forced profile={account.profile} onChanged={() => { account.reload(); onDone(); }} />}
      </div>
    </main>
  );
}
