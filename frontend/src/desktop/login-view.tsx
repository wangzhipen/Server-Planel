import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { ArrowLeft, ChevronsUpDown, KeyRound, Languages, Loader2, Moon, QrCode, RefreshCw, Sun, WifiOff } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { useTheme } from "@/themes/theme-provider";
import { desktopPost, desktopLoginTarget } from "@/lib/desktop";
import { setPanelPalette } from "@/lib/preferences";
import { cn } from "@/lib/utils";
import { PlainTitleBar } from "@/desktop/connect-view";
import { AuthLayout, panelTitle } from "@/desktop/panel-identity";
import { useNativeState } from "@/desktop/native";
import { CertificateChangeDialog, PlainHttpNotice } from "@/desktop/panel-address";
import { PanelIdentityDialog } from "@/desktop/panel-identity";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { SsoPane, ssoProviderName } from "@/desktop/sso-pane";
import "@/i18n/pages/desktop-sso";
import { PlainButton } from "@/components/ui/plain-button";

// The client's own sign-in. The account checks stay the panel's: this posts the
// same form its login page does and reads the answer from the page it renders,
// so two-factor, lockouts and sign-in policy all behave exactly as in a browser.

type PanelInfo = { name: string; notice: string; noticeWarn: boolean; contact: string; icp: string; qr: boolean; remember: boolean; sso: string | null };
type Stage =
  | { kind: "loading" }
  | { kind: "offline"; certificate: boolean }
  | { kind: "password" }
  | { kind: "qr" }
  | { kind: "sso" }
  | { kind: "mfa"; token: string; username: string; remember: boolean };

const STORED_USER = "server-panel-last-username";
const STORED_KEEP = "server-panel-keep-signed-in";

const store = {
  get: (key: string) => { try { return window.localStorage.getItem(key); } catch { return null; } },
  set: (key: string, value: string | null) => { try { if (value === null) window.localStorage.removeItem(key); else window.localStorage.setItem(key, value); } catch { /* optional */ } },
};

/** The same device hash the panel's login page sends to the Security Center. */
function deviceHash() {
  try {
    const n = navigator as Navigator & { deviceMemory?: number };
    const traits = [n.userAgent, n.language, (n.languages || []).join(","), n.platform, n.hardwareConcurrency, n.deviceMemory, `${screen.width}x${screen.height}x${screen.colorDepth}`, Intl.DateTimeFormat().resolvedOptions().timeZone, n.maxTouchPoints].join("|");
    let h1 = 0x811c9dc5;
    let h2 = 0x01000193;
    for (let index = 0; index < traits.length; index += 1) {
      const code = traits.charCodeAt(index);
      h1 = Math.imul(h1 ^ code, 16777619);
      h2 = Math.imul(h2 ^ code, 2246822507);
    }
    return (h1 >>> 0).toString(16).padStart(8, "0") + (h2 >>> 0).toString(16).padStart(8, "0");
  } catch {
    return "";
  }
}

function enter() {
  window.location.assign(desktopLoginTarget());
}

function parsePanelInfo(page: Document, fallbackName: string): PanelInfo {
  const footer = page.querySelector(".page-footer span")?.textContent || "";
  const notice = page.querySelector(".notice");
  return {
    name: footer.replace(/^©\s*\d+\s*/, "").trim() || fallbackName,
    notice: notice?.textContent?.trim() || "",
    noticeWarn: Boolean(notice?.classList.contains("warn")),
    contact: page.querySelector("#forgot-help b")?.textContent?.trim() || "",
    icp: page.querySelector(".page-footer a")?.textContent?.trim() || "",
    qr: Boolean(page.querySelector("#tab-qr")),
    remember: Boolean(page.querySelector("#remember-me")),
    sso: ssoProviderName(page),
  };
}

