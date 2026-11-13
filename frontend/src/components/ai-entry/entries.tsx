// The assistant's entry points in shared components (plan I4), loaded on
// demand: the drawer's AI tab, "Ask AI" on an error, "Let AI handle these"
// in a table's batch bar and "AI fill" next to a form field. Each checks the
// host's AI access for this user first (plan I12) and shows the reason when
// it is unavailable.
import "@/i18n/pages/ai-entry";
import { useState, type FormEvent } from "react";
import { ClipboardCheck, Lightbulb, Loader2, Send, Sparkles, Stethoscope } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { ErrorNotice } from "@/components/error-notice";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
import { useI18n } from "@/i18n";
import { aiEntryBlock, useHostAIAccess, type AIEntryNeed } from "@/lib/ai-access";
import { askAI, clip } from "@/lib/ask-ai";
import { pageContext } from "@/lib/page-context";
import { cn } from "@/lib/utils";

export type AIFillKind = "cron" | "nginx" | "sql" | "firewall" | "compose" | "alert";

function useEntry(need: AIEntryNeed, hostId?: string) {
  const { t } = useI18n();
  const block = aiEntryBlock(useHostAIAccess(hostId), need);
  return { blocked: Boolean(block), reason: block ? t(block) : undefined };
}

function ask(prompt: string, hostId?: string) {
  askAI({ prompt, hostId: hostId || pageContext().hostId });
}

/** The drawer's AI tab: explain, diagnose, suggest, or a question of your own. */
export function DrawerAIPanel({ name, compact = false }: { name?: string; compact?: boolean }) {
  const { t } = useI18n();
  const entry = useEntry("read");
  const [question, setQuestion] = useState("");
  const subject = name?.trim() || t("aiEntry.drawer.thisObject");
  const quick = [
    { key: "explain", icon: ClipboardCheck, prompt: "aiEntry.drawer.explainPrompt" },
    { key: "diagnose", icon: Stethoscope, prompt: "aiEntry.drawer.diagnosePrompt" },
    { key: "suggest", icon: Lightbulb, prompt: "aiEntry.drawer.suggestPrompt" },
  ] as const;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!question.trim() || entry.blocked) return;
    ask(t("aiEntry.drawer.askPrompt", { name: subject, question: question.trim() }));
    setQuestion("");
  };
  if (entry.blocked) return <p className={cn("rounded-lg border border-dashed p-3 text-sm text-muted-foreground", compact && "mt-4")}>{entry.reason}</p>;
  if (compact) {
    return (
      <div className="mt-4 flex flex-wrap items-center gap-2 border-t pt-3">
        <Sparkles className="h-4 w-4 text-primary" />
        {quick.map((item) => <Button key={item.key} size="sm" variant="ghost" onClick={() => ask(t(item.prompt, { name: subject }))}><item.icon className="h-4 w-4" />{t(`aiEntry.drawer.${item.key}`)}</Button>)}
      </div>
    );
  }
  return (
    <div className="space-y-3">
      <p className="text-sm text-muted-foreground">{t("aiEntry.drawer.intro")}</p>
      <div className="grid gap-2 sm:grid-cols-3">
        {quick.map((item) => (
          <PlainButton key={item.key} type="button" onClick={() => ask(t(item.prompt, { name: subject }))} className="rounded-lg border p-3 text-left hover:border-primary/50 hover:bg-accent">
            <span className="flex items-center gap-2 text-sm font-medium"><item.icon className="h-4 w-4 text-primary" />{t(`aiEntry.drawer.${item.key}`)}</span>
            <span className="mt-1 block text-xs text-muted-foreground">{t(`aiEntry.drawer.${item.key}Hint`)}</span>
          </PlainButton>
        ))}
      </div>
      <form onSubmit={submit} className="flex gap-2">
        <Input value={question} onChange={(event) => setQuestion(event.target.value)} placeholder={t("aiEntry.drawer.placeholder")} maxLength={1000} />
        <Button type="submit" disabled={!question.trim()}><Send className="h-4 w-4" />{t("aiEntry.drawer.send")}</Button>
      </form>
    </div>
  );
}

/** "Ask AI" on a failed action: the error's text goes along as data. */
export function ErrorAskAI({ summary }: { summary: string }) {
  const { t } = useI18n();
  const entry = useEntry("read");
  return (
    <Button size="sm" variant="ghost" disabled={entry.blocked} title={entry.reason} onClick={() => ask(t("aiEntry.error.prompt") + "\n```\n" + clip(summary, 3000) + "\n```")}>
      <Sparkles className="h-4 w-4" />{t("aiEntry.error.ask")}
    </Button>
  );
}

