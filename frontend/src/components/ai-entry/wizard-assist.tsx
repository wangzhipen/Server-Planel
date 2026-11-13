// "Describe what you want" above a creation wizard (plan I9): the AI fills
// the wizard's fields; nothing is created until the user goes through the
// steps and submits. The server keeps only fields that fit the wizard.
import "@/i18n/pages/wizard-assist";
import { useState, type FormEvent } from "react";
import { Loader2, Sparkles } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { ErrorNotice } from "@/components/error-notice";
import { Input } from "@/components/ui/input";
import { useI18n } from "@/i18n";
import { aiEntryBlock, useHostAIAccess } from "@/lib/ai-access";
import { pageContext } from "@/lib/page-context";

export type WizardKind = "site" | "database" | "vm" | "deploy";
export type WizardFields = Record<string, string | number | boolean>;

/** Reads the server's draft value: an object of plain fields, or nothing. */
export function wizardFields(value: string): WizardFields {
  try {
    const parsed: unknown = JSON.parse(value);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    return Object.fromEntries(Object.entries(parsed as Record<string, unknown>).filter((entry): entry is [string, string | number | boolean] => ["string", "number", "boolean"].includes(typeof entry[1])));
  } catch {
    return {};
  }
}

export function WizardAssist({ kind, hint, hostId, onFill }: { kind: WizardKind; /** Facts the model needs, such as the images on offer. */ hint?: string; hostId?: string; onFill: (fields: WizardFields) => void }) {
  const { t, language } = useI18n();
  const block = aiEntryBlock(useHostAIAccess(hostId || pageContext().hostId), "read");
  const [description, setDescription] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [filled, setFilled] = useState<string[] | null>(null);
  if (block) return null;
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!description.trim() || busy) return;
    setBusy(true);
    setError(undefined);
    setFilled(null);
    try {
      const result = await v8Api.call<{ value?: string }>("POST", "/api/v8/ai/draft", { kind: `wizard.${kind}`, description: hint ? `${hint}\n${description.trim()}` : description.trim(), current: "", hostId: hostId || pageContext().hostId || "", language });
      const fields = wizardFields(String(result.value || ""));
      setFilled(Object.keys(fields));
      if (Object.keys(fields).length) onFill(fields);
    } catch (reason) {
      setError(reason);
    } finally {
      setBusy(false);
    }
  };
  return (
    <form onSubmit={(event) => void submit(event)} className="space-y-1.5 rounded-xl border border-primary/20 bg-primary/5 p-2.5">
      <label className="flex items-center gap-1.5 text-xs font-medium"><Sparkles className="h-3.5 w-3.5 text-primary" />{t("wizardAssist.label")}</label>
      <div className="flex gap-2">
        <Input className="h-9 min-w-0 flex-1" value={description} maxLength={1500} onChange={(event) => setDescription(event.target.value)} placeholder={t(`wizardAssist.placeholders.${kind}`)} />
        <Button type="submit" size="sm" className="h-9" disabled={busy || !description.trim()}>{busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Sparkles className="h-3.5 w-3.5" />}{t("wizardAssist.fill")}</Button>
      </div>
      {error !== undefined && <ErrorNotice error={error} compact />}
      {filled && <p className="text-xs text-muted-foreground">{filled.length ? t("wizardAssist.filled", { n: filled.length, fields: filled.map((name) => t(`wizardAssist.fields.${name}`)).join(language.startsWith("en") ? ", " : "、") }) : t("wizardAssist.nothing")}</p>}
    </form>
  );
}