export function LoginView({ panel }: { panel: { name: string; url: string } }) {
  const { t, tx, language, setLanguage } = useI18n();
  const { theme, toggleTheme } = useTheme();
  const { panels, lastKnown } = useNativeState();
  const otherPanels = panels.length > 1;
  const own = panels.find((item) => item.current);
  // A name the user gave wins over the one the panel calls itself.
  const shown = own?.name ? panelTitle(own) : "";
  // The address in use, which can change while this page is open.
  const panelUrl = own?.url || panel.url;
  const address = panelUrl.replace(/^https?:\/\//, "");
  const [checkingCert, setCheckingCert] = useState(false);
  const [editing, setEditing] = useState(false);
  const [foreignApi, setForeignApi] = useState("");
  // The client still holds a login the panel no longer accepts: it expired.
  const expired = Boolean(window.__SP_DESKTOP__?.session);
  const [stage, setStage] = useState<Stage>({ kind: "loading" });
  const [info, setInfo] = useState<PanelInfo>({ name: panel.name || address, notice: "", noticeWarn: false, contact: "", icp: "", qr: false, remember: true, sso: null });
  const [error, setError] = useState("");
  const signingIn = stage.kind === "password" || stage.kind === "qr" || stage.kind === "sso";

  useEffect(() => { desktopPost({ t: "lang", lang: language }); }, [language]);
  const down = stage.kind === "offline";
  useEffect(() => { desktopPost({ t: "trayStatus", hosts: [], panelDown: down }); }, [down]);

  const load = useCallback(async () => {
    setStage({ kind: "loading" });
    try {
      const response = await fetch("/__panel/login", { redirect: "manual", cache: "no-store" });
      // Already signed in: the panel redirects its login page away.
      if (response.type === "opaqueredirect") { enter(); return; }
      if (response.status >= 500) {
        setStage({ kind: "offline", certificate: response.headers.get("X-Gateway-Error") === "certificate" });
        return;
      }
      const api = response.headers.get("X-Api-Version") || "";
      setForeignApi(api && api !== "v8" ? api : "");
      const page = new DOMParser().parseFromString(await response.text(), "text/html");
      // The administrator's default theme, as on the panel's own sign-in page.
      setPanelPalette(page.querySelector<HTMLMetaElement>("meta[name='sp-theme']")?.content || "stone");
      setInfo(parsePanelInfo(page, panel.name || address));
      setStage({ kind: "password" });
    } catch {
      setStage({ kind: "offline", certificate: false });
    }
  }, [address, panel.name]);
  useEffect(() => { void load(); }, [load]);

  // Comes back by itself when the panel does.
  useEffect(() => {
    if (stage.kind !== "offline") return;
    const timer = window.setInterval(() => { void fetch("/__gateway/health", { cache: "no-store" }).then((r) => r.json()).then((health: { online?: boolean }) => { if (health.online) void load(); }).catch(() => undefined); }, 4000);
    return () => window.clearInterval(timer);
  }, [load, stage.kind]);

  /** Posts the sign-in form and acts on what the panel answers. */
  const submit = async (fields: Record<string, string>) => {
    setError("");
    const response = await fetch("/login", {
      method: "POST",
      redirect: "manual",
      cache: "no-store",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams({ ...fields, fp: deviceHash() }).toString(),
    });
    if (response.type === "opaqueredirect") { enter(); return; }
    if (response.status >= 500) throw new Error(tx("连不上面板，请稍后重试。", "Cannot reach the panel; try again shortly."));
    const page = new DOMParser().parseFromString(await response.text(), "text/html");
    const token = page.querySelector<HTMLInputElement>("input[name='mfa_token']")?.value;
    if (token) setStage({ kind: "mfa", token, username: fields.username, remember: fields.remember === "1" });
    else if (fields.mfa_token) setStage({ kind: "password" });
    const message = page.querySelector(".form-error")?.textContent?.trim() || "";
    if (message) setError(message);
    else if (!token) setError(tx("登录失败，请重试。", "Sign-in failed; try again."));
  };

  return (
    <div className="dt-shell">
      <PlainTitleBar title={shown || info.name} />
      <AuthLayout panel={{ name: shown || info.name, url: panelUrl, icon: own?.icon }}>
        <div className="dt-card">
          {stage.kind === "loading" && <div className="grid h-52 place-items-center"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div>}
          {stage.kind === "offline" && (
            <div className="py-4 text-center">
              <WifiOff className="mx-auto h-7 w-7 text-muted-foreground" />
              <h1 className="mt-3 text-base font-semibold">{stage.certificate ? tx("面板的证书变了", "The panel's certificate changed") : tx("连不上面板", "Cannot reach the panel")}</h1>
              <p className="mt-1 text-body-sm text-muted-foreground">{stage.certificate ? tx("为了安全已拒绝连接。如果证书是你自己换的，核对后可以继续使用。", "The connection was refused for safety. If you replaced it yourself, check it and carry on.") : tx("{address} 没有响应。恢复后这里会自动继续。", "{address} is not answering. This continues by itself when it is back.", { address })}</p>
              <div className="mt-4 flex justify-center gap-2">
                {stage.certificate
                  ? <Button onClick={() => setCheckingCert(true)}>{tx("核对新证书", "Check the new certificate")}</Button>
                  : <Button variant="outline" onClick={() => void load()}><RefreshCw className="h-4 w-4" />{tx("重试", "Retry")}</Button>}
                {own && <Button variant="ghost" onClick={() => setEditing(true)}>{tx("更改地址", "Change address")}</Button>}
                <Button variant="ghost" onClick={() => desktopPost({ t: "showConnect" })}>{otherPanels ? tx("切换或移除面板", "Switch or remove panels") : tx("连接其他面板", "Connect to another panel")}</Button>
              </div>
              {!stage.certificate && lastKnown?.hosts && lastKnown.hosts.length > 0 && (
                <div className="mt-4 border-t pt-3 text-left">
                  <p className="text-xs text-muted-foreground">{tx("{time} 时的主机状态", "Hosts as of {time}", { time: new Date(lastKnown.at * 1000).toLocaleString() })}</p>
                  <ul className="mt-1.5 max-h-40 space-y-1 overflow-y-auto text-body-sm">
                    {lastKnown.hosts.map((host) => <li key={host.id} className="flex items-center gap-2"><span className="status-dot" data-status={host.online ? "online" : "offline"} /><span className="truncate">{host.name}</span></li>)}
                  </ul>
                </div>
              )}
            </div>
          )}
          {foreignApi && signingIn && <p role="note" className="dt-notice dt-notice-warn">{tx("这个面板的接口版本是 {api}，这个客户端需要 v8，很多功能可能用不了。请把面板和客户端升级到同一版本。", "This panel's API is {api} and this client needs v8, so much of it may not work. Upgrade both to the same version.", { api: foreignApi })}</p>}
          {expired && signingIn && <p role="note" className="dt-notice">{tx("上次的登录已过期：面板设置了一段时间没有操作就自动退出，电脑睡眠也算在内。管理员可以在「设置 → 安全」里调整会话有效期。", "Your last sign-in expired: the panel signs you out after a while without activity, and sleep counts too. An administrator can change the session lifetime under Settings → Security.")}</p>}
          {signingIn && <PlainHttpNotice url={panelUrl} />}
          {info.notice && signingIn && <p role="note" className={cn("dt-notice", info.noticeWarn && "dt-notice-warn")}>{info.notice}</p>}
          {signingIn && (info.qr || info.sso !== null) && (
            <div className="dt-segments mb-4 w-full" role="tablist">
              <PlainButton type="button" role="tab" aria-selected={stage.kind === "password"} className={cn("flex-1", stage.kind === "password" && "dt-segment-on")} onClick={() => setStage({ kind: "password" })}>{tx("账号登录", "Password")}</PlainButton>
              {info.qr && <PlainButton type="button" role="tab" aria-selected={stage.kind === "qr"} className={cn("flex-1", stage.kind === "qr" && "dt-segment-on")} onClick={() => { setError(""); setStage({ kind: "qr" }); }}><QrCode className="mr-1 inline h-3.5 w-3.5" />{tx("扫码登录", "QR code")}</PlainButton>}
              {info.sso !== null && <PlainButton type="button" role="tab" aria-selected={stage.kind === "sso"} className={cn("flex-1", stage.kind === "sso" && "dt-segment-on")} onClick={() => { setError(""); setStage({ kind: "sso" }); }}><KeyRound className="mr-1 inline h-3.5 w-3.5" />{t("desktopSso.tab")}</PlainButton>}
            </div>
          )}
          {stage.kind === "password" && <PasswordForm info={info} error={error} setError={setError} onSubmit={submit} />}
          {stage.kind === "qr" && <QrPane remember={store.get(STORED_KEEP) !== "0" && info.remember} />}
          {stage.kind === "sso" && <SsoPane name={info.sso || ""} remember={store.get(STORED_KEEP) !== "0" && info.remember} device={deviceHash} onDone={(outcome) => { if (outcome.kind === "approved") enter(); else setStage({ kind: "mfa", token: outcome.token, username: outcome.username, remember: store.get(STORED_KEEP) !== "0" && info.remember }); }} />}
          {stage.kind === "mfa" && <MfaForm stage={stage} error={error} setError={setError} onSubmit={submit} onBack={() => { setError(""); setStage({ kind: "password" }); }} />}
        </div>
        <footer className="dt-login-footer">
          <PlainButton type="button" onClick={() => desktopPost({ t: "showConnect" })} title={otherPanels ? tx("切换或移除面板", "Switch or remove panels") : tx("连接其他面板", "Connect to another panel")}>{address}{otherPanels && <ChevronsUpDown className="ml-1 inline h-3 w-3" />}</PlainButton>
          {info.contact && <span>{tx("联系管理员：{contact}", "Contact: {contact}", { contact: info.contact })}</span>}
          {info.icp && <span>{info.icp}</span>}
          <span className="flex-1" />
          <PlainButton type="button" aria-label={tx("切换语言", "Change language")} onClick={() => setLanguage(language === "zh-CN" ? "en-US" : "zh-CN")}><Languages className="mr-1 inline h-3.5 w-3.5" />{tx("English", "中文")}</PlainButton>
          <PlainButton type="button" aria-label={theme === "light" ? tx("切换到深色", "Switch to dark") : tx("切换到浅色", "Switch to light")} onClick={toggleTheme}>{theme === "light" ? <Moon className="h-3.5 w-3.5" /> : <Sun className="h-3.5 w-3.5" />}</PlainButton>
        </footer>
        <CertificateChangeDialog panel={own} open={checkingCert} onClose={() => setCheckingCert(false)} onTrusted={() => void load()} />
        <PanelIdentityDialog panel={editing && own ? own : null} onClose={() => setEditing(false)} />
      </AuthLayout>
    </div>
  );
}

function useSubmitting(error: string, setError: (message: string) => void, onSubmit: (fields: Record<string, string>) => Promise<void>) {
  const { tx } = useI18n();
  const [busy, setBusy] = useState(false);
  const run = async (fields: Record<string, string>) => {
    if (busy) return;
    setBusy(true);
    try {
      await onSubmit(fields);
    } catch (reason) {
      setError(reason instanceof Error && reason.message !== "Failed to fetch" ? reason.message : tx("连不上面板，请稍后重试。", "Cannot reach the panel; try again shortly."));
    } finally {
      setBusy(false);
    }
  };
  return { busy, run, error };
}

function PasswordForm({ info, error, setError, onSubmit }: { info: PanelInfo; error: string; setError: (message: string) => void; onSubmit: (fields: Record<string, string>) => Promise<void> }) {
  const { tx } = useI18n();
  const savedUser = store.get(STORED_USER);
  const [username, setUsername] = useState(savedUser || "");
  const [password, setPassword] = useState("");
  const [show, setShow] = useState(false);
  const [caps, setCaps] = useState(false);
  const [rememberUser, setRememberUser] = useState(savedUser !== null);
  const [keep, setKeep] = useState(store.get(STORED_KEEP) !== "0");
  const [forgot, setForgot] = useState(false);
  const { busy, run } = useSubmitting(error, setError, onSubmit);
  const userInput = useRef<HTMLInputElement>(null);
  const passwordInput = useRef<HTMLInputElement>(null);
  useEffect(() => { (savedUser ? passwordInput : userInput).current?.focus(); }, [savedUser]);
  useEffect(() => { if (error) { setPassword(""); passwordInput.current?.focus(); } }, [error]);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!username.trim() || !password) return;
    store.set(STORED_USER, rememberUser ? username.trim() : null);
    if (info.remember) store.set(STORED_KEEP, keep ? "1" : "0");
    void run({ username: username.trim(), password, remember: info.remember && keep ? "1" : "" });
  };
  return (
    <form onSubmit={submit} autoComplete="on">
      <h1 className="text-lg font-semibold tracking-tight">{tx("登录", "Sign in")}</h1>
      <p className="mt-1 text-body-sm text-muted-foreground">{tx("登录到 {name}", "Sign in to {name}", { name: info.name })}</p>
      {error && <p role="alert" className="dt-form-error mt-3">{error}</p>}
      <label className="dt-field mt-4">
        <span>{tx("用户名", "Username")}</span>
        <Input className="w-auto" ref={userInput} name="username" value={username} autoComplete="username" autoCapitalize="none" spellCheck={false} onChange={(event) => setUsername(event.target.value)} />
      </label>
      <label className="dt-field mt-3">
        <span>{tx("密码", "Password")}</span>
        <span className="relative block">
          <Input ref={passwordInput} name="password" type={show ? "text" : "password"} value={password} autoComplete="current-password" className="w-auto pr-14" onChange={(event) => setPassword(event.target.value)} onKeyUp={(event) => setCaps(event.getModifierState("CapsLock"))} onKeyDown={(event) => setCaps(event.getModifierState("CapsLock"))} />
          <PlainButton type="button" tabIndex={-1} className="dt-link absolute right-2.5 top-1/2 -translate-y-1/2" aria-pressed={show} onClick={() => setShow((value) => !value)}>{show ? tx("隐藏", "Hide") : tx("显示", "Show")}</PlainButton>
        </span>
      </label>
      {caps && <p className="mt-1 text-xs text-amber-600 dark:text-amber-400">{tx("大写锁定已开启", "Caps Lock is on")}</p>}
      <div className="mt-3 flex items-center justify-between text-body-sm">
        <label className="flex items-center gap-2"><Checkbox checked={rememberUser} onChange={(event) => setRememberUser(event.target.checked)} />{tx("记住用户名", "Remember username")}</label>
        <PlainButton type="button" className="dt-link" aria-expanded={forgot} onClick={() => setForgot((value) => !value)}>{tx("忘记密码？", "Forgot password?")}</PlainButton>
      </div>
      {info.remember && <label className="mt-2 flex items-center gap-2 text-body-sm"><Checkbox checked={keep} onChange={(event) => setKeep(event.target.checked)} />{tx("保持登录（登录信息加密保存在这台电脑上）", "Keep me signed in (encrypted on this computer)")}</label>}
      {forgot && (
        <div className="mt-3 rounded-lg bg-muted/60 p-3 text-xs leading-5 text-muted-foreground">
          {tx("请联系面板管理员在「设置 → 成员」中为你重置密码", "Ask a panel administrator to reset your password under Settings → Members")}{info.contact && <>：<b>{info.contact}</b></>}。
          {tx("管理员本人无法登录时，在服务器上运行：", "If the administrator cannot sign in, run this on the server:")}
          <code className="mt-1 block break-all">sudo /opt/server-panel/current/server-panel-admin reset-password {tx("用户名", "username")}</code>
        </div>
      )}
      <Button type="submit" className="mt-4 w-full" disabled={busy || !username.trim() || !password}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{busy ? tx("正在登录…", "Signing in…") : tx("登录", "Sign in")}</Button>
    </form>
  );
}

