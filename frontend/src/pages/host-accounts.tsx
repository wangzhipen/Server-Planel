import { LoadingState } from "@/components/ui/states";
import "@/i18n/pages/host-accounts";
import { useCallback, useEffect, useState } from "react";
import { FolderOpen, KeyRound, Loader2, Lock, Plus, RefreshCw, ShieldCheck, Trash2, Unlock, UserRound, Users } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useV8Query } from "@/hooks/use-v8-query";
import { cn } from "@/lib/utils";
import { useAppStore } from "@/stores/app-store";

type SudoMode = "none" | "password" | "nopasswd" | "group" | "root";
type SystemUser = { name: string; uid: number; gid: number; group: string; home: string; shell: string; comment: string; groups: string[]; locked: boolean; sudo: SudoMode; system: boolean; self?: boolean };
type SystemGroup = { name: string; gid: number; members: string[]; system: boolean };
type Accounts = { users: SystemUser[]; groups: SystemGroup[]; sudoGroup: string; shells: string[]; sudoReady: boolean };
type FTPAccount = { name: string; directory: string; readOnly: boolean; enabled: boolean };
type FTPStatus = { installed: boolean; running: boolean; managed: boolean; config: string; tls: boolean; forceTls: boolean; ports: string; accounts: FTPAccount[]; acl: boolean; other?: string };

type UserDraft = { name: string; password: string; again: string; shell: string; comment: string; groups: string; sudo: SudoMode; locked: boolean; editing: boolean };
type FTPDraft = { name: string; password: string; directory: string; readOnly: boolean; editing: boolean };

const field = "h-9 w-full rounded-lg border bg-background px-2.5 text-sm";

/** A Linux host's system users, groups, sudo rules and FTP accounts. Admin
 * only; the panel changes the host as root through the Agent or SSH. */
export function HostAccountsPage({ hostId, hostReady = true, hostReadyMessage = "" }: { hostId: string; hostReady?: boolean; hostReadyMessage?: string }) {
  const { t } = useI18n();
  const [isWindows, setIsWindows] = useState(false);
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  if (!hostReady) return <p className="rounded-lg border border-warning/40 bg-warning/10 p-3 text-sm">{hostReadyMessage || t("hostAccounts.hostUnavailableRightNow")}</p>;
  if (session.data && session.data.user?.role !== "admin") {
    return <Card><CardContent className="py-8 text-center text-sm text-muted-foreground">{t("hostAccounts.onlyAdminsCanManage")}</CardContent></Card>;
  }
  return (
    <div className="space-y-4" key={hostId} data-ai-avoid-ai>
      <SystemUsers hostId={hostId} onPlatform={setIsWindows} />
      {!isWindows && <FTPAccounts hostId={hostId} />}
    </div>
  );
}

function useRunner(load: () => Promise<void>) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState("");
  async function run(name: string, action: () => Promise<{ warning?: string } | unknown>, done: string) {
    setBusy(name);
    try {
      const result = (await action()) as { warning?: string } | undefined;
      toast(done, result?.warning);
      await load();
      return true;
    } catch (value) {
      toast(t("hostAccounts.actionFailed"), errorMessage(value, t));
      return false;
    } finally {
      setBusy("");
    }
  }
  return { busy, run };
}

function sudoLabel(mode: SudoMode, t: ReturnType<typeof useI18n>["t"], sudoGroup = "sudo") {
  switch (mode) {
    case "password": return t("hostAccounts.sudoPassword");
    case "nopasswd": return t("hostAccounts.sudoNoPassword");
    case "group": return t("hostAccounts.sudoGGroup",  { g: sudoGroup });
    case "root": return "root";
    default: return "";
  }
}

