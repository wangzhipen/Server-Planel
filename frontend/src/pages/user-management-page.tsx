import { PageActions } from "@/components/page-shell";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { useRemembered } from "@/lib/remembered";
import { ChevronLeft, ChevronRight, Copy, Download, KeyRound, Loader2, MailPlus, Lock, RefreshCw, Search, ShieldCheck, ShieldOff, Trash2, UserCog, UserPlus, HelpCircle } from "lucide-react";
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
import { failed, outcomeLabel } from "@/pages/audit-describe";

const field = "h-10 w-full rounded-md border bg-background px-3 text-sm";
const PAGE_SIZE = 20;

type Filter = "all" | "active" | "disabled" | "locked" | "mustChange" | "noMfa" | "expiring";
type SortBy = "" | "username" | "lastLogin" | "sessions";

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
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [users, setUsers] = useState<ManagedUser[]>([]);
  const [groups, setGroups] = useState<HostGroup[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [query, setQuery] = useRemembered("users.query", "");
  const [role, setRole] = useRemembered<"all" | Role>("users.role", "all");
  const [filter, setFilter] = useRemembered<Filter>("users.filter", "all");
  const [sortBy, setSortBy] = useRemembered<SortBy>("users.sort", "");
  const [page, setPage] = useState(0);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [creating, setCreating] = useState(false);
  const [inviting, setInviting] = useState(false);
  const [rolesOpen, setRolesOpen] = useState(false);
  const [detailId, setDetailId] = useState("");
  const [busy, setBusy] = useState(false);
  const [roleBusyId, setRoleBusyId] = useState("");
  const [selfId, setSelfId] = useState("");
  const detail = useMemo(() => (detailId ? users.find((u) => u.id === detailId) || null : null), [users, detailId]);

  const roleLabel = (value: string) => (value === "admin" ? tx("管理员", "Admin") : value === "readonly" ? tx("只读用户", "Read-only") : value === "auditor" ? t("userInvites.roleAuditor") : value === "user" ? tx("普通用户", "User") : tx("运维人员", "Operator"));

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
    const needle = query.trim().toLowerCase();
    const list = users.filter((user) => {
      if (role !== "all" && user.role !== role) return false;
      if (filter === "active" && user.status !== "active") return false;
      if (filter === "disabled" && user.status === "active") return false;
      if (filter === "locked" && !isLocked(user)) return false;
      if (filter === "mustChange" && !user.mustChangePassword) return false;
      if (filter === "noMfa" && user.mfaEnabled) return false;
      if (filter === "expiring" && !user.expiresAt) return false;
      if (!needle) return true;
      return [user.username, user.displayName, user.email, user.note].some((value) => (value || "").toLowerCase().includes(needle));
    });
    if (sortBy === "username") return list.slice().sort((a, b) => a.username.localeCompare(b.username));
    if (sortBy === "lastLogin") return list.slice().sort((a, b) => String(b.lastLoginAt || "").localeCompare(String(a.lastLoginAt || "")));
    if (sortBy === "sessions") return list.slice().sort((a, b) => (b.sessionCount || 0) - (a.sessionCount || 0));
    return list;
  }, [users, query, role, filter, sortBy]);
  const pages = Math.max(1, Math.ceil(filtered.length / PAGE_SIZE));
  const current = Math.min(page, pages - 1);
  const visible = filtered.slice(current * PAGE_SIZE, current * PAGE_SIZE + PAGE_SIZE);
  useEffect(() => {
    setPage(0);
    setSelected(new Set());
  }, [query, role, filter]);
  const counts = useMemo(() => ({
    total: users.length,
    admins: users.filter((u) => u.role === "admin" && u.status === "active").length,
    disabled: users.filter((u) => u.status !== "active").length,
    locked: users.filter(isLocked).length,
  }), [users]);
  const selectableVisible = visible.filter((u) => u.id !== selfId);
  const allVisibleSelected = selectableVisible.length > 0 && selectableVisible.every((u) => selected.has(u.id));

  function exportUsers(format: "csv" | "json") {
    if (!filtered.length) return;
    const stamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
    if (format === "json") {
      downloadUserFile(JSON.stringify(filtered, null, 2), `users-${stamp}.json`, "application/json;charset=utf-8");
    } else {
      const headers = ["id", "username", "displayName", "email", "role", "status", "mfaEnabled", "mustChangePassword", "hostCount", "groupCount", "sessionCount", "lastLoginAt", "expiresAt", "createdAt"];
      const esc = (v: unknown) => `"${String(v ?? "").replace(/"/g, '""')}"`;
      const lines = [
        headers.join(","),
        ...filtered.map((u) =>
          [u.id, u.username, u.displayName, u.email, u.role, u.status, u.mfaEnabled, u.mustChangePassword, u.hostCount, u.groupIds.length, u.sessionCount, u.lastLoginAt || "", u.expiresAt || "", u.createdAt || ""]
            .map(esc)
            .join(","),
        ),
      ];
      downloadUserFile("\uFEFF" + lines.join("\n"), `users-${stamp}.csv`, "text/csv;charset=utf-8");
    }
    toast(t("usersExtra.exported", { n: filtered.length }));
  }

  function toggle(id: string) {
    setSelected((items) => {
      const next = new Set(items);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  async function batch(action: "enable" | "disable" | "delete" | "unlock" | "signout") {
    const ids = [...selected];
    if (!ids.length) return;
    const verb =
      action === "delete" ? tx("删除", "delete")
      : action === "disable" ? tx("禁用", "disable")
      : action === "unlock" ? t("usersExtra.batchUnlock")
      : action === "signout" ? t("usersExtra.batchSignout")
      : tx("启用", "enable");
    const ok = await confirm(tx("确定要{verb}选中的 {n} 个用户吗？{extra}", "{verb} {n} selected users?{extra}", { verb, n: ids.length, extra: action === "delete" ? tx("删除后其登录会话立即失效，此操作不可撤销。", " Their sessions end immediately; this cannot be undone.") : "" }), { destructive: action === "delete" || action === "disable" || action === "signout", confirmLabel: verb });
    if (!ok) return;
    setBusy(true);
    try {
      const result = await userAdminApi.batch(action, ids);
      const failed = result.results.filter((r) => !r.success);
      toast(failed.length ? tx("部分完成：{ok} 成功，{bad} 失败", "Partly done: {ok} ok, {bad} failed", { ok: ids.length - failed.length, bad: failed.length }) : tx("已完成", "Done"), failed.map((r) => `${users.find((u) => u.id === r.id)?.username || r.id}: ${r.message}`).join("; "));
      setSelected(new Set());
      await reload();
    } catch (error) {
      toast(tx("操作失败", "Operation failed"), message(error));
    } finally {
      setBusy(false);
    }
  }

  async function changeRole(user: ManagedUser, next: Role) {
    if (next === user.role || roleBusyId) return;
    if (!(await confirm(tx("把 {user} 的角色改为「{role}」？", "Change {user}'s role to {role}?", { user: user.username, role: roleLabel(next) })))) return;
    setRoleBusyId(user.id);
    try {
      await userAdminApi.update(user.id, { role: next });
      toast(tx("角色已更新", "Role updated"));
      await reload();
    } catch (error) {
      toast(tx("操作失败", "Operation failed"), message(error));
    } finally {
      setRoleBusyId("");
    }
  }

  return (
    <div className="space-y-5">
      {confirmDialog}
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">{tx("用户管理", "Users")}</p>
          <p className="mt-1 text-sm text-muted-foreground">{tx("管理面板账号、角色、主机/主机组授权、登录会话和安全状态。", "Manage panel accounts, roles, host and host-group access, sessions and security state.")}</p>
        </div>
        <PageActions primary={<Button onClick={() => setCreating(true)}><UserPlus className="h-4 w-4" />{tx("新建用户", "New user")}</Button>}>
          <Button variant="outline" onClick={() => void reload()} disabled={loading}><RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />{tx("刷新", "Refresh")}</Button>
          <Button variant="outline" onClick={() => setInviting(true)}><MailPlus className="h-4 w-4" />{t("userInvites.button")}</Button>
          <Button variant="outline" size="sm" onClick={() => exportUsers("csv")} disabled={!filtered.length}><Download className="h-4 w-4" />{t("usersExtra.exportCsv")}</Button>
          <Button variant="outline" onClick={() => setRolesOpen(true)}><HelpCircle className="h-4 w-4" />{t("userRoles.button")}</Button>
          <Button variant="outline" size="sm" onClick={() => exportUsers("json")} disabled={!filtered.length}><Download className="h-4 w-4" />{t("usersExtra.exportJson")}</Button>
        </PageActions>
        <RoleTableDialog open={rolesOpen} onOpenChange={setRolesOpen} />
      </div>

      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        {[
          { label: tx("全部用户", "All users"), value: counts.total, key: "all" as Filter },
          { label: tx("有效管理员", "Active admins"), value: counts.admins, key: "active" as Filter },
          { label: tx("已禁用", "Disabled"), value: counts.disabled, key: "disabled" as Filter },
          { label: tx("已锁定", "Locked"), value: counts.locked, key: "locked" as Filter },
        ].map((item, index) => (
          <PlainButton key={index} type="button" onClick={() => { setFilter(item.key); setRole(index === 1 ? "admin" : "all"); }} className="rounded-xl border bg-card p-3 text-left hover:border-primary/40">
            <p className="text-xs text-muted-foreground">{item.label}</p>
            <p className="mt-1 text-xl font-semibold">{loading && !users.length ? "—" : item.value}</p>
          </PlainButton>
        ))}
      </div>

      <Card>
        <CardContent className="space-y-4 pt-5">
          <div className="flex flex-col gap-2 md:flex-row">
            <label className="relative flex-1">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <Input className={`w-auto ${field} pl-9`} value={query} onChange={(e) => setQuery(e.target.value)} placeholder={tx("搜索用户名、显示名、邮箱、备注", "Search username, name, email, note")} aria-label={tx("搜索用户", "Search users")} />
            </label>
            <Select className={`${field} md:w-40`} value={role} onChange={(e) => setRole(e.target.value as "all" | Role)} aria-label={tx("角色", "Role")}>
              <option value="all">{tx("全部角色", "All roles")}</option>
              <option value="admin">{roleLabel("admin")}</option>
              <option value="member">{roleLabel("member")}</option>
              <option value="user">{roleLabel("user")}</option>
              <option value="readonly">{roleLabel("readonly")}</option>
              <option value="auditor">{roleLabel("auditor")}</option>
            </Select>
            <Select className={`${field} md:w-44`} value={filter} onChange={(e) => setFilter(e.target.value as Filter)} aria-label={tx("状态", "Status")}>
              <option value="all">{tx("全部状态", "All states")}</option>
              <option value="active">{tx("正常", "Active")}</option>
              <option value="disabled">{tx("已禁用", "Disabled")}</option>
              <option value="locked">{tx("已锁定", "Locked")}</option>
              <option value="mustChange">{tx("需改密码", "Must change password")}</option>
              <option value="noMfa">{tx("未开两步验证", "No two-factor")}</option>
              <option value="expiring">{t("usersExtra.filterExpiring")}</option>
            </Select>
            <Select className={`${field} md:w-36`} value={sortBy} onChange={(e) => setSortBy(e.target.value as SortBy)} aria-label={t("usersExtra.sortLabel")}>
              <option value="">{t("usersExtra.sortDefault")}</option>
              <option value="username">{t("usersExtra.sortUsername")}</option>
              <option value="lastLogin">{t("usersExtra.sortLastLogin")}</option>
              <option value="sessions">{t("usersExtra.sortSessions")}</option>
            </Select>
          </div>

          {selected.size > 0 && (
            <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/40 px-3 py-2 text-sm">
              <span>{tx("已选 {n} 个", "{n} selected", { n: selected.size })}</span>
              <Button size="sm" variant="outline" disabled={busy} onClick={() => void batch("enable")}>{tx("启用", "Enable")}</Button>
              <Button size="sm" variant="outline" disabled={busy} onClick={() => void batch("disable")}>{tx("禁用", "Disable")}</Button>
              <Button size="sm" variant="outline" disabled={busy} onClick={() => void batch("unlock")}>{t("usersExtra.batchUnlock")}</Button>
              <Button size="sm" variant="outline" disabled={busy} onClick={() => void batch("signout")}>{t("usersExtra.batchSignout")}</Button>
              <Button size="sm" variant="destructive" disabled={busy} onClick={() => void batch("delete")}><Trash2 className="h-3.5 w-3.5" />{tx("删除", "Delete")}</Button>
              <Button size="sm" variant="ghost" onClick={() => setSelected(new Set())}>{tx("取消选择", "Clear")}</Button>
            </div>
          )}

          {loading && !users.length ? (
            <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />
          ) : loadError ? (
            <p className="text-sm text-destructive">{loadError}</p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full min-w-[620px] text-sm">
                <thead className="text-left text-xs text-muted-foreground">
                  <tr>
                    <th className="w-8 py-2"><Checkbox aria-label={tx("全选本页", "Select page")} disabled={!selectableVisible.length} checked={allVisibleSelected} onChange={() => setSelected((items) => {
                      const next = new Set(items);
                      selectableVisible.forEach((u) => (allVisibleSelected ? next.delete(u.id) : next.add(u.id)));
                      return next;
                    })} /></th>
                    <th className="py-2 pr-3">{tx("用户", "User")}</th>
                    <th className="py-2 pr-3">{tx("角色", "Role")}</th>
                    <th className="py-2 pr-3">{tx("状态", "Status")}</th>
                    <th className="py-2 pr-3">{tx("授权", "Access")}</th>
                    <th className="py-2 pr-3">{tx("最近登录", "Last sign-in")}</th>
                    <th className="py-2 text-right">{tx("操作", "Actions")}</th>
                  </tr>
                </thead>
                <tbody>
                  {visible.map((user) => (
                    <tr key={user.id} className="border-t align-top">
                      <td className="py-3"><Checkbox disabled={user.id === selfId} aria-label={user.username} checked={selected.has(user.id)} onChange={() => toggle(user.id)} /></td>
                      <td className="py-3 pr-3">
                        <PlainButton type="button" className="text-left" onClick={() => setDetailId(user.id)}>
                          <span className="font-medium hover:underline">{user.username}</span>
                          {user.id === selfId && <Badge className="ml-2" variant="outline">{tx("你", "You")}</Badge>}
                          {(user.displayName || user.email) && <span className="block text-xs text-muted-foreground">{[user.displayName, user.email].filter(Boolean).join(" · ")}{user.email && !user.emailVerified && <span className="ml-1 text-warning">{t("accountEmail.unverified")}</span>}</span>}
                        </PlainButton>
                      </td>
                      <td className="py-3 pr-3">
                        <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={user.role} disabled={user.id === selfId || roleBusyId === user.id} onChange={(e) => void changeRole(user, e.target.value as Role)} aria-label={tx("角色", "Role")}>
                          <option value="admin">{roleLabel("admin")}</option>
                          <option value="member">{roleLabel("member")}</option>
                          <option value="user">{roleLabel("user")}</option>
                          <option value="readonly">{roleLabel("readonly")}</option>
                          <option value="auditor">{roleLabel("auditor")}</option>
                        </Select>
                      </td>
                      <td className="py-3 pr-3">
                        <div className="flex flex-wrap gap-1">
                          <Badge variant={user.status === "active" ? "success" : "secondary"}>{user.status === "active" ? tx("正常", "Active") : tx("已禁用", "Disabled")}</Badge>
                          {isLocked(user) && <Badge variant="danger"><Lock className="mr-1 h-3 w-3" />{tx("锁定中", "Locked")}</Badge>}
                          <ExpiryBadge user={user} />
                          {user.mustChangePassword && <Badge variant="warning">{tx("需改密码", "Must change")}</Badge>}
                          {user.mfaEnabled ? <Badge variant="outline"><ShieldCheck className="mr-1 h-3 w-3" />2FA</Badge> : null}
                        </div>
                      </td>
                      <td className="py-3 pr-3 text-xs text-muted-foreground">
                        {user.role === "admin" || user.role === "auditor" ? tx("全部主机", "All hosts") : tx("{h} 台主机 · {g} 个组", "{h} hosts · {g} groups", { h: user.hostCount, g: user.groupIds.length })}
                        {user.sessionCount > 0 && <span className="block">{tx("{n} 个在线会话", "{n} active sessions", { n: user.sessionCount })}</span>}
                      </td>
                      <td className="py-3 pr-3 whitespace-nowrap text-xs">{formatTimestamp(user.lastLoginAt)}</td>
                      <td className="py-3 text-right"><Button size="sm" variant="outline" onClick={() => setDetailId(user.id)}><UserCog className="h-3.5 w-3.5" />{tx("管理", "Manage")}</Button></td>
                    </tr>
                  ))}
                  {!visible.length && <tr><td colSpan={7} className="py-10 text-center text-sm text-muted-foreground">{tx("没有符合条件的用户", "No users match")}</td></tr>}
                </tbody>
              </table>
            </div>
          )}
          <div className="flex items-center justify-between text-xs text-muted-foreground">
            <span>{tx("共 {n} 个，当前第 {p}/{t} 页", "{n} users · page {p} of {t}", { n: filtered.length, p: current + 1, t: pages })}</span>
            <div className="flex gap-1">
              <Button size="sm" variant="outline" disabled={current === 0} onClick={() => setPage(current - 1)} aria-label={tx("上一页", "Previous page")}><ChevronLeft className="h-4 w-4" /></Button>
              <Button size="sm" variant="outline" disabled={current >= pages - 1} onClick={() => setPage(current + 1)} aria-label={tx("下一页", "Next page")}><ChevronRight className="h-4 w-4" /></Button>
            </div>
          </div>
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
  const { t, tx } = useI18n();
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
            <DialogTitle>{tx("新建用户", "New user")}</DialogTitle>
            <DialogDescription>{tx("密码需符合「设置 → 安全」中的密码策略。建议勾选首次登录修改密码。", "The password must satisfy Settings → Security. Requiring a change at first sign-in is recommended.")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("用户名", "Username")}</span><Input className={`w-auto ${field}`} required maxLength={64} autoComplete="off" value={form.username} onChange={set("username")} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("初始密码", "Initial password")}</span><Input className={`w-auto ${field}`} required type="password" autoComplete="new-password" value={form.password} onChange={set("password")} aria-invalid={Boolean(problem)} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("角色", "Role")}</span>
              <Select className={`w-auto ${field}`} value={form.role} onChange={set("role")}>
                <option value="member">{roleLabel("member")}</option>
                <option value="user">{roleLabel("user")}</option>
                <option value="readonly">{roleLabel("readonly")}</option>
                <option value="auditor">{roleLabel("auditor")}</option>
                <option value="admin">{roleLabel("admin")}</option>
              </Select>
            </label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("显示名称", "Display name")}</span><Input className={`w-auto ${field}`} maxLength={64} value={form.displayName} onChange={set("displayName")} /></label>
            <label className="space-y-1 text-sm sm:col-span-2"><span className="text-muted-foreground">{tx("邮箱", "Email")}</span><Input className={`w-auto ${field}`} type="email" maxLength={254} value={form.email} onChange={set("email")} /></label>
            <label className="space-y-1 text-sm sm:col-span-2"><span className="text-muted-foreground">{tx("备注", "Note")}</span><Input className={`w-auto ${field}`} maxLength={500} value={form.note} onChange={set("note")} /></label>
            <label className="flex items-center gap-2 text-sm sm:col-span-2"><Checkbox checked={form.mustChangePassword} onChange={(e) => setForm((v) => ({ ...v, mustChangePassword: e.target.checked }))} />{tx("首次登录必须修改密码", "Require a new password at first sign-in")}</label>
            <p className="text-xs text-muted-foreground sm:col-span-2">
              {form.role === "admin" ? tx("管理员可访问全部主机和全部管理功能。", "Admins can reach every host and every admin function.") : form.role === "auditor" ? t("userInvites.auditorHint") : form.role === "readonly" ? tx("只读用户只能查看被授权主机的数据，不能打开终端、文件、远程桌面，也不能执行任何变更。", "Read-only users can view granted hosts but cannot open terminals, files or desktops, or change anything.") : form.role === "user" ? tx("普通用户在被授权主机上最多「操作」级：可启停服务、改文件和配置，不能删除、卸载、打开终端。", "Users can at most operate granted hosts: start services, edit files and settings, but not delete, uninstall or open a terminal.") : tx("运维人员可在被授权的主机上操作（按主机或主机组授予 查看 / 操作 / 管理 级别）。", "Operators work on granted hosts at the level granted per host or group: view, operate or manage.")}
            </p>
            {error && <p role="alert" className="text-sm text-destructive sm:col-span-2">{error}</p>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>{tx("取消", "Cancel")}</Button>
            <Button type="submit" disabled={busy}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("创建", "Create")}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function UserDetail({ user, allUsers, self, groups, roleLabel, onChanged, onClosed }: { user: ManagedUser; allUsers: ManagedUser[]; self: boolean; groups: HostGroup[]; roleLabel: (role: string) => string; onChanged: () => void; onClosed: () => void }) {
  const { t, tx } = useI18n();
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
    { value: "view", label: tx("查看", "View"), hint: tx("只读：指标、列表、日志、配置", "Read only: metrics, lists, logs, settings") },
    { value: "operate", label: tx("操作", "Operate"), hint: tx("可启停服务、改文件和配置、建站、装软件", "Start services, edit files and settings, create sites, install software") },
    { value: "manage", label: tx("管理", "Manage"), hint: tx("另可删除、卸载、结束进程、关端口、打开终端", "Also delete, uninstall, kill processes, close ports, open a terminal") },
  ];
  const rank = (level: GrantLevel) => levels.findIndex((l) => l.value === level);
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [logins, setLogins] = useState<LoginEvent[]>([]);
  const [hostFilter, setHostFilter] = useState("");

  async function run(action: () => Promise<unknown>, ok: string, after?: () => void) {
    setBusy(true);
    try {
      await action();
      toast(ok);
      after?.();
      onChanged();
    } catch (error) {
      toast(tx("操作失败", "Operation failed"), message(error));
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
  useEffect(() => {
    v8Api.listHosts().then((r) => setHosts(((r as { hosts?: Array<{ id: string; name: string; address: string }> }).hosts || []))).catch(() => undefined);
    userAdminApi.hosts(user.id).then((r) => setHostGrants(r.grants || (r.hostIds || []).map((hostId) => ({ hostId, level: "operate" as GrantLevel })))).catch(() => undefined);
    userAdminApi.groups(user.id).then((r) => setGroupGrants(r.grants || (r.groupIds || []).map((groupId) => ({ groupId, level: "operate" as GrantLevel })))).catch(() => undefined);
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
      toast(tx("操作失败", "Operation failed"), message(error));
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
      toast(tx("操作失败", "Operation failed"), message(error));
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
      toast(tx("操作失败", "Operation failed"), message(error));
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
      toast(tx("操作失败", "Operation failed"), message(error));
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
    grant.expiresAt ? <span className={grant.expired ? "text-xs text-destructive" : "text-xs text-muted-foreground"}>{grant.expired ? tx("已过期", "Expired") : tx("至 {t}", "until {t}", { t: formatTimestamp(grant.expiresAt) })}</span> : null;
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
          <p className="text-lg font-semibold">{user.username}{self && <Badge className="ml-2" variant="outline">{tx("你", "You")}</Badge>}</p>
          <p className="text-sm text-muted-foreground">{roleLabel(user.role)} · {tx("创建于", "Created")} {formatTimestamp(user.createdAt)} · {tx("最近登录", "Last sign-in")} {formatTimestamp(user.lastLoginAt)}</p>
        </div>
        <Button type="button" size="sm" variant="outline" onClick={openAudit}>{t("usersExtra.viewAudit")}</Button>
      </div>
      <Tabs defaultValue="profile">
        <TabsList>
          <TabsTrigger value="profile">{tx("资料与安全", "Profile & security")}</TabsTrigger>
          <TabsTrigger value="access">{tx("主机权限", "Host access")}</TabsTrigger>
          <TabsTrigger value="sessions">{tx("会话", "Sessions")} ({sessions.length})</TabsTrigger>
          <TabsTrigger value="tokens">{t("usersExtra.tokensTab")} ({userTokens.length})</TabsTrigger>
          <TabsTrigger value="logins">{tx("登录记录", "Sign-ins")}</TabsTrigger>
        </TabsList>

        <TabsContent value="profile" className="space-y-5 pt-4">
          <form className="grid gap-3 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); void run(() => userAdminApi.profile(user.id, profile), tx("资料已保存", "Profile saved")); }}>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("显示名称", "Display name")}</span><Input className={`w-auto ${field}`} maxLength={64} value={profile.displayName} onChange={(e) => setProfile((v) => ({ ...v, displayName: e.target.value }))} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("邮箱", "Email")}</span><Input className={`w-auto ${field}`} type="email" maxLength={254} value={profile.email} onChange={(e) => setProfile((v) => ({ ...v, email: e.target.value }))} /></label>
            <label className="space-y-1 text-sm sm:col-span-2"><span className="text-muted-foreground">{tx("备注（仅管理员可见）", "Note (admins only)")}</span><Input className={`w-auto ${field}`} maxLength={500} value={profile.note} onChange={(e) => setProfile((v) => ({ ...v, note: e.target.value }))} /></label>
            <div className="sm:col-span-2"><Button type="submit" disabled={busy}>{tx("保存资料", "Save profile")}</Button></div>
          </form>
          <TemporaryAccount user={user} busy={busy} run={run} />

          <form className="space-y-2 rounded-lg border p-4" onSubmit={async (e) => {
            e.preventDefault();
            if (busy || !password) return;
            if (await confirm(tx("重置 {user} 的密码？该用户的所有登录会话会立即退出。", "Reset {user}'s password? All their sessions end now.", { user: user.username }))) {
              await run(() => userAdminApi.resetPassword(user.id, password, mustChange), tx("密码已重置", "Password reset"), () => { setPassword(""); void loadSessions(); void loadTokens(); });
            }
          }}>
            <p className="flex items-center gap-2 font-medium"><KeyRound className="h-4 w-4" />{tx("重置密码", "Reset password")}</p>
            <div className="flex flex-wrap items-center gap-2">
              <Input className={`${field} max-w-xs`} type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder={tx("新密码", "New password")} aria-label={tx("新密码", "New password")} />
              <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => {
                const pw = generateStrongPassword();
                setPassword(pw);
                void copyText(pw).then(() => toast(t("usersExtra.passwordCopied")));
              }}><Copy className="h-3.5 w-3.5" />{t("usersExtra.generatePassword")}</Button>
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={mustChange} onChange={(e) => setMustChange(e.target.checked)} />{tx("下次登录必须修改", "Must change at next sign-in")}</label>
              <Button type="submit" variant="outline" disabled={busy || !password}>{tx("重置", "Reset")}</Button>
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
            {isLocked(user) && <Button variant="outline" disabled={busy} onClick={() => void run(() => userAdminApi.unlock(user.id), tx("已解除锁定", "Unlocked"))}><Lock className="h-4 w-4" />{tx("解除锁定（至 {t}）", "Unlock (until {t})", { t: formatTimestamp(user.lockedUntil) })}</Button>}
            {user.mfaEnabled && <Button variant="outline" disabled={busy} onClick={async () => {
              if (await confirm(tx("重置 {user} 的两步验证？用于用户丢失身份验证器的情况，重置后可只凭密码登录。", "Reset {user}'s two-factor authentication? Use this when the authenticator is lost; they can then sign in with the password alone.", { user: user.username }), { destructive: true })) await run(() => userAdminApi.resetMfa(user.id), tx("两步验证已重置", "Two-factor reset"));
            }}><ShieldOff className="h-4 w-4" />{tx("重置两步验证", "Reset two-factor")}</Button>}
            {!self && <Button variant="outline" disabled={busy} onClick={async () => {
              const disable = user.status === "active";
              if (await confirm(disable ? tx("禁用 {user}？其登录会话会立即失效。", "Disable {user}? Their sessions stop working now.", { user: user.username }) : tx("启用 {user}？", "Enable {user}?", { user: user.username }), { destructive: disable })) await run(() => userAdminApi.update(user.id, { status: disable ? "disabled" : "active" }), disable ? tx("已禁用", "Disabled") : tx("已启用", "Enabled"), onClosed);
            }}>{user.status === "active" ? tx("禁用账号", "Disable account") : tx("启用账号", "Enable account")}</Button>}
            {!self && <Button variant="destructive" disabled={busy} onClick={async () => {
              if (await confirm(tx("删除用户 {user}？此操作不可撤销。", "Delete user {user}? This cannot be undone.", { user: user.username }), { destructive: true, confirmLabel: tx("删除", "Delete") })) await run(() => userAdminApi.remove(user.id), tx("用户已删除", "User deleted"), onClosed);
            }}><Trash2 className="h-4 w-4" />{tx("删除用户", "Delete user")}</Button>}
          </div>
        </TabsContent>

        <TabsContent value="access" className="space-y-5 pt-4">
          {user.role === "admin" ? (
            <p className="text-sm text-muted-foreground">{tx("管理员可以访问全部主机，无需单独授权。", "Admins can reach every host; no grants needed.")}</p>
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
                  {tx("实际权限 = 角色上限与授权级别中较低者；同一主机有多条授权时取最高。该用户角色上限：", "Effective level = the lower of the role's cap and the grant; the strongest grant on a host wins. This user's cap: ")}
                  <b className="text-foreground">{levels.find((l) => l.value === cap)?.label}</b>
                  {" · "}{levels.map((l) => `${l.label}：${l.hint}`).join("；")}
                </p>
                <p className="font-medium">{tx("按主机组授权", "Grant by host group")}</p>
                <p className="text-xs text-muted-foreground">{tx("授权一个组后，组内现在和以后加入的主机都可访问。主机组在「主机」页管理。", "A group grant covers every host in the group, now and later. Manage groups on the Hosts page.")}</p>
                {groups.length ? (
                  <div className="flex flex-wrap gap-2">
                    {groups.map((group) => {
                      const grant = groupGrants.find((g) => g.groupId === group.id);
                      return (
                        <div key={group.id} className={`flex flex-wrap items-center gap-2 rounded-full border px-3 py-1 text-sm ${grant ? "border-primary bg-primary/10" : ""}`}>
                          <label className="flex cursor-pointer items-center gap-2"><Checkbox disabled={accessBusy} checked={Boolean(grant)} onChange={() => toggleGroup(group.id)} />{group.name}</label>
                          {grant && levelSelect(grant.level, (level) => void saveGroups(groupGrants.map((g) => (g.groupId === group.id ? { ...g, level } : g))), tx("{g} 的权限级别", "Level for {g}", { g: group.name }))}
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
                ) : <p className="text-sm text-muted-foreground">{tx("还没有主机组。", "No host groups yet.")}</p>}
              </div>
              <div className="space-y-2">
                <p className="font-medium">{tx("单台主机授权", "Individual hosts")} <span className="text-xs font-normal text-muted-foreground">({hostAccess.length})</span></p>
                <Input className={`w-auto ${field}`} value={hostFilter} onChange={(e) => setHostFilter(e.target.value)} placeholder={tx("筛选主机", "Filter hosts")} aria-label={tx("筛选主机", "Filter hosts")} />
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
                          }} aria-label={tx("有效期", "Expiry")}>
                            <option value="" disabled>{tx("有效期…", "Expiry…")}</option>
                            <option value="0">{tx("长期有效", "No expiry")}</option>
                            <option value="1">{tx("1 天", "1 day")}</option>
                            <option value="7">{tx("7 天", "7 days")}</option>
                            <option value="30">{tx("30 天", "30 days")}</option>
                          </Select>
                        )}
                        {grant && levelSelect(grant.level, (level) => void setHostLevel(grant, level), tx("{h} 的权限级别", "Level for {h}", { h: host.name }))}
                      </div>
                    );
                  })}
                  {!shownHosts.length && <p className="p-2 text-sm text-muted-foreground">{tx("没有主机", "No hosts")}</p>}
                </div>
              </div>
            </>
          )}
        </TabsContent>

        <TabsContent value="sessions" className="space-y-3 pt-4">
          <SessionsTable sessions={sessions} busy={busy} onRevoke={(session) => void run(() => userAdminApi.revokeSession(user.id, session.id), tx("已退出该会话", "Session signed out"), () => void loadSessions())} />
          {sessions.some((s) => !s.current) && <Button variant="outline" disabled={busy} onClick={async () => {
            if (await confirm(tx("让 {user} 在所有设备上退出登录？", "Sign {user} out everywhere?", { user: user.username }))) await run(() => userAdminApi.revokeSessions(user.id), tx("已全部退出", "Signed out everywhere"), () => void loadSessions());
          }}>{tx("全部强制下线", "Sign out everywhere")}</Button>}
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
                    <Button size="sm" variant="ghost" disabled={busy} onClick={() => void run(() => v8Api.call("DELETE", `/api/v8/account/api-tokens/${encodeURIComponent(tok.id)}`), t("usersExtra.tokenRevoked"), () => void loadTokens())}>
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
          {logins.length ? (
            <table className="w-full text-sm">
              <thead className="text-left text-xs text-muted-foreground"><tr><th className="py-2 pr-3">{tx("时间", "Time")}</th><th className="py-2 pr-3">{tx("事件", "Event")}</th><th className="py-2 pr-3">{tx("结果", "Result")}</th><th className="py-2">{tx("来源地址", "From")}</th></tr></thead>
              <tbody>
                {logins.map((event, index) => (
                  <tr key={index} className="border-t">
                    <td className="py-2 pr-3 whitespace-nowrap">{formatTimestamp(event.at)}</td>
                    <td className="py-2 pr-3">{event.action === "auth.logout" ? tx("退出", "Sign-out") : event.action === "auth.mfa" ? tx("两步验证", "Two-factor") : tx("登录", "Sign-in")}<span className="block text-xs text-muted-foreground">{event.message}</span></td>
                    <td className="py-2 pr-3"><Badge variant={event.outcome === "success" ? "success" : failed(event) ? "danger" : "secondary"}>{outcomeLabel(event.outcome)}</Badge></td>
                    <td className="py-2 font-mono text-xs">{event.clientIp || "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          ) : <p className="text-sm text-muted-foreground">{tx("暂无登录记录。", "No sign-in records yet.")}</p>}
        </TabsContent>
      </Tabs>
    </div>
  );
}
