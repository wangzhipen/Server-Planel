import { useEffect, useRef, useState } from "react";
import { ExternalLink, Loader2, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import "@/i18n/pages/desktop-sso";
import { errorMessage } from "@/errors";
import { desktopPost } from "@/lib/desktop";

// Single sign-on in the client (plan C-13). The provider sends the browser
// back to the panel's own address, which the client's window never sees, so
// the sign-in happens in the system browser: the panel hands this window a
// two-digit number, the browser asks the person to pick it, and this window
// then receives its session from the panel.

type Start = { success?: boolean; message?: string; id?: string; url?: string; number?: number; expiresIn?: number };
type Status = { status?: string; message?: string; identified?: boolean; token?: string; username?: string };

export type SsoOutcome = { kind: "approved" } | { kind: "mfa"; token: string; username: string };

/** The provider's name on the panel's login page, without the "使用 … 登录" around it. */
export function ssoProviderName(page: Document) {
  const link = page.querySelector("#sso-signin");
  if (!link) return null;
  const copy = link.cloneNode(true) as Element;
  copy.querySelectorAll("[data-t]").forEach((part) => part.remove());
  return (copy.textContent || "").replace(/\s+/g, " ").trim();
}

/** What a status answer means for the waiting client. */
export function ssoStep(data: Status): "wait" | "identified" | SsoOutcome | { kind: "stop"; reason: "denied" | "expired" | "failed"; message?: string } {
  switch (data.status) {
    case "approved":
      return { kind: "approved" };
    case "mfa":
      return data.token ? { kind: "mfa", token: data.token, username: data.username || "" } : { kind: "stop", reason: "failed" };
    case "denied":
      return { kind: "stop", reason: "denied" };
    case "expired":
    case "invalid":
    case "used":
      return { kind: "stop", reason: "expired" };
    case "failed":
      return { kind: "stop", reason: "failed", message: data.message };
  }
  return data.identified ? "identified" : "wait";
}

export function SsoPane({ name, remember, device, onDone }: { name: string; remember: boolean; device: () => string; onDone: (outcome: SsoOutcome) => void }) {
  const { t } = useI18n();
  const [run, setRun] = useState(0);
  const [number, setNumber] = useState<number | null>(null);
  const [url, setUrl] = useState("");
  const [state, setState] = useState<{ text: string; busy: boolean; stopped: boolean; note?: string }>({ text: "", busy: true, stopped: false });
  const done = useRef(onDone);
  done.current = onDone;
  useEffect(() => {
    let active = true;
    let timer = 0;
    let expiry = 0;
    const numberRef = { current: null as number | null };
    const stop = (text: string, note?: string) => {
      window.clearTimeout(timer);
      window.clearTimeout(expiry);
      setState({ text, busy: false, stopped: true, note });
    };
    const poll = (id: string) => {
      timer = window.setTimeout(async () => {
        if (!active) return;
        try {
          const response = await fetch(`/login/sso/client/status?id=${encodeURIComponent(id)}&remember=${remember ? "1" : "0"}&fp=${encodeURIComponent(device())}`, { cache: "no-store" });
          const step = ssoStep((await response.json().catch(() => ({}))) as Status);
          if (!active) return;
          if (step === "identified") setState({ text: t("desktopSso.identified", { number: String(numberRef.current ?? "") }), busy: true, stopped: false });
          else if (step !== "wait") {
            if (step.kind === "stop") {
              stop(step.reason === "denied" ? t("desktopSso.denied") : step.reason === "expired" ? t("desktopSso.expired") : step.message ? errorMessage(new Error(step.message), t) : t("desktopSso.failed"));
              return;
            }
            if (step.kind === "approved") setState({ text: t("desktopSso.approved"), busy: true, stopped: false });
            done.current(step);
            return;
          }
        } catch { /* Keep waiting through a network blip. */ }
        poll(id);
      }, 2000);
    };
    void (async () => {
      setState({ text: t("desktopSso.starting"), busy: true, stopped: false });
      setNumber(null);
      setUrl("");
      try {
        const response = await fetch("/login/sso/client/start", { method: "POST", cache: "no-store" });
        const data = (await response.json().catch(() => ({}))) as Start;
        if (!active) return;
        if (!response.ok || !data.success || !data.id || !data.url || !/^https?:\/\//.test(data.url)) {
          stop(data.message ? errorMessage(new Error(data.message), t) : t("desktopSso.startFailed"), response.status === 503 ? t("desktopSso.noPublic") : undefined);
          return;
        }
        numberRef.current = data.number ?? null;
        setNumber(data.number ?? null);
        setUrl(data.url);
        desktopPost({ t: "external", url: data.url });
        setState({ text: t("desktopSso.waiting"), busy: true, stopped: false });
        expiry = window.setTimeout(() => stop(t("desktopSso.expired")), (data.expiresIn || 300) * 1000);
        poll(data.id);
      } catch {
        if (active) stop(t("desktopSso.startFailed"));
      }
    })();
    return () => {
      active = false;
      window.clearTimeout(timer);
      window.clearTimeout(expiry);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [run, remember]);
  return (
    <div className="text-center">
      <h1 className="text-base font-semibold">{name ? t("desktopSso.title", { name }) : t("desktopSso.titlePlain")}</h1>
      <p className="mt-1 text-body-sm text-muted-foreground">{t("desktopSso.hint")}</p>
      {number !== null && !state.stopped && (
        <div className="mt-4">
          <p className="text-xs text-muted-foreground">{t("desktopSso.pick")}</p>
          <p className="mt-1 text-4xl font-semibold tabular-nums tracking-widest">{number}</p>
        </div>
      )}
      <p role="status" className={state.stopped ? "dt-form-error mt-4" : "mt-4 text-body-sm text-muted-foreground"}>
        {state.busy && <Loader2 className="mr-1 inline h-3.5 w-3.5 animate-spin" />}{state.text}
      </p>
      {state.note && <p className="mt-2 text-xs text-muted-foreground">{state.note}</p>}
      <div className="mt-4 flex justify-center gap-2">
        {state.stopped
          ? <Button variant="outline" onClick={() => setRun((value) => value + 1)}><RefreshCw className="h-4 w-4" />{t("desktopSso.retry")}</Button>
          : url && <Button variant="outline" onClick={() => desktopPost({ t: "external", url })}><ExternalLink className="h-4 w-4" />{t("desktopSso.reopen")}</Button>}
      </div>
    </div>
  );
}