function SystemUsers({ hostId, onPlatform }: { hostId: string; onPlatform?: (windows: boolean) => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [accounts, setAccounts] = useState<Accounts | null>(null);
  const [error, setError] = useState("");
  const [showSystem, setShowSystem] = useState(false);
  const [draft, setDraft] = useState<UserDraft | null>(null);
  const [reset, setReset] = useState<{ name: string; password: string } | null>(null);
  const [group, setGroup] = useState<string | null>(null);
  const base = `/api/v8/hosts/${encodeURIComponent(hostId)}`;

  const load = useCallback(async () => {
    setError("");
    try {
      const response = await v8Api.call<{ accounts: Accounts }>("GET", `${base}/system-users`);
      setAccounts(response.accounts);
      onPlatform?.(response.accounts?.sudoGroup === "Administrators");
    } catch (value) {
      setAccounts(null);
      setError(errorMessage(value, t));
    }
  }, [base, onPlatform, t]);
  useEffect(() => { void load(); }, [load]);
  const { busy, run } = useRunner(load);

  const isWindows = accounts?.sudoGroup === "Administrators";
  const shells = accounts?.shells.length ? accounts.shells : [isWindows ? "powershell.exe" : "/bin/bash"];
  const users = (accounts?.users || []).filter((user) => showSystem || !user.system);
  const groups = (accounts?.groups || []).filter((value) => showSystem || !value.system);

  async function save() {
    if (!draft) return;
    if (!draft.editing && draft.password !== draft.again) { toast(t("hostAccounts.passwordsDoNotMatch")); return; }
    const body = { name: draft.name.trim(), password: draft.editing ? undefined : draft.password, shell: draft.shell, comment: draft.comment.trim(), groups: draft.groups.split(/[,，]+/).map((s) => s.trim()).filter(Boolean), sudo: draft.sudo, locked: draft.locked };
    const ok = draft.editing
      ? await run("save", () => v8Api.call("PUT", `${base}/system-users/${encodeURIComponent(body.name)}`, body), t("hostAccounts.userUpdated"))
      : await run("save", () => v8Api.call("POST", `${base}/system-users`, body), t("hostAccounts.userCreated"));
    if (ok) setDraft(null);
  }

  const edit = (user: SystemUser) => setDraft({ name: user.name, password: "", again: "", shell: user.shell, comment: user.comment, groups: user.groups.filter((value) => value !== user.group && value !== accounts?.sudoGroup).join(", "), sudo: user.sudo === "group" ? "group" : user.sudo, locked: user.locked, editing: true });

  return (
    <Card>
      <CardContent className="space-y-3 pt-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <p className="flex items-center gap-2 text-sm font-semibold"><UserRound className="h-4 w-4" />{isWindows ? tx("Windows 本地用户与组", "Windows local users & groups") : t("hostAccounts.systemUsersSudo")}</p>
            <p className="mt-0.5 text-xs text-muted-foreground">{isWindows ? tx("管理 Windows 本地账号、密码、禁用状态、Administrators 与 Remote Desktop Users 组。", "Manage Windows local users, passwords, enabled state, Administrators and Remote Desktop Users.") : t("hostAccounts.panelChangesOnlyRegular")}</p>
          </div>
          <div className="flex flex-wrap gap-1.5">
            <label className="flex items-center gap-1.5 px-1 text-xs text-muted-foreground"><Checkbox checked={showSystem} onChange={(event) => setShowSystem(event.target.checked)} />{t("hostAccounts.showSystemAccounts")}</label>
            <Button size="sm" variant="ghost" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{t("common.refresh")}</Button>
            <Button size="sm" variant="outline" disabled={!accounts} onClick={() => setGroup("")}><Users className="h-3.5 w-3.5" />{t("hostAccounts.newGroup")}</Button>
            <Button size="sm" disabled={!accounts} onClick={() => setDraft({ name: "", password: "", again: "", shell: shells.includes("/bin/bash") ? "/bin/bash" : shells[0], comment: "", groups: isWindows ? "Remote Desktop Users" : "", sudo: "none", locked: false, editing: false })}><Plus className="h-3.5 w-3.5" />{t("hostAccounts.newUser")}</Button>
          </div>
        </div>
        {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2.5 text-xs text-destructive">{error}</p>}
        {accounts && !accounts.sudoReady && <p className="rounded-lg border border-warning/40 bg-warning/10 p-2.5 text-xs">{t("hostAccounts.hostHasNoSudo")}</p>}
        {!accounts && !error && <LoadingState className="py-8" />}

        {group !== null && (
          <div className="flex flex-wrap items-end gap-2 rounded-lg border bg-muted/20 p-3">
            <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("hostAccounts.groupName")}</span><Input autoFocus className={`w-auto ${field}`} value={group} onChange={(event) => setGroup(event.target.value.trim())} placeholder="developers" /></label>
            <Button size="sm" disabled={!group || Boolean(busy)} onClick={async () => { if (await run("group", () => v8Api.call("POST", `${base}/system-groups`, { name: group }), t("hostAccounts.groupCreated"))) setGroup(null); }}>{busy === "group" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t("hostAccounts.create")}</Button>
            <Button size="sm" variant="ghost" onClick={() => setGroup(null)}>{t("hostAccounts.cancel")}</Button>
          </div>
        )}

        {draft && (
          <div className="grid gap-2 rounded-lg border bg-muted/20 p-3 sm:grid-cols-2 lg:grid-cols-3">
            <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("hostAccounts.userName")}</span><Input autoFocus={!draft.editing} disabled={draft.editing} className={`w-auto ${field}`} autoComplete="off" value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value.trim() })} placeholder={isWindows ? "opsuser" : "deploy"} /></label>
            {!draft.editing && <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("hostAccounts.password8128")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={draft.password} onChange={(event) => setDraft({ ...draft, password: event.target.value })} /></label>}
            {!draft.editing && <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("hostAccounts.confirm")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={draft.again} onChange={(event) => setDraft({ ...draft, again: event.target.value })} /></label>}
            {!isWindows && <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("hostAccounts.loginShell")}</span><Select className={`w-auto ${field}`} value={draft.shell} onChange={(event) => setDraft({ ...draft, shell: event.target.value })}>{shells.map((shell) => <option key={shell} value={shell}>{shell}{/nologin|false/.test(shell) ? t("hostAccounts.noLogin") : ""}</option>)}</Select></label>}
            <label className="space-y-1 text-xs"><span className="text-muted-foreground">{isWindows ? tx("管理员权限", "Administrator privilege") : t("hostAccounts.sudo")}</span><Select className={`w-auto ${field}`} value={draft.sudo} disabled={!accounts?.sudoReady && draft.sudo === "none"} onChange={(event) => setDraft({ ...draft, sudo: event.target.value as SudoMode })}>
              <option value="none">{t("hostAccounts.none")}</option>
              {isWindows ? (
                <option value="group">{tx("加入 Administrators 管理员组", "Add to Administrators")}</option>
              ) : (
                <>
                  <option value="password">{t("hostAccounts.sudoAsksOwnPassword")}</option>
                  <option value="nopasswd">{t("hostAccounts.sudoWithoutPassword")}</option>
                  <option value="group">{t("hostAccounts.joinGGroup", { g: accounts?.sudoGroup || "sudo" })}</option>
                </>
              )}
            </Select></label>
            <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("hostAccounts.extraGroupsCommaSeparated")}</span><Input className={`w-auto ${field}`} value={draft.groups} onChange={(event) => setDraft({ ...draft, groups: event.target.value })} placeholder={isWindows ? "Remote Desktop Users" : "docker, www-data"} /></label>
            <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("hostAccounts.comment")}</span><Input className={`w-auto ${field}`} value={draft.comment} onChange={(event) => setDraft({ ...draft, comment: event.target.value })} placeholder={t("hostAccounts.opsAlex")} /></label>
            {draft.editing && <label className="flex items-center gap-2 pt-5 text-xs"><Checkbox checked={draft.locked} onChange={(event) => setDraft({ ...draft, locked: event.target.checked })} />{t("hostAccounts.lockedCannotSign")}</label>}
            <div className="flex items-end gap-1.5 sm:col-span-2 lg:col-span-3">
              <Button size="sm" disabled={Boolean(busy) || !draft.name || (!draft.editing && draft.password.length < 8)} onClick={() => void save()}>{busy === "save" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{draft.editing ? t("hostAccounts.save") : t("hostAccounts.create")}</Button>
              <Button size="sm" variant="ghost" onClick={() => setDraft(null)}>{t("hostAccounts.cancel")}</Button>
              {draft.sudo === "nopasswd" && <span className="text-xs text-warning">{t("hostAccounts.passwordlessSudoEqualsRoot")}</span>}
            </div>
          </div>
        )}

        {accounts && (users.length ? (
          <ul className="divide-y rounded-lg border">
            {users.map((user) => {
              const editable = !user.system && user.name !== "root";
              return (
                <li key={user.name} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
                  <span className="font-medium">{user.name}</span>
                  <span className="num text-xs text-muted-foreground">uid {user.uid}</span>
                  {user.comment && <span className="truncate text-xs text-muted-foreground">{user.comment}</span>}
                  {user.self && <Badge variant="outline">{t("hostAccounts.panelSAccount")}</Badge>}
                  {user.system && <Badge variant="secondary">{t("hostAccounts.system")}</Badge>}
                  {user.locked && <Badge variant="warning"><Lock className="h-3 w-3" />{t("hostAccounts.locked")}</Badge>}
                  {user.sudo !== "none" && <Badge variant="default"><ShieldCheck className="h-3 w-3" />{sudoLabel(user.sudo, t, accounts.sudoGroup)}</Badge>}
                  <span className="hidden text-xs text-muted-foreground md:inline">{user.home} · {user.shell}</span>
                  {editable && (
                    <span className="ml-auto flex flex-wrap gap-1">
                      <Button size="sm" variant="ghost" onClick={() => edit(user)}>{t("hostAccounts.edit")}</Button>
                      <Button size="sm" variant="ghost" onClick={() => setReset({ name: user.name, password: "" })}><KeyRound className="h-3.5 w-3.5" />{t("hostAccounts.password")}</Button>
                      {!user.self && <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => void run(user.name, () => v8Api.call("PUT", `${base}/system-users/${encodeURIComponent(user.name)}`, { shell: user.shell, comment: user.comment, groups: user.groups.filter((value) => value !== user.group && value !== accounts.sudoGroup), sudo: user.sudo, locked: !user.locked }), user.locked ? t("hostAccounts.unlocked") : t("hostAccounts.locked"))}>{user.locked ? <Unlock className="h-3.5 w-3.5" /> : <Lock className="h-3.5 w-3.5" />}<span className="max-sm:sr-only">{user.locked ? t("hostAccounts.unlock") : t("hostAccounts.lock")}</span></Button>}
                      {!user.self && <Button size="sm" variant="ghost" aria-label={t("hostAccounts.deleteN",  { n: user.name })} className="text-destructive hover:text-destructive" disabled={Boolean(busy)} onClick={async () => {
                        const choice = await confirm(t("hostAccounts.deleteNProcessesEnd",  { n: user.name, h: user.home }), { title: t("hostAccounts.deleteUser"), confirmLabel: t("hostAccounts.delete"), destructive: true });
                        if (choice) void run(user.name, () => v8Api.call("POST", `${base}/system-users/${encodeURIComponent(user.name)}/delete`, { removeHome: false }), t("hostAccounts.userDeleted"));
                      }}>{busy === user.name ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Trash2 className="h-3.5 w-3.5" />}</Button>}
                    </span>
                  )}
                  {reset?.name === user.name && (
                    <div className="flex w-full flex-wrap items-center gap-2 pt-1">
                      <Input autoFocus className={`w-auto ${cn(field, "max-w-xs")}`} type="password" autoComplete="new-password" placeholder={t("hostAccounts.newPassword8128")} value={reset.password} onChange={(event) => setReset({ ...reset, password: event.target.value })} />
                      <Button size="sm" disabled={reset.password.length < 8 || Boolean(busy)} onClick={async () => { if (await run(user.name, () => v8Api.call("POST", `${base}/system-users/${encodeURIComponent(user.name)}/password`, { password: reset.password }), t("hostAccounts.passwordChanged"))) setReset(null); }}>{t("hostAccounts.save")}</Button>
                      <Button size="sm" variant="ghost" onClick={() => setReset(null)}>{t("hostAccounts.cancel")}</Button>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        ) : <p className="rounded-lg border border-dashed p-4 text-center text-xs text-muted-foreground">{t("hostAccounts.noRegularUsers")}</p>)}

        {accounts && groups.length > 0 && (
          <div className="space-y-1.5">
            <p className="text-xs font-medium text-muted-foreground">{t("hostAccounts.groups")}</p>
            <div className="flex flex-wrap gap-1.5">
              {groups.map((value) => (
                <span key={value.name} className="inline-flex items-center gap-1 rounded-md border px-2 py-1 text-xs" title={value.members.join(", ")}>
                  {value.name}<span className="num text-muted-foreground">{value.members.length}</span>
                  {!value.system && value.name !== accounts.sudoGroup && (
                    <Button size="sm" variant="ghost" className="h-5 px-1 text-destructive hover:text-destructive" aria-label={t("hostAccounts.deleteGroupN",  { n: value.name })} disabled={Boolean(busy)} onClick={async () => { if (await confirm(t("hostAccounts.deleteGroupN2",  { n: value.name }), { title: t("hostAccounts.deleteGroup"), confirmLabel: t("hostAccounts.delete"), destructive: true })) void run(`group:${value.name}`, () => v8Api.call("POST", `${base}/system-groups/${encodeURIComponent(value.name)}/delete`), t("hostAccounts.groupDeleted")); }}><Trash2 className="h-3 w-3" /></Button>
                  )}
                </span>
              ))}
            </div>
          </div>
        )}
        {confirmDialog}
      </CardContent>
    </Card>
  );
}

function FTPAccounts({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const [status, setStatus] = useState<FTPStatus | null>(null);
  const [error, setError] = useState("");
  const [draft, setDraft] = useState<FTPDraft | null>(null);
  const [forceTls, setForceTls] = useState(true);
  const base = `/api/v8/hosts/${encodeURIComponent(hostId)}/ftp`;

  const load = useCallback(async () => {
    setError("");
    try {
      const response = await v8Api.call<{ ftp: FTPStatus }>("GET", base);
      setStatus(response.ftp);
      if (response.ftp.managed) setForceTls(response.ftp.forceTls);
    } catch (value) {
      setStatus(null);
      setError(errorMessage(value, t));
    }
  }, [base, t]);
  useEffect(() => { void load(); }, [load]);
  const { busy, run } = useRunner(load);

  async function save() {
    if (!draft) return;
    const body = { name: draft.name.trim(), password: draft.password || undefined, directory: draft.directory.trim(), readOnly: draft.readOnly };
    const ok = draft.editing
      ? await run("save", () => v8Api.call("PUT", `${base}/accounts/${encodeURIComponent(body.name)}`, body), t("hostAccounts.ftpAccountUpdated"))
      : await run("save", () => v8Api.call("POST", `${base}/accounts`, body), t("hostAccounts.ftpAccountCreated"));
    if (ok) setDraft(null);
  }

  const ready = Boolean(status?.managed && status.running);
  return (
    <Card>
      <CardContent className="space-y-3 pt-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <p className="flex items-center gap-2 text-sm font-semibold"><FolderOpen className="h-4 w-4" />{t("hostAccounts.ftpAccounts")}</p>
            <p className="mt-0.5 text-xs text-muted-foreground">{t("hostAccounts.servedVsftpdFtpAccounts")}</p>
          </div>
          <div className="flex flex-wrap gap-1.5">
            <Button size="sm" variant="ghost" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{t("common.refresh")}</Button>
            {ready && <Button size="sm" onClick={() => setDraft({ name: "", password: "", directory: "/var/www/", readOnly: false, editing: false })}><Plus className="h-3.5 w-3.5" />{t("hostAccounts.newFtpAccount")}</Button>}
          </div>
        </div>
        {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2.5 text-xs text-destructive">{error}</p>}
        {!status && !error && <LoadingState className="py-8" />}

        {status && (
          <div className="flex flex-wrap items-center gap-2 rounded-lg border p-2.5 text-xs">
            <Badge variant={status.running ? "success" : status.installed ? "warning" : "secondary"}>{status.running ? t("hostAccounts.running") : status.installed ? t("hostAccounts.installedStopped") : t("hostAccounts.notInstalled")}</Badge>
            {status.managed && <Badge variant="outline">{status.forceTls ? t("hostAccounts.ftpsRequired") : status.tls ? t("hostAccounts.ftpsAvailable") : t("hostAccounts.noEncryption")}</Badge>}
            {status.managed && <span className="text-muted-foreground">{t("hostAccounts.port21DataPorts",  { p: status.ports || "39000-39100" })}</span>}
            <span className="ml-auto flex flex-wrap items-center gap-2">
              <label className="flex items-center gap-1.5"><Checkbox checked={forceTls} onChange={(event) => setForceTls(event.target.checked)} />{t("hostAccounts.requireEncryptionRecommended")}</label>
              <Button size="sm" variant={status.managed ? "outline" : "default"} disabled={Boolean(busy) || Boolean(status.other)} onClick={async () => {
                const text = status.managed
                  ? t("hostAccounts.rewriteVsftpdSettingsOptions")
                  : t("hostAccounts.installsVsftpdCreatesSelf");
                if (await confirm(text, { title: t("hostAccounts.turnFtp"), confirmLabel: status.managed ? t("hostAccounts.apply") : t("hostAccounts.turn") })) void run("setup", () => v8Api.call("POST", `${base}/setup`, { forceTls }), t("hostAccounts.ftpReady"));
              }}>{busy === "setup" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{status.managed ? t("hostAccounts.apply2") : t("hostAccounts.turnFtp2")}</Button>
            </span>
          </div>
        )}
        {status?.other && <p className="rounded-lg border border-warning/40 bg-warning/10 p-2.5 text-xs">{t("hostAccounts.otherFtpServer", { name: status.other })}</p>}
        {status?.managed && !status.acl && <p className="rounded-lg border border-warning/40 bg-warning/10 p-2.5 text-xs">{t("hostAccounts.hostHasNoSetfacl")}</p>}

        {draft && (
          <div className="grid gap-2 rounded-lg border bg-muted/20 p-3 sm:grid-cols-2 lg:grid-cols-4 lg:items-end">
            <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("hostAccounts.userName")}</span><Input autoFocus={!draft.editing} disabled={draft.editing} className={`w-auto ${field}`} autoComplete="off" value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value.trim() })} placeholder="webftp" /></label>
            <label className="space-y-1 text-xs"><span className="text-muted-foreground">{draft.editing ? t("hostAccounts.newPasswordBlankKeeps") : t("hostAccounts.password8128")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={draft.password} onChange={(event) => setDraft({ ...draft, password: event.target.value })} /></label>
            <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("hostAccounts.folder")}</span><Input className={`w-auto ${field}`} value={draft.directory} onChange={(event) => setDraft({ ...draft, directory: event.target.value })} placeholder="/var/www/site" /></label>
            <label className="flex items-center gap-2 text-xs lg:pb-2"><Checkbox checked={draft.readOnly} onChange={(event) => setDraft({ ...draft, readOnly: event.target.checked })} />{t("hostAccounts.readOnly")}</label>
            <div className="flex flex-wrap items-center gap-1.5 sm:col-span-2 lg:col-span-4">
              <Button size="sm" disabled={Boolean(busy) || !draft.name || !draft.directory.startsWith("/") || (!draft.editing && draft.password.length < 8)} onClick={() => void save()}>{busy === "save" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{draft.editing ? t("hostAccounts.save") : t("hostAccounts.create")}</Button>
              <Button size="sm" variant="ghost" onClick={() => setDraft(null)}>{t("hostAccounts.cancel")}</Button>
              <span className="text-xs text-muted-foreground">{t("hostAccounts.missingFolderCreatedSystem")}</span>
            </div>
          </div>
        )}

        {status?.managed && (status.accounts.length ? (
          <ul className="divide-y rounded-lg border">
            {status.accounts.map((account) => (
              <li key={account.name} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
                <span className="font-medium">{account.name}</span>
                <span className="min-w-0 truncate font-mono text-xs text-muted-foreground">{account.directory}</span>
                {account.readOnly && <Badge variant="secondary">{t("hostAccounts.readOnly")}</Badge>}
                {!account.enabled && <Badge variant="warning">{t("hostAccounts.disabled")}</Badge>}
                <span className="ml-auto flex flex-wrap gap-1">
                  <Button size="sm" variant="ghost" onClick={() => setDraft({ name: account.name, password: "", directory: account.directory, readOnly: account.readOnly, editing: true })}>{t("hostAccounts.edit")}</Button>
                  <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => void run(account.name, () => v8Api.call("PUT", `${base}/accounts/${encodeURIComponent(account.name)}`, { directory: account.directory, readOnly: account.readOnly, enabled: !account.enabled }), account.enabled ? t("hostAccounts.disabled") : t("hostAccounts.enabled"))}>{account.enabled ? t("hostAccounts.disable") : t("hostAccounts.enable")}</Button>
                  <Button size="sm" variant="ghost" aria-label={t("hostAccounts.deleteN",  { n: account.name })} className="text-destructive hover:text-destructive" disabled={Boolean(busy)} onClick={async () => { if (await confirm(t("hostAccounts.deleteFtpAccountN",  { n: account.name, d: account.directory }), { title: t("hostAccounts.deleteFtpAccount"), confirmLabel: t("hostAccounts.delete"), destructive: true })) void run(account.name, () => v8Api.call("POST", `${base}/accounts/${encodeURIComponent(account.name)}/delete`), t("hostAccounts.ftpAccountDeleted")); }}>{busy === account.name ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Trash2 className="h-3.5 w-3.5" />}</Button>
                </span>
              </li>
            ))}
          </ul>
        ) : <p className="rounded-lg border border-dashed p-4 text-center text-xs text-muted-foreground">{t("hostAccounts.noFtpAccountsYet")}</p>)}
        {confirmDialog}
      </CardContent>
    </Card>
  );
}

/** /accounts outside a host's workspace: the selected host's accounts. */
export function HostAccountsRoutePage() {
  const { t } = useI18n();
  const { selectedHostId } = useAppStore();
  if (!selectedHostId) return <Card><CardContent className="py-8 text-center text-sm text-muted-foreground">{t("hostAccounts.pickLinuxHostFirst")}</CardContent></Card>;
  return <HostAccountsPage hostId={selectedHostId} />;
}
