import { EmptyState } from "@/components/ui/states";
import { useState } from "react";
import { BookMarked, Loader2, Pencil, Plus, Trash2, Users } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
import "@/i18n/pages/ai-prompts";

/* Saved prompts for the assistant: the user's own and shared ones kept by
   administrators. Typing "/" in the composer lists them; {{names}} in a
   prompt are asked for before it lands in the composer. */

export type SavedPrompt = { id: string; title: string; body: string; shared: boolean; variables: string[]; updatedAt: string; updatedBy?: string; uses: number };

const API = "/api/v8/ai/prompts";

export function usePrompts(enabled = true) {
  return useV8Query((signal) => v8Api.call<{ prompts: SavedPrompt[] }>("GET", API, undefined, { signal }).then((response) => response.prompts ?? []), [enabled], { enabled, passSignal: true, dedupKey: "ai-prompts" });
}

/** The filter after a leading "/", or null when the composer is not asking for a prompt. */
export function slashQuery(input: string): string | null {
  const match = /^\/(\S{0,40})$/.exec(input);
  return match ? match[1] : null;
}

export function filterPrompts(prompts: SavedPrompt[], query: string) {
  const needle = query.trim().toLowerCase();
  return (needle ? prompts.filter((item) => item.title.toLowerCase().includes(needle) || item.body.toLowerCase().includes(needle)) : prompts).slice(0, 8);
}

/** The prompt with each {{name}} replaced; a name left empty stays as it was. */
export function fillPrompt(body: string, values: Record<string, string>) {
  return body.replace(/\{\{\s*([^{}\n]{1,40}?)\s*\}\}/g, (whole, name: string) => {
    const value = values[name.trim()];
    return value && value.trim() ? value.trim() : whole;
  });
}

/** Counted so the most used come first; losing a count is harmless. */
export function markUsed(prompt: SavedPrompt) {
  void v8Api.call("POST", `${API}/${encodeURIComponent(prompt.id)}/used`, {}).catch(() => undefined);
}

/** below: the composer sits at the top of an empty chat, with no room above it. */
export function PromptMenu({ prompts, active, onPick, onManage, below }: { prompts: SavedPrompt[]; active: number; onPick: (prompt: SavedPrompt) => void; onManage: () => void; below?: boolean }) {
  const { t } = useI18n();
  return (
    <div role="listbox" aria-label={t("aiPrompts.prompts")} className={cn("absolute left-0 right-0 z-20 max-h-72 overflow-y-auto rounded-xl border bg-card text-card-foreground shadow-elev2", below ? "top-full mt-2" : "bottom-full mb-2")}>
      {prompts.length === 0 && <p className="px-3 py-2.5 text-xs text-muted-foreground">{t("aiPrompts.noMatchingPrompt")}</p>}
      {prompts.map((prompt, index) => (
        <PlainButton key={prompt.id} type="button" role="option" aria-selected={index === active} onMouseDown={(event) => event.preventDefault()} onClick={() => onPick(prompt)} className={cn("flex w-full items-start gap-2 px-3 py-2 text-left text-sm", index === active ? "bg-primary/10" : "hover:bg-muted")}>
          <span className="min-w-0 flex-1">
            <span className="flex items-center gap-1.5 font-medium">{prompt.shared && <Users className="h-3 w-3 text-muted-foreground" aria-label={t("aiPrompts.shared")} />}{prompt.title}</span>
            <span className="block truncate text-xs text-muted-foreground">{prompt.body}</span>
          </span>
        </PlainButton>
      ))}
      <PlainButton type="button" onMouseDown={(event) => event.preventDefault()} onClick={onManage} className="flex w-full items-center gap-1.5 border-t px-3 py-2 text-xs text-muted-foreground hover:bg-muted hover:text-foreground"><BookMarked className="h-3.5 w-3.5" />{t("aiPrompts.managePrompts")}<span className="ml-auto">{t("aiPrompts.chooseEnterUseEsc")}</span></PlainButton>
    </div>
  );
}

