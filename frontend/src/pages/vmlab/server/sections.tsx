// Labels, groups, networks and credentials of the server lab.
import { useState, type FormEvent } from "react";
import { statusText } from "@/i18n/status";
import { KeyRound, Loader2, Network, Plus } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8CredentialPublic, V8VMLabInstance, V8VMLabNetwork } from "@/api/generated/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { Section } from "@/components/vmlab/workspace";
import { errorMessage } from "@/errors";
import { useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
import { requireSuccess } from "@/pages/vmlab/server/shared";
import "@/i18n/pages/sections";
import "@/i18n/pages/shared-vmlab";

export function LabelForm({ item, onSaved }: { item: V8VMLabInstance; onSaved: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [group, setGroup] = useState(item.group || "");
  const [note, setNote] = useState(item.note || "");
  const [working, setWorking] = useState(false);
  const dirty = group.trim() !== (item.group || "") || note.trim() !== (item.note || "");
  const save = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    try {
      requireSuccess(await v8Api.setVMLabLabel(item.id, { group: group.trim(), note: note.trim() }), t("vmlab.operationFailed"));
      toast(t("sections.saved"), "");
      onSaved();
    } catch (failure) {
      toast(t("sections.notSaved"), errorMessage(failure, t));
    } finally {
      setWorking(false);
    }
  };
  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  return (
    <form onSubmit={(event) => void save(event)}>
      <Section title={t("sections.groupAndNote")}>
        <div className="grid gap-2 sm:grid-cols-[14rem_1fr]">
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("sections.group")}</span>
            <Input className={`w-auto ${field}`} maxLength={40} value={group} onChange={(event) => setGroup(event.target.value)} placeholder={t("sections.eGK8sWeb")} /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("sections.noteWhatItIs")}</span>
            <Textarea className="min-h-[4.5rem] w-full rounded-lg border border-input bg-background px-2.5 py-1.5 text-sm" maxLength={500} value={note} onChange={(event) => setNote(event.target.value)} /></label>
        </div>
        <div className="mt-3 flex justify-end"><Button type="submit" disabled={!dirty || working}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{t("sections.save")}</Button></div>
      </Section>
    </form>
  );
}

