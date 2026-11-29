// Invitations (account plan A3): an administrator names the email, role and
// hosts; the panel mails the link or shows it once to copy.
import { DataTable } from "@/components/data-table";
import "@/i18n/pages/user-invites";
import "@/i18n/pages/users-extra";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Copy, Loader2, MailPlus, X } from "lucide-react";
import { systemMailApi, userInviteApi, type GrantLevel, type Invite, type InviteRole } from "@/api/account";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { copyText } from "@/lib/clipboard";
import { formatTimestamp } from "@/lib/formatters";

const field = "h-10 w-full rounded-md border bg-background px-3 text-sm";

export type InviteForm = { email: string; role: InviteRole; level: GrantLevel; hostIds: string[]; days: number; send: boolean };

/** The request for a form: administrators get no hosts, read-only members
 * only view access. */
export function inviteRequest(form: InviteForm, language: string) {
  const allHosts = form.role === "admin" || form.role === "auditor";
  return {
    email: form.email.trim(),
    role: form.role,
    level: allHosts ? "" : form.role === "readonly" ? "view" : form.level,
    hostIds: allHosts ? [] : form.hostIds,
    days: Math.min(7, Math.max(1, Math.round(form.days) || 2)),
    send: form.send,
    language,
  };
}

export const inviteStatusTone = { pending: "warning", used: "success", revoked: "secondary", expired: "secondary" } as const;

function errorText(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}