export function PromptFillDialog({ prompt, onDone, onClose }: { prompt: SavedPrompt | null; onDone: (text: string) => void; onClose: () => void }) {
  const { t } = useI18n();
  const [values, setValues] = useState<Record<string, string>>({});
  if (!prompt) return null;
  const submit = () => { onDone(fillPrompt(prompt.body, values)); setValues({}); };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) { setValues({}); onClose(); } }}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{prompt.title}</DialogTitle>
          <DialogDescription>{t("aiPrompts.fillTheseInTo")}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => { event.preventDefault(); submit(); }}>
          {prompt.variables.map((name, index) => (
            <label key={name} className="block space-y-1 text-sm">
              <span className="text-muted-foreground">{name}</span>
              <Input autoFocus={index === 0} value={values[name] || ""} onChange={(event) => setValues((current) => ({ ...current, [name]: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3 text-sm" />
            </label>
          ))}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={() => { setValues({}); onClose(); }}>{t("aiPrompts.cancel")}</Button>
            <Button type="submit">{t("aiPrompts.use")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

type Draft = { id?: string; title: string; body: string; shared: boolean };

export function PromptLibraryDialog({ open, onOpenChange, isAdmin, initialBody, onUse }: { open: boolean; onOpenChange: (open: boolean) => void; isAdmin: boolean; initialBody?: string; onUse: (prompt: SavedPrompt) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const prompts = usePrompts(open);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [saving, setSaving] = useState(false);
  const save = async () => {
    if (!draft) return;
    setSaving(true);
    try {
      await v8Api.call("POST", API, { id: draft.id || undefined, title: draft.title, body: draft.body, shared: draft.shared });
      setDraft(null);
      prompts.reload();
    } catch (error) {
      toast(t("aiPrompts.couldNotSave"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  };
  const remove = async (prompt: SavedPrompt) => {
    if (!(await confirm(prompt.shared ? t("aiPrompts.thisPromptIsShared") : t("aiPrompts.thisCannotBeUndone"), { title: t("aiPrompts.deleteThePrompt", { name: prompt.title }), confirmLabel: t("aiPrompts.delete"), destructive: true }))) return;
    try {
      await v8Api.call("DELETE", `${API}/${encodeURIComponent(prompt.id)}`);
      prompts.reload();
    } catch (error) {
      toast(t("aiPrompts.couldNotDelete"), errorMessage(error, t));
    }
  };
  const list = prompts.data || [];
  return (
    <Dialog open={open} onOpenChange={(value) => { if (!value) setDraft(null); onOpenChange(value); }}>
      <DialogContent className="max-w-2xl">
        {confirmDialog}
        <DialogHeader>
          <DialogTitle>{t("aiPrompts.promptLibrary")}</DialogTitle>
          <DialogDescription>{t("aiPrompts.typeInTheComposer")}</DialogDescription>
        </DialogHeader>
        {draft ? (
          <form className="space-y-3" onSubmit={(event) => { event.preventDefault(); void save(); }}>
            <Input autoFocus value={draft.title} maxLength={80} onChange={(event) => setDraft({ ...draft, title: event.target.value })} placeholder={t("aiPrompts.title")} className="h-9 w-full rounded-md border bg-background px-3 text-sm" />
            <Textarea value={draft.body} maxLength={8000} rows={8} onChange={(event) => setDraft({ ...draft, body: event.target.value })} placeholder={t("aiPrompts.promptText")} className="w-full rounded-md border bg-background px-3 py-2 text-sm" />
            {isAdmin && !draft.id && <label className="flex items-center gap-2 text-sm"><Checkbox checked={draft.shared} onChange={(event) => setDraft({ ...draft, shared: event.target.checked })} />{t("aiPrompts.shareWithEveryUser")}</label>}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => setDraft(null)}>{t("aiPrompts.cancel")}</Button>
              <Button type="submit" disabled={saving || !draft.title.trim() || !draft.body.trim()}>{saving && <Loader2 className="h-4 w-4 animate-spin" />}{t("aiPrompts.save")}</Button>
            </div>
          </form>
        ) : (
          <div className="space-y-3">
            <div className="flex flex-wrap gap-2">
              <Button size="sm" onClick={() => setDraft({ title: "", body: "", shared: false })}><Plus className="h-4 w-4" />{t("aiPrompts.new")}</Button>
              {initialBody?.trim() && <Button size="sm" variant="outline" onClick={() => setDraft({ title: initialBody.trim().slice(0, 30), body: initialBody.trim(), shared: false })}>{t("aiPrompts.saveTheComposerText")}</Button>}
            </div>
            {prompts.error && <p role="alert" className="text-sm text-destructive">{errorMessage(prompts.error, t)}</p>}
            {prompts.data && !list.length && <EmptyState title={t("aiPrompts.noPromptsYet")} className="py-6" />}
            <div className="max-h-[50vh] divide-y overflow-y-auto rounded-lg border">
              {list.map((prompt) => {
                const editable = !prompt.shared || isAdmin;
                return (
                  <div key={prompt.id} className="flex items-start gap-2 px-3 py-2">
                    <PlainButton type="button" className="min-w-0 flex-1 text-left" onClick={() => onUse(prompt)}>
                      <span className="flex items-center gap-1.5 text-sm font-medium">{prompt.shared && <Users className="h-3 w-3 text-muted-foreground" />}{prompt.title}{prompt.uses > 0 && <span className="text-micro font-normal text-muted-foreground">{t("aiPrompts.used", { n: prompt.uses })}</span>}</span>
                      <span className="line-clamp-2 text-xs text-muted-foreground">{prompt.body}</span>
                    </PlainButton>
                    {editable && <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t("aiPrompts.edit")} onClick={() => setDraft({ id: prompt.id, title: prompt.title, body: prompt.body, shared: prompt.shared })}><Pencil className="h-3.5 w-3.5" /></Button>}
                    {editable && <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t("aiPrompts.delete")} onClick={() => void remove(prompt)}><Trash2 className="h-3.5 w-3.5" /></Button>}
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
