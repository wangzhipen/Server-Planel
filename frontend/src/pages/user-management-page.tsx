import { useState, type FormEvent } from "react";
import {
  Check,
  KeyRound,
  Loader2,
  RefreshCw,
  Shield,
  Trash2,
  UserPlus,
} from "lucide-react";
import { coreApi } from "@/api/core";
import { useAsync } from "@/hooks/use-async";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

type Row = Record<string, any>;
function rows(value: unknown, key: string): Row[] {
  const data =
    value && typeof value === "object"
      ? (value as Record<string, unknown>)
      : {};
  return Array.isArray(data[key]) ? (data[key] as Row[]) : [];
}
function display(row: Row, ...keys: string[]) {
  for (const key of keys)
    if (row[key] !== undefined && row[key] !== null && row[key] !== "")
      return String(row[key]);
  return "—";
}
function isEnabled(row: Row) {
  const status = display(row, "status").toLowerCase();
  return (
    row.enabled === true ||
    status === "active" ||
    status === "enabled" ||
    status === "online"
  );
}
function statusVariant(row: Row) {
  return isEnabled(row) ? ("success" as const) : ("secondary" as const);
}
function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function UserManagementPage() {
  const { t } = useI18n();
  const { toast } = useToast();
  const users = useAsync(
    (signal) =>
      coreApi
        .listUsers({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "user-management-users" },
  );
  const hosts = useAsync(
    (signal) =>
      coreApi
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "user-management-hosts" },
  );
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [role, setRole] = useState("member");
  const [selected, setSelected] = useState<Row | null>(null);
  const [access, setAccess] = useState<string[]>([]);
  const [pendingDelete, setPendingDelete] = useState<Row | null>(null);
  const [pendingStatus, setPendingStatus] = useState<Row | null>(null);
  const [pendingReset, setPendingReset] = useState<Row | null>(null);
  const [resetPassword, setResetPassword] = useState("");
  const [acting, setActing] = useState(false);
  const [message, setMessage] = useState("");
  async function create(event: FormEvent) {
    event.preventDefault();
    setActing(true);
    try {
      requireSuccess(
        await coreApi.createUser({ username, password, role }),
        t("core.operationFailed"),
      );
      setUsername("");
      setPassword("");
      setMessage("用户创建成功");
      users.reload();
    } catch (error) {
      setMessage(errorMessage(error, t));
    } finally {
      setActing(false);
    }
  }
  async function showAccess(user: Row) {
    const id = display(user, "id", "userId");
    if (id === "—") return;
    setSelected(user);
    try {
      const result = requireSuccess(
        await coreApi.listUserHosts(id),
        t("core.operationFailed"),
      );
      setAccess(result.hostIds || []);
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }
  async function toggleHost(hostId: string) {
    if (!selected) return;
    const id = display(selected, "id", "userId");
    try {
      if (access.includes(hostId)) {
        requireSuccess(
          await coreApi.revokeUserHost(id, hostId),
          t("core.operationFailed"),
        );
        setAccess((items) => items.filter((item) => item !== hostId));
      } else {
        requireSuccess(
          await coreApi.grantUserHost(id, { hostId }),
          t("core.operationFailed"),
        );
        setAccess((items) => [...items, hostId]);
      }
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }
  async function updateStatus() {
    if (!pendingStatus) return;
    const id = display(pendingStatus, "id", "userId");
    setActing(true);
    try {
      requireSuccess(
        await coreApi.updateUser(id, {
          status: isEnabled(pendingStatus) ? "disabled" : "active",
        }),
        t("core.operationFailed"),
      );
      toast(isEnabled(pendingStatus) ? "用户已停用" : "用户已启用");
      users.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setPendingStatus(null);
      setActing(false);
    }
  }
  async function reset() {
    if (!pendingReset || !resetPassword.trim()) return;
    const id = display(pendingReset, "id", "userId");
    setActing(true);
    try {
      requireSuccess(
        await coreApi.resetUserPassword(id, { password: resetPassword }),
        t("core.operationFailed"),
      );
      toast("密码已重置");
      setPendingReset(null);
      setResetPassword("");
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setActing(false);
    }
  }
  async function remove() {
    if (!pendingDelete) return;
    const id = display(pendingDelete, "id", "userId");
    setActing(true);
    try {
      requireSuccess(await coreApi.deleteUser(id), t("core.operationFailed"));
      toast("用户已删除");
      users.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setPendingDelete(null);
      setActing(false);
    }
  }
  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("nav.users.label")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            管理用户、角色、启停状态、密码和主机访问范围。
          </p>
        </div>
        <Button variant="outline" onClick={users.reload}>
          <RefreshCw className="h-4 w-4" />
          {t("common.refresh")}
        </Button>
      </div>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <UserPlus className="h-4 w-4" />
            {t("core.create")}
          </CardTitle>
          <CardDescription>
            密码只发送到受保护接口，不会显示在列表、审计或错误详情中。
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form className="grid gap-3 md:grid-cols-4" onSubmit={create}>
            <input
              required
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              placeholder={t("core.user")}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            />
            <input
              required
              minLength={8}
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              placeholder="至少 8 位密码"
              className="h-10 rounded-md border bg-background px-3 text-sm"
            />
            <select
              value={role}
              onChange={(event) => setRole(event.target.value)}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="member">{t("core.member")}</option>
              <option value="admin">{t("core.admin")}</option>
            </select>
            <Button type="submit" disabled={acting}>
              {acting && <Loader2 className="h-4 w-4 animate-spin" />}
              {t("core.create")}
            </Button>
          </form>
          {message && (
            <p className="mt-3 text-sm text-muted-foreground">{message}</p>
          )}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("core.list")}</CardTitle>
        </CardHeader>
        <CardContent>
          {users.loading ? (
            <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />
          ) : users.error ? (
            <p className="text-sm text-red-600">
              {errorMessage(users.error, t)}
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("core.user")}</TableHead>
                  <TableHead>{t("core.role")}</TableHead>
                  <TableHead>{t("common.status")}</TableHead>
                  <TableHead>{t("core.lastSeen")}</TableHead>
                  <TableHead className="text-right">
                    {t("core.actions")}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows(users.data, "users").map((user, index) => {
                  const id = display(user, "id", "userId");
                  const enabled = isEnabled(user);
                  return (
                    <TableRow key={id === "—" ? index : id}>
                      <TableCell className="font-medium">
                        {display(user, "username", "name")}
                      </TableCell>
                      <TableCell>
                        <select
                          aria-label="用户角色"
                          value={display(user, "role")}
                          onChange={(event) =>
                            void coreApi
                              .updateUser(id, { role: event.target.value })
                              .then((response) => {
                                requireSuccess(
                                  response,
                                  t("core.operationFailed"),
                                );
                                toast("角色已更新");
                                users.reload();
                              })
                              .catch((error) =>
                                toast(
                                  t("core.operationFailed"),
                                  errorMessage(error, t),
                                ),
                              )
                          }
                          className="h-8 rounded border bg-background px-2 text-xs"
                        >
                          <option value="member">{t("core.member")}</option>
                          <option value="admin">{t("core.admin")}</option>
                        </select>
                      </TableCell>
                      <TableCell>
                        <Badge variant={statusVariant(user)}>
                          {statusLabel(display(user, "status", "enabled"), t)}
                        </Badge>
                      </TableCell>
                      <TableCell>
                        {display(user, "lastLogin", "lastSeen", "updatedAt")}
                      </TableCell>
                      <TableCell>
                        <div className="flex justify-end gap-2">
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={() => void showAccess(user)}
                          >
                            <KeyRound className="h-4 w-4" />
                            主机权限
                          </Button>
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={() => setPendingStatus(user)}
                          >
                            {enabled ? "停用" : "启用"}
                          </Button>
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={() => {
                              setPendingReset(user);
                              setResetPassword("");
                            }}
                          >
                            重置密码
                          </Button>
                          <Button
                            size="sm"
                            variant="ghost"
                            onClick={() => setPendingDelete(user)}
                          >
                            <Trash2 className="h-4 w-4" />
                            {t("core.delete")}
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <Shield className="h-4 w-4 text-primary" />
        Permission / HostAccessResolver / Audit 由后端统一执行。
      </div>
      <Dialog
        open={Boolean(selected)}
        onOpenChange={(open) => !open && setSelected(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>主机访问权限</DialogTitle>
            <DialogDescription>
              {display(selected || {}, "username", "name")}{" "}
              可访问的主机由服务端权限模型最终决定。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            {hosts.data?.hosts.map((host) => (
              <button
                type="button"
                key={host.id}
                onClick={() => void toggleHost(host.id)}
                className="flex w-full items-center justify-between rounded-md border p-3 text-left hover:bg-muted/50"
              >
                <span>{host.name || host.address}</span>
                {access.includes(host.id) ? (
                  <Check className="h-4 w-4 text-emerald-600" />
                ) : (
                  <span className="text-xs text-muted-foreground">未授权</span>
                )}
              </button>
            ))}
          </div>
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(pendingStatus)}
        onOpenChange={(open) => !open && setPendingStatus(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {isEnabled(pendingStatus || {})
                ? "确认停用用户？"
                : "确认启用用户？"}
            </DialogTitle>
            <DialogDescription>
              该操作会立即改变登录权限，并记录审计事件。
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingStatus(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant={
                isEnabled(pendingStatus || {}) ? "destructive" : "default"
              }
              disabled={acting}
              onClick={() => void updateStatus()}
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(pendingReset)}
        onOpenChange={(open) => !open && setPendingReset(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>重置用户密码</DialogTitle>
            <DialogDescription>
              新密码只提交到受保护接口，成功后不会再次显示。
            </DialogDescription>
          </DialogHeader>
          <input
            required
            minLength={8}
            type="password"
            autoComplete="new-password"
            value={resetPassword}
            onChange={(event) => setResetPassword(event.target.value)}
            placeholder="至少 8 位密码"
            className="h-10 w-full rounded-md border bg-background px-3"
          />
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingReset(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              onClick={() => void reset()}
              disabled={acting || resetPassword.length < 8}
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => !open && setPendingDelete(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>
              删除用户后，该用户的登录和主机访问权限都会失效。
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingDelete(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              disabled={acting}
              onClick={() => void remove()}
            >
              {t("core.delete")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
