import { useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { Layers, Loader2, Pencil, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { useNativeEvent, useNativeState } from "@/desktop/native";
import { ResizeGrips, WindowControls, dragHandlers } from "@/desktop/window-controls";
import { AuthLayout, PanelIdentityDialog, PanelMark, panelTitle } from "@/desktop/panel-identity";
import { CertificatePrompt } from "@/desktop/panel-address";
import { connectFailure } from "@/desktop/connect-messages";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/connect-view";

/** The bar of a window that has no workspace yet: sign-in and connect. */
export function PlainTitleBar({ title }: { title: string }) {
  return (
    <div className="dt-titlebar" {...dragHandlers()}>
      <ResizeGrips />
      <div className="dt-plain-title"><Layers className="h-4 w-4 text-primary" />{title}</div>
      <div className="flex-1 self-stretch" {...dragHandlers()} />
      <WindowControls />
    </div>
  );
}

/** The panels this client knows, to switch to or remove. */
export function PanelList({ children }: { children?: ReactNode }) {
  const { t } = useI18n();
  const { panels } = useNativeState();
  const [removing, setRemoving] = useState("");
  const [editing, setEditing] = useState("");
  return (
    <ul className="divide-y rounded-lg border">
      <PanelIdentityDialog panel={panels.find((panel) => panel.id === editing) || null} onClose={() => setEditing("")} />
      {panels.map((panel) => (
        <li key={panel.id} className="flex items-center gap-3 px-3 py-2">
          <PanelMark icon={panel.icon} size={28} />
          <div className="min-w-0 flex-1">
            <p className="truncate text-body-sm font-medium">{panelTitle(panel)}{panel.current && <span className="ml-2 rounded bg-accent px-1.5 py-0.5 text-micro font-normal text-accent-foreground">{t("connectView.current")}</span>}</p>
            {panel.name && <p className="truncate text-xs text-muted-foreground">{panel.url}</p>}
          </div>
          {!panel.current && <Button type="button" size="sm" variant="ghost" onClick={() => desktopPost({ t: "switchPanel", id: panel.id })}>{t("connectView.switch")}</Button>}
          <Button type="button" size="icon" variant="ghost" className="h-8 w-8" aria-label={t("connectView.nameAndPicture")} title={t("connectView.nameAndPicture")} onClick={() => setEditing(panel.id)}><Pencil className="h-3.5 w-3.5" /></Button>
          {removing === panel.id
            ? <Button type="button" size="sm" variant="destructive" onClick={() => { desktopPost({ t: "removePanel", id: panel.id }); setRemoving(""); }}>{t("connectView.removeAndSignOut")}</Button>
            : <Button type="button" size="icon" variant="ghost" className="h-8 w-8" aria-label={t("connectView.remove")} title={t("connectView.remove")} onClick={() => setRemoving(panel.id)}><Trash2 className="h-4 w-4" /></Button>}
        </li>
      ))}
      {children}
    </ul>
  );
}

type Result = { ok: boolean; code?: string; url?: string; fingerprint?: string; plain?: string; why?: string };

export function ConnectView() {
  const { t } = useI18n();
  const { panels } = useNativeState();
  const [address, setAddress] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<Result | null>(null);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => { input.current?.focus(); }, []);
  useNativeEvent("connectResult", (event) => {
    setBusy(false);
    setResult(event as unknown as Result);
  });
  const connect = (options: { url?: string; pin?: string; force?: boolean } = {}) => {
    setBusy(true);
    setResult(null);
    desktopPost({ t: "connect", name, ...options, url: options.url || address });
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (address.trim()) connect();
  };
  const message = result && !result.ok
    ? connectFailure(result, t) || (result.code === "invalid" ? t("connectView.thatAddressIsNot")
    : result.code === "unreachable" ? t("connectView.cannotReachCheckThe", { url: result.url || "" })
    : result.code === "notPanel" ? t("connectView.answeredButDoesNot", { url: result.url || "" })
    : "") : "";
  return (
    <div className="dt-shell">
      <PlainTitleBar title="Server Panel" />
      <AuthLayout>
        <form className="dt-card" onSubmit={submit}>
          <h1 className="text-lg font-semibold tracking-tight">{t("connectView.connectToAPanel")}</h1>
          <p className="mt-1 text-body-sm text-muted-foreground">{t("connectView.enterYourServerPanel")}</p>
          {panels.length > 0 && <div className="mt-4 max-h-44 overflow-y-auto"><PanelList /></div>}
          <label className="dt-field mt-5">
            <span>{t("connectView.panelAddress")}</span>
            <Input className="w-auto" ref={input} value={address} spellCheck={false} autoCapitalize="none" placeholder="1.2.3.4:8080" onChange={(event) => { setAddress(event.target.value); setResult(null); }} />
          </label>
          <label className="dt-field mt-3">
            <span>{t("connectView.nameOptional")}</span>
            <Input className="w-auto" value={name} placeholder={t("connectView.forExampleHomeServers")} onChange={(event) => setName(event.target.value)} />
          </label>
          {message && <p role="alert" className="dt-form-error mt-3">{message}</p>}
          {result && !result.ok && result.code === "notPanel" && <PlainButton type="button" className="dt-link mt-2" onClick={() => connect({ force: true })}>{t("connectView.connectAnyway")}</PlainButton>}
          {result?.code === "certificate" && <CertificatePrompt fingerprint={result.fingerprint} url={result.url} onTrust={(pin) => connect({ url: result.url, pin })} />}
          {result?.plain && <PlainButton type="button" className="dt-link mt-2" onClick={() => connect({ url: result.plain })}>{t("connectView.useUnencryptedInstead", { url: result.plain })}</PlainButton>}
          <div className="mt-5 flex justify-end gap-2">
            {panels.length > 0 && <Button type="button" variant="ghost" onClick={() => desktopPost({ t: "cancelConnect" })}>{t("connectView.back")}</Button>}
            <Button type="submit" disabled={busy || !address.trim()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{busy ? t("connectView.connecting") : t("connectView.connect")}</Button>
          </div>
        </form>
      </AuthLayout>
    </div>
  );
}
