// The assistant in the code editor: one tap asks it to explain, fix, test,
// refactor or comment the open file (or the selected lines), or anything
// typed. The question opens in the docked assistant, in a new conversation
// that works in this project, so what it changes lands in these files. Below
// are its recent changes, each with a before-and-after comparison.
import { useState } from "react";
import { Bot, BookOpen, Bug, FlaskConical, GitCompare, MessageSquareText, Send, Wand2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { askAI } from "@/lib/ask-ai";
import { formatAgo } from "@/lib/formatters";
import type { IDEChange, IDEWorkspace } from "@/lib/ide";
import type { EditorCursor } from "@/components/ai-workspace/code-editor";
import { cn } from "@/lib/utils";

type Action = "promptExplain" | "promptFix" | "promptTests" | "promptRefactor" | "promptComment";

const ACTIONS: Array<{ key: Action; label: string; icon: typeof Bot }> = [
  { key: "promptExplain", label: "ide.aiExplain", icon: BookOpen },
  { key: "promptFix", label: "ide.aiFix", icon: Bug },
  { key: "promptTests", label: "ide.aiTests", icon: FlaskConical },
  { key: "promptRefactor", label: "ide.aiRefactor", icon: Wand2 },
  { key: "promptComment", label: "ide.aiComment", icon: MessageSquareText },
];

const KIND: Record<string, string> = { create: "ide.kindCreate", edit: "ide.kindEdit", delete: "ide.kindDelete", move: "ide.kindMove" };
const KIND_TONE: Record<string, string> = { create: "text-success", edit: "text-warning", delete: "text-destructive", move: "text-primary" };

export function IDEAIPanel({ workspace, path, cursor, changes, onOpen, onDiff }: { workspace: IDEWorkspace; path: string; cursor: EditorCursor | null; changes: IDEChange[]; onOpen: (path: string) => void; onDiff: (change: IDEChange) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [text, setText] = useState("");
  const selected = Boolean(path && cursor && cursor.selected > 0);
  const scope = !path ? "" : selected && cursor ? t("ide.aiSelection", { path, from: cursor.fromLine, to: cursor.toLine }) : t("ide.aiWholeFile", { path });
  const target = !path ? "" : selected && cursor ? t("ide.promptLines", { path, from: cursor.fromLine, to: cursor.toLine }) : t("ide.promptFile", { path });

  function ask(prompt: string) {
    askAI({ prompt, hostId: workspace.deviceId ? undefined : workspace.hostId || undefined, workspace: { id: workspace.id, root: workspace.root } });
    toast(t("ide.aiOpened"));
  }

  return (
    <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-3 pb-4 text-xs" data-testid="ide-ai">
      <p className="text-muted-foreground">{t("ide.aiHint")}</p>
      <section className="space-y-1.5">
        <p className="truncate font-medium" title={scope}>{path ? t("ide.aiFor", { target: scope }) : t("ide.aiNoFile")}</p>
        <div className="grid grid-cols-2 gap-1.5">
          {ACTIONS.map(({ key, label, icon: Icon }) => (
            <Button key={key} size="sm" variant="outline" className="h-8 justify-start text-xs" disabled={!path} onClick={() => ask(t(`ide.${key}`, { target }))}><Icon className="h-3.5 w-3.5" />{t(label)}</Button>
          ))}
        </div>
      </section>
      <form className="space-y-1.5" onSubmit={(event) => { event.preventDefault(); if (!text.trim()) return; ask(path ? `${text.trim()}\n\n${t("ide.promptCurrent", { path })}` : text.trim()); setText(""); }}>
        <Textarea value={text} onChange={(event) => setText(event.target.value)} rows={4} placeholder={t("ide.aiAskPlaceholder")} aria-label={t("ide.aiAskPlaceholder")} className="text-xs" onKeyDown={(event) => { if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) { event.preventDefault(); event.currentTarget.form?.requestSubmit(); } }} />
        <Button type="submit" size="sm" className="h-7" disabled={!text.trim()}><Send className="h-3.5 w-3.5" />{t("ide.aiSend")}</Button>
      </form>
      <section className="space-y-1 border-t pt-3">
        <h3 className="flex items-center gap-1.5 text-xs font-semibold"><Bot className="h-3.5 w-3.5 text-primary" />{t("ide.aiChanges")}</h3>
        {changes.length === 0 ? (
          <p className="text-muted-foreground">{t("ide.aiChangesNone")}</p>
        ) : (
          <ul data-testid="ide-ai-changes">
            {changes.slice(0, 30).map((change) => (
              <li key={change.id} className="group flex items-center gap-1.5 rounded px-1 py-0.5 hover:bg-muted/60">
                <span className={cn("w-8 shrink-0", KIND_TONE[change.kind] || "text-muted-foreground")}>{t(KIND[change.kind] || "ide.kindEdit")}</span>
                <PlainButton type="button" className="min-w-0 flex-1 truncate text-left font-mono md:min-h-0" title={change.toPath ? `${change.path} → ${change.toPath}` : change.path} disabled={change.kind === "delete"} onClick={() => onOpen(change.toPath || change.path)}>{change.toPath || change.path}</PlainButton>
                {(change.added > 0 || change.removed > 0) && <span className="shrink-0 tabular-nums"><span className="text-success">+{change.added}</span> <span className="text-destructive">-{change.removed}</span></span>}
                <span className="shrink-0 text-micro text-muted-foreground">{formatAgo(change.createdAt)}</span>
                {change.kind !== "move" && (
                  <PlainButton type="button" className="shrink-0 rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.aiDiff")} title={t("ide.aiDiff")} onClick={() => onDiff(change)}><GitCompare className="h-3.5 w-3.5" /></PlainButton>
                )}
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
