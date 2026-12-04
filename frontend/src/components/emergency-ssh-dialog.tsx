// Emergency SSH hosts kept by the desktop client (plan C-12): add one (a new
// key made on this computer, or a pasted one), show the line that puts its
// public key on the host, delete one, or forget a remembered host key.
import { useCallback, useEffect, useState } from "react";
import { Copy, Loader2, Plus, ShieldCheck, Trash2 } from "lucide-react";
import { useI18n } from "@/i18n";
import { addEmergencyHost, authorizeCommand, deleteEmergencyHost, fetchEmergencyHosts, trustEmergencyHostAgain, type EmergencyHost } from "@/lib/local-shell";
import { copyText } from "@/lib/clipboard";
import { formatTimestamp } from "@/lib/formatters";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import "@/i18n/pages/emergency-ssh";

type Draft = { name: string; address: string; port: string; user: string; privateKey: string; passphrase: string };
const EMPTY: Draft = { name: "", address: "", port: "22", user: "root", privateKey: "", passphrase: "" };

export function EmergencySshDialog({ onClose, onChanged }: { onClose: () => void; onChanged?: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [hosts, setHosts] = useState<EmergencyHost[] | null>(null);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [added, setAdded] = useState<EmergencyHost | null>(null);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");

  const load = useCallback(async () => { setHosts(await fetchEmergencyHosts()); }, []);
  useEffect(() => { void load(); }, [load]);

  async function act(work: () => Promise<void>) {
    setBusy(true);
    setProblem("");
    try {
      await work();
      onChanged?.();
    } catch (error) {
      setProblem(t("emergencySsh.failed", { error: error instanceof Error ? error.message : String(error) }));
    } finally {
      setBusy(false);
    }
  }

  const save = () => act(async () => {
    if (!draft) return;
    const entry = await addEmergencyHost({ name: draft.name.trim() || draft.address.trim(), address: draft.address.trim(), port: Number(draft.port) || 22, user: draft.user.trim(), privateKey: draft.privateKey, passphrase: draft.passphrase });
    setDraft(null);
    setAdded(entry);
    await load();
  });
  const remove = (host: EmergencyHost) => act(async () => {
    if (!(await confirm(t("emergencySsh.removeAsk", { name: host.name }), { destructive: true, confirmLabel: t("emergencySsh.remove") }))) return;
    await deleteEmergencyHost(host.id);
    if (added?.id === host.id) setAdded(null);
    await load();
  });
  const trust = (host: EmergencyHost) => act(async () => {
    if (!(await confirm(t("emergencySsh.trustAsk", { name: host.name }), { confirmLabel: t("emergencySsh.trust") }))) return;
    await trustEmergencyHostAgain(host.id);
    toast(t("emergencySsh.trusted"));
    await load();
  });
  const copy = async (text: string) => { await copyText(text); toast(t("emergencySsh.copied")); };

  return <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent className="max-w-xl">
      <DialogHeader><DialogTitle>{t("emergencySsh.title")}</DialogTitle><DialogDescription>{t("emergencySsh.description")}</DialogDescription></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        {draft ? <>
          <div className="grid gap-2 sm:grid-cols-[1fr_6rem]">
            <label className="block space-y-1"><span className="text-muted-foreground">{t("emergencySsh.address")}</span><Input className="h-9 font-mono" value={draft.address} placeholder="203.0.113.10" onChange={(event) => setDraft({ ...draft, address: event.target.value })} /></label>
            <label className="block space-y-1"><span className="text-muted-foreground">{t("emergencySsh.port")}</span><Input className="h-9 font-mono" inputMode="numeric" value={draft.port} onChange={(event) => setDraft({ ...draft, port: event.target.value.replace(/\D/g, "").slice(0, 5) })} /></label>
          </div>
          <div className="grid gap-2 sm:grid-cols-2">
            <label className="block space-y-1"><span className="text-muted-foreground">{t("emergencySsh.user")}</span><Input className="h-9 font-mono" value={draft.user} onChange={(event) => setDraft({ ...draft, user: event.target.value })} /></label>
            <label className="block space-y-1"><span className="text-muted-foreground">{t("emergencySsh.name")}</span><Input className="h-9" value={draft.name} maxLength={60} placeholder={draft.address} onChange={(event) => setDraft({ ...draft, name: event.target.value })} /></label>
          </div>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("emergencySsh.key")}</span><Textarea className="h-24 font-mono text-xs" value={draft.privateKey} spellCheck={false} autoComplete="off" placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" onChange={(event) => setDraft({ ...draft, privateKey: event.target.value })} /><span className="text-xs text-muted-foreground">{t("emergencySsh.keyHint")}</span></label>
          {draft.privateKey.trim() && <label className="block space-y-1"><span className="text-muted-foreground">{t("emergencySsh.passphrase")}</span><Input className="h-9" type="password" autoComplete="off" value={draft.passphrase} onChange={(event) => setDraft({ ...draft, passphrase: event.target.value })} /></label>}
        </> : hosts === null ? <Loader2 className="h-4 w-4 animate-spin" /> : <>
          {added && <div className="space-y-2 rounded-lg border border-success/40 bg-success/10 p-2">
            <p>{t("emergencySsh.saved")}</p>
            <pre className="whitespace-pre-wrap break-all rounded bg-background p-2 font-mono text-xs">{authorizeCommand(added.publicKey)}</pre>
            <Button size="sm" variant="outline" onClick={() => void copy(authorizeCommand(added.publicKey))}><Copy className="h-4 w-4" />{t("emergencySsh.copy")}</Button>
          </div>}
          <div className="flex items-center justify-between"><span className="font-medium">{t("emergencySsh.title")}</span><Button size="sm" variant="outline" disabled={busy} onClick={() => { setProblem(""); setAdded(null); setDraft(EMPTY); }}><Plus className="h-4 w-4" />{t("emergencySsh.add")}</Button></div>
          {hosts.length === 0 ? <p className="text-muted-foreground">{t("emergencySsh.none")}</p> : <ul className="space-y-2">{hosts.map((host) => <li key={host.id} className="space-y-1 rounded-lg border p-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{host.name}</span>
              <span className="font-mono text-xs text-muted-foreground">{host.user}@{host.address}{host.port !== 22 ? `:${host.port}` : ""}</span>
              <span className="ml-auto flex gap-1">
                <Button size="sm" variant="ghost" aria-label={t("emergencySsh.copy")} title={t("emergencySsh.publicKey")} onClick={() => void copy(authorizeCommand(host.publicKey))}><Copy className="h-4 w-4" /></Button>
                {host.fingerprint && <Button size="sm" variant="ghost" aria-label={t("emergencySsh.trust")} title={t("emergencySsh.trust")} disabled={busy} onClick={() => void trust(host)}><ShieldCheck className="h-4 w-4" /></Button>}
                <Button size="sm" variant="ghost" aria-label={t("emergencySsh.remove")} disabled={busy} onClick={() => void remove(host)}><Trash2 className="h-4 w-4" /></Button>
              </span>
            </div>
            <p className="break-all font-mono text-xs text-muted-foreground">{host.fingerprint ? t("emergencySsh.fingerprint", { value: host.fingerprint }) : t("emergencySsh.notYet")}{host.lastUsedAt && !host.lastUsedAt.startsWith("0001") ? ` · ${t("emergencySsh.lastUsed", { when: formatTimestamp(host.lastUsedAt) })}` : ""}</p>
          </li>)}</ul>}
        </>}
        {problem && <p role="alert" className="whitespace-pre-wrap text-destructive">{problem}</p>}
      </DialogBody>
      <DialogFooter>
        {draft ? <>
          <Button variant="outline" disabled={busy} onClick={() => { setProblem(""); setDraft(null); }}>{t("emergencySsh.back")}</Button>
          <Button loading={busy} disabled={!draft.address.trim() || !draft.user.trim()} onClick={() => void save()}>{t("emergencySsh.save")}</Button>
        </> : <Button variant="outline" disabled={busy} onClick={onClose}>{t("emergencySsh.close")}</Button>}
      </DialogFooter>
      {confirmDialog}
    </DialogContent>
  </Dialog>;
}
