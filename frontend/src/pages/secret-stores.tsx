// Outside secret stores (plan P-23): HashiCorp Vault and Infisical, which Git
// deploy variables can refer to with secret://store/path#key.
import { useState } from "react";
import { CheckCircle2, Copy, KeyRound, Loader2, Pencil, Plug, Plus, Trash2, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { formatTimestamp } from "@/lib/formatters";
import { copyText } from "@/lib/clipboard";
import "@/i18n/pages/secret-stores";

export type SecretStore = { id: string; name: string; kind: "vault" | "infisical"; address: string; mount?: string; namespace?: string; projectId?: string; environment?: string; authMethod: string; updatedAt: number; lastTestAt?: number; lastTestError?: string; example: string };
export type SecretStoreAuth = { token?: string; roleId?: string; secretId?: string; clientId?: string; clientSecret?: string };
export type SecretStoreDraft = { id?: string; name: string; kind: "vault" | "infisical"; address: string; mount: string; namespace: string; projectId: string; environment: string; authMethod: string; auth: SecretStoreAuth };

const API = "/api/v8/secret-stores";

export function blankStore(): SecretStoreDraft {
  return { name: "", kind: "vault", address: "", mount: "secret", namespace: "", projectId: "", environment: "prod", authMethod: "token", auth: {} };
}

export function draftFrom(store: SecretStore): SecretStoreDraft {
  return { id: store.id, name: store.name, kind: store.kind, address: store.address, mount: store.mount || "secret", namespace: store.namespace || "", projectId: store.projectId || "", environment: store.environment || "", authMethod: store.authMethod, auth: {} };
}

/** The credential fields a sign-in method needs. */
export function authFields(kind: string, method: string): (keyof SecretStoreAuth)[] {
  if (kind === "infisical") return ["clientId", "clientSecret"];
  return method === "approle" ? ["roleId", "secretId"] : ["token"];
}

/** The request body: only the credentials the method uses, and none at all
    when an edit leaves them empty (the server keeps the saved ones). */
export function storeBody(draft: SecretStoreDraft) {
  const method = draft.kind === "infisical" ? "universal" : draft.authMethod;
  const auth: SecretStoreAuth = {};
  for (const field of authFields(draft.kind, method)) {
    const value = (draft.auth[field] || "").trim();
    if (value) auth[field] = value;
  }
  const vault = draft.kind === "vault";
  return { name: draft.name.trim(), kind: draft.kind, address: draft.address.trim(), mount: vault ? draft.mount.trim() : "", namespace: vault ? draft.namespace.trim() : "", projectId: vault ? "" : draft.projectId.trim(), environment: vault ? "" : draft.environment.trim(), authMethod: method, auth };
}

/** Whether the form can be sent. A new store needs every credential field;
    an edit may leave them all empty to keep the saved ones. */
export function canSaveStore(draft: SecretStoreDraft, savedMethod?: string) {
  const body = storeBody(draft);
  if (!/^[a-z0-9][a-z0-9-]{0,39}$/.test(body.name) || !/^https?:\/\/[^\s]+$/i.test(body.address)) return false;
  if (draft.kind === "infisical" && (!body.projectId || !body.environment)) return false;
  const fields = authFields(draft.kind, body.authMethod);
  const filled = fields.filter((field) => body.auth[field]).length;
  if (filled === fields.length) return true;
  return Boolean(draft.id) && filled === 0 && savedMethod === body.authMethod;
}

export function SecretStoresSection() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const stores = useV8Query((signal) => v8Api.call<{ stores: SecretStore[] }>("GET", API, undefined, { signal }).then((response) => response.stores ?? []), [], { passSignal: true, dedupKey: "secret-stores" });
  const [editing, setEditing] = useState<{ draft: SecretStoreDraft; savedMethod?: string } | null>(null);
  const [testing, setTesting] = useState("");
  // Only administrators manage secret stores; others don't see the card.
  const denied = (stores.error as { status?: number } | null | undefined)?.status === 403;

  const test = async (store: SecretStore) => {
    setTesting(store.id);
    try {
      const response = await v8Api.call<{ success: boolean; message?: string }>("POST", `${API}/${store.id}/test`);
      if (response.success) toast(t("secretStores.testOk"), store.name);
      else toast(t("secretStores.testFailed"), errorMessage(new Error(response.message || ""), t));
    } catch (error) {
      toast(t("secretStores.testFailed"), errorMessage(error, t));
    } finally {
      setTesting("");
      stores.reload();
    }
  };
  const remove = async (store: SecretStore) => {
    if (!await confirm(t("secretStores.removeAsk", { name: store.name }), { title: t("secretStores.remove"), confirmLabel: t("secretStores.remove"), destructive: true })) return;
    try {
      await v8Api.call("DELETE", `${API}/${store.id}`);
      toast(t("secretStores.removed"), store.name);
      stores.reload();
    } catch (error) {
      toast(t("secretStores.saveFailed"), errorMessage(error, t));
    }
  };

  if (denied) return null;
  return <Card>
    <CardHeader className="flex flex-row items-start justify-between gap-3 space-y-0">
      <div>
        <CardTitle className="flex items-center gap-2"><KeyRound className="h-4 w-4 text-primary" />{t("secretStores.title")}</CardTitle>
        <CardDescription>{t("secretStores.description")}</CardDescription>
      </div>
      <Button size="sm" onClick={() => setEditing({ draft: blankStore() })}><Plus className="h-4 w-4" />{t("secretStores.add")}</Button>
    </CardHeader>
    <CardContent className="space-y-2">
      {stores.loading && !stores.data && <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />}
      {stores.error && <ErrorNotice error={stores.error} onRetry={stores.reload} compact />}
      {stores.data?.length === 0 && <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">{t("secretStores.none")}</p>}
      {stores.data?.map((store) => <div key={store.id} className="flex flex-col gap-2 rounded-lg border p-3 md:flex-row md:items-center">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-medium">{store.name}</span>
            <Badge variant="outline">{store.kind === "vault" ? "Vault" : "Infisical"}</Badge>
            {store.lastTestAt ? (store.lastTestError
              ? <span className="inline-flex items-center gap-1 text-xs text-destructive"><XCircle className="h-3.5 w-3.5" />{t("secretStores.lastFailed", { when: formatTimestamp(new Date(store.lastTestAt * 1000).toISOString()) })}</span>
              : <span className="inline-flex items-center gap-1 text-xs text-emerald-600 dark:text-emerald-400"><CheckCircle2 className="h-3.5 w-3.5" />{t("secretStores.lastOk", { when: formatTimestamp(new Date(store.lastTestAt * 1000).toISOString()) })}</span>)
              : <span className="text-xs text-muted-foreground">{t("secretStores.neverTested")}</span>}
          </div>
          <p className="mt-1 truncate font-mono text-xs text-muted-foreground" title={store.address}>{store.address}{store.kind === "vault" ? ` · ${store.mount}` : ` · ${store.projectId} / ${store.environment}`}</p>
          {store.lastTestError && <p className="mt-0.5 text-xs text-destructive">{errorMessage(new Error(store.lastTestError), t)}</p>}
          <p className="mt-0.5 font-mono text-xs text-muted-foreground">{t("secretStores.example", { example: store.example })}</p>
        </div>
        <div className="flex flex-wrap gap-1">
          <Button size="sm" variant="outline" disabled={testing === store.id} onClick={() => void test(store)}>{testing === store.id ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plug className="h-4 w-4" />}{t("secretStores.test")}</Button>
          <Button size="sm" variant="ghost" aria-label={t("secretStores.copy")} title={t("secretStores.copy")} onClick={() => void copyText(store.example).then(() => toast(t("secretStores.copied"), store.example))}><Copy className="h-4 w-4" /></Button>
          <Button size="sm" variant="ghost" aria-label={t("secretStores.edit")} onClick={() => setEditing({ draft: draftFrom(store), savedMethod: store.authMethod })}><Pencil className="h-4 w-4" /></Button>
          <Button size="sm" variant="ghost" aria-label={t("secretStores.remove")} onClick={() => void remove(store)}><Trash2 className="h-4 w-4" /></Button>
        </div>
      </div>)}
    </CardContent>
    {editing && <StoreDialog initial={editing.draft} savedMethod={editing.savedMethod} onClose={() => setEditing(null)} onSaved={() => { setEditing(null); stores.reload(); }} />}
    {confirmDialog}
  </Card>;
}

function StoreDialog({ initial, savedMethod, onClose, onSaved }: { initial: SecretStoreDraft; savedMethod?: string; onClose: () => void; onSaved: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [draft, setDraft] = useState(initial);
  const [busy, setBusy] = useState(false);
  const set = (patch: Partial<SecretStoreDraft>) => setDraft((current) => ({ ...current, ...patch }));
  const setAuth = (patch: SecretStoreAuth) => setDraft((current) => ({ ...current, auth: { ...current.auth, ...patch } }));
  const method = draft.kind === "infisical" ? "universal" : draft.authMethod;
  const keep = Boolean(draft.id) && savedMethod === method;
  const label = (text: string, hint?: string) => <span className="text-xs font-medium">{text}{hint && <span className="ml-1 font-normal text-muted-foreground">{hint}</span>}</span>;
  const secretInput = (field: keyof SecretStoreAuth, text: string, masked = true) => <label key={field} className="space-y-1">{label(text)}<Input className="h-9 w-full font-mono text-xs" type={masked ? "password" : "text"} autoComplete="off" value={draft.auth[field] || ""} placeholder={keep ? t("secretStores.keepAuth") : ""} onChange={(event) => setAuth({ [field]: event.target.value })} /></label>;
  const save = async () => {
    setBusy(true);
    try {
      if (draft.id) await v8Api.call("PUT", `${API}/${draft.id}`, storeBody(draft));
      else await v8Api.call("POST", API, storeBody(draft));
      toast(t("secretStores.saved"), draft.name);
      onSaved();
    } catch (error) {
      toast(t("secretStores.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
    <DialogContent className="max-w-2xl overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{draft.id ? t("secretStores.edit") : t("secretStores.add")}</DialogTitle>
        <DialogDescription>{t("secretStores.authHint")}</DialogDescription>
      </DialogHeader>
      <div className="grid gap-3 sm:grid-cols-2">
        <label className="space-y-1">{label(t("secretStores.name"), t("secretStores.nameHint"))}<Input className="h-9 w-full font-mono text-xs" value={draft.name} onChange={(event) => set({ name: event.target.value.toLowerCase() })} placeholder="prod-vault" /></label>
        <label className="space-y-1">{label(t("secretStores.kind"))}<Select className="h-9 w-full rounded-md border bg-background px-3 text-sm" value={draft.kind} onChange={(event) => set({ kind: event.target.value as SecretStoreDraft["kind"], address: draft.address || (event.target.value === "infisical" ? "https://app.infisical.com" : "") })}><option value="vault">HashiCorp Vault</option><option value="infisical">Infisical</option></Select></label>
        <label className="space-y-1 sm:col-span-2">{label(t("secretStores.address"))}<Input className="h-9 w-full font-mono text-xs" value={draft.address} onChange={(event) => set({ address: event.target.value })} placeholder={draft.kind === "vault" ? "https://vault.example.com:8200" : "https://app.infisical.com"} /></label>
        {draft.kind === "vault" ? <>
          <label className="space-y-1">{label(t("secretStores.mount"))}<Input className="h-9 w-full font-mono text-xs" value={draft.mount} onChange={(event) => set({ mount: event.target.value })} placeholder="secret" /></label>
          <label className="space-y-1">{label(t("secretStores.namespace"), t("secretStores.namespaceHint"))}<Input className="h-9 w-full font-mono text-xs" value={draft.namespace} onChange={(event) => set({ namespace: event.target.value })} /></label>
          <label className="space-y-1">{label(t("secretStores.authMethod"))}<Select className="h-9 w-full rounded-md border bg-background px-3 text-sm" value={draft.authMethod} onChange={(event) => set({ authMethod: event.target.value })}><option value="token">{t("secretStores.authToken")}</option><option value="approle">{t("secretStores.authApprole")}</option></Select></label>
          <span className="hidden sm:block" />
          {draft.authMethod === "approle" ? [secretInput("roleId", t("secretStores.roleId"), false), secretInput("secretId", t("secretStores.secretId"))] : secretInput("token", t("secretStores.token"))}
        </> : <>
          <label className="space-y-1">{label(t("secretStores.projectId"))}<Input className="h-9 w-full font-mono text-xs" value={draft.projectId} onChange={(event) => set({ projectId: event.target.value })} /></label>
          <label className="space-y-1">{label(t("secretStores.environment"))}<Input className="h-9 w-full font-mono text-xs" value={draft.environment} onChange={(event) => set({ environment: event.target.value })} placeholder="prod" /></label>
          <p className="text-xs text-muted-foreground sm:col-span-2">{t("secretStores.universalHint")}</p>
          {secretInput("clientId", t("secretStores.clientId"), false)}
          {secretInput("clientSecret", t("secretStores.clientSecret"))}
        </>}
      </div>
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={onClose}>{t("secretStores.cancel")}</Button>
        <Button disabled={busy || !canSaveStore(draft, savedMethod)} onClick={() => void save()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("secretStores.save")}</Button>
      </div>
    </DialogContent>
  </Dialog>;
}