export function GroupDialog({ items, groups, onClose, onChanged }: { items: V8VMLabInstance[]; groups: string[]; onClose: () => void; onChanged: () => void }) {
  const { t } = useI18n();
  const shared = items.every((item) => (item.group || "") === (items[0]?.group || "")) ? items[0]?.group || "" : "";
  const [group, setGroup] = useState(shared);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const save = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    setError("");
    try {
      for (const item of items) requireSuccess(await v8Api.setVMLabLabel(item.id, { group: group.trim(), note: item.note || "" }), t("vmlab.operationFailed"));
      onChanged();
      onClose();
    } catch (failure) {
      setError(errorMessage(failure, t));
      onChanged();
    } finally {
      setWorking(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{t("sections.setGroup")}</DialogTitle>
          <DialogDescription>{items.map((item) => item.name).join(listSep())}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void save(event)}>
          <Input className="h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm" maxLength={40} value={group} autoFocus onChange={(event) => setGroup(event.target.value)} placeholder={t("sections.groupNameEmptyFor")} />
          {groups.length > 0 && <div className="flex flex-wrap gap-1.5">{groups.map((item) => <PlainButton key={item} type="button" className={cn("rounded-full border px-2 py-0.5 text-xs", item === group ? "border-primary bg-primary/10" : "hover:bg-muted")} onClick={() => setGroup(item)}>{item}</PlainButton>)}</div>}
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={onClose}>{t("sections.cancel")}</Button>
            <Button type="submit" disabled={working}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{t("sections.save")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function NetworksSection({ networks, isAdmin, onChanged }: { networks: V8VMLabNetwork[]; isAdmin: boolean; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [form, setForm] = useState({ id: "lab-private", cidr: "10.254.0.0/24", gateway: "10.254.0.1", poolStart: "10.254.0.100", poolEnd: "10.254.0.220" });
  const [working, setWorking] = useState(false);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    try {
      const response = requireSuccess(await v8Api.createVMLabNetwork({ ...form }), t("vmlab.operationFailed"));
      toast(t("vmlab.networkCreated"), response.network?.cidr || "");
      onChanged();
    } catch (failure) {
      toast(t("sections.notCreated"), errorMessage(failure, t));
    } finally {
      setWorking(false);
    }
  };
  return (
    <Section title={<span className="flex items-center gap-2"><Network className="h-4 w-4" />{t("sections.networks")}</span>}>
      {networks.length === 0 ? <p className="text-sm text-muted-foreground">{t("sections.noNetworksYet")}</p> : (
        <ul className="space-y-2 text-sm">{networks.map((network) => (
          <li key={network.id} className="rounded-lg border bg-muted/20 px-3 py-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{network.id}</span>
              <span className="num text-muted-foreground">{network.cidr}</span>
              {network.gateway && <span className="num text-xs text-muted-foreground">{t("sections.gw")} {network.gateway}</span>}
              {network.poolStart && network.poolEnd && <span className="num text-xs text-muted-foreground">{t("sections.pool")} {network.poolStart}–{network.poolEnd}</span>}
              <Badge variant={network.state === "disabled" ? "secondary" : "success"}>{statusText(network.state, t)}</Badge>
            </div>
            {network.checkReason && <p className="mt-1 text-xs text-amber-600 dark:text-amber-400">{network.checkReason}</p>}
          </li>
        ))}</ul>
      )}
      {isAdmin && (
        <form onSubmit={(event) => void submit(event)} className="mt-3 grid gap-2 border-t pt-3 sm:grid-cols-3 xl:grid-cols-6">
          {(["id", "cidr", "gateway", "poolStart", "poolEnd"] as const).map((field) => <label key={field} className="space-y-1 text-xs"><span className="text-muted-foreground">{t(`vmlab.networkField.${field}`)}</span><Input required value={form[field]} onChange={(event) => setForm((current) => ({ ...current, [field]: event.target.value }))} className="h-9 w-full rounded-lg border bg-background px-2.5 text-sm" /></label>)}
          <div className="flex items-end"><Button type="submit" variant="outline" disabled={working}>{working ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("vmlab.addNetwork")}</Button></div>
          <p className="text-xs text-muted-foreground sm:col-span-3 xl:col-span-6">{t("vmlab.networkSafetyNote")}</p>
        </form>
      )}
    </Section>
  );
}

export function CredentialSection({ credentials, canCreate, onChanged }: { credentials: V8CredentialPublic[]; canCreate: boolean; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [form, setForm] = useState({ username: "ubuntu", privateKey: "" });
  const [working, setWorking] = useState(false);
  const usable = credentials.filter((credential) => credential.configured && credential.hasPrivateKey);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    try {
      const result = requireSuccess(await v8Api.createCredential({ username: form.username.trim(), privateKey: form.privateKey }), t("vmlab.operationFailed"));
      if (!result.credential?.id || !result.credential.hasPrivateKey) throw new Error(t("vmlab.credentialSaveFailed"));
      setForm((current) => ({ ...current, privateKey: "" }));
      toast(t("vmlab.credentialSaved"), result.credential.displayName);
      onChanged();
    } catch (failure) {
      toast(t("sections.notSaved"), errorMessage(failure, t));
    } finally {
      setWorking(false);
    }
  };
  return (
    <Section title={<span className="flex items-center gap-2"><KeyRound className="h-4 w-4" />{t("sections.sshKeys")}</span>}>
      {usable.length === 0 ? <p className="text-sm text-muted-foreground">{t("vmlab.sshKeyRequired")}</p> : <ul className="space-y-1 text-sm">{usable.map((credential) => <li key={credential.id}>{credential.displayName}</li>)}</ul>}
      {canCreate && (
        <form onSubmit={(event) => void submit(event)} className="mt-3 grid gap-2 border-t pt-3">
          <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("vmlab.loginUsername")}</span><Input required pattern="[A-Za-z_][A-Za-z0-9_-]{0,31}" maxLength={32} value={form.username} onChange={(event) => setForm((current) => ({ ...current, username: event.target.value }))} className="h-9 w-full max-w-xs rounded-lg border bg-background px-2.5 text-sm" /></label>
          <label className="space-y-1 text-xs"><span className="text-muted-foreground">{t("vmlab.privateKey")}</span><Textarea required rows={4} autoComplete="off" spellCheck={false} value={form.privateKey} onChange={(event) => setForm((current) => ({ ...current, privateKey: event.target.value }))} className="w-full rounded-lg border bg-background px-2.5 py-2 font-mono text-xs" /></label>
          <p className="text-xs text-muted-foreground">{t("vmlab.credentialOwnershipNote")}</p>
          <div><Button type="submit" variant="outline" disabled={working || !form.privateKey.trim()}>{working ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("vmlab.saveCredential")}</Button></div>
        </form>
      )}
    </Section>
  );
}