function MfaForm({ stage, error, setError, onSubmit, onBack }: { stage: Extract<Stage, { kind: "mfa" }>; error: string; setError: (message: string) => void; onSubmit: (fields: Record<string, string>) => Promise<void>; onBack: () => void }) {
  const { tx } = useI18n();
  const [code, setCode] = useState("");
  const { busy, run } = useSubmitting(error, setError, onSubmit);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => { input.current?.focus(); }, []);
  useEffect(() => { if (error) { setCode(""); input.current?.focus(); } }, [error]);
  const send = (value: string) => void run({ mfa_token: stage.token, username: stage.username, remember: stage.remember ? "1" : "", code: value });
  return (
    <form onSubmit={(event) => { event.preventDefault(); if (code.trim()) send(code); }} autoComplete="off">
      <h1 className="text-lg font-semibold tracking-tight">{tx("输入验证码", "Enter the code")}</h1>
      <p className="mt-1 text-body-sm text-muted-foreground">{tx("账号 {name} 已开启两步验证，请输入身份验证器应用中的 6 位数字。", "{name} uses two-factor authentication. Enter the 6 digits from your authenticator app.", { name: stage.username })}</p>
      {error && <p role="alert" className="dt-form-error mt-3">{error}</p>}
      <label className="dt-field mt-4">
        <span>{tx("验证码", "Code")}</span>
        <Input
          ref={input}
          value={code}
          inputMode="numeric"
          maxLength={7}
          autoComplete="one-time-code"
          placeholder="123456"
          className="w-auto text-center text-lg tracking-[0.3em]"
          onChange={(event) => {
            const next = event.target.value.replace(/[^0-9 ]/g, "");
            setCode(next);
            // Six digits is the whole code; nothing more to wait for.
            if (next.replace(/\s/g, "").length === 6 && !busy) send(next);
          }}
        />
      </label>
      <Button type="submit" className="mt-4 w-full" disabled={busy || !code.trim()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{busy ? tx("正在验证…", "Verifying…") : tx("验证并登录", "Verify and sign in")}</Button>
      <PlainButton type="button" className="dt-link mt-3 inline-flex items-center gap-1" onClick={onBack}><ArrowLeft className="h-3.5 w-3.5" />{tx("返回重新输入账号密码", "Back to username and password")}</PlainButton>
    </form>
  );
}

