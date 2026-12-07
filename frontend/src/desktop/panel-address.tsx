import "@/i18n/pages/desktop-grants";
import "@/i18n/pages/client-update";
import { useEffect, useState } from "react";
import { Loader2, Plus, ShieldAlert, Trash2, TriangleAlert, X } from "lucide-react";
import { getRuntimeManifest } from "@/api/runtime";
import { V8_CONTRACT_HASH } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { useNativeEvent, useNativeState, type NativePanel } from "@/desktop/native";
import { openUpdateDialog } from "@/desktop/update-dialog";
import { comparePanel, formatFingerprint, isPlainHttp, isPrivateAddress } from "@/desktop/panel-connection";
import { Input } from "@/components/ui/input";
import { connectFailure } from "@/desktop/connect-messages";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/panel-address";

/** A certificate this computer doesn't trust, to compare with the server before accepting it. */
export function CertificatePrompt({ fingerprint, url, onTrust }: { fingerprint?: string; url?: string; onTrust: (fingerprint: string) => void }) {
  const { t } = useI18n();
  return (
    <div role="alert" className="mt-3 rounded-lg border border-amber-500/40 bg-amber-500/5 p-3 text-body-sm">
      <p className="flex items-center gap-2 font-medium"><ShieldAlert className="h-4 w-4 text-amber-600" />{t("panelAddress.thisComputerDoesNot")}</p>
      <p className="mt-1 text-xs text-muted-foreground">{t("panelAddress.continueOnlyIfThis")}</p>
      <code className="mt-2 block break-all rounded bg-muted p-2 text-micro">{fingerprint ? formatFingerprint(fingerprint) : t("panelAddress.couldNotReadThe")}</code>
      <FingerprintHint url={url} />
      {fingerprint && <Button type="button" size="sm" variant="outline" className="mt-2" onClick={() => onTrust(fingerprint)}>{t("panelAddress.iCheckedItTrust")}</Button>}
    </div>
  );
}

