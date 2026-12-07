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
import "@/i18n/pages/account-settings";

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
  const { t } = useI18n();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const rules = policy || { passwordMinLength: 8, passwordRequireMixed: false, passwordExpiryDays: 0, requireMfaForAdmins: false };
  const problem = next ? passwordProblem(next, rules) : null;
  const problemText = problem?.startsWith("min:")
    ? t("accountSettings.atLeastCharacters", { n: problem.slice(4) })
    : problem === "mixed"
      ? t("accountSettings.mustContainLettersAnd")
      : "";
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (next !== confirm) {
      setMessage({ ok: false, text: t("accountSettings.theNewPasswordsDo") });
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
      setMessage({ ok: true, text: t("accountSettings.passwordChangedOtherSessions") });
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
        <CardTitle className="flex items-center gap-2"><KeyRound className="h-4 w-4" />{t("accountSettings.changePassword")}</CardTitle>
        <CardDescription>
          {forced
            ? t("accountSettings.anAdministratorRequiresA")
            : t("accountSettings.changingItSignsYou")}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form className="grid gap-3 md:max-w-md" onSubmit={submit}>
          <Input className={`w-auto ${input}`} type="password" autoComplete="current-password" required value={current} onChange={(e) => setCurrent(e.target.value)} placeholder={t("accountSettings.currentPassword")} aria-label={t("accountSettings.currentPassword")} />
          <Input className={`w-auto ${input}`} type="password" autoComplete="new-password" required value={next} onChange={(e) => setNext(e.target.value)} placeholder={t("accountSettings.newPassword")} aria-label={t("accountSettings.newPassword")} aria-invalid={Boolean(problem)} />
          <Input className={`w-auto ${input}`} type="password" autoComplete="new-password" required value={confirm} onChange={(e) => setConfirm(e.target.value)} placeholder={t("accountSettings.repeatNewPassword")} aria-label={t("accountSettings.repeatNewPassword")} />
          <p className="text-xs text-muted-foreground">
            {t("accountSettings.rulesAtLeastCharacters", { n: Math.max(8, rules.passwordMinLength) })}
            {rules.passwordRequireMixed ? t("accountSettings.lettersAndDigits") : ""}
            {problemText && <span className="ml-2 text-destructive">{problemText}</span>}
          </p>
          <div><Button type="submit" disabled={busy}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("accountSettings.saveNewPassword")}</Button></div>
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
  const { t } = useI18n();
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
  const passwordLabel = profile.authSource === "ldap" ? t("ssoSettings.directoryPassword") : t("accountSettings.currentPassword");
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
          {t("accountSettings.twoFactorAuthentication")}
          <Badge variant={profile.mfaEnabled ? "success" : "secondary"}>{profile.mfaEnabled ? t("accountSettings.on") : t("accountSettings.off")}</Badge>
        </CardTitle>
        <CardDescription>
          {forced
            ? t("accountSettings.theSecurityPolicyRequires")
            : t("accountSettings.signInAlsoAsks")}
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
            {!sso && <Input type="password" autoComplete="current-password" aria-label={passwordLabel} placeholder={profile.authSource === "ldap" ? t("ssoSettings.directoryPasswordFirst") : t("accountSettings.enterYourCurrentPassword")} value={password} onChange={(event) => setPassword(event.target.value)} className="h-9 w-full max-w-xs rounded-md border bg-background px-3 text-sm" />}
            <Button type="submit" disabled={busy || (!password && !sso)}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("accountSettings.setUp")}</Button>
          </form>
        )}
        {!profile.mfaEnabled && setup && (
          <div className="grid gap-4 md:grid-cols-[auto_1fr] md:items-start">
            <QrImage text={setup.url} />
            <div className="space-y-3 text-sm">
              <p>{t("accountSettings.n1ScanTheQr")}</p>
              <div className="flex flex-wrap items-center gap-2">
                <code className="block break-all rounded-md bg-muted px-3 py-2 font-mono text-xs">{setup.secret.replace(/(.{4})/g, "$1 ").trim()}</code>
                <Button type="button" size="sm" variant="outline" onClick={() => void copyText(setup.secret).then(() => toast(t("usersExtra.mfaKeyCopied")))}>
                  <Copy className="h-3.5 w-3.5" />
                  {t("usersExtra.mfaCopyKey")}
                </Button>
              </div>
              <p>{t("accountSettings.n2EnterThe6")}</p>
              <form className="flex flex-wrap gap-2" onSubmit={async (event) => {
                event.preventDefault();
                if (busy || code.replace(/\s/g, "").length !== 6) return;
                let codes: string[] = [];
                if (await run(async () => { codes = (await accountApi.mfaEnable(code)).recoveryCodes || []; }, t("accountSettings.twoFactorAuthenticationIs"))) {
                  setSetup(null);
                  setCode("");
                  if (codes.length) setNewCodes(codes);
                  else onChanged();
                }
              }}>
                <Input className={`${input} w-40 font-mono`} inputMode="numeric" autoComplete="one-time-code" maxLength={7} value={code} onChange={(e) => setCode(e.target.value)} placeholder="123456" aria-label={t("accountSettings.code")} />
                <Button type="submit" disabled={busy || code.replace(/\s/g, "").length !== 6}>{t("accountSettings.enable")}</Button>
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
              if (await run(() => accountApi.mfaDisable(password), t("accountSettings.twoFactorAuthenticationIs2"))) {
                setPassword("");
                onChanged();
              }
            }}>
              {!sso && <Input className={`${input} w-56`} type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder={t("accountSettings.passwordToTurnOff")} aria-label={passwordLabel} />}
              <Button type="submit" variant="outline" disabled={busy || (!password && !sso)}>{t("accountSettings.turnOff")}</Button>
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
  const { t } = useI18n();
  return (
    <DataTable
      id="account-sessions"
      rows={sessions}
      rowKey={(session) => session.id}
      searchable={sessions.length > 8}
      emptyTitle={t("accountSettings.noActiveSessions")}
      columns={[
        { key: "device", header: t("accountSettings.device"), required: true, width: 220, value: (session) => describeAgent(session.userAgent), cell: (session) => <span title={session.userAgent}>{describeAgent(session.userAgent)}{session.current && <Badge className="ml-2" variant="success">{t("accountSettings.thisDevice")}</Badge>}</span> },
        { key: "address", header: t("accountSettings.address"), width: 130, value: (session) => session.clientIp || "", cell: (session) => <span className="font-mono text-xs">{session.clientIp || "—"}</span> },
        { key: "createdAt", header: t("accountSettings.signedIn"), width: 200, value: (session) => session.createdAt, cell: (session) => formatDateTime(session.createdAt) },
        { key: "lastSeenAt", header: t("accountSettings.lastActive"), width: 200, value: (session) => session.lastSeenAt || "", cell: (session) => session.lastSeenAt ? formatDateTime(session.lastSeenAt) : "—" },
        { key: "expiresAt", header: t("accountSettings.expires"), width: 200, value: (session) => session.expiresAt, cell: (session) => formatDateTime(session.expiresAt) },
        { key: "actions", header: "", required: true, align: "right", width: 110, cell: (session) => !session.current && <Button size="sm" variant="outline" disabled={busy} onClick={() => onRevoke(session)}><LogOut className="h-3.5 w-3.5" />{t("accountSettings.signOut")}</Button> },
      ]}
    />
  );
}

