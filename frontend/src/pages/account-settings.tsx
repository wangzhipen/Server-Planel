import { LoadingState } from "@/components/ui/states";
import { DataTable } from "@/components/data-table";
import { useEffect, useState, type FormEvent } from "react";
import { Copy, KeyRound, Loader2, LogOut, MonitorSmartphone, ShieldCheck, ShieldOff, Trash2, UserRound } from "lucide-react";
import { v8Api } from "@/api/v8";
import { accountApi, describeAgent, passwordProblem, type AccountProfile, type LoginEvent, type PasswordRules, type SessionInfo } from "@/api/account";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import "@/i18n/pages/sso-settings";
import "@/i18n/pages/user-invites";
import "@/i18n/pages/users-extra";
import { formatTimestamp as formatDateTime } from "@/lib/formatters";
import { copyText } from "@/lib/clipboard";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { Field } from "@/components/ui/field";
import { auditActionName, outcomeLabel } from "@/pages/audit-describe";
import { EmailCard } from "@/pages/account-email-card";
import { RecoveryCodesSection, RecoveryCodesShow } from "@/pages/recovery-codes";
import { PasskeysCard } from "@/pages/passkeys";

const input = "h-10 w-full rounded-md border bg-background px-3 text-sm";

function errorText(error: unknown) {
  if (error && typeof error === "object" && "message" in error) return String((error as { message: unknown }).message);
  return String(error);
}

export function useAccountProfile() {
  const [state, setState] = useState<{ profile?: AccountProfile; policy?: PasswordRules; error?: string; loading: boolean }>({ loading: true });
  const reload = () => {
    setState((current) => ({ ...current, loading: true }));
    accountApi
      .profile()
      .then((response) => setState({ profile: response.profile, policy: response.policy, loading: false }))
      .catch((error) => setState({ error: errorText(error), loading: false }));
  };
  useEffect(reload, []);
  return { ...state, reload };
}

export function PasswordChangeCard({ policy, forced, onChanged }: { policy?: PasswordRules; forced?: boolean; onChanged?: () => void }) {
  const { tx } = useI18n();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const rules = policy || { passwordMinLength: 8, passwordRequireMixed: false, passwordExpiryDays: 0, requireMfaForAdmins: false };
  const problem = next ? passwordProblem(next, rules) : null;
  const problemText = problem?.startsWith("min:")
    ? tx("至少 {n} 个字符", "At least {n} characters", { n: problem.slice(4) })
    : problem === "mixed"
      ? tx("需同时包含字母和数字", "Must contain letters and digits")
      : "";
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (next !== confirm) {
      setMessage({ ok: false, text: tx("两次输入的新密码不一致", "The new passwords do not match") });
      return;
    }
    if (problem) {
      setMessage({ ok: false, text: problemText });
      return;
    }
    setBusy(true);
    setMessage(null);
    try {
      await accountApi.changePassword(current, next);
      setCurrent("");
      setNext("");
      setConfirm("");
      setMessage({ ok: true, text: tx("密码已修改，其他设备上的登录已退出。", "Password changed. Other sessions were signed out.") });
      onChanged?.();
    } catch (error) {
      setMessage({ ok: false, text: errorText(error) });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><KeyRound className="h-4 w-4" />{tx("修改密码", "Change password")}</CardTitle>
        <CardDescription>
          {forced
            ? tx("管理员要求你设置新密码，或密码已超过有效期。完成后才能继续使用面板。", "An administrator requires a new password, or yours has expired. Set one to continue.")
            : tx("修改后会退出你在其他设备上的登录。", "Changing it signs you out everywhere else.")}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form className="grid gap-3 md:max-w-md" onSubmit={submit}>
          <Input className={`w-auto ${input}`} type="password" autoComplete="current-password" required value={current} onChange={(e) => setCurrent(e.target.value)} placeholder={tx("当前密码", "Current password")} aria-label={tx("当前密码", "Current password")} />
          <Input className={`w-auto ${input}`} type="password" autoComplete="new-password" required value={next} onChange={(e) => setNext(e.target.value)} placeholder={tx("新密码", "New password")} aria-label={tx("新密码", "New password")} aria-invalid={Boolean(problem)} />
          <Input className={`w-auto ${input}`} type="password" autoComplete="new-password" required value={confirm} onChange={(e) => setConfirm(e.target.value)} placeholder={tx("再次输入新密码", "Repeat new password")} aria-label={tx("再次输入新密码", "Repeat new password")} />
          <p className="text-xs text-muted-foreground">
            {tx("要求：至少 {n} 位", "Rules: at least {n} characters", { n: Math.max(8, rules.passwordMinLength) })}
            {rules.passwordRequireMixed ? tx("，包含字母和数字", ", letters and digits") : ""}
            {problemText && <span className="ml-2 text-destructive">{problemText}</span>}
          </p>
          <div><Button type="submit" disabled={busy}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存新密码", "Save new password")}</Button></div>
          {message && <p role="status" className={`text-sm ${message.ok ? "text-emerald-600" : "text-destructive"}`}>{message.text}</p>}
        </form>
      </CardContent>
    </Card>
  );
}