export function UserInvites({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [items, setItems] = useState<Invite[]>([]);
  const [hideEnded, setHideEnded] = useState(true);
  const [busyId, setBusyId] = useState("");
  const reload = useCallback(() => {
    userInviteApi.list().then((r) => setItems(r.invites || [])).catch(() => undefined);
  }, []);
  useEffect(reload, [reload]);
  const roleLabel = (role: string) => (role === "admin" ? t("userInvites.roleAdmin") : role === "readonly" ? t("userInvites.roleReadonly") : role === "auditor" ? t("userInvites.roleAuditor") : t("userInvites.roleMember"));
  async function revoke(item: Invite) {
    if (busyId) return;
    if (!(await confirm(t("userInvites.revokeConfirm", { email: item.email })))) return;
    setBusyId(item.id);
    try {
      await userInviteApi.revoke(item.id);
      toast(t("userInvites.revokedToast"));
    } catch (error) {
      toast(t("userInvites.failed"), errorText(error));
    } finally {
      setBusyId("");
    }
    reload();
  }
  async function resend(item: Invite) {
    if (busyId) return;
    setBusyId(item.id);
    try {
      const res = await userInviteApi.resend(item.id, language);
      if (res.link) await copyText(res.link).catch(() => undefined);
      toast(res.mailed ? t("usersExtra.inviteResentMailed") : t("usersExtra.inviteResentCopied"));
      reload();
    } catch (error) {
      toast(t("userInvites.failed"), errorText(error));
    } finally {
      setBusyId("");
    }
  }
  const visibleItems = hideEnded ? items.filter((i) => i.status === "pending") : items;
  return (
    <>
      {confirmDialog}
      <InviteDialog open={open} onOpenChange={onOpenChange} onCreated={reload} roleLabel={roleLabel} />
      {items.length > 0 && (
        <Card>
          <CardContent className="space-y-3 pt-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <p className="font-medium">{t("userInvites.listTitle")}</p>
                <p className="text-xs text-muted-foreground">{t("userInvites.listHint")}</p>
              </div>
              {items.some((i) => i.status !== "pending") && (
                <Button type="button" size="sm" variant="ghost" onClick={() => setHideEnded((v) => !v)}>
                  {hideEnded ? t("usersExtra.showAllInvites", { n: items.length }) : t("usersExtra.hideEndedInvites")}
                </Button>
              )}
            </div>
            <DataTable
              id="user-invites"
              rows={visibleItems}
              rowKey={(item) => item.id}
              searchable={visibleItems.length > 8}
              columns={[
                { key: "email", header: t("userInvites.colEmail"), required: true, width: 240, value: (item) => item.email, cell: (item) => <span className="break-all">{item.email}</span> },
                { key: "role", header: t("userInvites.colRole"), width: 110, value: (item) => roleLabel(item.role), cell: (item) => roleLabel(item.role) },
                { key: "status", header: t("userInvites.colStatus"), width: 110, value: (item) => t(`userInvites.${item.status}`), cell: (item) => <Badge variant={inviteStatusTone[item.status] || "secondary"}>{t(`userInvites.${item.status}`)}</Badge> },
                { key: "expires", header: t("userInvites.colExpires"), width: 160, value: (item) => item.expiresAt, cell: (item) => <span className="text-muted-foreground">{formatTimestamp(item.expiresAt)}</span> },
                { key: "by", header: t("userInvites.colBy"), width: 120, value: (item) => item.createdByName || "", cell: (item) => <span className="text-muted-foreground">{item.createdByName || "—"}</span> },
                { key: "actions", header: "", required: true, align: "right", width: 200, cell: (item) => item.status === "pending" && (
                          <div className="inline-flex items-center gap-1.5">
                            <Button size="sm" variant="outline" disabled={busyId === item.id} onClick={() => void resend(item)}>{t("usersExtra.inviteResend")}</Button>
                            <Button size="sm" variant="outline" disabled={busyId === item.id} onClick={() => void revoke(item)}><X className="h-3.5 w-3.5" />{t("userInvites.revoke")}</Button>
                          </div>
                        ) },
              ]}
            />
          </CardContent>
        </Card>
      )}
    </>
  );
}

type Created = { invite: Invite; link: string; mailed: boolean; mailError?: string };

function InviteDialog({ open, onOpenChange, onCreated, roleLabel }: { open: boolean; onOpenChange: (open: boolean) => void; onCreated: () => void; roleLabel: (role: string) => string }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const blank: InviteForm = { email: "", role: "member", level: "operate", hostIds: [], days: 2, send: true };
  const [form, setForm] = useState<InviteForm>(blank);
  const [hosts, setHosts] = useState<Array<{ id: string; name: string; address: string }>>([]);
  const [mail, setMail] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [created, setCreated] = useState<Created | null>(null);
  useEffect(() => {
    if (!open) return;
    v8Api.listHosts().then((r) => setHosts((r as { hosts?: Array<{ id: string; name: string; address: string }> }).hosts || [])).catch(() => undefined);
    systemMailApi.get().then((r) => setMail(Boolean(r.configured))).catch(() => setMail(false));
  }, [open]);
  function close(next: boolean) {
    if (!next) {
      setForm(blank);
      setCreated(null);
      setError("");
    }
    onOpenChange(next);
  }
  async function submit(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      const result = await userInviteApi.create(inviteRequest({ ...form, send: form.send && mail }, language));
      setCreated(result);
      onCreated();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }
  const toggleHost = (id: string, on: boolean) => setForm((v) => ({ ...v, hostIds: on ? [...v.hostIds, id] : v.hostIds.filter((h) => h !== id) }));
  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent className="max-w-lg">
        {created ? (
          <>
            <DialogHeader>
              <DialogTitle>{t("userInvites.createdTitle")}</DialogTitle>
              <DialogDescription>{created.mailed ? t("userInvites.mailed", { email: created.invite.email }) : created.mailError ? t("userInvites.mailFailed", { error: created.mailError }) : t("userInvites.copyHint", { email: created.invite.email, t: formatTimestamp(created.invite.expiresAt) })}</DialogDescription>
            </DialogHeader>
            <DialogBody className="space-y-2">
              <Input readOnly className={`w-auto ${field} font-mono text-xs`} value={created.link} onFocus={(e) => e.target.select()} aria-label={t("userInvites.copy")} />
              <Button variant="outline" onClick={() => void copyText(created.link).then(() => toast(t("userInvites.copied")))}><Copy className="h-4 w-4" />{t("userInvites.copy")}</Button>
            </DialogBody>
            <DialogFooter><Button onClick={() => close(false)}>{t("userInvites.done")}</Button></DialogFooter>
          </>
        ) : (
          <form onSubmit={submit}>
            <DialogHeader>
              <DialogTitle>{t("userInvites.title")}</DialogTitle>
              <DialogDescription>{t("userInvites.description")}</DialogDescription>
            </DialogHeader>
            <DialogBody className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-sm sm:col-span-2"><span className="text-muted-foreground">{t("userInvites.email")}</span><Input className={`w-auto ${field}`} type="email" required maxLength={254} autoComplete="off" value={form.email} onChange={(e) => setForm((v) => ({ ...v, email: e.target.value }))} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("userInvites.role")}</span>
                <Select className={`w-auto ${field}`} value={form.role} onChange={(e) => setForm((v) => ({ ...v, role: e.target.value as InviteRole }))}>
                  {(["member", "readonly", "auditor", "admin"] as const).map((role) => <option key={role} value={role}>{roleLabel(role)}</option>)}
                </Select>
              </label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("userInvites.days")}</span>
                <Select className={`w-auto ${field}`} value={String(form.days)} onChange={(e) => setForm((v) => ({ ...v, days: Number(e.target.value) }))}>
                  {[1, 2, 3, 5, 7].map((n) => <option key={n} value={n}>{t("userInvites.daysValue", { n })}</option>)}
                </Select>
              </label>
              {form.role === "admin" || form.role === "auditor" ? <p className="text-xs text-muted-foreground sm:col-span-2">{form.role === "admin" ? t("userInvites.adminHint") : t("userInvites.auditorHint")}</p> : (
                <>
                  {form.role === "member" ? (
                    <label className="space-y-1 text-sm sm:col-span-2"><span className="text-muted-foreground">{t("userInvites.level")}</span>
                      <Select className={`w-auto ${field}`} value={form.level} onChange={(e) => setForm((v) => ({ ...v, level: e.target.value as GrantLevel }))}>
                        {(["view", "operate", "manage"] as const).map((level) => <option key={level} value={level}>{t(`userInvites.level${level[0].toUpperCase()}${level.slice(1)}`)}</option>)}
                      </Select>
                    </label>
                  ) : <p className="text-xs text-muted-foreground sm:col-span-2">{t("userInvites.readonlyHint")}</p>}
                  <fieldset className="space-y-1 text-sm sm:col-span-2">
                    <legend className="text-muted-foreground">{t("userInvites.hosts")}</legend>
                    <div className="max-h-40 space-y-1 overflow-y-auto rounded-md border p-2">
                      {hosts.length === 0 ? <p className="text-xs text-muted-foreground">{t("userInvites.noHosts")}</p> : hosts.map((host) => (
                        <label key={host.id} className="flex items-center gap-2"><Checkbox checked={form.hostIds.includes(host.id)} onChange={(e) => toggleHost(host.id, e.target.checked)} /><span className="truncate">{host.name || host.id}</span><span className="truncate text-xs text-muted-foreground">{host.address}</span></label>
                      ))}
                    </div>
                    <p className="text-xs text-muted-foreground">{t("userInvites.hostsHint")}</p>
                  </fieldset>
                </>
              )}
              <label className="flex items-center gap-2 text-sm sm:col-span-2"><Checkbox checked={form.send && mail} disabled={!mail} onChange={(e) => setForm((v) => ({ ...v, send: e.target.checked }))} />{t("userInvites.send")}</label>
              {!mail && <p className="text-xs text-muted-foreground sm:col-span-2">{t("userInvites.noMail")}</p>}
              {error && <p role="alert" className="text-sm text-destructive sm:col-span-2">{error}</p>}
            </DialogBody>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => close(false)}>{t("userInvites.cancel")}</Button>
              <Button type="submit" disabled={busy}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <MailPlus className="h-4 w-4" />}{t("userInvites.create")}</Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
