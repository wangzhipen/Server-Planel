import { LoadingState } from "@/components/ui/states";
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
import "@/i18n/pages/credentials-card";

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
      toast(t("credentialsCard.credentialUpdated"), t("credentialsCard.everyHostAndPolicy"));
      setEditing(undefined);
      list.reload();
    } catch (cause) {
      toast(t("credentialsCard.updateFailed"), errorMessage(cause, t));
    } finally {
      setBusy("");
    }
  }

  async function replace() {
    if (!replacing?.target) return;
    const item = items.find((entry) => entry.id === replacing.id);
    const target = items.find((entry) => entry.id === replacing.target);
    const uses = (item?.uses || []).filter((use) => use.kind === "host" || use.kind === "backup-policy").length;
    if (!await confirm(t("credentialsCard.pointTheHostsAnd", { from: `${item?.displayName} · ${replacing.id}`, to: `${target?.displayName} · ${replacing.target}`, count: String(uses) }), { title: t("credentialsCard.replaceCredential"), confirmLabel: t("credentialsCard.replace") })) return;
    setBusy(replacing.id);
    try {
      const result = await v8Api.call<V8CredentialReplaceResult>("POST", `/api/v8/credentials/${encodeURIComponent(replacing.id)}/replace`, { targetId: replacing.target, confirm: true });
      toast(t("credentialsCard.replacedInPlaces", { n: String(result.replaced) }), result.skipped.length ? t("credentialsCard.leftAlone", { list: result.skipped.join(listSep()) }) : undefined);
      setReplacing(undefined);
      list.reload();
    } catch (cause) {
      toast(t("credentialsCard.replaceFailed"), errorMessage(cause, t));
    } finally {
      setBusy("");
    }
  }

  async function remove(item: V8CredentialPublic) {
    if (!await confirm(t("credentialsCard.deleteCredentialThisCannot", { name: `${item.displayName} · ${item.id}` }), { title: t("credentialsCard.deleteCredential"), confirmLabel: t("credentialsCard.delete"), destructive: true })) return;
    setBusy(item.id);
    try {
      await v8Api.deleteCredential(item.id);
      toast(t("credentialsCard.credentialDeleted"), item.displayName);
      list.reload();
    } catch (cause) {
      toast(t("credentialsCard.deleteFailed"), errorMessage(cause, t));
    } finally {
      setBusy("");
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><KeyRound className="h-4 w-4" />{t("credentialsCard.credentials")}</CardTitle>
        <CardDescription>{t("credentialsCard.whereEachCredentialIs", { days: String(credentialRotationDays) })}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {list.error ? <ErrorNotice error={list.error} onRetry={list.reload} compact /> : null}
        <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
          <span>{t("credentialsCard.inAll", { n: String(items.length) })}{stale ? t("credentialsCard.unchangedForOverDays", { n: String(stale), days: String(credentialRotationDays) }) : ""}</span>
          <label className="flex items-center gap-1.5"><Checkbox checked={onlyStale} onChange={(event) => setOnlyStale(event.target.checked)} />{t("credentialsCard.onlyThoseDueFor")}</label>
        </div>
        {list.loading && !items.length ? <LoadingState className="py-6" /> : null}
        {!list.loading && !shown.length ? <p className="py-4 text-center text-muted-foreground">{onlyStale ? t("credentialsCard.noCredentialIsDue") : t("credentialsCard.noCredentialsYetThey")}</p> : null}
        <ul className="divide-y rounded-md border">
          {shown.map((item) => {
            const age = credentialAgeDays(item.updatedAt);
            const uses = item.uses || [];
            return <li key={item.id} className="space-y-2 px-3 py-2.5">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{item.displayName}</span>
                <span className="font-mono text-xs text-muted-foreground">{item.id}</span>
                {item.hasPrivateKey ? <Badge variant="secondary">{t("credentialsCard.key")}</Badge> : null}
                {age === undefined ? null : age >= credentialRotationDays ? <Badge variant="warning">{t("credentialsCard.unchangedForDays", { n: String(age) })}</Badge> : <span className="text-xs text-muted-foreground" title={formatTimestamp(item.updatedAt)}>{t("credentialsCard.changedDaysAgo", { n: String(age) })}</span>}
                <span className="ml-auto flex gap-1">
                  <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => { setReplacing(undefined); setEditing({ id: item.id, username: item.displayName, password: "", privateKey: "" }); }}><Pencil className="h-3.5 w-3.5" />{t("credentialsCard.changeSecret")}</Button>
                  {uses.some((use) => use.kind === "host" || use.kind === "backup-policy") ? <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => { setEditing(undefined); setReplacing({ id: item.id, target: "" }); }}><ArrowRightLeft className="h-3.5 w-3.5" />{t("credentialsCard.replaceWith")}</Button> : null}
                  <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={t("credentialsCard.delete")} title={uses.length ? t("credentialsCard.stillInUseReplace") : undefined} disabled={Boolean(busy) || uses.length > 0} onClick={() => void remove(item)}><Trash2 className="h-3.5 w-3.5" /></Button>
                </span>
              </div>
              <p className="text-xs text-muted-foreground">
                {uses.length ? uses.map((use, index) => <span key={`${use.kind}:${use.id}`}>{index ? "、" : ""}{credentialUseLabel(use, tx)} {use.kind === "host" ? <HostLink hostId={use.id} name={use.name} /> : use.name}</span>) : t("credentialsCard.notUsed")}
              </p>
              {editing?.id === item.id ? <div className="grid gap-2 rounded-md border bg-muted/20 p-3 sm:grid-cols-2">
                <label className="space-y-1 text-xs"><span>{t("credentialsCard.username")}</span><Input className={`w-auto ${inputClass}`} autoComplete="off" value={editing.username} onChange={(event) => setEditing({ ...editing, username: event.target.value })} /></label>
                <label className="space-y-1 text-xs"><span>{t("credentialsCard.newPassword")}</span><Input className={`w-auto ${inputClass}`} type="password" autoComplete="new-password" value={editing.password} onChange={(event) => setEditing({ ...editing, password: event.target.value })} /></label>
                <label className="space-y-1 text-xs sm:col-span-2"><span>{t("credentialsCard.newPrivateKeyOptional")}</span><Textarea rows={3} autoComplete="off" className="w-full rounded-md border bg-background px-3 py-2 font-mono text-xs" value={editing.privateKey} onChange={(event) => setEditing({ ...editing, privateKey: event.target.value })} /></label>
                <p className="text-xs text-muted-foreground sm:col-span-2">{t("credentialsCard.savingReplacesBothThe")}</p>
                <div className="flex gap-2 sm:col-span-2">
                  <Button size="sm" disabled={busy === item.id || !editing.username.trim() || (!editing.password && !editing.privateKey.trim())} onClick={() => void saveSecret()}>{busy === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}{t("credentialsCard.save")}</Button>
                  <Button size="sm" variant="ghost" onClick={() => setEditing(undefined)}>{t("credentialsCard.cancel")}</Button>
                </div>
              </div> : null}
              {replacing?.id === item.id ? <div className="flex flex-wrap items-center gap-2 rounded-md border bg-muted/20 p-3">
                <span className="text-xs">{t("credentialsCard.switchTo")}</span>
                <Select className={`${inputClass} w-auto min-w-48`} value={replacing.target} onChange={(event) => setReplacing({ ...replacing, target: event.target.value })}>
                  <option value="">{t("credentialsCard.chooseACredential")}</option>
                  {items.filter((entry) => entry.id !== item.id && entry.configured).map((entry) => <option key={entry.id} value={entry.id}>{entry.displayName} · {entry.id}</option>)}
                </Select>
                <Button size="sm" disabled={!replacing.target || busy === item.id} onClick={() => void replace()}>{busy === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}{t("credentialsCard.replace")}</Button>
                <Button size="sm" variant="ghost" onClick={() => setReplacing(undefined)}>{t("credentialsCard.cancel")}</Button>
              </div> : null}
            </li>;
          })}
        </ul>
        {confirmDialog}
      </CardContent>
    </Card>
  );
}