/** A single sign-on or directory account: its password lives at the provider. */
function ExternalPasswordCard({ source }: { source: "oidc" | "ldap" }) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><KeyRound className="h-4 w-4" />{t("ssoSettings.accountHowTitle")}</CardTitle>
        <CardDescription>
          {source === "oidc"
            ? t("ssoSettings.accountOidc")
            : t("ssoSettings.accountLdap")}
        </CardDescription>
      </CardHeader>
    </Card>
  );
}

export function QrImage({ text }: { text: string }) {
  const [svg, setSvg] = useState("");
  useEffect(() => {
    let alive = true;
    import("qrcode-generator").then((module) => {
      const qrcode = (module as unknown as { default: typeof import("qrcode-generator") }).default ?? module;
      const code = (qrcode as unknown as (type: number, level: string) => { addData(d: string): void; make(): void; createSvgTag(o: { cellSize: number; margin: number; scalable?: boolean }): string })(0, "M");
      code.addData(text);
      code.make();
      if (alive) setSvg(code.createSvgTag({ cellSize: 4, margin: 2, scalable: true }));
    }).catch(() => setSvg(""));
    return () => { alive = false; };
  }, [text]);
  if (!svg) return null;
  return <div className="h-44 w-44 rounded-md border bg-white p-1 [&_svg]:h-full [&_svg]:w-full" dangerouslySetInnerHTML={{ __html: svg }} />;
}

