import { DataTable, type DataColumn } from "@/components/data-table";
import { ErrorNotice } from "@/components/error-notice";
import { PageActions } from "@/components/page-shell";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { useRemembered } from "@/lib/remembered";
import { Copy, Download, KeyRound, Loader2, MailPlus, Lock, RefreshCw, ShieldCheck, ShieldOff, Trash2, UserCog, UserPlus, HelpCircle } from "lucide-react";
import { hostGroupApi, passwordProblem, roleCap, userAdminApi, type GrantLevel, type GroupGrant, type HostGroup, type HostGrant, type LoginEvent, type ManagedUser, type Role, type SessionInfo } from "@/api/account";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import "@/i18n/pages/sso-settings";
import { RoleTableDialog } from "@/pages/user-roles";
import "@/i18n/pages/account-email";
import "@/i18n/pages/users-extra";
import { copyText } from "@/lib/clipboard";
import { formatTimestamp } from "@/lib/formatters";
import { SessionsTable } from "@/pages/account-settings";
import { ExpiryBadge, TemporaryAccount } from "@/pages/user-expiry";
import { UserInvites } from "@/pages/user-invites";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { failed, outcomeLabel, readableAuditMessage } from "@/pages/audit-describe";
import "@/i18n/pages/user-management-page";

const field = "h-10 w-full rounded-md border bg-background px-3 text-sm";

type Filter = "all" | "active" | "disabled" | "locked" | "mustChange" | "noMfa" | "expiring";

function generateStrongPassword(length = 16) {
  const chars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789!@#$%^&*";
  const bytes = new Uint8Array(length);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => chars[b % chars.length]).join("");
}

function downloadUserFile(content: string, filename: string, mime: string) {
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  URL.revokeObjectURL(url);
}

function message(error: unknown) {
  return error && typeof error === "object" && "message" in error ? String((error as { message: unknown }).message) : String(error);
}

function isLocked(user: ManagedUser) {
  return Boolean(user.lockedUntil);
}