function OwnSessionsCard() {
  const { t } = useI18n();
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
        <CardTitle className="flex items-center gap-2"><MonitorSmartphone className="h-4 w-4" />{t("accountSettings.signedInDevices")}</CardTitle>
        <CardDescription>{t("accountSettings.ifYouSeeA")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {loading ? <LoadingState className="py-4" /> : <SessionsTable sessions={sessions} busy={busy} onRevoke={(s) => void act(() => accountApi.revokeSession(s.id))} />}
        {!loading && sessions.filter((s) => !s.current).length > 0 && (
          <Button variant="outline" disabled={busy} onClick={async () => {
            if (!(await confirm(t("usersExtra.signOutOthersConfirm"), { destructive: true }))) return;
            await act(() => accountApi.revokeOtherSessions(), t("usersExtra.signOutOthersDone"));
          }}>{t("accountSettings.signOutAllOther")}</Button>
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
  const { t } = useI18n();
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
    if (!(await confirm(t("accountSettings.scriptsUsingTheToken", { name: token.name }), { title: t("accountSettings.revokeTheToken"), confirmLabel: t("accountSettings.revoke"), destructive: true }))) return;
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
          <CardTitle className="flex items-center gap-2"><KeyRound className="h-4 w-4" />{t("accountSettings.apiTokens")}</CardTitle>
          {isAdmin && (
            <Button type="button" size="sm" variant="outline" onClick={() => setShowAll((v) => !v)}>
              {showAll ? t("usersExtra.myTokensToggle") : t("usersExtra.allTokensToggle")}
            </Button>
          )}
        </div>
        <CardDescription>{t("accountSettings.forScriptsAndTools")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {secret && (
          <div className="space-y-1.5 rounded-md border border-warning/40 bg-warning/5 p-3 text-sm">
            <p className="font-medium">{t("accountSettings.newTokenShownOnly")}</p>
            <div className="flex items-center gap-2"><code className="min-w-0 flex-1 break-all rounded bg-background p-2 text-xs">{secret}</code><Button size="sm" variant="outline" onClick={() => void copyText(secret).then(() => toast(t("usersExtra.tokenCopied")))}><Copy className="h-3.5 w-3.5" />{t("accountSettings.copy")}</Button></div>
            <Button size="sm" variant="ghost" onClick={() => setSecret("")}>{t("accountSettings.iSavedIt")}</Button>
          </div>
        )}
        <form className="flex flex-wrap items-center gap-2" onSubmit={(event) => void create(event)}>
          <Input className={`${input} min-w-0 flex-1 basis-48`} value={name} maxLength={64} placeholder={t("accountSettings.purposeEGBackup")} onChange={(event) => setName(event.target.value)} />
          <Select className="w-auto h-10 rounded-md border bg-background px-2 text-sm" value={days} onChange={(event) => setDays(Number(event.target.value))} aria-label={t("accountSettings.expires2")}>
            <option value={30}>{t("accountSettings.n30Days")}</option><option value={90}>{t("accountSettings.n90Days")}</option><option value={365}>{t("accountSettings.n1Year")}</option><option value={0}>{t("accountSettings.never")}</option>
          </Select>
          <label className="flex items-center gap-1.5 text-sm"><Checkbox checked={readOnly} onChange={(event) => setReadOnly(event.target.checked)} />{t("accountSettings.readOnly")}</label>
          <Button type="submit" disabled={busy || !name.trim()}>{t("accountSettings.createToken")}</Button>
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
                  {token.readOnly ? <Badge variant="secondary">{t("accountSettings.readOnly")}</Badge> : <Badge variant="warning">{t("accountSettings.readWrite")}</Badge>}
                  {(token.hosts?.length ?? 0) > 0 && <Badge variant="outline" title={t("usersExtra.tokenScopeTitle", { hosts: (token.hosts ?? []).map(hostName).join(", ") })}>{t("usersExtra.tokenScopeHostsBadge", { n: token.hosts?.length ?? 0 })}</Badge>}
                  {(token.modules?.length ?? 0) > 0 && <Badge variant="outline">{t("usersExtra.tokenScopeModulesBadge", { list: (token.modules ?? []).join(", ") })}</Badge>}
                  {expired && <Badge variant="danger">{t("usersExtra.tokenExpired")}</Badge>}
                  <span className="min-w-0 flex-1 text-xs text-muted-foreground">{t("accountSettings.created")} {formatDateTime(token.createdAt)}{token.expiresAt ? ` · ${t("accountSettings.expires3")} ${formatDateTime(token.expiresAt)}` : ""}{token.lastUsedAt ? ` · ${t("accountSettings.lastUsed")} ${formatDateTime(token.lastUsedAt)}` : ` · ${t("accountSettings.neverUsed")}`}</span>
                  <Button size="sm" variant="ghost" disabled={busy} aria-label={t("accountSettings.revoke")} onClick={() => void revoke(token)}><Trash2 className="h-3.5 w-3.5" /></Button>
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
  const { t } = useI18n();
  const [displayName, setDisplayName] = useState(profile.displayName);
  useEffect(() => setDisplayName(profile.displayName), [profile.displayName]);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const roleLabel = profile.role === "admin" ? t("accountSettings.administrator") : profile.role === "readonly" ? t("accountSettings.readOnly2") : profile.role === "auditor" ? t("userInvites.roleAuditor") : profile.role === "user" ? t("accountSettings.user") : t("accountSettings.operator");
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><UserRound className="h-4 w-4" />{t("accountSettings.profile")}</CardTitle>
        <CardDescription>{profile.username} · {roleLabel}{profile.lastLoginAt ? ` · ${t("accountSettings.lastSignIn")} ${formatDateTime(profile.lastLoginAt)}` : ""}</CardDescription>
      </CardHeader>
      <CardContent>
        <form className="grid gap-3 md:max-w-xl md:grid-cols-2" onSubmit={async (event) => {
          event.preventDefault();
          setBusy(true);
          setMessage(null);
          try {
            await accountApi.updateProfile({ displayName });
            setMessage({ ok: true, text: t("accountSettings.saved") });
            onSaved();
          } catch (error) {
            setMessage({ ok: false, text: errorText(error) });
          } finally {
            setBusy(false);
          }
        }}>
          <Field label={t("accountSettings.displayName")}><Input className={`${input}`} maxLength={64} value={displayName} onChange={(e) => setDisplayName(e.target.value)} /></Field>
          <div className="flex items-center gap-3 md:col-span-2">
            <Button type="submit" disabled={busy}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("accountSettings.save")}</Button>
            {profile.passwordExpiresAt && <span className="text-xs text-muted-foreground">{t("accountSettings.passwordExpires")}{formatDateTime(profile.passwordExpiresAt)}</span>}
            {message && <span role="status" className={`text-sm ${message.ok ? "text-emerald-600" : "text-destructive"}`}>{message.text}</span>}
          </div>
        </form>
      </CardContent>
    </Card>
  );
}

/** Settings → My account. */
export function AccountSection() {
  const { t } = useI18n();
  const account = useAccountProfile();
  if (account.loading && !account.profile) return <LoadingState />;
  if (!account.profile) return <p className="text-sm text-destructive">{account.error || t("accountSettings.couldNotLoadThe")}</p>;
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