export function MFACard({ profile, policy, onChanged, forced }: { profile: AccountProfile; policy?: PasswordRules; onChanged: () => void; forced?: boolean }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [setup, setSetup] = useState<{ secret: string; url: string } | null>(null);
  const [newCodes, setNewCodes] = useState<string[] | null>(null);
  const [code, setCode] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const adminMfaLocked = profile.role === "admin" && Boolean(policy?.requireMfaForAdmins);
  // A single sign-on account has no panel password: the session's recent
  // sign-in (or an identity check) stands in for it.
  const sso = profile.authSource === "oidc";
  const passwordLabel = profile.authSource === "ldap" ? t("ssoSettings.directoryPassword") : tx("当前密码", "Current password");
  async function run(action: () => Promise<unknown>, ok: string) {
    setBusy(true);
    setMessage(null);
    try {
      await action();
      setMessage({ ok: true, text: ok });
      return true;
    } catch (error) {
      setMessage({ ok: false, text: errorText(error) });
      return false;
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          {profile.mfaEnabled ? <ShieldCheck className="h-4 w-4 text-emerald-600" /> : <ShieldOff className="h-4 w-4" />}
          {tx("两步验证", "Two-factor authentication")}
          <Badge variant={profile.mfaEnabled ? "success" : "secondary"}>{profile.mfaEnabled ? tx("已开启", "On") : tx("未开启", "Off")}</Badge>
        </CardTitle>
        <CardDescription>
          {forced
            ? tx("安全策略要求管理员开启两步验证，完成后才能继续使用面板。", "The security policy requires administrators to enable two-factor authentication before continuing.")
            : tx("登录时除密码外还需输入身份验证器（如 Google Authenticator、Microsoft Authenticator、1Password）中的 6 位数字。", "Sign-in also asks for a 6-digit code from an authenticator app.")}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {!profile.mfaEnabled && !setup && !newCodes && (
          <form className="flex flex-wrap items-center gap-2" onSubmit={async (event) => {
            event.preventDefault();
            if ((!password && !sso) || busy) return;
            setBusy(true);
            setMessage(null);
            try {
              const result = await accountApi.mfaSetup(password);
              setPassword("");
              setSetup({ secret: result.secret, url: result.otpauthUrl });
            } catch (error) {
              setMessage({ ok: false, text: errorText(error) });
            } finally {
              setBusy(false);
            }
          }}>
            {!sso && <Input type="password" autoComplete="current-password" aria-label={passwordLabel} placeholder={profile.authSource === "ldap" ? t("ssoSettings.directoryPasswordFirst") : tx("输入当前密码后开始", "Enter your current password first")} value={password} onChange={(event) => setPassword(event.target.value)} className="h-9 w-full max-w-xs rounded-md border bg-background px-3 text-sm" />}
            <Button type="submit" disabled={busy || (!password && !sso)}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("开始设置", "Set up")}</Button>
          </form>
        )}
        {!profile.mfaEnabled && setup && (
          <div className="grid gap-4 md:grid-cols-[auto_1fr] md:items-start">
            <QrImage text={setup.url} />
            <div className="space-y-3 text-sm">
              <p>{tx("1. 用身份验证器扫描二维码，或手动输入密钥：", "1. Scan the QR code, or enter this key manually:")}</p>
              <div className="flex flex-wrap items-center gap-2">
                <code className="block break-all rounded-md bg-muted px-3 py-2 font-mono text-xs">{setup.secret.replace(/(.{4})/g, "$1 ").trim()}</code>
                <Button type="button" size="sm" variant="outline" onClick={() => void copyText(setup.secret).then(() => toast(t("usersExtra.mfaKeyCopied")))}>
                  <Copy className="h-3.5 w-3.5" />
                  {t("usersExtra.mfaCopyKey")}
                </Button>
              </div>
              <p>{tx("2. 输入应用中显示的 6 位数字完成绑定：", "2. Enter the 6-digit code shown in the app:")}</p>
              <form className="flex flex-wrap gap-2" onSubmit={async (event) => {
                event.preventDefault();
                if (busy || code.replace(/\s/g, "").length !== 6) return;
                let codes: string[] = [];
                if (await run(async () => { codes = (await accountApi.mfaEnable(code)).recoveryCodes || []; }, tx("两步验证已开启，下次登录生效。", "Two-factor authentication is on from the next sign-in."))) {
                  setSetup(null);
                  setCode("");
                  if (codes.length) setNewCodes(codes);
                  else onChanged();
                }
              }}>
                <Input className={`${input} w-40 font-mono`} inputMode="numeric" autoComplete="one-time-code" maxLength={7} value={code} onChange={(e) => setCode(e.target.value)} placeholder="123456" aria-label={tx("验证码", "Code")} />
                <Button type="submit" disabled={busy || code.replace(/\s/g, "").length !== 6}>{tx("确认开启", "Enable")}</Button>
                <Button type="button" variant="ghost" disabled={busy} onClick={() => { setSetup(null); setCode(""); setMessage(null); }}>{t("usersExtra.mfaCancel")}</Button>
              </form>
            </div>
          </div>
        )}
        {newCodes && <RecoveryCodesShow codes={newCodes} username={profile.username} onDone={() => { setNewCodes(null); onChanged(); }} />}
        {profile.mfaEnabled && !newCodes && (
          adminMfaLocked ? (
            <p className="text-xs text-muted-foreground">{t("usersExtra.mfaRequiredByPolicy")}</p>
          ) : (
            <form className="flex flex-wrap items-center gap-2" onSubmit={async (event) => {
              event.preventDefault();
              if ((!password && !sso) || busy) return;
              if (!(await confirm(t("usersExtra.mfaDisableConfirm"), { destructive: true }))) return;
              if (await run(() => accountApi.mfaDisable(password), tx("两步验证已关闭。", "Two-factor authentication is off."))) {
                setPassword("");
                onChanged();
              }
            }}>
              {!sso && <Input className={`${input} w-56`} type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder={tx("输入密码以关闭", "Password to turn off")} aria-label={passwordLabel} />}
              <Button type="submit" variant="outline" disabled={busy || (!password && !sso)}>{tx("关闭两步验证", "Turn off")}</Button>
            </form>
          )
        )}
        {profile.mfaEnabled && !newCodes && <RecoveryCodesSection profile={profile} onChanged={onChanged} />}
        {message && <p role="status" className={`text-sm ${message.ok ? "text-emerald-600" : "text-destructive"}`}>{message.text}</p>}
      </CardContent>
    </Card>
  );
}

