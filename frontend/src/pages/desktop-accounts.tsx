import { useCallback, useEffect, useState } from "react";
import { CheckCircle2, KeyRound, Loader2, Plus, RefreshCw, Trash2, UserRound, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import "@/i18n/pages/desktop-accounts";

type Account = { name: string; enabled: boolean; managed: boolean; remoteGroup?: boolean };
type Desktop = { session: string; xrdp: boolean; install?: "running" | "done" | "failed" | ""; installTail?: string; fullDesktop: boolean; installAvailable: boolean };
type Overview = { platform: "windows" | "linux"; edition?: string; rdpOff?: boolean; accounts: Account[]; desktop?: Desktop };
type Test = { name: string; password: string; result?: { valid: boolean; message: string }; busy?: boolean };

const field = "h-9 w-full rounded-lg border bg-background px-2.5 text-sm";

/** Sign-in accounts for the remote desktop: create one, test it, then use it
 * to connect. The panel can manage them because it already controls the host
 * through the Agent or SSH. */
export function DesktopAccounts({ hostId, protocol, onUse, hideInstall = false }: { hostId: string; protocol: "rdp" | "vnc"; onUse: (name: string, password: string, windows: boolean) => void; hideInstall?: boolean }) {
  return <HostDesktopAccounts key={hostId} hostId={hostId} protocol={protocol} onUse={onUse} hideInstall={hideInstall} />;
}

function HostDesktopAccounts({ hostId, protocol, onUse, hideInstall }: { hostId: string; protocol: "rdp" | "vnc"; onUse: (name: string, password: string, windows: boolean) => void; hideInstall: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [overview, setOverview] = useState<Overview | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [draft, setDraft] = useState<{ name: string; password: string; again: string } | null>(null);
  const [test, setTest] = useState<Test | null>(null);
  const [reset, setReset] = useState<{ name: string; password: string } | null>(null);

  const load = useCallback(async () => {
    setError("");
    try {
      const response = await v8Api.call<{ overview: Overview }>("POST", "/api/v8/desktop/accounts", { hostId });
      setOverview(response.overview);
    } catch (value) {
      setOverview(null);
      setError(errorMessage(value, t));
    }
  }, [hostId, t]);
  useEffect(() => { setOverview(null); setTest(null); setDraft(null); void load(); }, [load]);
  const installing = overview?.desktop?.install === "running";
  useEffect(() => {
    if (!installing) return;
    const timer = window.setInterval(() => void load(), 8000);
    return () => window.clearInterval(timer);
  }, [installing, load]);

  const windows = overview?.platform === "windows";
  const home = windows && /home|家庭/i.test(overview?.edition || "");
  const passwordRule = windows ? t("desktopAccounts.n864CharactersWith") : t("desktopAccounts.n864Characters");

  async function run(name: string, action: () => Promise<unknown>, done: string) {
    setBusy(name);
    try {
      await action();
      toast(done);
      await load();
      return true;
    } catch (value) {
      toast(t("desktopAccounts.actionFailed"), errorMessage(value, t));
      return false;
    } finally {
      setBusy("");
    }
  }

  async function create() {
    if (!draft) return;
    if (draft.password !== draft.again) { toast(t("desktopAccounts.thePasswordsDoNot")); return; }
    const ok = await run("create", () => v8Api.call("POST", "/api/v8/desktop/accounts/create", { hostId, name: draft.name.trim(), password: draft.password }), t("desktopAccounts.accountCreated"));
    if (ok) {
      setTest({ name: draft.name.trim(), password: draft.password });
      setDraft(null);
    }
  }

  async function runTest() {
    if (!test) return;
    setTest({ ...test, busy: true, result: undefined });
    try {
      const response = await v8Api.call<{ result: { valid: boolean; message: string } }>("POST", "/api/v8/desktop/accounts/test", { hostId, name: test.name, password: test.password });
      setTest({ ...test, busy: false, result: response.result });
    } catch (value) {
      setTest({ ...test, busy: false, result: { valid: false, message: errorMessage(value, t) } });
    }
  }

  return (
    <div className="space-y-3 rounded-xl border border-border/70 p-4" data-ai-avoid-ai>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <p className="flex items-center gap-2 text-sm font-semibold"><UserRound className="h-4 w-4" />{t("desktopAccounts.desktopSignInAccounts")}</p>
          <p className="mt-0.5 text-xs text-muted-foreground">
            {!overview ? t("desktopAccounts.loading") : windows ? (home ? t("desktopAccounts.noRdpServerSo", { e: overview.edition || "Windows" }) : t("desktopAccounts.nativeRdp3389Sign", { e: overview.edition || "Windows" })) : protocol === "rdp" ? t("desktopAccounts.linuxXrdpRdpSign") : t("desktopAccounts.linuxVncUsesIts")}
          </p>
        </div>
        <div className="flex gap-1.5">
          <Button size="sm" variant="ghost" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{t("common.refresh")}</Button>
          <Button size="sm" variant="outline" onClick={() => setDraft({ name: "", password: "", again: "" })} disabled={!overview}><Plus className="h-3.5 w-3.5" />{t("desktopAccounts.newAccount")}</Button>
        </div>
      </div>

      {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2.5 text-xs text-destructive">{error}</p>}
      {windows && overview?.rdpOff && !home && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-warning/40 bg-warning/10 p-2.5 text-xs">
          <span>{t("desktopAccounts.remoteDesktopRdpIs")}</span>
          <Button size="sm" onClick={() => void run("rdp", () => v8Api.call("POST", "/api/v8/desktop/rdp-enable", { hostId }), t("desktopAccounts.remoteDesktopTurnedOn"))} disabled={Boolean(busy)}>{busy === "rdp" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t("desktopAccounts.turnOnRdp")}</Button>
        </div>
      )}

      {!hideInstall && overview?.desktop && (overview.desktop.installAvailable || installing || overview.desktop.install === "failed") && (
        <div className={cn("space-y-2 rounded-lg border p-2.5 text-xs", installing ? "border-primary/40 bg-primary/5" : "border-warning/40 bg-warning/10")}>
          {installing ? (
            <p className="flex items-center gap-2"><Loader2 className="h-3.5 w-3.5 animate-spin" />{t("desktopAccounts.installingTheXfceDesktop")}<span className="truncate font-mono text-muted-foreground">{overview.desktop.installTail}</span></p>
          ) : (
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span>
                {!overview.desktop.xrdp ? t("desktopAccounts.xrdpIsNotInstalled") : overview.desktop.session === "xterm" ? t("desktopAccounts.thereIsNoDesktop") : t("desktopAccounts.thereIsNoDesktop2")}
                {overview.desktop.install === "failed" && <span className="mt-1 block text-destructive">{t("desktopAccounts.theLastInstallFailed", { l: overview.desktop.installTail || "—" })}</span>}
              </span>
              <Button size="sm" disabled={Boolean(busy)} onClick={async () => { if (await confirm(t("desktopAccounts.installsXfceCjkFonts"), { title: t("desktopAccounts.installADesktop"), confirmLabel: t("desktopAccounts.install") })) void run("install", () => v8Api.call("POST", "/api/v8/desktop/desktop-install", { hostId }), t("desktopAccounts.desktopInstallationStarted")); }}>{busy === "install" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t("desktopAccounts.installADesktop2")}</Button>
            </div>
          )}
        </div>
      )}

      {draft && (
        <div className="grid gap-2 rounded-lg border bg-muted/20 p-3 sm:grid-cols-[1fr_1fr_1fr_auto] sm:items-end">
          <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("desktopAccounts.userName")}</span><Input autoFocus className={`w-auto ${field}`} autoComplete="off" value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value.trim() })} placeholder={windows ? "remote01" : "desktop01"} /></label>
          <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("desktopAccounts.password")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={draft.password} onChange={(event) => setDraft({ ...draft, password: event.target.value })} /></label>
          <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("desktopAccounts.confirm")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={draft.again} onChange={(event) => setDraft({ ...draft, again: event.target.value })} onKeyDown={(event) => { if (event.key === "Enter") void create(); }} /></label>
          <div className="flex gap-1.5"><Button size="sm" onClick={() => void create()} disabled={Boolean(busy) || !draft.name || draft.password.length < 8}>{busy === "create" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t("desktopAccounts.create")}</Button><Button size="sm" variant="ghost" onClick={() => setDraft(null)}>{t("desktopAccounts.cancel")}</Button></div>
          <p className="text-micro text-muted-foreground sm:col-span-4">{t("desktopAccounts.password2", { r: passwordRule })}{windows ? t("desktopAccounts.theAccountJoinsRemote") : t("desktopAccounts.onlyAHashOf")}</p>
        </div>
      )}

      {overview && (overview.accounts.length ? (
        <ul className="divide-y rounded-lg border">
          {overview.accounts.map((account) => (
            <li key={account.name} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
              <span className="font-medium">{account.name}</span>
              {account.managed ? <Badge variant="default">{t("desktopAccounts.panel")}</Badge> : <Badge variant="secondary">{t("desktopAccounts.existing")}</Badge>}
              {!account.enabled && <Badge variant="warning">{t("desktopAccounts.disabled")}</Badge>}
              {windows && account.remoteGroup && <Badge variant="outline">{t("desktopAccounts.rdpUsers")}</Badge>}
              <span className="ml-auto flex flex-wrap gap-1">
                <Button size="sm" variant="ghost" onClick={() => setTest({ name: account.name, password: "" })}><KeyRound className="h-3.5 w-3.5" />{t("desktopAccounts.testConnect")}</Button>
                {account.managed && <Button size="sm" variant="ghost" onClick={() => setReset({ name: account.name, password: "" })}>{t("desktopAccounts.password3")}</Button>}
                {account.managed && <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" disabled={Boolean(busy)} onClick={async () => { if (await confirm(windows ? t("desktopAccounts.deleteTheWindowsAccount", { n: account.name }) : t("desktopAccounts.deleteItsSessionsEnd", { n: account.name }), { title: t("desktopAccounts.deleteAccount"), confirmLabel: t("desktopAccounts.delete"), destructive: true })) void run(account.name, () => v8Api.call("POST", "/api/v8/desktop/accounts/delete", { hostId, name: account.name }), t("desktopAccounts.accountDeleted")); }}>{busy === account.name ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Trash2 className="h-3.5 w-3.5" />}</Button>}
              </span>
              {reset?.name === account.name && (
                <div className="flex w-full flex-wrap items-center gap-2 pt-1">
                  <Input autoFocus className={`w-auto ${cn(field, "max-w-xs")}`} type="password" autoComplete="new-password" placeholder={t("desktopAccounts.newPassword", { r: passwordRule })} value={reset.password} onChange={(event) => setReset({ ...reset, password: event.target.value })} />
                  <Button size="sm" disabled={reset.password.length < 8 || Boolean(busy)} onClick={async () => { if (await run(account.name, () => v8Api.call("POST", "/api/v8/desktop/accounts/password", { hostId, name: account.name, password: reset.password }), t("desktopAccounts.passwordChanged"))) { setTest({ name: account.name, password: reset.password }); setReset(null); } }}>{t("desktopAccounts.save")}</Button>
                  <Button size="sm" variant="ghost" onClick={() => setReset(null)}>{t("desktopAccounts.cancel")}</Button>
                </div>
              )}
              {test?.name === account.name && (
                <div className="w-full space-y-2 pt-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <Input autoFocus className={`w-auto ${cn(field, "max-w-xs")}`} type="password" autoComplete="current-password" placeholder={t("desktopAccounts.passwordOf", { n: account.name })} value={test.password} onChange={(event) => setTest({ name: test.name, password: event.target.value })} onKeyDown={(event) => { if (event.key === "Enter" && test.password) void runTest(); }} />
                    <Button size="sm" variant="outline" disabled={!test.password || test.busy} onClick={() => void runTest()}>{test.busy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t("desktopAccounts.test")}</Button>
                    {test.result?.valid && <Button size="sm" onClick={() => { onUse(test.name, test.password, windows); setTest(null); }}>{t("desktopAccounts.connectWithIt")}</Button>}
                    <Button size="sm" variant="ghost" onClick={() => setTest(null)}>{t("desktopAccounts.cancel")}</Button>
                  </div>
                  {test.result && <p className={cn("flex items-center gap-1.5 text-xs", test.result.valid ? "text-success" : "text-destructive")}>{test.result.valid ? <CheckCircle2 className="h-3.5 w-3.5" /> : <XCircle className="h-3.5 w-3.5" />}{test.result.message}</p>}
                </div>
              )}
            </li>
          ))}
        </ul>
      ) : <p className="rounded-lg border border-dashed p-4 text-center text-xs text-muted-foreground">{t("desktopAccounts.noSignInAccounts")}</p>)}
      {confirmDialog}
    </div>
  );
}