export function UserManagementPage() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [users, setUsers] = useState<ManagedUser[]>([]);
  const [groups, setGroups] = useState<HostGroup[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [role, setRole] = useRemembered<"all" | Role>("users.role", "all");
  const [filter, setFilter] = useRemembered<Filter>("users.filter", "all");
  const [creating, setCreating] = useState(false);
  const [inviting, setInviting] = useState(false);
  const [rolesOpen, setRolesOpen] = useState(false);
  const [detailId, setDetailId] = useState("");
  const [busy, setBusy] = useState(false);
  const [roleBusyId, setRoleBusyId] = useState("");
  const [selfId, setSelfId] = useState("");
  const detail = useMemo(() => (detailId ? users.find((u) => u.id === detailId) || null : null), [users, detailId]);

  const roleLabel = (value: string) => (value === "admin" ? t("userManagementPage.admin") : value === "readonly" ? t("userManagementPage.readOnly") : value === "auditor" ? t("userInvites.roleAuditor") : value === "user" ? t("userManagementPage.user") : t("userManagementPage.operator"));

  async function reload() {
    setLoading(true);
    try {
      const [list, meta] = await Promise.all([userAdminApi.list(), hostGroupApi.list().catch(() => ({ groups: [] as HostGroup[] }))]);
      setUsers(list.users || []);
      setGroups(meta.groups || []);
      setLoadError("");
    } catch (error) {
      setLoadError(message(error));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void reload();
    v8Api.getCurrentSession().then((r) => setSelfId(String((r as { user?: { id?: string } }).user?.id || ""))).catch(() => undefined);
  }, []);

  const filtered = useMemo(() => {
    return users.filter((user) => {
      if (role !== "all" && user.role !== role) return false;
      if (filter === "active" && user.status !== "active") return false;
      if (filter === "disabled" && user.status === "active") return false;
      if (filter === "locked" && !isLocked(user)) return false;
      if (filter === "mustChange" && !user.mustChangePassword) return false;
      if (filter === "noMfa" && user.mfaEnabled) return false;
      if (filter === "expiring" && !user.expiresAt) return false;
      return true;
    });
  }, [users, role, filter]);
  const counts = useMemo(() => ({
    total: users.length,
    admins: users.filter((u) => u.role === "admin" && u.status === "active").length,
    disabled: users.filter((u) => u.status !== "active").length,
    locked: users.filter(isLocked).length,
  }), [users]);

  function exportUsers() {
    if (!filtered.length) return;
    const stamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
    downloadUserFile(JSON.stringify(filtered, null, 2), `users-${stamp}.json`, "application/json;charset=utf-8");
    toast(t("usersExtra.exported", { n: filtered.length }));
  }

  async function batch(action: "enable" | "disable" | "delete" | "unlock" | "signout", ids: string[], clear: () => void) {
    if (!ids.length) return;
    const verb =
      action === "delete" ? t("userManagementPage.delete")
      : action === "disable" ? t("userManagementPage.disable")
      : action === "unlock" ? t("usersExtra.batchUnlock")
      : action === "signout" ? t("usersExtra.batchSignout")
      : t("userManagementPage.enable");
    const ok = await confirm(t("userManagementPage.selectedUsers", { verb, n: ids.length, extra: action === "delete" ? t("userManagementPage.theirSessionsEndImmediately") : "" }), { destructive: action === "delete" || action === "disable" || action === "signout", confirmLabel: verb });
    if (!ok) return;
    setBusy(true);
    try {
      const result = await userAdminApi.batch(action, ids);
      const failed = result.results.filter((r) => !r.success);
      toast(failed.length ? t("userManagementPage.partlyDoneOkFailed", { ok: ids.length - failed.length, bad: failed.length }) : t("userManagementPage.done"), failed.map((r) => `${users.find((u) => u.id === r.id)?.username || r.id}: ${r.message}`).join("; "));
      clear();
      await reload();
    } catch (error) {
      toast(t("userManagementPage.operationFailed"), message(error));
    } finally {
      setBusy(false);
    }
  }

  async function changeRole(user: ManagedUser, next: Role) {
    if (next === user.role || roleBusyId) return;
    if (!(await confirm(t("userManagementPage.changeSRoleTo", { user: user.username, role: roleLabel(next) })))) return;
    setRoleBusyId(user.id);
    try {
      await userAdminApi.update(user.id, { role: next });
      toast(t("userManagementPage.roleUpdated"));
      await reload();
    } catch (error) {
      toast(t("userManagementPage.operationFailed"), message(error));
    } finally {
      setRoleBusyId("");
    }
  }

  const columns: DataColumn<ManagedUser>[] = [
    { key: "user", header: t("userManagementPage.user2"), required: true, width: 260, value: (user) => user.username, cell: (user) => <PlainButton type="button" className="text-left" onClick={() => setDetailId(user.id)}>
                          <span className="font-medium hover:underline">{user.username}</span>
                          {user.id === selfId && <Badge className="ml-2" variant="outline">{t("userManagementPage.you")}</Badge>}
                          {(user.displayName || user.email) && <span className="block text-xs text-muted-foreground">{[user.displayName, user.email].filter(Boolean).join(" · ")}{user.email && !user.emailVerified && <span className="ml-1 text-warning">{t("accountEmail.unverified")}</span>}</span>}
                        </PlainButton> },
    { key: "role", header: t("userManagementPage.role"), width: 130, value: (user) => roleLabel(user.role), cell: (user) => <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={user.role} disabled={user.id === selfId || roleBusyId === user.id} onChange={(e) => void changeRole(user, e.target.value as Role)} aria-label={t("userManagementPage.role")}>
                          <option value="admin">{roleLabel("admin")}</option>
                          <option value="member">{roleLabel("member")}</option>
                          <option value="user">{roleLabel("user")}</option>
                          <option value="readonly">{roleLabel("readonly")}</option>
                          <option value="auditor">{roleLabel("auditor")}</option>
                        </Select> },
    { key: "status", header: t("userManagementPage.status"), width: 190, value: (user) => user.status, cell: (user) => <div className="flex flex-wrap gap-1">
                          <Badge variant={user.status === "active" ? "success" : "secondary"}>{user.status === "active" ? t("userManagementPage.active") : t("userManagementPage.disabled")}</Badge>
                          {isLocked(user) && <Badge variant="danger"><Lock className="mr-1 h-3 w-3" />{t("userManagementPage.locked")}</Badge>}
                          <ExpiryBadge user={user} />
                          {user.mustChangePassword && <Badge variant="warning">{t("userManagementPage.mustChange")}</Badge>}
                          {user.mfaEnabled ? <Badge variant="outline"><ShieldCheck className="mr-1 h-3 w-3" />2FA</Badge> : null}
                          {user.authSource ? <Badge variant="outline" title={user.authSource === "oidc" ? t("ssoSettings.userOidc") : t("ssoSettings.userLdap")}>{user.authSource === "oidc" ? "SSO" : "LDAP"}</Badge> : null}
                        </div> },
    { key: "access", header: t("userManagementPage.access"), width: 160, value: (user) => user.hostCount, cell: (user) => <div className="text-xs text-muted-foreground">{user.role === "admin" || user.role === "auditor" ? t("userManagementPage.allHosts") : t("userManagementPage.hostsGroups", { h: user.hostCount, g: user.groupIds.length })}
                        {user.sessionCount > 0 && <span className="block">{t("userManagementPage.activeSessions", { n: user.sessionCount })}</span>}</div> },
    { key: "sessions", header: t("usersExtra.sortSessions"), width: 110, defaultHidden: true, value: (user) => user.sessionCount || 0, cell: (user) => user.sessionCount || 0 },
    { key: "lastLogin", header: t("userManagementPage.lastSignIn"), width: 160, value: (user) => user.lastLoginAt || "", cell: (user) => <span className="whitespace-nowrap text-xs">{formatTimestamp(user.lastLoginAt)}</span> },
    { key: "created", header: t("usersExtra.colCreated"), width: 160, defaultHidden: true, value: (user) => user.createdAt || "", cell: (user) => <span className="whitespace-nowrap text-xs">{formatTimestamp(user.createdAt)}</span> },
    { key: "actions", header: t("userManagementPage.actions"), required: true, align: "right", width: 110, cell: (user) => <Button size="sm" variant="outline" onClick={() => setDetailId(user.id)}><UserCog className="h-3.5 w-3.5" />{t("userManagementPage.manage")}</Button> },
  ];

  return (
    <div className="space-y-5">
      {confirmDialog}
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">{t("userManagementPage.users")}</p>
          <p className="mt-1 text-sm text-muted-foreground">{t("userManagementPage.managePanelAccountsRoles")}</p>
        </div>
        <PageActions primary={<Button onClick={() => setCreating(true)}><UserPlus className="h-4 w-4" />{t("userManagementPage.newUser")}</Button>}>
          <Button variant="outline" onClick={() => void reload()} disabled={loading}><RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />{t("userManagementPage.refresh")}</Button>
          <Button variant="outline" onClick={() => setInviting(true)}><MailPlus className="h-4 w-4" />{t("userInvites.button")}</Button>
          <Button variant="outline" onClick={() => setRolesOpen(true)}><HelpCircle className="h-4 w-4" />{t("userRoles.button")}</Button>
          <Button variant="outline" size="sm" onClick={() => exportUsers()} disabled={!filtered.length}><Download className="h-4 w-4" />{t("usersExtra.exportJson")}</Button>
        </PageActions>
        <RoleTableDialog open={rolesOpen} onOpenChange={setRolesOpen} />
      </div>

      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        {[
          { label: t("userManagementPage.allUsers"), value: counts.total, key: "all" as Filter },
          { label: t("userManagementPage.activeAdmins"), value: counts.admins, key: "active" as Filter },
          { label: t("userManagementPage.disabled"), value: counts.disabled, key: "disabled" as Filter },
          { label: t("userManagementPage.locked2"), value: counts.locked, key: "locked" as Filter },
        ].map((item, index) => (
          <PlainButton key={index} type="button" onClick={() => { setFilter(item.key); setRole(index === 1 ? "admin" : "all"); }} className="rounded-xl border bg-card p-3 text-left hover:border-primary/40">
            <p className="text-xs text-muted-foreground">{item.label}</p>
            <p className="mt-1 text-xl font-semibold">{loading && !users.length ? "—" : item.value}</p>
          </PlainButton>
        ))}
      </div>

      <Card>
        <CardContent className="space-y-4 pt-5">
          <DataTable
            id="users"
            columns={columns}
            rows={filtered}
            rowKey={(user) => user.id}
            loading={loading && !users.length}
            error={users.length ? undefined : loadError || undefined}
            onRetry={() => void reload()}
            emptyTitle={t("userManagementPage.noUsersMatch")}
            searchPlaceholder={t("userManagementPage.searchUsernameNameEmail")}
            searchText={(user) => [user.username, user.displayName, user.email, user.note].filter(Boolean).join(" ")}
            toolbar={<>
            <Select className={"h-9 w-auto"} value={role} onChange={(e) => setRole(e.target.value as "all" | Role)} aria-label={t("userManagementPage.role")}>
              <option value="all">{t("userManagementPage.allRoles")}</option>
              <option value="admin">{roleLabel("admin")}</option>
              <option value="member">{roleLabel("member")}</option>
              <option value="user">{roleLabel("user")}</option>
              <option value="readonly">{roleLabel("readonly")}</option>
              <option value="auditor">{roleLabel("auditor")}</option>
            </Select>
            <Select className={"h-9 w-auto"} value={filter} onChange={(e) => setFilter(e.target.value as Filter)} aria-label={t("userManagementPage.status")}>
              <option value="all">{t("userManagementPage.allStates")}</option>
              <option value="active">{t("userManagementPage.active")}</option>
              <option value="disabled">{t("userManagementPage.disabled")}</option>
              <option value="locked">{t("userManagementPage.locked2")}</option>
              <option value="mustChange">{t("userManagementPage.mustChangePassword")}</option>
              <option value="noMfa">{t("userManagementPage.noTwoFactor")}</option>
              <option value="expiring">{t("usersExtra.filterExpiring")}</option>
            </Select>
            </>}
            onRowClick={(user) => setDetailId(user.id)}
            activeKey={detailId}
            exportName="users"
            bulkActions={(rows, clear) => {
              const chosen = rows.filter((user) => user.id !== selfId).map((user) => user.id);
              return <>
              <Button size="sm" variant="outline" disabled={busy} onClick={() => void batch("enable", chosen, clear)}>{t("userManagementPage.enable2")}</Button>
              <Button size="sm" variant="outline" disabled={busy} onClick={() => void batch("disable", chosen, clear)}>{t("userManagementPage.disable2")}</Button>
              <Button size="sm" variant="outline" disabled={busy} onClick={() => void batch("unlock", chosen, clear)}>{t("usersExtra.batchUnlock")}</Button>
              <Button size="sm" variant="outline" disabled={busy} onClick={() => void batch("signout", chosen, clear)}>{t("usersExtra.batchSignout")}</Button>
              <Button size="sm" variant="destructive" disabled={busy} onClick={() => void batch("delete", chosen, clear)}><Trash2 className="h-3.5 w-3.5" />{t("userManagementPage.delete2")}</Button>
              </>;
            }}
          />
        </CardContent>
      </Card>

      <UserInvites open={inviting} onOpenChange={setInviting} />
      <CreateUserDialog open={creating} onOpenChange={setCreating} onCreated={() => void reload()} roleLabel={roleLabel} />
      <Drawer open={Boolean(detail)} onOpenChange={(open) => !open && setDetailId("")}>
        <DrawerContent className="w-full max-w-2xl overflow-y-auto">
          {detail && <UserDetail key={detail.id} user={detail} allUsers={users} self={detail.id === selfId} groups={groups} roleLabel={roleLabel} onChanged={() => void reload()} onClosed={() => { setDetailId(""); void reload(); }} />}
        </DrawerContent>
      </Drawer>
    </div>
  );
}