export function SessionsTable({ sessions, onRevoke, busy }: { sessions: SessionInfo[]; onRevoke: (session: SessionInfo) => void; busy?: boolean }) {
  const { tx } = useI18n();
  return (
    <DataTable
      id="account-sessions"
      rows={sessions}
      rowKey={(session) => session.id}
      searchable={sessions.length > 8}
      emptyTitle={tx("没有有效的登录会话。", "No active sessions.")}
      columns={[
        { key: "device", header: tx("设备", "Device"), required: true, width: 220, value: (session) => describeAgent(session.userAgent), cell: (session) => <span title={session.userAgent}>{describeAgent(session.userAgent)}{session.current && <Badge className="ml-2" variant="success">{tx("当前", "This device")}</Badge>}</span> },
        { key: "address", header: tx("地址", "Address"), width: 130, value: (session) => session.clientIp || "", cell: (session) => <span className="font-mono text-xs">{session.clientIp || "—"}</span> },
        { key: "createdAt", header: tx("登录时间", "Signed in"), width: 200, value: (session) => session.createdAt, cell: (session) => formatDateTime(session.createdAt) },
        { key: "lastSeenAt", header: tx("最近活动", "Last active"), width: 200, value: (session) => session.lastSeenAt || "", cell: (session) => session.lastSeenAt ? formatDateTime(session.lastSeenAt) : "—" },
        { key: "expiresAt", header: tx("到期", "Expires"), width: 200, value: (session) => session.expiresAt, cell: (session) => formatDateTime(session.expiresAt) },
        { key: "actions", header: "", required: true, align: "right", width: 110, cell: (session) => !session.current && <Button size="sm" variant="outline" disabled={busy} onClick={() => onRevoke(session)}><LogOut className="h-3.5 w-3.5" />{tx("退出", "Sign out")}</Button> },
      ]}
    />
  );
}

