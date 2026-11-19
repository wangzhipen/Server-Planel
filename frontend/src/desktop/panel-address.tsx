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

/** A certificate this computer doesn't trust, to compare with the server before accepting it. */
export function CertificatePrompt({ fingerprint, url, onTrust }: { fingerprint?: string; url?: string; onTrust: (fingerprint: string) => void }) {
  const { tx } = useI18n();
  return (
    <div role="alert" className="mt-3 rounded-lg border border-amber-500/40 bg-amber-500/5 p-3 text-body-sm">
      <p className="flex items-center gap-2 font-medium"><ShieldAlert className="h-4 w-4 text-amber-600" />{tx("这台电脑不信任它的证书", "This computer does not trust its certificate")}</p>
      <p className="mt-1 text-xs text-muted-foreground">{tx("只有当下面的指纹和面板服务器上的一致时才继续。之后证书一旦变化，客户端会拒绝连接。", "Continue only if this fingerprint matches the one on the panel server. If the certificate later changes, the client refuses to connect.")}</p>
      <code className="mt-2 block break-all rounded bg-muted p-2 text-micro">{fingerprint ? formatFingerprint(fingerprint) : tx("无法读取证书", "Could not read the certificate")}</code>
      <FingerprintHint url={url} />
      {fingerprint && <Button type="button" size="sm" variant="outline" className="mt-2" onClick={() => onTrust(fingerprint)}>{tx("我已核对，信任这个证书", "I checked it; trust this certificate")}</Button>}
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
  const { tx } = useI18n();
  return <p className="mt-2 text-xs text-muted-foreground">{tx("在服务器上查看：", "To see it on the server: ")}<code className="break-all">{fingerprintCommand(url)}</code></p>;
}

/** The panel presents another certificate than the accepted one: compare, then accept it or stay refused. */
export function CertificateChangeDialog({ panel, open, onClose, onTrusted }: { panel?: NativePanel; open: boolean; onClose: () => void; onTrusted: () => void }) {
  const { tx } = useI18n();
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
          <DialogTitle>{tx("核对面板的新证书", "Check the panel's new certificate")}</DialogTitle>
          <DialogDescription>{tx("如果证书不是你换的，可能有人在冒充面板，请不要继续。信任后登录和设置都会保留。", "If you didn't replace the certificate, someone may be impersonating the panel, so don't continue. Trusting it keeps your login and settings.")}</DialogDescription>
        </DialogHeader>
        {!seen
          ? <div className="grid h-24 place-items-center"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div>
          : <div className="space-y-3 text-body-sm">
              <div><p className="text-xs text-muted-foreground">{tx("之前接受的", "Accepted before")}</p><code className="mt-1 block break-all rounded bg-muted p-2 text-micro">{seen.old ? formatFingerprint(seen.old) : tx("由系统信任的证书", "A certificate the system trusted")}</code></div>
              <div><p className="text-xs text-muted-foreground">{tx("面板现在出示的", "Presented now")}</p><code className="mt-1 block break-all rounded bg-muted p-2 text-micro">{seen.fingerprint ? formatFingerprint(seen.fingerprint) : tx("无法读取证书", "Could not read the certificate")}</code></div>
              <FingerprintHint url={panel?.url} />
              {failed && <p role="alert" className="dt-form-error">{tx("证书又变了，或者面板连不上了。请关闭后重新核对。", "The certificate changed again, or the panel can't be reached. Close this and check again.")}</p>}
            </div>}
        <DialogFooter>
          <Button type="button" variant="ghost" onClick={onClose}>{tx("取消", "Cancel")}</Button>
          <Button type="button" disabled={!seen?.fingerprint || busy || failed} onClick={() => { setBusy(true); desktopPost({ t: "certTrust", id, pin: seen?.fingerprint }); }}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("我已核对，信任新证书", "I checked it; trust the new certificate")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type AddressResult = { ok: boolean; code?: string; url?: string; fingerprint?: string; plain?: string; why?: string };

/** Every address a panel can be reached at; the client moves between them by itself. */
export function PanelAddresses({ panel }: { panel: NativePanel }) {
  const { t, tx } = useI18n();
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
    ? connectFailure(result, t) || (result.code === "invalid" ? tx("这个地址不正确，请输入例如 192.168.1.10:8080 或 https://panel.lan。", "That address is not valid. Enter something like 192.168.1.10:8080 or https://panel.lan.")
    : result.code === "unreachable" ? tx("连不上 {url}。", "Cannot reach {url}.", { url: result.url || "" })
    : result.code === "notPanel" ? tx("{url} 有响应，但看起来不是服务器面板。", "{url} answered, but does not look like a Server Panel.", { url: result.url || "" })
    : result.code === "exists" ? tx("这个地址已经在列表里了。", "That address is already on the list.")
    : result.code === "otherPanel" ? tx("{url} 已经属于另一个面板。", "{url} already belongs to another panel.", { url: result.url || "" })
    : result.code === "refused" ? t("desktopGrants.refused")
    : "") : "";
  return (
    <div>
      <p className="text-body-sm font-medium">{tx("地址", "Addresses")}</p>
      <ul className="mt-1.5 divide-y rounded-lg border">
        {addresses.map((address) => (
          <li key={address} className="flex items-center gap-2 px-3 py-1.5 text-body-sm">
            <span className="min-w-0 flex-1 truncate" title={address}>{address.replace(/^https?:\/\//, "")}</span>
            {isPlainHttp(address) && <span className="shrink-0 text-micro text-amber-600 dark:text-amber-400">{tx("未加密", "Not encrypted")}</span>}
            {address === panel.url
              ? <span className="shrink-0 rounded bg-accent px-1.5 py-0.5 text-micro text-accent-foreground">{tx("使用中", "In use")}</span>
              : <Button type="button" size="sm" variant="ghost" className="h-7" disabled={busy} onClick={() => { setBusy(true); setResult(null); desktopPost({ t: "addressUse", id: panel.id, url: address }); }}>{tx("使用", "Use")}</Button>}
            {addresses.length > 1 && <Button type="button" size="icon" variant="ghost" className="h-7 w-7" aria-label={tx("移除地址 {url}", "Remove address {url}", { url: address })} title={tx("移除", "Remove")} onClick={() => desktopPost({ t: "addressRemove", id: panel.id, url: address })}><Trash2 className="h-3.5 w-3.5" /></Button>}
          </li>
        ))}
      </ul>
      <div className="mt-2 flex gap-2">
        <label className="dt-field min-w-0 flex-1">
          <span className="sr-only">{tx("添加地址", "Add an address")}</span>
          <Input className="w-auto" value={input} spellCheck={false} autoCapitalize="none" placeholder={tx("添加地址，例如内网或 VPN 地址", "Add an address, such as a LAN or VPN one")} onChange={(event) => { setInput(event.target.value); setResult(null); }} onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); if (input.trim() && !busy) add(); } }} />
        </label>
        <Button type="button" variant="outline" disabled={busy || !input.trim()} onClick={() => add()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{tx("添加", "Add")}</Button>
      </div>
      {message && <p role="alert" className="dt-form-error mt-2">{message}</p>}
      {result?.code === "certificate" && <CertificatePrompt fingerprint={result.fingerprint} url={result.url} onTrust={(pin) => add({ url: result.url, pin })} />}
      {result?.plain && <PlainButton type="button" className="dt-link mt-2" onClick={() => add({ url: result.plain })}>{tx("改用未加密的 {url}", "Use unencrypted {url} instead", { url: result.plain })}</PlainButton>}
      <p className="mt-2 text-xs text-muted-foreground">{tx("当前地址连不上时，客户端会自动改用其他能连上的地址，登录和打开的页面都保留。不会自动从 HTTPS 换到未加密的 HTTP。", "When the address in use stops answering, the client moves to another that answers, keeping your login and open pages. It never moves from HTTPS to unencrypted HTTP by itself.")}</p>
    </div>
  );
}

/** Said before a password goes over a connection that isn't encrypted. */
export function PlainHttpNotice({ url }: { url: string }) {
  const { tx } = useI18n();
  if (!isPlainHttp(url)) return null;
  return (
    <p role="note" className="dt-notice dt-notice-warn">{isPrivateAddress(url)
      ? tx("这个连接没有加密：密码和操作内容在内网中以明文传输。只建议在可信的网络里使用。", "This connection isn't encrypted: your password and everything you do travel in plain text on the local network. Use it only on a network you trust.")
      : tx("这个连接没有加密，而且经过公网：密码和操作内容可能被中途看到。建议给面板配置 HTTPS。", "This connection isn't encrypted and crosses the public internet: your password and everything you do could be read on the way. Set up HTTPS for the panel.")}</p>
  );
}

const DISMISSED = "server-panel-compat-dismissed";
const readDismissed = () => { try { return window.localStorage.getItem(DISMISSED) || ""; } catch { return ""; } };

/** Says plainly which side to upgrade when the client and the panel don't agree on the API. */
export function PanelCompatNotice() {
  const { t, tx } = useI18n();
  const { update } = useNativeState();
  const runtime = useV8Query("desktop-panel-compat", (signal) => getRuntimeManifest(signal), [], { cacheTtlMs: 60_000, staleWhileRevalidate: false, retry: 1, timeoutMs: 15_000 });
  const [dismissed, setDismissed] = useState(readDismissed);
  const version = window.__SP_DESKTOP__?.version || "";
  const contract = runtime.data?.v8ContractHash || runtime.data?.apiContractHash;
  const compat = comparePanel({ version: runtime.data?.version, contract }, { version, contract: V8_CONTRACT_HASH });
  const key = `${contract}|${version}`;
  if (runtime.loading || runtime.error || compat.kind === "same" || dismissed === key) return null;
  const text = update.required ? t("clientUpdate.required", { min: update.minVersion || "", current: version })
    : compat.kind === "panelOlder" ? tx("这个面板（{panel}）比客户端（{client}）旧，部分功能可能报错。把面板升级后就好了。", "This panel ({panel}) is older than the client ({client}), so some features may fail. Upgrading the panel fixes it.", { panel: compat.panel, client: compat.client })
    : compat.kind === "clientOlder" ? tx("客户端（{client}）比这个面板（{panel}）旧，部分功能可能报错。", "The client ({client}) is older than this panel ({panel}), so some features may fail.", { panel: compat.panel, client: compat.client })
    : tx("客户端和这个面板的版本不一致，部分功能可能报错。建议升级到同一版本。", "The client and this panel are on different versions, so some features may fail. Upgrading both to the same version fixes it.");
  return (
    <div role="status" className="flex items-center gap-2 border-b bg-amber-500/10 px-3 py-1.5 text-xs">
      <TriangleAlert className="h-3.5 w-3.5 shrink-0 text-amber-600" />
      <span className="min-w-0 flex-1">{text}</span>
      {compat.kind === "clientOlder" && (update.state === "ready"
        ? <PlainButton type="button" className="dt-link" onClick={() => desktopPost({ t: "applyUpdate" })}>{tx("重启以更新", "Restart to update")}</PlainButton>
        : update.state === "available" || update.state === "downloading" || (update.state === "failed" && update.downloadFailed)
          ? <PlainButton type="button" className="dt-link" onClick={openUpdateDialog}>{update.state === "downloading" ? tx("正在下载更新…", "Downloading the update…") : tx("查看并更新到 {version}", "See and update to {version}", { version: update.version || "" })}</PlainButton>
          : <PlainButton type="button" className="dt-link" disabled={update.state === "checking"} onClick={() => desktopPost({ t: "checkUpdate" })}>{tx("检查更新", "Check for updates")}</PlainButton>)}
      <PlainButton type="button" aria-label={tx("不再提示", "Don't show again")} title={tx("这两个版本之间不再提示", "Don't show again for these versions")} className="shrink-0 opacity-70 hover:opacity-100" onClick={() => { try { window.localStorage.setItem(DISMISSED, key); } catch { /* optional */ } setDismissed(key); }}><X className="h-3.5 w-3.5" /></PlainButton>
    </div>
  );
}
