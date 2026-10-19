import { Suspense, lazy, useEffect, useState, type ReactNode } from "react";
import { Loader2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { Restriction } from "@/components/restricted-account";

const RestrictedAccount = lazy(() => import("@/components/restricted-account"));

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
  if (state.restricted) return <Suspense fallback={<div className="flex min-h-screen items-center justify-center"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div>}><RestrictedAccount restricted={state.restricted} onDone={check} /></Suspense>;
  return <>{children}</>;
}