/** The command reads the certificate the panel is serving, so nobody has to know where its file is. */
export function fingerprintCommand(url?: string) {
  let port = "443";
  try {
    const parsed = new URL(/^[a-z]+:\/\//i.test(url || "") ? String(url) : `https://${url || ""}`);
    port = parsed.port || "443";
  } catch { /* keep 443 */ }
  return `openssl s_client -connect 127.0.0.1:${port} </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256`;
}

function FingerprintHint({ url }: { url?: string }) {
  const { t } = useI18n();
  return <p className="mt-2 text-xs text-muted-foreground">{t("panelAddress.toSeeItOn")}<code className="break-all">{fingerprintCommand(url)}</code></p>;
}

/** The panel presents another certificate than the accepted one: compare, then accept it or stay refused. */
export function CertificateChangeDialog({ panel, open, onClose, onTrusted }: { panel?: NativePanel; open: boolean; onClose: () => void; onTrusted: () => void }) {
  const { t } = useI18n();
  const [seen, setSeen] = useState<{ old: string; fingerprint: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const id = panel?.id;
  useEffect(() => {
    if (!open || !id) return;
    setSeen(null);
    setBusy(false);
    setFailed(false);
    desktopPost({ t: "certLook", id });
  }, [open, id]);
  useNativeEvent("certInfo", (event) => {
    if (event.id === id) setSeen({ old: String(event.old || ""), fingerprint: String(event.fingerprint || "") });
  });
  useNativeEvent("certResult", (event) => {
    if (event.id !== id) return;
    setBusy(false);
    if (event.ok) { onClose(); onTrusted(); } else setFailed(true);
  });
  return (
    <Dialog open={open} onOpenChange={(next) => { if (!next) onClose(); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("panelAddress.checkThePanelS")}</DialogTitle>
          <DialogDescription>{t("panelAddress.ifYouDidnT")}</DialogDescription>
        </DialogHeader>
        {!seen
          ? <div className="grid h-24 place-items-center"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div>
          : <div className="space-y-3 text-body-sm">
              <div><p className="text-xs text-muted-foreground">{t("panelAddress.acceptedBefore")}</p><code className="mt-1 block break-all rounded bg-muted p-2 text-micro">{seen.old ? formatFingerprint(seen.old) : t("panelAddress.aCertificateTheSystem")}</code></div>
              <div><p className="text-xs text-muted-foreground">{t("panelAddress.presentedNow")}</p><code className="mt-1 block break-all rounded bg-muted p-2 text-micro">{seen.fingerprint ? formatFingerprint(seen.fingerprint) : t("panelAddress.couldNotReadThe")}</code></div>
              <FingerprintHint url={panel?.url} />
              {failed && <p role="alert" className="dt-form-error">{t("panelAddress.theCertificateChangedAgain")}</p>}
            </div>}
        <DialogFooter>
          <Button type="button" variant="ghost" onClick={onClose}>{t("panelAddress.cancel")}</Button>
          <Button type="button" disabled={!seen?.fingerprint || busy || failed} onClick={() => { setBusy(true); desktopPost({ t: "certTrust", id, pin: seen?.fingerprint }); }}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("panelAddress.iCheckedItTrust2")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type AddressResult = { ok: boolean; code?: string; url?: string; fingerprint?: string; plain?: string; why?: string };

/** Every address a panel can be reached at; the client moves between them by itself. */
export function PanelAddresses({ panel }: { panel: NativePanel }) {
  const { t } = useI18n();
  const [input, setInput] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<AddressResult | null>(null);
  const addresses = panel.addresses?.length ? panel.addresses : [panel.url];
  useNativeEvent("addressResult", (event) => {
    setBusy(false);
    const answer = event as unknown as AddressResult;
    setResult(answer);
    if (answer.ok) setInput("");
  });
  const add = (options: { url?: string; pin?: string } = {}) => {
    setBusy(true);
    setResult(null);
    desktopPost({ t: "addressAdd", id: panel.id, url: options.url || input, pin: options.pin });
  };
  const message = result && !result.ok
    ? connectFailure(result, t) || (result.code === "invalid" ? t("panelAddress.thatAddressIsNot")
    : result.code === "unreachable" ? t("panelAddress.cannotReach", { url: result.url || "" })
    : result.code === "notPanel" ? t("panelAddress.answeredButDoesNot", { url: result.url || "" })
    : result.code === "exists" ? t("panelAddress.thatAddressIsAlready")
    : result.code === "otherPanel" ? t("panelAddress.alreadyBelongsToAnother", { url: result.url || "" })
    : result.code === "refused" ? t("desktopGrants.refused")
    : "") : "";
  return (
    <div>
      <p className="text-body-sm font-medium">{t("panelAddress.addresses")}</p>
      <ul className="mt-1.5 divide-y rounded-lg border">
        {addresses.map((address) => (
          <li key={address} className="flex items-center gap-2 px-3 py-1.5 text-body-sm">
            <span className="min-w-0 flex-1 truncate" title={address}>{address.replace(/^https?:\/\//, "")}</span>
            {isPlainHttp(address) && <span className="shrink-0 text-micro text-amber-600 dark:text-amber-400">{t("panelAddress.notEncrypted")}</span>}
            {address === panel.url
              ? <span className="shrink-0 rounded bg-accent px-1.5 py-0.5 text-micro text-accent-foreground">{t("panelAddress.inUse")}</span>
              : <Button type="button" size="sm" variant="ghost" className="h-7" disabled={busy} onClick={() => { setBusy(true); setResult(null); desktopPost({ t: "addressUse", id: panel.id, url: address }); }}>{t("panelAddress.use")}</Button>}
            {addresses.length > 1 && <Button type="button" size="icon" variant="ghost" className="h-7 w-7" aria-label={t("panelAddress.removeAddress", { url: address })} title={t("panelAddress.remove")} onClick={() => desktopPost({ t: "addressRemove", id: panel.id, url: address })}><Trash2 className="h-3.5 w-3.5" /></Button>}
          </li>
        ))}
      </ul>
      <div className="mt-2 flex gap-2">
        <label className="dt-field min-w-0 flex-1">
          <span className="sr-only">{t("panelAddress.addAnAddress")}</span>
          <Input className="w-auto" value={input} spellCheck={false} autoCapitalize="none" placeholder={t("panelAddress.addAnAddressSuch")} onChange={(event) => { setInput(event.target.value); setResult(null); }} onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); if (input.trim() && !busy) add(); } }} />
        </label>
        <Button type="button" variant="outline" disabled={busy || !input.trim()} onClick={() => add()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("panelAddress.add")}</Button>
      </div>
      {message && <p role="alert" className="dt-form-error mt-2">{message}</p>}
      {result?.code === "certificate" && <CertificatePrompt fingerprint={result.fingerprint} url={result.url} onTrust={(pin) => add({ url: result.url, pin })} />}
      {result?.plain && <PlainButton type="button" className="dt-link mt-2" onClick={() => add({ url: result.plain })}>{t("panelAddress.useUnencryptedInstead", { url: result.plain })}</PlainButton>}
      <p className="mt-2 text-xs text-muted-foreground">{t("panelAddress.whenTheAddressIn")}</p>
    </div>
  );
}

/** Said before a password goes over a connection that isn't encrypted. */
export function PlainHttpNotice({ url }: { url: string }) {
  const { t } = useI18n();
  if (!isPlainHttp(url)) return null;
  return (
    <p role="note" className="dt-notice dt-notice-warn">{isPrivateAddress(url)
      ? t("panelAddress.thisConnectionIsnT")
      : t("panelAddress.thisConnectionIsnT2")}</p>
  );
}

const DISMISSED = "server-panel-compat-dismissed";
const readDismissed = () => { try { return window.localStorage.getItem(DISMISSED) || ""; } catch { return ""; } };

/** Says plainly which side to upgrade when the client and the panel don't agree on the API. */
export function PanelCompatNotice() {
  const { t } = useI18n();
  const { update } = useNativeState();
  const runtime = useV8Query("desktop-panel-compat", (signal) => getRuntimeManifest(signal), [], { cacheTtlMs: 60_000, staleWhileRevalidate: false, retry: 1, timeoutMs: 15_000 });
  const [dismissed, setDismissed] = useState(readDismissed);
  const version = window.__SP_DESKTOP__?.version || "";
  const contract = runtime.data?.v8ContractHash || runtime.data?.apiContractHash;
  const compat = comparePanel({ version: runtime.data?.version, contract }, { version, contract: V8_CONTRACT_HASH });
  const key = `${contract}|${version}`;
  if (runtime.loading || runtime.error || compat.kind === "same" || dismissed === key) return null;
  const text = update.required ? t("clientUpdate.required", { min: update.minVersion || "", current: version })
    : compat.kind === "panelOlder" ? t("panelAddress.thisPanelIsOlder", { panel: compat.panel, client: compat.client })
    : compat.kind === "clientOlder" ? t("panelAddress.theClientIsOlder", { panel: compat.panel, client: compat.client })
    : t("panelAddress.theClientAndThis");
  return (
    <div role="status" className="flex items-center gap-2 border-b bg-amber-500/10 px-3 py-1.5 text-xs">
      <TriangleAlert className="h-3.5 w-3.5 shrink-0 text-amber-600" />
      <span className="min-w-0 flex-1">{text}</span>
      {compat.kind === "clientOlder" && (update.state === "ready"
        ? <PlainButton type="button" className="dt-link" onClick={() => desktopPost({ t: "applyUpdate" })}>{t("panelAddress.restartToUpdate")}</PlainButton>
        : update.state === "available" || update.state === "downloading" || (update.state === "failed" && update.downloadFailed)
          ? <PlainButton type="button" className="dt-link" onClick={openUpdateDialog}>{update.state === "downloading" ? t("panelAddress.downloadingTheUpdate") : t("panelAddress.seeAndUpdateTo", { version: update.version || "" })}</PlainButton>
          : <PlainButton type="button" className="dt-link" disabled={update.state === "checking"} onClick={() => desktopPost({ t: "checkUpdate" })}>{t("panelAddress.checkForUpdates")}</PlainButton>)}
      <PlainButton type="button" aria-label={t("panelAddress.donTShowAgain")} title={t("panelAddress.donTShowAgain2")} className="shrink-0 opacity-70 hover:opacity-100" onClick={() => { try { window.localStorage.setItem(DISMISSED, key); } catch { /* optional */ } setDismissed(key); }}><X className="h-3.5 w-3.5" /></PlainButton>
    </div>
  );
}
