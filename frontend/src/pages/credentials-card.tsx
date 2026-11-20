import { useState } from "react";
import { ArrowRightLeft, KeyRound, Loader2, Pencil, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8CredentialPublic, V8CredentialReplaceResult, V8CredentialUse } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { ErrorNotice } from "@/components/error-notice";
import { HostLink } from "@/components/host-link";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

type Tx = (zh: string, en: string, values?: Record<string, string>) => string;

/** A credential not changed for this long is flagged for rotation. */
export const credentialRotationDays = 180;

const inputClass = "h-9 w-full rounded-md border bg-background px-3 text-sm";

/** Whole days since the credential was last stored, or undefined when unknown. */
export function credentialAgeDays(updatedAt: string | undefined, now = Date.now()) {
  const at = updatedAt ? Date.parse(updatedAt) : NaN;
  return Number.isFinite(at) ? Math.max(0, Math.floor((now - at) / 86_400_000)) : undefined;
}

export function credentialUseLabel(use: V8CredentialUse, tx: Tx) {
  return ({ host: tx("主机", "Host"), "backup-policy": tx("备份策略", "Backup policy"), vm: tx("实验室虚拟机", "Lab VM"), database: tx("数据库登录", "Database login") } as Record<string, string>)[use.kind] || use.kind;
}

/** Credentials sorted with the stalest first, optionally only the stale ones. */
export function sortCredentials(items: V8CredentialPublic[], onlyStale: boolean, now = Date.now()) {
  const age = (item: V8CredentialPublic) => credentialAgeDays(item.updatedAt, now) ?? -1;
  return items.filter((item) => !onlyStale || age(item) >= credentialRotationDays).sort((a, b) => age(b) - age(a) || a.id.localeCompare(b.id));
}