/** "Let AI handle these" in a table's batch bar. */
export function BatchAIButton({ rows, table }: { rows: string[]; table: string }) {
  const { t } = useI18n();
  const entry = useEntry("read");
  const [open, setOpen] = useState(false);
  const [task, setTask] = useState("");
  const send = () => {
    if (!task.trim()) return;
    const list = rows.slice(0, 50).map((row, index) => `${index + 1}. ${row}`).join("\n");
    ask(t("aiEntry.batch.prompt", { count: rows.length, table, task: task.trim() }) + "\n```\n" + clip(list, 6000) + "\n```");
    setOpen(false);
    setTask("");
  };
  return (
    <>
      <Button type="button" size="sm" variant="outline" disabled={entry.blocked} title={entry.reason} onClick={() => setOpen(true)}><Sparkles className="h-4 w-4" />{t("aiEntry.batch.open")}</Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>{t("aiEntry.batch.title", { count: rows.length })}</DialogTitle>
            <DialogDescription>{t("aiEntry.batch.intro")}</DialogDescription>
          </DialogHeader>
          <Textarea value={task} onChange={(event) => setTask(event.target.value)} placeholder={t("aiEntry.batch.placeholder")} rows={3} maxLength={1000} autoFocus />
          <DialogFooter><Button onClick={send} disabled={!task.trim()}><Send className="h-4 w-4" />{t("aiEntry.batch.send")}</Button></DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

type Draft = { value: string; note: string };

/** "AI fill" next to a form field: describe, preview, then fill in. */
export function AIFillButton({ kind, value, onFill, hostId, field, hint, accept }: { kind: AIFillKind; value?: string; onFill: (value: string) => void; hostId?: string; field?: string; /** Facts the model needs, such as the database engine. */ hint?: string; /** Whether a draft fits the form; one that does not cannot be filled in. */ accept?: (value: string) => boolean }) {
  const { t, language } = useI18n();
  const entry = useEntry("read", hostId);
  const [open, setOpen] = useState(false);
  const [description, setDescription] = useState("");
  const [busy, setBusy] = useState(false);
  const [draft, setDraft] = useState<Draft>();
  const [error, setError] = useState<unknown>();
  const generate = async () => {
    if (!description.trim() || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const result = await v8Api.call<Draft>("POST", "/api/v8/ai/draft", { kind, description: hint ? `${hint}\n${description.trim()}` : description.trim(), current: value || "", hostId: hostId || pageContext().hostId || "", language });
      setDraft({ value: String(result.value || ""), note: String(result.note || "") });
    } catch (reason) {
      setError(reason);
    } finally {
      setBusy(false);
    }
  };
  const fits = !draft || !accept || accept(draft.value);
  const apply = () => {
    if (!draft || !fits) return;
    onFill(draft.value);
    setOpen(false);
    setDraft(undefined);
  };
  return (
    <>
      <Button type="button" size="sm" variant="ghost" className="h-7 px-2 text-xs" disabled={entry.blocked} title={entry.reason} onClick={() => setOpen(true)}>
        <Sparkles className="h-3.5 w-3.5" />{t("aiEntry.fill.open")}
      </Button>
      <Dialog open={open} onOpenChange={(next) => { setOpen(next); if (!next) { setDraft(undefined); setError(undefined); } }}>
        <DialogContent className="max-h-[92vh] max-w-2xl overflow-y-auto">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2"><Sparkles className="h-4 w-4 text-primary" />{t("aiEntry.fill.title", { field: field || t(`aiEntry.fill.kinds.${kind}`) })}</DialogTitle>
          </DialogHeader>
          <div className="space-y-3">
            <label className="block space-y-1.5 text-sm">
              <span className="font-medium">{t("aiEntry.fill.describe")}</span>
              <Textarea value={description} onChange={(event) => setDescription(event.target.value)} placeholder={t(`aiEntry.fill.placeholders.${kind}`)} rows={2} maxLength={2000} autoFocus />
            </label>
            {error !== undefined && <ErrorNotice error={error} compact />}
            {draft && (
              <div className="space-y-1.5">
                <p className="text-sm font-medium">{t("aiEntry.fill.preview")}</p>
                <pre className="max-h-72 overflow-auto whitespace-pre-wrap break-all rounded-lg border bg-muted/50 p-3 font-mono text-xs">{draft.value}</pre>
                {draft.note && <p className="text-xs text-muted-foreground">{t("aiEntry.fill.note")}: {draft.note}</p>}
                {!fits && <p className="text-xs text-destructive">{t("aiEntry.fill.unfit")}</p>}
                {value?.trim() && <p className="text-xs text-muted-foreground">{t("aiEntry.fill.replaces")}</p>}
              </div>
            )}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => void generate()} disabled={!description.trim() || busy}>
              {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Sparkles className="h-4 w-4" />}{draft ? t("aiEntry.fill.regenerate") : t("aiEntry.fill.generate")}
            </Button>
            <Button onClick={apply} disabled={!draft || busy || !fits}>{t("aiEntry.fill.apply")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
