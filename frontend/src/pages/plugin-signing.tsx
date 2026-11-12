// Plugin source signing: what a manifest's signature says, who signed an
// installed plugin, and the publishers an administrator trusts.
import "@/i18n/pages/plugin-signing";
import { useState } from "react";
import { BadgeCheck, KeyRound, ShieldAlert, ShieldQuestion, ShieldX, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8PluginSignature, V8PluginTrust } from "@/api/generated/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";

type Draft = { name: string; publicKey: string; fingerprint?: string; addedAt?: string };

/** Whether a value is a base64 Ed25519 public key. */
export function validPublicKey(value: string) {
  try {
    return atob(value.trim()).length === 32;
  } catch {
    return false;
  }
}

export function validPublisherName(value: string) {
  return /^[a-z0-9][a-z0-9._-]{0,63}$/.test(value.trim().toLowerCase());
}

/** Whether an install may go ahead with this signature under this policy. */
export function signatureBlocks(signature: V8PluginSignature | undefined, requireSigned: boolean) {
  if (!signature) return false;
  return signature.state === "invalid" || (requireSigned && signature.state !== "verified");
}

/** What the preview's signature check found, in words. */
export function SignatureNotice({ signature, requireSigned }: { signature?: V8PluginSignature; requireSigned: boolean }) {
  const { t } = useI18n();
  if (!signature) return null;
  const publisher = signature.publisher || "";
  const [Icon, tone, title, text] =
    signature.state === "verified" ? [BadgeCheck, "border-success/40 bg-success/5 text-success", t("pluginSigning.verified", { publisher }), t("pluginSigning.verifiedText")]
      : signature.state === "invalid" ? [ShieldX, "border-destructive/40 bg-destructive/5 text-destructive", t("pluginSigning.invalid"), t("pluginSigning.invalidText", { publisher })]
        : signature.state === "unknownPublisher" ? [ShieldQuestion, "border-warning/40 bg-warning/5 text-warning", t("pluginSigning.unknown", { publisher }), t("pluginSigning.unknownText", { publisher })]
          : [ShieldAlert, "border-warning/40 bg-warning/5 text-warning", t("pluginSigning.unsigned"), t("pluginSigning.unsignedText")];
  return (
    <div role={signature.state === "invalid" ? "alert" : undefined} className={cn("flex gap-2 rounded-md border px-3 py-2 text-xs", tone)}>
      <Icon className="mt-0.5 h-4 w-4 shrink-0" />
      <div className="space-y-0.5">
        <p className="font-medium">{title}</p>
        <p className="text-muted-foreground">{text}</p>
        {signature.state !== "verified" && signature.state !== "invalid" && requireSigned && <p className="text-destructive">{t("pluginSigning.unsignedBlocked")}</p>}
      </div>
    </div>
  );
}

export function SignerBadge({ signer }: { signer?: string }) {
  const { t } = useI18n();
  if (!signer) return null;
  return <Badge variant="success"><BadgeCheck className="mr-1 h-3 w-3" />{t("pluginSigning.signedBy", { publisher: signer })}</Badge>;
}

/** Problems with a list of publishers before it is saved, by row. */
export function publisherProblems(items: Draft[]) {
  const names = new Set<string>();
  const keys = new Set<string>();
  return items.map((item) => {
    const name = item.name.trim().toLowerCase();
    const key = item.publicKey.trim();
    if (!validPublisherName(name)) return "badName";
    if (!validPublicKey(key)) return "badKey";
    if (names.has(name) || keys.has(key)) return "duplicate";
    names.add(name);
    keys.add(key);
    return "";
  });
}

