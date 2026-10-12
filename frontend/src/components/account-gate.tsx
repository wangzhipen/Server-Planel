import { useEffect, useState, type ReactNode } from "react";
import { Loader2, LogOut, ShieldAlert } from "lucide-react";
import { v8Api } from "@/api/v8";
import { MFACard, PasswordChangeCard, useAccountProfile } from "@/pages/account-settings";
import { useI18n } from "@/i18n";

type Restriction = "" | "password" | "mfa";

/** Holds the workspace back while the account must change its password or
 * enable two-factor authentication; the gateway refuses everything else in
 * that state, so the normal UI would only show errors. */
export function AccountGate({ children }: { children: ReactNode }) {
  const [state, setState] = useState<{ checked: boolean; restricted: Restriction }>({ checked: false, restricted: "" });
  const check = () => {
    v8Api
      .getCurrentSession()
      .then((response) => {
        const restricted = String((response as { user?: { restricted?: string } })?.user?.restricted || "") as Restriction;
        setState({ checked: true, restricted });
      })
      .catch(() => setState({ checked: true, restricted: "" }));
  };
  useEffect(check, []);
  if (!state.checked) {
    return <div className="flex min-h-screen items-center justify-center"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div>;
  }
  if (state.restricted) return <RestrictedAccount restricted={state.restricted} onDone={check} />;
  return <>{children}</>;
}

function RestrictedAccount({ restricted, onDone }: { restricted: Restriction; onDone: () => void }) {
  const { tx } = useI18n();
  const account = useAccountProfile();
  return (
    <main className="min-h-screen bg-background px-4 py-10">
      <div className="mx-auto max-w-2xl space-y-6">
        <div className="flex items-start justify-between gap-4">
          <div>
            <p className="flex items-center gap-2 text-xl font-semibold"><ShieldAlert className="h-5 w-5 text-amber-500" />{tx("继续之前需要完成一步", "One step before you continue")}</p>
            <p className="mt-1 text-sm text-muted-foreground">{account.profile?.username}</p>
          </div>
          <form method="post" action="/logout"><button className="inline-flex h-9 items-center gap-1 rounded-md border px-3 text-sm hover:bg-muted" type="submit"><LogOut className="h-4 w-4" />{tx("退出登录", "Sign out")}</button></form>
        </div>
        {account.loading && !account.profile && <Loader2 className="mx-auto h-5 w-5 animate-spin" />}
        {restricted === "password" && <PasswordChangeCard forced policy={account.policy} onChanged={onDone} />}
        {restricted === "mfa" && account.profile && <MFACard forced profile={account.profile} onChanged={() => { account.reload(); onDone(); }} />}
      </div>
    </main>
  );
}