function OwnSessionsCard() {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const reload = () => {
    accountApi
      .sessions()
      .then((r) => { setSessions(r.sessions || []); setMessage(""); })
      .catch((e) => setMessage(errorText(e)))
      .finally(() => setLoading(false));
  };
  useEffect(reload, []);
  async function act(action: () => Promise<unknown>, okToast?: string) {
    setBusy(true);
    setMessage("");
    try {
      await action();
      if (okToast) toast(okToast);
      reload();
    } catch (e) {
      setMessage(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><MonitorSmartphone className="h-4 w-4" />{tx("登录设备", "Signed-in devices")}</CardTitle>
        <CardDescription>{tx("发现不认识的设备时，立即将其退出并修改密码。", "If you see a device you don't recognize, sign it out and change your password.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {loading ? <LoadingState className="py-4" /> : <SessionsTable sessions={sessions} busy={busy} onRevoke={(s) => void act(() => accountApi.revokeSession(s.id))} />}
        {!loading && sessions.filter((s) => !s.current).length > 0 && (
          <Button variant="outline" disabled={busy} onClick={async () => {
            if (!(await confirm(t("usersExtra.signOutOthersConfirm"), { destructive: true }))) return;
            await act(() => accountApi.revokeOtherSessions(), t("usersExtra.signOutOthersDone"));
          }}>{tx("退出其他所有设备", "Sign out all other devices")}</Button>
        )}
        {message && <p className="text-sm text-destructive">{message}</p>}
      </CardContent>
    </Card>
  );
}

function OwnLoginsCard() {
  const { t } = useI18n();
  const [events, setEvents] = useState<LoginEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  useEffect(() => {
    accountApi
      .logins()
      .then((r) => { setEvents(r.events || []); setError(""); })
      .catch((e) => setError(errorText(e)))
      .finally(() => setLoading(false));
  }, []);
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4" />{t("usersExtra.ownLoginsTitle")}</CardTitle>
        <CardDescription>{t("usersExtra.ownLoginsDesc")}</CardDescription>
      </CardHeader>
      <CardContent>
        <DataTable
          id="own-logins"
          rows={events.map((event, index) => ({ ...event, key: `${event.at}-${index}` }))}
          rowKey={(event) => event.key}
          loading={loading}
          error={error || undefined}
          searchable={events.length > 8}
          emptyTitle={t("usersExtra.ownLoginsEmpty")}
          columns={[
            { key: "at", header: t("usersExtra.colTime"), width: 220, value: (event) => event.at, cell: (event) => <span className="text-xs">{formatDateTime(event.at)}</span> },
            { key: "action", header: t("usersExtra.colEvent"), required: true, value: (event) => event.action, cell: (event) => <span className="text-xs" title={event.action}>{auditActionName(event.action)}</span> },
            { key: "outcome", header: t("usersExtra.colResult"), width: 110, value: (event) => event.outcome, cell: (event) => <Badge variant={event.outcome === "success" ? "success" : "danger"}>{outcomeLabel(event.outcome)}</Badge> },
            { key: "from", header: t("usersExtra.colFrom"), width: 140, value: (event) => event.clientIp || "", cell: (event) => <span className="font-mono text-xs">{event.clientIp || "—"}</span> },
          ]}
        />
      </CardContent>
    </Card>
  );
}

type APIToken = { id: string; name: string; userId?: string; username: string; readOnly: boolean; hosts?: string[]; modules?: string[]; hint: string; createdAt: string; expiresAt?: string; lastUsedAt?: string };

// The modules a token can be limited to: the part of a host page's address
// after the host (operations/cron counts as cron), or a top-level area.
const TOKEN_MODULES = ["docker", "files", "database", "websites", "services", "cron", "software", "processes", "monitor", "storage", "network", "backups", "monitoring", "alert-center"];

// APITokensCard: personal tokens for scripts ("Authorization: Bearer spk_…"),
// acting as this account, optionally read-only. Admins can also audit all users' tokens.
function APITokensCard({ isAdmin = false }: { isAdmin?: boolean }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [tokens, setTokens] = useState<APIToken[]>([]);
  const [loading, setLoading] = useState(true);
  const [showAll, setShowAll] = useState(false);
  const [name, setName] = useState("");
  const [readOnly, setReadOnly] = useState(true);
  const [days, setDays] = useState(90);
  const [scopeHosts, setScopeHosts] = useState<string[]>([]);
  const [scopeModules, setScopeModules] = useState<string[]>([]);
  const [hostChoices, setHostChoices] = useState<{ id: string; name: string }[] | null>(null);
  const [secret, setSecret] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const reload = (all = showAll) => {
    setLoading(true);
    v8Api
      .call<{ tokens: APIToken[] }>("GET", all ? "/api/v8/account/api-tokens?all=1" : "/api/v8/account/api-tokens")
      .then((r) => { setTokens(r.tokens || []); setMessage(""); })
      .catch((e) => setMessage(errorText(e)))
      .finally(() => setLoading(false));
  };
  useEffect(() => { reload(showAll); }, [showAll]);
  function loadHostChoices() {
    if (hostChoices) return;
    v8Api
      .call<{ hosts?: { id: string; name?: string }[] }>("GET", "/api/v8/hosts")
      .then((r) => setHostChoices((r.hosts ?? []).map((h) => ({ id: h.id, name: h.name || h.id }))))
      .catch(() => setHostChoices([]));
  }
  const toggle = (list: string[], value: string) => (list.includes(value) ? list.filter((item) => item !== value) : [...list, value]);
  const hostName = (id: string) => hostChoices?.find((h) => h.id === id)?.name ?? id;
  async function create(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setMessage("");
    try {
      const response = await v8Api.call<{ secret: string }>("POST", "/api/v8/account/api-tokens", { name: name.trim(), readOnly, days, hosts: scopeHosts, modules: scopeModules });
      setSecret(response.secret);
      setName("");
      setScopeHosts([]);
      setScopeModules([]);
      reload(showAll);
    } catch (e) { setMessage(errorText(e)); } finally { setBusy(false); }
  }
  async function revoke(token: APIToken) {
    if (!(await confirm(tx("使用令牌「{name}」的脚本会立即失效，吊销后不能恢复。", "Scripts using the token \"{name}\" stop working at once; a revoked token cannot be restored.", { name: token.name }), { title: tx("吊销令牌？", "Revoke the token?"), confirmLabel: tx("吊销", "Revoke"), destructive: true }))) return;
    setBusy(true);
    setMessage("");
    try {
      await v8Api.call("DELETE", `/api/v8/account/api-tokens/${encodeURIComponent(token.id)}`);
      toast(t("usersExtra.tokenRevoked"));
      reload(showAll);
    } catch (e) { setMessage(errorText(e)); } finally { setBusy(false); }
  }
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle className="flex items-center gap-2"><KeyRound className="h-4 w-4" />{tx("API 令牌", "API tokens")}</CardTitle>
          {isAdmin && (
            <Button type="button" size="sm" variant="outline" onClick={() => setShowAll((v) => !v)}>
              {showAll ? t("usersExtra.myTokensToggle") : t("usersExtra.allTokensToggle")}
            </Button>
          )}
        </div>
        <CardDescription>{tx("给脚本或第三方工具调用面板 API 用：请求头带 Authorization: Bearer <令牌>，以你的账号身份执行。只读令牌只能读取。令牌只在创建时显示一次，面板只保存其摘要。", "For scripts and tools calling the panel API: send Authorization: Bearer <token> and it acts as your account. Read-only tokens can only read. A token is shown once, when created; the panel keeps only its digest.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {secret && (
          <div className="space-y-1.5 rounded-md border border-warning/40 bg-warning/5 p-3 text-sm">
            <p className="font-medium">{tx("新令牌（只显示这一次，请立即保存）", "New token (shown only now; save it)")}</p>
            <div className="flex items-center gap-2"><code className="min-w-0 flex-1 break-all rounded bg-background p-2 text-xs">{secret}</code><Button size="sm" variant="outline" onClick={() => void copyText(secret).then(() => toast(t("usersExtra.tokenCopied")))}><Copy className="h-3.5 w-3.5" />{tx("复制", "Copy")}</Button></div>
            <Button size="sm" variant="ghost" onClick={() => setSecret("")}>{tx("我已保存", "I saved it")}</Button>
          </div>
        )}
        <form className="flex flex-wrap items-center gap-2" onSubmit={(event) => void create(event)}>
          <Input className={`${input} min-w-0 flex-1 basis-48`} value={name} maxLength={64} placeholder={tx("用途，例如：备份脚本", "Purpose, e.g. backup script")} onChange={(event) => setName(event.target.value)} />
          <Select className="w-auto h-10 rounded-md border bg-background px-2 text-sm" value={days} onChange={(event) => setDays(Number(event.target.value))} aria-label={tx("有效期", "Expires")}>
            <option value={30}>{tx("30 天", "30 days")}</option><option value={90}>{tx("90 天", "90 days")}</option><option value={365}>{tx("1 年", "1 year")}</option><option value={0}>{tx("永不过期", "Never")}</option>
          </Select>
          <label className="flex items-center gap-1.5 text-sm"><Checkbox checked={readOnly} onChange={(event) => setReadOnly(event.target.checked)} />{tx("只读", "Read-only")}</label>
          <Button type="submit" disabled={busy || !name.trim()}>{tx("创建令牌", "Create token")}</Button>
          <details className="basis-full rounded-md border px-3 py-2 text-sm" onToggle={(event) => { if ((event.target as HTMLDetailsElement).open) loadHostChoices(); }}>
            <summary className="cursor-pointer select-none">{t("usersExtra.tokenScope")}{scopeHosts.length + scopeModules.length > 0 ? ` · ${scopeHosts.length + scopeModules.length}` : ""}</summary>
            <p className="mt-1 text-xs text-muted-foreground">{t("usersExtra.tokenScopeHint")}</p>
            <p className="mt-2 text-xs font-medium">{t("usersExtra.tokenScopeHosts")}</p>
            {hostChoices === null ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : hostChoices.length === 0 ? (
              <p className="text-xs text-muted-foreground">{t("usersExtra.tokenScopeNoHosts")}</p>
            ) : (
              <div className="flex flex-wrap gap-x-3 gap-y-1">
                {hostChoices.map((host) => (
                  <label key={host.id} className="flex items-center gap-1.5"><Checkbox checked={scopeHosts.includes(host.id)} onChange={() => setScopeHosts((list) => toggle(list, host.id))} />{host.name}</label>
                ))}
              </div>
            )}
            <p className="mt-2 text-xs font-medium">{t("usersExtra.tokenScopeModules")}</p>
            <div className="flex flex-wrap gap-x-3 gap-y-1">
              {TOKEN_MODULES.map((module) => (
                <label key={module} className="flex items-center gap-1.5 font-mono text-xs"><Checkbox checked={scopeModules.includes(module)} onChange={() => setScopeModules((list) => toggle(list, module))} />{module}</label>
              ))}
            </div>
          </details>
        </form>
        {loading ? (
          <Loader2 className="h-4 w-4 animate-spin" />
        ) : tokens.length > 0 ? (
          <ul className="divide-y rounded-md border text-sm">
            {tokens.map((token) => {
              const expired = Boolean(token.expiresAt && new Date(token.expiresAt).getTime() <= Date.now());
              return (
                <li key={token.id} className="flex flex-wrap items-center gap-2 px-3 py-2">
                  <span className="font-medium">{token.name}</span>
                  {showAll && token.username && <Badge variant="outline">{token.username}</Badge>}
                  <code className="text-xs text-muted-foreground">{token.hint}…</code>
                  {token.readOnly ? <Badge variant="secondary">{tx("只读", "Read-only")}</Badge> : <Badge variant="warning">{tx("读写", "Read-write")}</Badge>}
                  {(token.hosts?.length ?? 0) > 0 && <Badge variant="outline" title={t("usersExtra.tokenScopeTitle", { hosts: (token.hosts ?? []).map(hostName).join(", ") })}>{t("usersExtra.tokenScopeHostsBadge", { n: token.hosts?.length ?? 0 })}</Badge>}
                  {(token.modules?.length ?? 0) > 0 && <Badge variant="outline">{t("usersExtra.tokenScopeModulesBadge", { list: (token.modules ?? []).join(", ") })}</Badge>}
                  {expired && <Badge variant="danger">{t("usersExtra.tokenExpired")}</Badge>}
                  <span className="min-w-0 flex-1 text-xs text-muted-foreground">{tx("创建于", "created")} {formatDateTime(token.createdAt)}{token.expiresAt ? ` · ${tx("到期", "expires")} ${formatDateTime(token.expiresAt)}` : ""}{token.lastUsedAt ? ` · ${tx("最近使用", "last used")} ${formatDateTime(token.lastUsedAt)}` : ` · ${tx("未使用", "never used")}`}</span>
                  <Button size="sm" variant="ghost" disabled={busy} aria-label={tx("吊销", "Revoke")} onClick={() => void revoke(token)}><Trash2 className="h-3.5 w-3.5" /></Button>
                </li>
              );
            })}
          </ul>
        ) : null}
        {message && <p className="text-sm text-destructive">{message}</p>}
      </CardContent>
    </Card>
  );
}

function ProfileCard({ profile, onSaved }: { profile: AccountProfile; onSaved: () => void }) {
  const { t, tx } = useI18n();
  const [displayName, setDisplayName] = useState(profile.displayName);
  useEffect(() => setDisplayName(profile.displayName), [profile.displayName]);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const roleLabel = profile.role === "admin" ? tx("管理员", "Administrator") : profile.role === "readonly" ? tx("只读用户", "Read-only") : profile.role === "auditor" ? t("userInvites.roleAuditor") : profile.role === "user" ? tx("普通用户", "User") : tx("运维人员", "Operator");
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><UserRound className="h-4 w-4" />{tx("个人资料", "Profile")}</CardTitle>
        <CardDescription>{profile.username} · {roleLabel}{profile.lastLoginAt ? ` · ${tx("上次登录", "Last sign-in")} ${formatDateTime(profile.lastLoginAt)}` : ""}</CardDescription>
      </CardHeader>
      <CardContent>
        <form className="grid gap-3 md:max-w-xl md:grid-cols-2" onSubmit={async (event) => {
          event.preventDefault();
          setBusy(true);
          setMessage(null);
          try {
            await accountApi.updateProfile({ displayName });
            setMessage({ ok: true, text: tx("已保存", "Saved") });
            onSaved();
          } catch (error) {
            setMessage({ ok: false, text: errorText(error) });
          } finally {
            setBusy(false);
          }
        }}>
          <Field label={tx("显示名称", "Display name")}><Input className={`${input}`} maxLength={64} value={displayName} onChange={(e) => setDisplayName(e.target.value)} /></Field>
          <div className="flex items-center gap-3 md:col-span-2">
            <Button type="submit" disabled={busy}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存", "Save")}</Button>
            {profile.passwordExpiresAt && <span className="text-xs text-muted-foreground">{tx("密码到期：", "Password expires: ")}{formatDateTime(profile.passwordExpiresAt)}</span>}
            {message && <span role="status" className={`text-sm ${message.ok ? "text-emerald-600" : "text-destructive"}`}>{message.text}</span>}
          </div>
        </form>
      </CardContent>
    </Card>
  );
}

/** Settings → My account. */
export function AccountSection() {
  const { tx } = useI18n();
  const account = useAccountProfile();
  if (account.loading && !account.profile) return <LoadingState />;
  if (!account.profile) return <p className="text-sm text-destructive">{account.error || tx("无法读取账号信息", "Could not load the account")}</p>;
  return (
    <div className="space-y-6">
      <ProfileCard profile={account.profile} onSaved={account.reload} />
      <EmailCard profile={account.profile} onChanged={account.reload} />
      {account.profile.authSource ? <ExternalPasswordCard source={account.profile.authSource} /> : <PasswordChangeCard policy={account.policy} onChanged={account.reload} />}
      <MFACard profile={account.profile} policy={account.policy} onChanged={account.reload} />
      <PasskeysCard />
      <OwnSessionsCard />
      <OwnLoginsCard />
      <APITokensCard isAdmin={account.profile.role === "admin"} />
    </div>
  );
}