export function TrustedPublishersDialog({ open, onOpenChange, trust, onSaved }: { open: boolean; onOpenChange: (open: boolean) => void; trust?: V8PluginTrust; onSaved: (trust: V8PluginTrust) => void }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [items, setItems] = useState<Draft[]>([]);
  const [requireSigned, setRequireSigned] = useState(false);
  const [name, setName] = useState("");
  const [publicKey, setPublicKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [loadedFrom, setLoadedFrom] = useState<V8PluginTrust>();
  if (open && trust && loadedFrom !== trust) {
    setLoadedFrom(trust);
    setItems(trust.publishers.map((item) => ({ ...item })));
    setRequireSigned(trust.requireSigned);
  }
  const draftProblem = name || publicKey ? publisherProblems([...items, { name, publicKey }]).at(-1) : "";
  const add = () => {
    if (draftProblem || !name || !publicKey) return;
    setItems([...items, { name: name.trim().toLowerCase(), publicKey: publicKey.trim() }]);
    setName("");
    setPublicKey("");
  };
  const save = async () => {
    setBusy(true);
    setProblem("");
    try {
      const next = await v8Api.call<V8PluginTrust>("PUT", "/api/v8/plugin-trust", { requireSigned, publishers: items.map(({ name, publicKey }) => ({ name, publicKey })) });
      onSaved(next);
      setLoadedFrom(next);
      toast(t("pluginSigning.saved"));
      onOpenChange(false);
    } catch (cause) {
      setProblem(errorMessage(cause, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open={open} onOpenChange={(value) => { if (!busy) { onOpenChange(value); if (!value) setLoadedFrom(undefined); } }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("pluginSigning.title")}</DialogTitle>
          <DialogDescription>{t("pluginSigning.description")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4 text-sm">
          <label className="flex items-start gap-3">
            <Switch checked={requireSigned} onCheckedChange={setRequireSigned} aria-label={t("pluginSigning.requireSigned")} />
            <span><span className="font-medium">{t("pluginSigning.requireSigned")}</span><span className="block text-xs text-muted-foreground">{t("pluginSigning.requireSignedHint")}</span></span>
          </label>
          {items.length === 0 ? <p className="text-xs text-muted-foreground">{t("pluginSigning.none")}</p> : (
            <ul className="space-y-1.5">
              {items.map((item, index) => (
                <li key={item.name} className="flex items-center gap-2 rounded-md border px-2 py-1.5 text-xs">
                  <KeyRound className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                  <span className="font-medium">{item.name}</span>
                  <span className="min-w-0 flex-1 truncate font-mono text-muted-foreground" title={item.publicKey}>{item.fingerprint ? t("pluginSigning.fingerprint", { value: item.fingerprint }) : item.publicKey}</span>
                  {item.addedAt && <span className="hidden text-muted-foreground sm:inline">{t("pluginSigning.addedAt", { date: new Date(item.addedAt).toLocaleDateString(language) })}</span>}
                  <Button size="sm" variant="ghost" aria-label={t("pluginSigning.remove")} onClick={() => setItems(items.filter((_, i) => i !== index))}><Trash2 className="h-3.5 w-3.5" /></Button>
                </li>
              ))}
            </ul>
          )}
          <form className="grid gap-2 sm:grid-cols-[10rem_1fr_auto] sm:items-end" onSubmit={(event) => { event.preventDefault(); add(); }}>
            <Field label={t("pluginSigning.name")}><Input value={name} maxLength={64} placeholder={t("pluginSigning.namePlaceholder")} onChange={(event) => setName(event.target.value)} /></Field>
            <Field label={t("pluginSigning.publicKey")}><Input value={publicKey} maxLength={64} className="font-mono" placeholder={t("pluginSigning.publicKeyPlaceholder")} onChange={(event) => setPublicKey(event.target.value)} /></Field>
            <Button type="submit" size="sm" variant="outline" disabled={!name || !publicKey || Boolean(draftProblem)}>{t("pluginSigning.add")}</Button>
          </form>
          {draftProblem && <p className="text-xs text-destructive">{t(`pluginSigning.${draftProblem}`)}</p>}
          <details className="rounded-lg border px-3 py-2 text-xs">
            <summary className="cursor-pointer text-muted-foreground">{t("pluginSigning.howTo")}</summary>
            <p className="mt-2 text-muted-foreground">{t("pluginSigning.howToText")}</p>
            <pre className="mt-2 overflow-x-auto rounded bg-muted p-2 font-mono">{"go run ./cmd/pluginsign keygen -key acme.key\ngo run ./cmd/pluginsign sign -key acme.key -publisher acme manifest.json > plugin.signed.json"}</pre>
          </details>
          {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" disabled={busy} onClick={() => onOpenChange(false)}>{t("common.cancel")}</Button>
            <Button size="sm" loading={busy} onClick={() => void save()}>{t("pluginSigning.save")}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
