// Passkeys in Settings → My account (account plan A7): add, name and remove
// them. Adding and removing ask for the password first (the identity check
// opens on its own when the server asks for it).
import { LoadingState } from "@/components/ui/states";
import "@/i18n/pages/passkeys";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Fingerprint, Loader2, Pencil, Plus, Trash2 } from "lucide-react";
import { passkeyApi, type Passkey } from "@/api/account";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { browserPasskeyProblem, creationOptions, registrationJSON } from "@/lib/webauthn";

const field = "h-10 w-full rounded-md border bg-background px-3 text-sm";

function errorText(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}

type State = { loading: boolean; available: boolean; reason?: "domain" | "https"; signInAllowed: boolean; passkeys: Passkey[] };

export function PasskeysCard() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [state, setState] = useState<State>({ loading: true, available: false, signInAllowed: true, passkeys: [] });
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<{ id: string; name: string } | null>(null);
  const reload = useCallback(() => {
    passkeyApi.list()
      .then((r) => { setError(""); setState({ loading: false, available: r.available, reason: r.reason, signInAllowed: r.signInAllowed, passkeys: r.passkeys || [] }); })
      .catch((err) => { setError(errorText(err)); setState((s) => ({ ...s, loading: false })); });
  }, []);
  useEffect(reload, [reload]);
  const browserProblem = browserPasskeyProblem();
  const blocked = error ? "" : !state.available ? (state.reason === "https" ? t("passkeys.needHTTPS") : t("passkeys.needDomain")) : browserProblem === "insecure" ? t("passkeys.needHTTPS") : browserProblem === "unsupported" ? t("passkeys.unsupported") : "";
  const full = state.passkeys.length >= 10;

  async function add(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      const begun = await passkeyApi.begin();
      const credential = (await navigator.credentials.create(creationOptions(begun.options))) as PublicKeyCredential | null;
      if (!credential) throw new Error(t("passkeys.cancelled"));
      await passkeyApi.add(begun.ceremony, name.trim(), registrationJSON(credential));
      toast(t("passkeys.added"));
      setAdding(false);
      setName("");
      reload();
    } catch (err) {
      // The person closing the browser's prompt is not an error worth red text.
      setError(err instanceof DOMException && err.name === "NotAllowedError" ? t("passkeys.cancelled") : errorText(err));
    } finally {
      setBusy(false);
    }
  }
  async function rename(event: FormEvent) {
    event.preventDefault();
    if (!editing || busy) return;
    setBusy(true);
    try {
      await passkeyApi.rename(editing.id, editing.name.trim());
      setEditing(null);
      reload();
    } catch (err) {
      toast(t("passkeys.failed"), errorText(err));
    } finally {
      setBusy(false);
    }
  }
  async function remove(item: Passkey) {
    if (busy) return;
    if (!(await confirm(t("passkeys.removeConfirm", { name: item.name })))) return;
    setBusy(true);
    try {
      await passkeyApi.remove(item.id);
      toast(t("passkeys.removed"));
    } catch (err) {
      toast(t("passkeys.failed"), errorText(err));
    } finally {
      setBusy(false);
    }
    reload();
  }

  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Fingerprint className="h-4 w-4" />{t("passkeys.title")}</CardTitle>
        <CardDescription>{t("passkeys.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {state.loading ? <LoadingState className="py-4" /> : (
          <>
            {blocked && <p role="note" className="rounded-md border border-warning/30 bg-warning/10 px-3 py-2 text-sm">{blocked}</p>}
            {!state.signInAllowed && <p className="text-xs text-muted-foreground">{t("passkeys.secondOnly")}</p>}
            {state.passkeys.length === 0 ? <p className="text-sm text-muted-foreground">{t("passkeys.empty")}</p> : (
              <ul className="divide-y rounded-md border">
                {state.passkeys.map((item) => (
                  <li key={item.id} className="flex flex-wrap items-center gap-3 px-3 py-2.5">
                    {editing?.id === item.id ? (
                      <form className="flex flex-1 items-center gap-2" onSubmit={rename}>
                        <Input className={`w-auto ${field} h-8`} autoFocus maxLength={64} value={editing.name} onChange={(e) => setEditing({ id: item.id, name: e.target.value })} aria-label={t("passkeys.name")} />
                        <Button size="sm" type="submit">{t("passkeys.save")}</Button>
                        <Button size="sm" type="button" variant="ghost" onClick={() => setEditing(null)}>{t("passkeys.cancel")}</Button>
                      </form>
                    ) : (
                      <div className="min-w-0 flex-1">
                        <p className="flex items-center gap-2 truncate text-sm font-medium">{item.name}{item.synced && <Badge variant="secondary" title={t("passkeys.syncedHint")}>{t("passkeys.synced")}</Badge>}</p>
                        <p className="text-xs text-muted-foreground">{t("passkeys.created", { t: formatTimestamp(item.createdAt) })} · {item.lastUsedAt ? t("passkeys.used", { t: formatTimestamp(item.lastUsedAt) }) : t("passkeys.neverUsed")}</p>
                      </div>
                    )}
                    {editing?.id !== item.id && (
                      <div className="flex gap-1">
                        <Button size="sm" variant="ghost" onClick={() => setEditing({ id: item.id, name: item.name })}><Pencil className="h-3.5 w-3.5" />{t("passkeys.rename")}</Button>
                        <Button size="sm" variant="ghost" onClick={() => void remove(item)}><Trash2 className="h-3.5 w-3.5" />{t("passkeys.remove")}</Button>
                      </div>
                    )}
                  </li>
                ))}
              </ul>
            )}
            {adding ? (
              <form className="grid gap-2 md:max-w-md" onSubmit={add}>
                <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("passkeys.name")}</span>
                  <Input className={`w-auto ${field}`} autoFocus maxLength={64} placeholder={t("passkeys.namePlaceholder")} value={name} onChange={(e) => setName(e.target.value)} />
                </label>
                <p className="text-xs text-muted-foreground">{busy ? t("passkeys.waiting") : t("passkeys.nameHint")}</p>
                {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
                <div className="flex gap-2">
                  <Button type="submit" disabled={busy}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("passkeys.start")}</Button>
                  <Button type="button" variant="outline" disabled={busy} onClick={() => { setAdding(false); setError(""); }}>{t("passkeys.cancel")}</Button>
                </div>
              </form>
            ) : (
              <div className="flex items-center gap-3">
                <Button variant="outline" disabled={Boolean(blocked) || full} onClick={() => setAdding(true)}><Plus className="h-4 w-4" />{t("passkeys.add")}</Button>
                {full && <span className="text-xs text-muted-foreground">{t("passkeys.limit")}</span>}
              </div>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}