type QrFactory = (type: number, level: string) => { addData(data: string): void; make(): void; createSvgTag(options: { cellSize: number; margin: number; scalable: boolean }): string };

function loadQrLibrary() {
  return new Promise<QrFactory>((resolve, reject) => {
    const existing = (window as unknown as { qrcode?: QrFactory }).qrcode;
    if (existing) { resolve(existing); return; }
    const script = document.createElement("script");
    script.src = "/login/qrcode.js";
    script.onload = () => {
      const loaded = (window as unknown as { qrcode?: QrFactory }).qrcode;
      if (loaded) resolve(loaded); else reject(new Error("qr"));
    };
    script.onerror = () => reject(new Error("qr"));
    document.head.appendChild(script);
  });
}

function QrPane({ remember }: { remember: boolean }) {
  const { tx } = useI18n();
  const [run, setRun] = useState(0);
  const [svg, setSvg] = useState("");
  const [number, setNumber] = useState("--");
  const [mask, setMask] = useState<{ text: string; refresh: boolean } | null>({ text: "", refresh: false });
  const [status, setStatus] = useState("");
  useEffect(() => {
    let active = true;
    let timer = 0;
    let expiry = 0;
    const stop = (text: string) => {
      window.clearTimeout(timer);
      window.clearTimeout(expiry);
      setMask({ text, refresh: true });
      setStatus("");
    };
    const poll = (id: string) => {
      timer = window.setTimeout(async () => {
        if (!active) return;
        try {
          const response = await fetch(`/login/qr/status?id=${encodeURIComponent(id)}&remember=${remember ? "1" : "0"}&fp=${encodeURIComponent(deviceHash())}`, { cache: "no-store" });
          const data = (await response.json().catch(() => ({}))) as { status?: string; message?: string };
          if (!active) return;
          if (data.status === "approved") { setStatus(tx("已确认，正在进入面板…", "Approved, opening the panel…")); enter(); return; }
          if (data.status === "denied") { stop(tx("手机端已拒绝本次登录", "The phone refused this sign-in")); return; }
          if (data.status === "expired" || data.status === "invalid" || data.status === "used") { stop(tx("二维码已过期", "The QR code expired")); return; }
          if (data.status === "failed") { stop(data.message || tx("登录失败", "Sign-in failed")); return; }
        } catch { /* Keep waiting through a network blip. */ }
        poll(id);
      }, 2000);
    };
    void (async () => {
      setMask({ text: tx("正在生成二维码…", "Creating the QR code…"), refresh: false });
      setNumber("--");
      setStatus("");
      try {
        const factory = await loadQrLibrary();
        const response = await fetch("/login/qr/start", { method: "POST", cache: "no-store" });
        const data = (await response.json().catch(() => ({}))) as { success?: boolean; message?: string; url?: string; number?: number; id?: string; expiresIn?: number };
        if (!response.ok || !data.success || !data.url || !data.id) throw new Error(data.message || tx("无法生成二维码，请稍后重试", "Could not create a QR code"));
        if (!active) return;
        const code = factory(0, "M");
        code.addData(data.url);
        code.make();
        setSvg(code.createSvgTag({ cellSize: 4, margin: 0, scalable: true }));
        setNumber(String(data.number));
        setMask(null);
        setStatus(tx("等待手机确认…", "Waiting for the phone…"));
        expiry = window.setTimeout(() => stop(tx("二维码已过期", "The QR code expired")), (data.expiresIn || 120) * 1000);
        poll(data.id);
      } catch (reason) {
        if (active) setMask({ text: reason instanceof Error && reason.message !== "qr" ? reason.message : tx("无法生成二维码", "Could not create a QR code"), refresh: true });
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
      <h1 className="text-base font-semibold">{tx("用已登录的手机扫码", "Scan with a phone that is signed in")}</h1>
      <div className="dt-qr mx-auto mt-4">
        <div className="dt-qr-code" dangerouslySetInnerHTML={{ __html: svg }} />
        {mask && <div className="dt-qr-mask"><span>{mask.text}</span>{mask.refresh && <PlainButton type="button" className="dt-link" onClick={() => setRun((value) => value + 1)}>{tx("刷新二维码", "Refresh QR code")}</PlainButton>}</div>}
      </div>
      <p className="mt-3 text-xs text-muted-foreground">{tx("手机上请选择这个数字", "On the phone, pick this number")}</p>
      <p className="text-2xl font-semibold tracking-widest">{number}</p>
      <p role="status" aria-live="polite" className="mt-1 min-h-5 text-xs text-muted-foreground">{status}</p>
    </div>
  );
}