export function CredentialsCard() {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const list = useV8Query((signal) => v8Api.listCredentials({ signal }), [], { passSignal: true, dedupKey: "credentials-list" });
  const [onlyStale, setOnlyStale] = useState(false);
  const [editing, setEditing] = useState<{ id: string; username: string; password: string; privateKey: string }>();
  const [replacing, setReplacing] = useState<{ id: string; target: string }>();
  const [busy, setBusy] = useState("");
  const items = list.data?.credentials || [];
  const shown = sortCredentials(items, onlyStale);
  const stale = sortCredentials(items, true).length;

  async function saveSecret() {
    if (!editing) return;
    setBusy(editing.id);
    try {
      await v8Api.updateCredential(editing.id, { username: editing.username.trim(), password: editing.password || undefined, privateKey: editing.privateKey.trim() || undefined });
      toast(tx("凭据已更新", "Credential updated"), tx("所有使用它的主机和策略下次连接时都用新密码或密钥", "Every host and policy using it connects with the new secret from now on"));
      setEditing(undefined);
      list.reload();
    } catch (cause) {
      toast(tx("更新失败", "Update failed"), errorMessage(cause, t));
    } finally {
      setBusy("");
    }
  }

  async function replace() {
    if (!replacing?.target) return;
    const item = items.find((entry) => entry.id === replacing.id);
    const target = items.find((entry) => entry.id === replacing.target);
    const uses = (item?.uses || []).filter((use) => use.kind === "host" || use.kind === "backup-policy").length;
    if (!await confirm(tx("把使用「{from}」的 {count} 个主机和备份策略改为使用「{to}」。实验室虚拟机和数据库登录保留原凭据。", "Point the {count} hosts and backup policies that use “{from}” at “{to}”. Lab VMs and database logins keep theirs.", { from: `${item?.displayName} · ${replacing.id}`, to: `${target?.displayName} · ${replacing.target}`, count: String(uses) }), { title: tx("替换凭据", "Replace credential"), confirmLabel: tx("替换", "Replace") })) return;
    setBusy(replacing.id);
    try {
      const result = await v8Api.call<V8CredentialReplaceResult>("POST", `/api/v8/credentials/${encodeURIComponent(replacing.id)}/replace`, { targetId: replacing.target, confirm: true });
      toast(tx("已替换 {n} 处", "Replaced in {n} places", { n: String(result.replaced) }), result.skipped.length ? tx("未改：{list}", "Left alone: {list}", { list: result.skipped.join(listSep()) }) : undefined);
      setReplacing(undefined);
      list.reload();
    } catch (cause) {
      toast(tx("替换失败", "Replace failed"), errorMessage(cause, t));
    } finally {
      setBusy("");
    }
  }

  async function remove(item: V8CredentialPublic) {
    if (!await confirm(tx("删除凭据「{name}」？删除后无法恢复。", "Delete credential “{name}”? This cannot be undone.", { name: `${item.displayName} · ${item.id}` }), { title: tx("删除凭据", "Delete credential"), confirmLabel: tx("删除", "Delete"), destructive: true })) return;
    setBusy(item.id);
    try {
      await v8Api.deleteCredential(item.id);
      toast(tx("凭据已删除", "Credential deleted"), item.displayName);
      list.reload();
    } catch (cause) {
      toast(tx("删除失败", "Delete failed"), errorMessage(cause, t));
    } finally {
      setBusy("");
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><KeyRound className="h-4 w-4" />{tx("凭据", "Credentials")}</CardTitle>
        <CardDescription>{tx("每个凭据被哪些主机、备份策略和虚拟机使用，多久没换过。改密码后在这里更新一次，所有引用处立即生效；要换成另一个凭据时可一次替换全部引用。仍在使用的凭据不能删除。超过 {days} 天未更换会标出。", "Where each credential is used (hosts, backup policies, VMs) and how long since it changed. After changing a password, update it here once and every user of it follows; to switch to another credential, replace all references at once. A credential still in use cannot be deleted. Credentials unchanged for {days} days are flagged.", { days: String(credentialRotationDays) })}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {list.error ? <ErrorNotice error={list.error} onRetry={list.reload} compact /> : null}
        <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
          <span>{tx("共 {n} 个", "{n} in all", { n: String(items.length) })}{stale ? tx("，{n} 个超过 {days} 天未更换", ", {n} unchanged for over {days} days", { n: String(stale), days: String(credentialRotationDays) }) : ""}</span>
          <label className="flex items-center gap-1.5"><Checkbox checked={onlyStale} onChange={(event) => setOnlyStale(event.target.checked)} />{tx("只看需要更换的", "Only those due for a change")}</label>
        </div>
        {list.loading && !items.length ? <div className="flex justify-center py-6"><Loader2 className="h-4 w-4 animate-spin text-muted-foreground" /></div> : null}
        {!list.loading && !shown.length ? <p className="py-4 text-center text-muted-foreground">{onlyStale ? tx("没有需要更换的凭据", "No credential is due for a change") : tx("还没有凭据，添加主机或数据库连接时会创建", "No credentials yet; they are created when you add a host or database connection")}</p> : null}
        <ul className="divide-y rounded-md border">
          {shown.map((item) => {
            const age = credentialAgeDays(item.updatedAt);
            const uses = item.uses || [];
            return <li key={item.id} className="space-y-2 px-3 py-2.5">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{item.displayName}</span>
                <span className="font-mono text-xs text-muted-foreground">{item.id}</span>
                {item.hasPrivateKey ? <Badge variant="secondary">{tx("密钥", "Key")}</Badge> : null}
                {age === undefined ? null : age >= credentialRotationDays ? <Badge variant="warning">{tx("{n} 天未更换", "Unchanged for {n} days", { n: String(age) })}</Badge> : <span className="text-xs text-muted-foreground" title={formatTimestamp(item.updatedAt)}>{tx("{n} 天前更换", "Changed {n} days ago", { n: String(age) })}</span>}
                <span className="ml-auto flex gap-1">
                  <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => { setReplacing(undefined); setEditing({ id: item.id, username: item.displayName, password: "", privateKey: "" }); }}><Pencil className="h-3.5 w-3.5" />{tx("更换密码", "Change secret")}</Button>
                  {uses.some((use) => use.kind === "host" || use.kind === "backup-policy") ? <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => { setEditing(undefined); setReplacing({ id: item.id, target: "" }); }}><ArrowRightLeft className="h-3.5 w-3.5" />{tx("替换为…", "Replace with…")}</Button> : null}
                  <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={tx("删除", "Delete")} title={uses.length ? tx("仍在使用，先替换", "Still in use; replace it first") : undefined} disabled={Boolean(busy) || uses.length > 0} onClick={() => void remove(item)}><Trash2 className="h-3.5 w-3.5" /></Button>
                </span>
              </div>
              <p className="text-xs text-muted-foreground">
                {uses.length ? uses.map((use, index) => <span key={`${use.kind}:${use.id}`}>{index ? "、" : ""}{credentialUseLabel(use, tx)} {use.kind === "host" ? <HostLink hostId={use.id} name={use.name} /> : use.name}</span>) : tx("未被使用", "Not used")}
              </p>
              {editing?.id === item.id ? <div className="grid gap-2 rounded-md border bg-muted/20 p-3 sm:grid-cols-2">
                <label className="space-y-1 text-xs"><span>{tx("用户名", "Username")}</span><Input className={`w-auto ${inputClass}`} autoComplete="off" value={editing.username} onChange={(event) => setEditing({ ...editing, username: event.target.value })} /></label>
                <label className="space-y-1 text-xs"><span>{tx("新密码", "New password")}</span><Input className={`w-auto ${inputClass}`} type="password" autoComplete="new-password" value={editing.password} onChange={(event) => setEditing({ ...editing, password: event.target.value })} /></label>
                <label className="space-y-1 text-xs sm:col-span-2"><span>{tx("新私钥（可选）", "New private key (optional)")}</span><Textarea rows={3} autoComplete="off" className="w-full rounded-md border bg-background px-3 py-2 font-mono text-xs" value={editing.privateKey} onChange={(event) => setEditing({ ...editing, privateKey: event.target.value })} /></label>
                <p className="text-xs text-muted-foreground sm:col-span-2">{tx("保存后原密码和私钥都会被替换为这里填写的内容。", "Saving replaces both the old password and private key with what you enter here.")}</p>
                <div className="flex gap-2 sm:col-span-2">
                  <Button size="sm" disabled={busy === item.id || !editing.username.trim() || (!editing.password && !editing.privateKey.trim())} onClick={() => void saveSecret()}>{busy === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}{tx("保存", "Save")}</Button>
                  <Button size="sm" variant="ghost" onClick={() => setEditing(undefined)}>{tx("取消", "Cancel")}</Button>
                </div>
              </div> : null}
              {replacing?.id === item.id ? <div className="flex flex-wrap items-center gap-2 rounded-md border bg-muted/20 p-3">
                <span className="text-xs">{tx("改为使用", "Switch to")}</span>
                <Select className={`${inputClass} w-auto min-w-48`} value={replacing.target} onChange={(event) => setReplacing({ ...replacing, target: event.target.value })}>
                  <option value="">{tx("选择凭据", "Choose a credential")}</option>
                  {items.filter((entry) => entry.id !== item.id && entry.configured).map((entry) => <option key={entry.id} value={entry.id}>{entry.displayName} · {entry.id}</option>)}
                </Select>
                <Button size="sm" disabled={!replacing.target || busy === item.id} onClick={() => void replace()}>{busy === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}{tx("替换", "Replace")}</Button>
                <Button size="sm" variant="ghost" onClick={() => setReplacing(undefined)}>{tx("取消", "Cancel")}</Button>
              </div> : null}
            </li>;
          })}
        </ul>
        {confirmDialog}
      </CardContent>
    </Card>
  );
}