function CreateUserDialog({ open, onOpenChange, onCreated, roleLabel }: { open: boolean; onOpenChange: (open: boolean) => void; onCreated: () => void; roleLabel: (role: string) => string }) {
  const { t } = useI18n();
  const [form, setForm] = useState({ username: "", password: "", role: "member" as Role, displayName: "", email: "", note: "", mustChangePassword: true });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const problem = form.password ? passwordProblem(form.password, { passwordMinLength: 8, passwordRequireMixed: false }) : null;
  async function submit(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await userAdminApi.create({ ...form, username: form.username.trim() });
      setForm({ username: "", password: "", role: "member", displayName: "", email: "", note: "", mustChangePassword: true });
      onOpenChange(false);
      onCreated();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const set = (key: keyof typeof form) => (event: { target: { value: string } }) => setForm((value) => ({ ...value, [key]: event.target.value }));
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-lg">
        <form onSubmit={submit} className="flex max-h-[85vh] flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{t("userManagementPage.newUser")}</DialogTitle>
            <DialogDescription>{t("userManagementPage.thePasswordMustSatisfy")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("userManagementPage.username")}</span><Input className={`w-auto ${field}`} required maxLength={64} autoComplete="off" value={form.username} onChange={set("username")} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("userManagementPage.initialPassword")}</span><Input className={`w-auto ${field}`} required type="password" autoComplete="new-password" value={form.password} onChange={set("password")} aria-invalid={Boolean(problem)} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("userManagementPage.role")}</span>
              <Select className={`w-auto ${field}`} value={form.role} onChange={set("role")}>
                <option value="member">{roleLabel("member")}</option>
                <option value="user">{roleLabel("user")}</option>
                <option value="readonly">{roleLabel("readonly")}</option>
                <option value="auditor">{roleLabel("auditor")}</option>
                <option value="admin">{roleLabel("admin")}</option>
              </Select>
            </label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("userManagementPage.displayName")}</span><Input className={`w-auto ${field}`} maxLength={64} value={form.displayName} onChange={set("displayName")} /></label>
            <label className="space-y-1 text-sm sm:col-span-2"><span className="text-muted-foreground">{t("userManagementPage.email")}</span><Input className={`w-auto ${field}`} type="email" maxLength={254} value={form.email} onChange={set("email")} /></label>
            <label className="space-y-1 text-sm sm:col-span-2"><span className="text-muted-foreground">{t("userManagementPage.note")}</span><Input className={`w-auto ${field}`} maxLength={500} value={form.note} onChange={set("note")} /></label>
            <label className="flex items-center gap-2 text-sm sm:col-span-2"><Checkbox checked={form.mustChangePassword} onChange={(e) => setForm((v) => ({ ...v, mustChangePassword: e.target.checked }))} />{t("userManagementPage.requireANewPassword")}</label>
            <p className="text-xs text-muted-foreground sm:col-span-2">
              {form.role === "admin" ? t("userManagementPage.adminsCanReachEvery") : form.role === "auditor" ? t("userInvites.auditorHint") : form.role === "readonly" ? t("userManagementPage.readOnlyUsersCan") : form.role === "user" ? t("userManagementPage.usersCanAtMost") : t("userManagementPage.operatorsWorkOnGranted")}
            </p>
            {error && <p role="alert" className="text-sm text-destructive sm:col-span-2">{error}</p>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>{t("userManagementPage.cancel")}</Button>
            <Button type="submit" disabled={busy}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("userManagementPage.create")}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function UserDetail({ user, allUsers, self, groups, roleLabel, onChanged, onClosed }: { user: ManagedUser; allUsers: ManagedUser[]; self: boolean; groups: HostGroup[]; roleLabel: (role: string) => string; onChanged: () => void; onClosed: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [profile, setProfile] = useState({ displayName: user.displayName, email: user.email, note: user.note });
  const [password, setPassword] = useState("");
  const [mustChange, setMustChange] = useState(true);
  const [busy, setBusy] = useState(false);
  const [accessBusy, setAccessBusy] = useState(false);
  const [hosts, setHosts] = useState<Array<{ id: string; name: string; address: string }>>([]);
  const [hostGrants, setHostGrants] = useState<HostGrant[]>([]);
  const [groupGrants, setGroupGrants] = useState<GroupGrant[]>(user.groupIds.map((groupId) => ({ groupId, level: "operate" })));
  const [effectiveAccess, setEffectiveAccess] = useState<Array<{ hostId: string; name: string; address: string; enabled: boolean; level: string; source: string }>>([]);
  const [cloneSourceId, setCloneSourceId] = useState("");
  const [userTokens, setUserTokens] = useState<Array<{ id: string; name: string; userId?: string; username: string; readOnly: boolean; hint: string; createdAt: string; expiresAt?: string; lastUsedAt?: string }>>([]);
  const hostAccess = hostGrants.map((g) => g.hostId);
  const groupAccess = groupGrants.map((g) => g.groupId);
  const cap = roleCap(user.role);
  const levels: Array<{ value: GrantLevel; label: string; hint: string }> = [
    { value: "view", label: t("userManagementPage.view"), hint: t("userManagementPage.readOnlyMetricsLists") },
    { value: "operate", label: t("userManagementPage.operate"), hint: t("userManagementPage.startServicesEditFiles") },
    { value: "manage", label: t("userManagementPage.manage"), hint: t("userManagementPage.alsoDeleteUninstallKill") },
  ];
  const rank = (level: GrantLevel) => levels.findIndex((l) => l.value === level);
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [logins, setLogins] = useState<LoginEvent[]>([]);
  const loginEventLabel = (action: string) => action === "auth.logout" ? t("userManagementPage.signOut") : action === "auth.mfa" ? t("userManagementPage.twoFactor") : t("userManagementPage.signIn");
  const [hostFilter, setHostFilter] = useState("");

  async function run(action: () => Promise<unknown>, ok: string, after?: () => void) {
    setBusy(true);
    try {
      await action();
      toast(ok);
      after?.();
      onChanged();
    } catch (error) {
      toast(t("userManagementPage.operationFailed"), message(error));
    } finally {
      setBusy(false);
    }
  }
  const loadSessions = () => userAdminApi.sessions(user.id).then((r) => setSessions(r.sessions || [])).catch(() => setSessions([]));
  const loadEffective = () => userAdminApi.access(user.id).then((r) => setEffectiveAccess(r.hosts || [])).catch(() => setEffectiveAccess([]));
  const loadTokens = () =>
    v8Api
      .call<{ tokens?: Array<{ id: string; name: string; userId?: string; username: string; readOnly: boolean; hint: string; createdAt: string; expiresAt?: string; lastUsedAt?: string }> }>("GET", "/api/v8/account/api-tokens?all=1")
      .then((r) => setUserTokens((r.tokens || []).filter((tok) => tok.userId === user.id || tok.username === user.username)))
      .catch(() => setUserTokens([]));
  // A grant list that failed to load would read as "no access" and invite
  // granting what the user already has: say it failed and offer a retry.
  const [accessError, setAccessError] = useState<unknown>(null);
  const loadAccess = () => {
    setAccessError(null);
    v8Api.listHosts().then((r) => setHosts(((r as { hosts?: Array<{ id: string; name: string; address: string }> }).hosts || []))).catch(setAccessError);
    userAdminApi.hosts(user.id).then((r) => setHostGrants(r.grants || (r.hostIds || []).map((hostId) => ({ hostId, level: "operate" as GrantLevel })))).catch(setAccessError);
    userAdminApi.groups(user.id).then((r) => setGroupGrants(r.grants || (r.groupIds || []).map((groupId) => ({ groupId, level: "operate" as GrantLevel })))).catch(setAccessError);
  };
  useEffect(() => {
    loadAccess();
    void loadEffective();
    void loadSessions();
    void loadTokens();
    userAdminApi.logins(user.id).then((r) => setLogins(r.events || [])).catch(() => undefined);
  }, [user.id]);

  const defaultLevel: GrantLevel = cap === "manage" ? "operate" : cap;
  async function toggleHost(hostId: string) {
    if (accessBusy) return;
    setAccessBusy(true);
    const granted = hostAccess.includes(hostId);
    try {
      if (granted) await userAdminApi.revokeHost(user.id, hostId);
      else await userAdminApi.grantHost(user.id, hostId, defaultLevel);
      setHostGrants((items) => (granted ? items.filter((g) => g.hostId !== hostId) : [...items, { hostId, level: defaultLevel }]));
      void loadEffective();
      onChanged();
    } catch (error) {
      toast(t("userManagementPage.operationFailed"), message(error));
    } finally {
      setAccessBusy(false);
    }
  }
  async function setHostLevel(grant: HostGrant, level: GrantLevel, expiresAt = grant.expiresAt || "") {
    if (accessBusy) return;
    setAccessBusy(true);
    try {
      await userAdminApi.grantHost(user.id, grant.hostId, level, expiresAt);
      setHostGrants((items) => items.map((g) => (g.hostId === grant.hostId ? { ...g, level, expiresAt, expired: false } : g)));
      void loadEffective();
      onChanged();
    } catch (error) {
      toast(t("userManagementPage.operationFailed"), message(error));
    } finally {
      setAccessBusy(false);
    }
  }
  async function saveGroups(next: GroupGrant[]) {
    if (accessBusy) return;
    setAccessBusy(true);
    try {
      await userAdminApi.setGroupGrants(user.id, next);
      setGroupGrants(next);
      void loadEffective();
      onChanged();
    } catch (error) {
      toast(t("userManagementPage.operationFailed"), message(error));
    } finally {
      setAccessBusy(false);
    }
  }
  async function cloneAccessFrom() {
    if (!cloneSourceId || accessBusy) return;
    setAccessBusy(true);
    try {
      const res = await userAdminApi.cloneAccess(user.id, cloneSourceId);
      toast(t("usersExtra.cloneAccessDone", { h: res.copiedHosts, g: res.copiedGroups }));
      setCloneSourceId("");
      const [hRes, gRes] = await Promise.all([userAdminApi.hosts(user.id), userAdminApi.groups(user.id)]);
      setHostGrants(hRes.grants || []);
      setGroupGrants(gRes.grants || []);
      void loadEffective();
      onChanged();
    } catch (error) {
      toast(t("userManagementPage.operationFailed"), message(error));
    } finally {
      setAccessBusy(false);
    }
  }
  const toggleGroup = (groupId: string) =>
    void saveGroups(groupAccess.includes(groupId) ? groupGrants.filter((g) => g.groupId !== groupId) : [...groupGrants, { groupId, level: defaultLevel }]);
  const levelSelect = (value: GrantLevel, onChange: (level: GrantLevel) => void, label: string) => (
    <Select className="w-auto h-7 rounded-md border bg-background px-1.5 text-xs" value={value} disabled={accessBusy} onChange={(e) => onChange(e.target.value as GrantLevel)} onClick={(e) => e.stopPropagation()} aria-label={label} title={levels.find((l) => l.value === value)?.hint}>
      {levels.map((l) => <option key={l.value} value={l.value} disabled={rank(l.value) > rank(cap)}>{l.label}</option>)}
    </Select>
  );
  const expiryLabel = (grant: { expiresAt?: string; expired?: boolean }) =>
    grant.expiresAt ? <span className={grant.expired ? "text-xs text-destructive" : "text-xs text-muted-foreground"}>{grant.expired ? t("userManagementPage.expired") : t("userManagementPage.until", { t: formatTimestamp(grant.expiresAt) })}</span> : null;
  const shownHosts = hosts.filter((h) => !hostFilter || `${h.name} ${h.address}`.toLowerCase().includes(hostFilter.toLowerCase()));
  const accessibleEffective = effectiveAccess.filter((h) => h.level && h.level !== "none");
  const cloneCandidates = allUsers.filter((u) => u.id !== user.id && u.role !== "admin" && u.role !== "auditor");

  const openAudit = () => {
    window.history.pushState(null, "", `/audit?userId=${encodeURIComponent(user.id)}`);
    window.dispatchEvent(new PopStateEvent("popstate"));
    onClosed();
  };

  return (
    <div className="space-y-5 p-1">
      {confirmDialog}
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <p className="text-lg font-semibold">{user.username}{self && <Badge className="ml-2" variant="outline">{t("userManagementPage.you")}</Badge>}</p>
          <p className="text-sm text-muted-foreground">{roleLabel(user.role)} · {t("userManagementPage.created")} {formatTimestamp(user.createdAt)} · {t("userManagementPage.lastSignIn")} {formatTimestamp(user.lastLoginAt)}</p>
        </div>
        <Button type="button" size="sm" variant="outline" onClick={openAudit}>{t("usersExtra.viewAudit")}</Button>
      </div>
      <Tabs defaultValue="profile">
        <TabsList>
          <TabsTrigger value="profile">{t("userManagementPage.profileSecurity")}</TabsTrigger>
          <TabsTrigger value="access">{t("userManagementPage.hostAccess")}</TabsTrigger>
          <TabsTrigger value="sessions">{t("userManagementPage.sessions")} ({sessions.length})</TabsTrigger>
          <TabsTrigger value="tokens">{t("usersExtra.tokensTab")} ({userTokens.length})</TabsTrigger>
          <TabsTrigger value="logins">{t("userManagementPage.signIns")}</TabsTrigger>
        </TabsList>

        <TabsContent value="profile" className="space-y-5 pt-4">
          <form className="grid gap-3 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); void run(() => userAdminApi.profile(user.id, profile), t("userManagementPage.profileSaved")); }}>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("userManagementPage.displayName")}</span><Input className={`w-auto ${field}`} maxLength={64} value={profile.displayName} onChange={(e) => setProfile((v) => ({ ...v, displayName: e.target.value }))} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("userManagementPage.email")}</span><Input className={`w-auto ${field}`} type="email" maxLength={254} value={profile.email} onChange={(e) => setProfile((v) => ({ ...v, email: e.target.value }))} /></label>
            <label className="space-y-1 text-sm sm:col-span-2"><span className="text-muted-foreground">{t("userManagementPage.noteAdminsOnly")}</span><Input className={`w-auto ${field}`} maxLength={500} value={profile.note} onChange={(e) => setProfile((v) => ({ ...v, note: e.target.value }))} /></label>
            <div className="sm:col-span-2"><Button type="submit" disabled={busy}>{t("userManagementPage.saveProfile")}</Button></div>
          </form>
          <TemporaryAccount user={user} busy={busy} run={run} />

          <form className="space-y-2 rounded-lg border p-4" onSubmit={async (e) => {
            e.preventDefault();
            if (busy || !password) return;
            if (await confirm(t("userManagementPage.resetSPasswordAll", { user: user.username }))) {
              await run(() => userAdminApi.resetPassword(user.id, password, mustChange), t("userManagementPage.passwordReset"), () => { setPassword(""); void loadSessions(); void loadTokens(); });
            }
          }}>
            <p className="flex items-center gap-2 font-medium"><KeyRound className="h-4 w-4" />{t("userManagementPage.resetPassword")}</p>
            <div className="flex flex-wrap items-center gap-2">
              <Input className={`${field} max-w-xs`} type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder={t("userManagementPage.newPassword")} aria-label={t("userManagementPage.newPassword")} />
              <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => {
                const pw = generateStrongPassword();
                setPassword(pw);
                void copyText(pw).then(() => toast(t("usersExtra.passwordCopied")));
              }}><Copy className="h-3.5 w-3.5" />{t("usersExtra.generatePassword")}</Button>
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={mustChange} onChange={(e) => setMustChange(e.target.checked)} />{t("userManagementPage.mustChangeAtNext")}</label>
              <Button type="submit" variant="outline" disabled={busy || !password}>{t("userManagementPage.reset")}</Button>
            </div>
          </form>

          <div className="flex flex-wrap gap-2">
            {!self && (
              <Button variant="outline" disabled={busy} onClick={() => void run(
                () => userAdminApi.profile(user.id, { mustChangePassword: !user.mustChangePassword }),
                user.mustChangePassword ? t("usersExtra.clearForceChangeDone") : t("usersExtra.forceChangeDone"),
              )}>
                <KeyRound className="h-4 w-4" />
                {user.mustChangePassword ? t("usersExtra.clearForceChangeBtn") : t("usersExtra.forceChangeBtn")}
              </Button>
            )}
            {isLocked(user) && <Button variant="outline" disabled={busy} onClick={() => void run(() => userAdminApi.unlock(user.id), t("userManagementPage.unlocked"))}><Lock className="h-4 w-4" />{t("userManagementPage.unlockUntil", { t: formatTimestamp(user.lockedUntil) })}</Button>}
            {user.mfaEnabled && <Button variant="outline" disabled={busy} onClick={async () => {
              if (await confirm(t("userManagementPage.resetSTwoFactor", { user: user.username }), { destructive: true })) await run(() => userAdminApi.resetMfa(user.id), t("userManagementPage.twoFactorReset"));
            }}><ShieldOff className="h-4 w-4" />{t("userManagementPage.resetTwoFactor")}</Button>}
            {!self && <Button variant="outline" disabled={busy} onClick={async () => {
              const disable = user.status === "active";
              if (await confirm(disable ? t("userManagementPage.disableTheirSessionsStop", { user: user.username }) : t("userManagementPage.enable3", { user: user.username }), { destructive: disable })) await run(() => userAdminApi.update(user.id, { status: disable ? "disabled" : "active" }), disable ? t("userManagementPage.disabled") : t("userManagementPage.enabled"), onClosed);
            }}>{user.status === "active" ? t("userManagementPage.disableAccount") : t("userManagementPage.enableAccount")}</Button>}
            {!self && <Button variant="destructive" disabled={busy} onClick={async () => {
              if (await confirm(t("userManagementPage.deleteUserThisCannot", { user: user.username }), { destructive: true, confirmLabel: t("userManagementPage.delete2") })) await run(() => userAdminApi.remove(user.id), t("userManagementPage.userDeleted"), onClosed);
            }}><Trash2 className="h-4 w-4" />{t("userManagementPage.deleteUser")}</Button>}
          </div>
        </TabsContent>

        <TabsContent value="access" className="space-y-5 pt-4">
          {accessError ? <ErrorNotice compact error={accessError} onRetry={loadAccess} /> : null}
          {user.role === "admin" ? (
            <p className="text-sm text-muted-foreground">{t("userManagementPage.adminsCanReachEvery2")}</p>
          ) : user.role === "auditor" ? (
            <p className="text-sm text-muted-foreground">{t("usersExtra.auditorAccessHint")}</p>
          ) : (
            <>
              {cloneCandidates.length > 0 && (
                <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/20 p-3 text-sm">
                  <span className="text-xs text-muted-foreground">{t("usersExtra.cloneAccessLabel")}</span>
                  <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={cloneSourceId} disabled={accessBusy} onChange={(e) => setCloneSourceId(e.target.value)} aria-label={t("usersExtra.cloneAccessLabel")}>
                    <option value="">{t("usersExtra.cloneAccessPlaceholder")}</option>
                    {cloneCandidates.map((u) => <option key={u.id} value={u.id}>{u.username} ({roleLabel(u.role)})</option>)}
                  </Select>
                  <Button type="button" size="sm" variant="outline" disabled={accessBusy || !cloneSourceId} onClick={() => void cloneAccessFrom()}>{t("usersExtra.cloneAccessBtn")}</Button>
                </div>
              )}
              {accessibleEffective.length > 0 && (
                <div className="space-y-1.5 rounded-lg border bg-muted/20 p-3">
                  <p className="text-xs font-medium">{t("usersExtra.effectiveSummaryTitle")}</p>
                  <p className="text-xs text-muted-foreground">{t("usersExtra.effectiveSummaryHint", { n: accessibleEffective.length })}</p>
                  <div className="flex flex-wrap gap-1.5 pt-1">
                    {accessibleEffective.slice(0, 16).map((item) => (
                      <Badge key={item.hostId} variant="outline" className="text-xs">
                        {item.name || item.hostId} · {item.level} ({item.source === "direct" ? t("usersExtra.sourceDirect") : item.source === "group" ? t("usersExtra.sourceGroup") : item.source})
                      </Badge>
                    ))}
                  </div>
                </div>
              )}
              <div className="space-y-2">
                <p className="rounded-md bg-muted/50 p-3 text-xs text-muted-foreground">
                  {t("userManagementPage.effectiveLevelTheLower")}
                  <b className="text-foreground">{levels.find((l) => l.value === cap)?.label}</b>
                  {" · "}{levels.map((l) => `${l.label}：${l.hint}`).join("；")}
                </p>
                <p className="font-medium">{t("userManagementPage.grantByHostGroup")}</p>
                <p className="text-xs text-muted-foreground">{t("userManagementPage.aGroupGrantCovers")}</p>
                {groups.length ? (
                  <div className="flex flex-wrap gap-2">
                    {groups.map((group) => {
                      const grant = groupGrants.find((g) => g.groupId === group.id);
                      return (
                        <div key={group.id} className={`flex flex-wrap items-center gap-2 rounded-full border px-3 py-1 text-sm ${grant ? "border-primary bg-primary/10" : ""}`}>
                          <label className="flex cursor-pointer items-center gap-2"><Checkbox disabled={accessBusy} checked={Boolean(grant)} onChange={() => toggleGroup(group.id)} />{group.name}</label>
                          {grant && levelSelect(grant.level, (level) => void saveGroups(groupGrants.map((g) => (g.groupId === group.id ? { ...g, level } : g))), t("userManagementPage.levelFor", { g: group.name }))}
                          {grant && (
                            <Select className="w-auto h-7 rounded-md border bg-background px-1.5 text-xs" value="" disabled={accessBusy} onChange={(e) => {
                              const days = Number(e.target.value);
                              const expiresAt = days ? new Date(Date.now() + days * 86400000).toISOString() : "";
                              void saveGroups(groupGrants.map((g) => (g.groupId === group.id ? { ...g, expiresAt, expired: false } : g)));
                            }} aria-label={t("usersExtra.expiryLabel")}>
                              <option value="" disabled>{t("usersExtra.expiryPlaceholder")}</option>
                              <option value="0">{t("usersExtra.expiryNever")}</option>
                              <option value="1">{t("usersExtra.expiry1d")}</option>
                              <option value="7">{t("usersExtra.expiry7d")}</option>
                              <option value="30">{t("usersExtra.expiry30d")}</option>
                            </Select>
                          )}
                          {grant && expiryLabel(grant)}
                        </div>
                      );
                    })}
                  </div>
                ) : <p className="text-sm text-muted-foreground">{t("userManagementPage.noHostGroupsYet")}</p>}
              </div>
              <div className="space-y-2">
                <p className="font-medium">{t("userManagementPage.individualHosts")} <span className="text-xs font-normal text-muted-foreground">({hostAccess.length})</span></p>
                <Input className={`w-auto ${field}`} value={hostFilter} onChange={(e) => setHostFilter(e.target.value)} placeholder={t("userManagementPage.filterHosts")} aria-label={t("userManagementPage.filterHosts")} />
                <div className="max-h-80 space-y-1 overflow-y-auto rounded-md border p-2">
                  {shownHosts.map((host) => {
                    const grant = hostGrants.find((g) => g.hostId === host.id);
                    return (
                      <div key={host.id} className="flex flex-wrap items-center gap-2 rounded px-2 py-1.5 text-sm hover:bg-muted">
                        <label className="flex min-w-0 flex-1 cursor-pointer items-center gap-2">
                          <Checkbox disabled={accessBusy} checked={Boolean(grant)} onChange={() => void toggleHost(host.id)} />
                          <span className="truncate font-medium">{host.name}</span><span className="truncate text-xs text-muted-foreground">{host.address}</span>
                        </label>
                        {grant && expiryLabel(grant)}
                        {grant && (
                          <Select className="w-auto h-7 rounded-md border bg-background px-1.5 text-xs" value="" disabled={accessBusy} onChange={(e) => {
                            const days = Number(e.target.value);
                            void setHostLevel(grant, grant.level, days ? new Date(Date.now() + days * 86400000).toISOString() : "");
                          }} aria-label={t("userManagementPage.expiry")}>
                            <option value="" disabled>{t("userManagementPage.expiry2")}</option>
                            <option value="0">{t("userManagementPage.noExpiry")}</option>
                            <option value="1">{t("userManagementPage.n1Day")}</option>
                            <option value="7">{t("userManagementPage.n7Days")}</option>
                            <option value="30">{t("userManagementPage.n30Days")}</option>
                          </Select>
                        )}
                        {grant && levelSelect(grant.level, (level) => void setHostLevel(grant, level), t("userManagementPage.levelFor2", { h: host.name }))}
                      </div>
                    );
                  })}
                  {!shownHosts.length && <p className="p-2 text-sm text-muted-foreground">{t("userManagementPage.noHosts")}</p>}
                </div>
              </div>
            </>
          )}
        </TabsContent>

        <TabsContent value="sessions" className="space-y-3 pt-4">
          <SessionsTable sessions={sessions} busy={busy} onRevoke={(session) => void run(() => userAdminApi.revokeSession(user.id, session.id), t("userManagementPage.sessionSignedOut"), () => void loadSessions())} />
          {sessions.some((s) => !s.current) && <Button variant="outline" disabled={busy} onClick={async () => {
            if (await confirm(t("userManagementPage.signOutEverywhere", { user: user.username }))) await run(() => userAdminApi.revokeSessions(user.id), t("userManagementPage.signedOutEverywhere"), () => void loadSessions());
          }}>{t("userManagementPage.signOutEverywhere2")}</Button>}
        </TabsContent>

        <TabsContent value="tokens" className="space-y-3 pt-4">
          {userTokens.length ? (
            <ul className="divide-y rounded-md border text-sm">
              {userTokens.map((tok) => {
                const expired = Boolean(tok.expiresAt && new Date(tok.expiresAt).getTime() <= Date.now());
                return (
                  <li key={tok.id} className="flex flex-wrap items-center gap-2 px-3 py-2">
                    <span className="font-medium">{tok.name}</span>
                    <code className="text-xs text-muted-foreground">{tok.hint}…</code>
                    {tok.readOnly ? <Badge variant="secondary">{t("usersExtra.readOnly")}</Badge> : <Badge variant="warning">{t("usersExtra.readWrite")}</Badge>}
                    {expired && <Badge variant="danger">{t("usersExtra.tokenExpired")}</Badge>}
                    <span className="min-w-0 flex-1 text-xs text-muted-foreground">{formatTimestamp(tok.createdAt)}{tok.lastUsedAt ? ` · ${formatTimestamp(tok.lastUsedAt)}` : ""}</span>
                    <Button size="sm" variant="ghost" disabled={busy} aria-label={t("usersExtra.tokenRevokeLabel")} title={t("usersExtra.tokenRevokeLabel")} onClick={async () => {
                      if (!(await confirm(t("usersExtra.tokenRevokeBody", { name: tok.name }), { title: t("usersExtra.tokenRevokeTitle", { user: user.username }), confirmLabel: t("usersExtra.tokenRevokeLabel"), destructive: true }))) return;
                      await run(() => v8Api.call("DELETE", `/api/v8/account/api-tokens/${encodeURIComponent(tok.id)}`), t("usersExtra.tokenRevoked"), () => void loadTokens());
                    }}>
                      <Trash2 className="h-3.5 w-3.5" />
                    </Button>
                  </li>
                );
              })}
            </ul>
          ) : (
            <p className="text-sm text-muted-foreground">{t("usersExtra.noTokens")}</p>
          )}
        </TabsContent>

        <TabsContent value="logins" className="pt-4">
          <DataTable
            id="user-logins"
            rows={logins}
            rowKey={(event) => `${event.at}-${event.action}-${event.clientIp || ""}`}
            emptyTitle={t("userManagementPage.noSignInRecords")}
            initialSort={{ key: "at", direction: "desc" }}
            columns={[
              { key: "at", header: t("userManagementPage.time"), required: true, value: (event) => event.at, cell: (event) => <span className="whitespace-nowrap">{formatTimestamp(event.at)}</span> },
              { key: "event", header: t("userManagementPage.event"), value: (event) => loginEventLabel(event.action), cell: (event) => <>{loginEventLabel(event.action)}<span className="block text-xs text-muted-foreground">{readableAuditMessage(event.message || "", event.outcome)}</span></> },
              { key: "outcome", header: t("userManagementPage.result"), value: (event) => outcomeLabel(event.outcome), cell: (event) => <Badge variant={event.outcome === "success" ? "success" : failed(event) ? "danger" : "secondary"}>{outcomeLabel(event.outcome)}</Badge> },
              { key: "from", header: t("userManagementPage.from"), value: (event) => event.clientIp || "", cell: (event) => <span className="font-mono text-xs">{event.clientIp || "—"}</span> },
            ]}
          />
        </TabsContent>
      </Tabs>
    </div>
  );
}
