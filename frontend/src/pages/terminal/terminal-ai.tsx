// The terminal's AI sidebar (plan I8): explain the recent output, suggest the
// next command (inserted at the prompt, never run) and notice errors. The
// output is read in the browser; it is sent to the model only when the user
// presses a button.
import "@/i18n/pages/terminal-ai";
import { Suspense, lazy, useEffect, useState, type FormEvent } from "react";
import { AlertTriangle, ClipboardCopy, CornerDownLeft, Loader2, MessageSquare, Sparkles, Terminal } from "lucide-react";
import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useI18n } from "@/i18n";
import { aiEntryBlock, useHostAIAccess } from "@/lib/ai-access";
import { askAI, clip } from "@/lib/ask-ai";
import { askPrompts } from "@/lib/ask-prompts";
import { copyText } from "@/lib/clipboard";
import { lastErrorLine } from "@/lib/terminal-errors";

const AIMessageContent = lazy(() => import("@/components/ai-message").then((module) => ({ default: module.AIMessageContent })));

type Answer = { kind: "explain" | "command"; value: string; note: string };

export function TerminalAISidebar({ hostId, connected, snapshot, onInsert }: { hostId?: string; connected: boolean; snapshot: () => string; onInsert: (command: string) => void }) {
  const { t, language } = useI18n();
  const block = aiEntryBlock(useHostAIAccess(hostId), "read");
  const [goal, setGoal] = useState("");
  const [busy, setBusy] = useState<Answer["kind"]>();
  const [answer, setAnswer] = useState<Answer>();
  const [error, setError] = useState<unknown>();
  const [errorLine, setErrorLine] = useState<string>();
  const [copied, setCopied] = useState(false);

  // Watch the output locally for errors; nothing leaves the browser here.
  useEffect(() => {
    const check = () => setErrorLine(lastErrorLine(snapshot()));
    check();
    const timer = window.setInterval(check, 2000);
    return () => window.clearInterval(timer);
  }, [snapshot]);

  const output = () => clip(snapshot(), 8000);
  const run = async (kind: Answer["kind"], description: string) => {
    const text = output();
    if (!text.trim()) {
      setError(new Error(t("terminalAI.empty")));
      return;
    }
    setBusy(kind);
    setError(undefined);
    setCopied(false);
    try {
      const result = await v8Api.call<{ value?: string; note?: string }>("POST", "/api/v8/ai/draft", { kind, description, current: text, hostId: hostId || "", language });
      setAnswer({ kind, value: String(result.value || ""), note: String(result.note || "") });
    } catch (reason) {
      setError(reason);
    } finally {
      setBusy(undefined);
    }
  };
  const suggest = (event: FormEvent) => {
    event.preventDefault();
    void run("command", goal.trim() || t("terminalAI.suggestAsk"));
  };
  const toChat = () => {
    const text = snapshot();
    if (text.trim()) askAI({ prompt: askPrompts.terminal(text), hostId });
  };

  return (
    <aside className="flex w-72 shrink-0 flex-col border-l bg-muted/20" aria-label={t("terminalAI.title")}>
      <p className="flex items-center gap-1.5 border-b px-3 py-2 text-xs font-medium"><Sparkles className="h-3.5 w-3.5 text-primary" />{t("terminalAI.title")}</p>
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto p-3 text-sm">
        {block ? <p className="rounded-lg border border-dashed p-3 text-xs text-muted-foreground">{t(block)}</p> : (
          <>
            <p className="text-xs text-muted-foreground">{t("terminalAI.privacy")}</p>
            {errorLine && (
              <div className="space-y-1.5 rounded-lg border border-warning/40 bg-warning/10 p-2 text-xs">
                <p className="flex items-center gap-1.5 font-medium"><AlertTriangle className="h-3.5 w-3.5 text-warning" />{t("terminalAI.errorSeen")}</p>
                <p className="break-all font-mono text-micro text-muted-foreground">{errorLine}</p>
                <Button size="sm" variant="outline" className="h-7 w-full text-xs" disabled={Boolean(busy)} onClick={() => void run("explain", t("terminalAI.explainAsk"))}>{t("terminalAI.errorAsk")}</Button>
              </div>
            )}
            <Button size="sm" variant="outline" className="w-full justify-start" disabled={Boolean(busy)} onClick={() => void run("explain", t("terminalAI.explainAsk"))}>
              {busy === "explain" ? <Loader2 className="h-4 w-4 animate-spin" /> : <MessageSquare className="h-4 w-4" />}{t("terminalAI.explain")}
            </Button>
            <form onSubmit={suggest} className="space-y-1.5">
              <Input value={goal} onChange={(event) => setGoal(event.target.value)} placeholder={t("terminalAI.suggestPlaceholder")} maxLength={500} className="h-8 text-xs" />
              <Button type="submit" size="sm" variant="outline" className="w-full justify-start" disabled={Boolean(busy)}>
                {busy === "command" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Terminal className="h-4 w-4" />}{t("terminalAI.suggest")}
              </Button>
            </form>
            {error !== undefined && <ErrorNotice error={error} compact />}
            {answer?.kind === "command" && (
              <div className="space-y-1.5 rounded-lg border bg-card p-2">
                <pre className="whitespace-pre-wrap break-all rounded bg-muted/60 p-2 font-mono text-xs">{answer.value}</pre>
                {answer.note && <p className="text-xs text-muted-foreground">{answer.note}</p>}
                <div className="flex gap-1.5">
                  <Button size="sm" className="h-7 flex-1 text-xs" disabled={!connected} title={connected ? t("terminalAI.insertHint") : t("terminalAI.notConnected")} onClick={() => onInsert(answer.value)}><CornerDownLeft className="h-3.5 w-3.5" />{t("terminalAI.insert")}</Button>
                  <Button size="sm" variant="ghost" className="h-7 text-xs" onClick={() => void copyText(answer.value).then(() => setCopied(true), () => undefined)}><ClipboardCopy className="h-3.5 w-3.5" />{copied ? t("terminalAI.copied") : t("terminalAI.copy")}</Button>
                </div>
                <p className="text-micro text-muted-foreground">{t("terminalAI.insertHint")}</p>
              </div>
            )}
            {answer?.kind === "explain" && (
              <div className="rounded-lg border bg-card p-2 text-xs">
                <Suspense fallback={<Loader2 className="h-4 w-4 animate-spin" />}><AIMessageContent content={answer.value} bare /></Suspense>
              </div>
            )}
            <Button size="sm" variant="ghost" className="w-full justify-start text-xs" onClick={toChat}><Sparkles className="h-3.5 w-3.5" />{t("terminalAI.chat")}</Button>
          </>
        )}
      </div>
    </aside>
  );
}
