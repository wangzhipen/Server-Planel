// Panel users and their roles.
import { DataTable } from "@/components/data-table";
import { useState, type FormEvent } from "react";
import { Check, KeyRound, RefreshCw, Shield, Trash2, UserPlus } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { requireSuccess, type Row, rows, value, variant } from "@/pages/control/shared";
import "@/i18n/pages/users-page";
import { translate } from "@/i18n";

export function ProductUsersPage() {
  const { t } = useI18n();
  const { toast } = useToast();
  const users = useV8Query(
    (signal) =>
      v8Api
        .listUsers({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "users-list" },
  );
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [role, setRole] = useState("member");
  const [selected, setSelected] = useState<Row | null>(null);
  const [access, setAccess] = useState<string[]>([]);
  const [pendingDelete, setPendingDelete] = useState<Row | null>(null);
  const [message, setMessage] = useState("");
  async function create(event: FormEvent) {
    event.preventDefault();
    try {
      requireSuccess(
        await v8Api.createUser({ username, password, role }),
        t("core.operationFailed"),
      );
      setUsername("");
      setPassword("");
      setMessage(t("core.userCreated"));
      users.reload();
    } catch (error) {
      setMessage(errorMessage(error, t));
    }
  }
  async function showAccess(user: Row) {
    const id = value(user, "id", "userId");
    if (id === "—") return;
    setSelected(user);
    try {
      const result = requireSuccess(
        await v8Api.listUserHosts(id),
        t("core.operationFailed"),
      );
      setAccess(result.hostIds || []);
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }
  async function toggleHost(hostId: string) {
    if (!selected) return;
    const id = value(selected, "id", "userId");
    try {
      if (access.includes(hostId)) {
        requireSuccess(
          await v8Api.revokeUserHost(id, hostId),
          t("core.operationFailed"),
        );
        setAccess((items) => items.filter((item) => item !== hostId));
      } else {
        requireSuccess(
          await v8Api.grantUserHost(id, { hostId }),
          t("core.operationFailed"),
        );
        setAccess((items) => [...items, hostId]);
      }
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }
  async function remove() {
    if (!pendingDelete) return;
    const id = value(pendingDelete, "id", "userId");
    try {
      requireSuccess(await v8Api.deleteUser(id), t("core.operationFailed"));
      toast(t("core.userDeleted"));
      users.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setPendingDelete(null);
    }
  }
  return (
    <div className="space-y-6">
      <div>
        <p className="text-2xl font-semibold tracking-tight">
          {t("nav.users.label")}
        </p>
        <p className="mt-1 text-sm text-muted-foreground">
          {t("core.usersDescription")}
        </p>
      </div>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <UserPlus className="h-4 w-4" />
            {t("core.create")}
          </CardTitle>
          <CardDescription>{t("core.userPasswordDescription")}</CardDescription>
        </CardHeader>
        <CardContent>
          <form className="grid gap-3 md:grid-cols-4" onSubmit={create}>
            <Input
              required
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              placeholder={t("core.user")}
              className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
            />
            <Input
              required
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              placeholder="••••••••"
              className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
            />
            <Select
              value={role}
              onChange={(event) => setRole(event.target.value)}
              className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="member">{t("core.member")}</option>
              <option value="admin">{t("core.admin")}</option>
            </Select>
            <Button type="submit">{t("core.create")}</Button>
          </form>
          {message && (
            <p className="mt-3 text-sm text-muted-foreground">{message}</p>
          )}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <div className="flex items-center justify-between">
            <CardTitle>{t("core.list")}</CardTitle>
            <Button variant="outline" onClick={users.reload}>
              <RefreshCw className="h-4 w-4" />
              {t("common.refresh")}
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          <DataTable
            id="users"
            columns={[
              { key: "username", header: t("core.user"), required: true, value: (user: Row) => value(user, "username", "name"), cell: (user: Row) => <span className="font-medium">{value(user, "username", "name")}</span> },
              { key: "role", header: t("core.role"), width: 120, value: (user: Row) => value(user, "role"), cell: (user: Row) => value(user, "role") },
              { key: "status", header: t("common.status"), width: 120, value: (user: Row) => value(user, "status"), csv: (user: Row) => statusLabel(value(user, "status"), t), cell: (user: Row) => <Badge variant={variant(value(user, "status"))}>{statusLabel(value(user, "status"), t)}</Badge> },
              { key: "actions", header: t("core.actions"), align: "right", required: true, cell: (user: Row) => (
                <div className="flex justify-end gap-2">
                  <Button size="sm" variant="outline" onClick={() => void showAccess(user)}><KeyRound className="h-4 w-4" />{t("core.hostAccess")}</Button>
                  <Button size="sm" variant="ghost" onClick={() => setPendingDelete(user)}><Trash2 className="h-4 w-4" />{t("core.delete")}</Button>
                </div>
              ) },
            ]}
            rows={rows(users.data, "users")}
            rowKey={(user) => value(user, "id", "username")}
            loading={users.loading}
            error={users.error}
            onRetry={users.reload}
            searchable
            paged={false}
            exportName="users"
            emptyTitle={translate("usersPage.noOtherUsersYet")}
          />
        </CardContent>
      </Card>
      <Dialog
        open={Boolean(selected)}
        onOpenChange={(open) => !open && setSelected(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.hostAccessDialogTitle")}</DialogTitle>
            <DialogDescription>
              {value(selected || {}, "username", "name")}{" "}
              {t("core.hostAccessDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            {hosts.data?.hosts.map((host) => (
              <PlainButton
                type="button"
                key={host.id}
                onClick={() => void toggleHost(host.id)}
                className="flex w-full items-center justify-between rounded-md border p-3 text-left hover:bg-muted/50"
              >
                <span>{host.name || host.address}</span>
                {access.includes(host.id) ? (
                  <Check className="h-4 w-4 text-emerald-600" />
                ) : (
                  <span className="text-xs text-muted-foreground">
                    {t("core.unauthorized")}
                  </span>
                )}
              </PlainButton>
            ))}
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
              {t("core.deleteUserDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingDelete(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="destructive" onClick={() => void remove()}>
              {t("core.delete")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export function PermissionBoundaryNote() {
  const { t } = useI18n();
  return (
    <div className="flex items-center gap-2 text-xs text-muted-foreground">
      <Shield className="h-4 w-4 text-primary" />
      {t("core.permissionBoundaryNote")}
    </div>
  );
}
