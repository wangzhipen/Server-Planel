// Ctrl+P: find a file by part of its name and open it; with nothing typed,
// the files opened lately. The same box takes ">" for a command (Ctrl+Shift+P),
// ":" for a line (Ctrl+G) and "@" for a symbol in the open file (Ctrl+Shift+O).
import { useEffect, useMemo, useRef, useState } from "react";
import { Braces, Clock, CornerDownLeft, File, Hash, Terminal } from "lucide-react";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";
import { quickOpen } from "@/lib/ide";
import { matchWords, parseQuickQuery } from "@/lib/ide-nav";
import { cn } from "@/lib/utils";

export type QuickCommand = { id: string; label: string; hint?: string; disabled?: boolean; run: () => void };
export type QuickSymbol = { name: string; kind: string; line: number; depth: number };

type Row = { key: string; icon: typeof File; title: string; detail?: string; hint?: string; disabled?: boolean; pick: () => void };

export function QuickOpen({ open, onOpenChange, initial = "", files, truncated, recent = [], commands = [], symbols = null, lineCount = null, onPick, onLine, onSymbol, onClosed }: {
  open: boolean;
  /** After the box closes, so focus can go back to the editor. */
  onClosed?: () => void;
  onOpenChange: (open: boolean) => void;
  /** What the box starts with: "", ">", ":" or "@". */
  initial?: string;
  files: string[] | null;
  truncated: boolean;
  recent?: string[];
  commands?: QuickCommand[];
  /** The open file's symbols, or null without a file. */
  symbols?: QuickSymbol[] | null;
  /** Lines in the open file, or null without a file. */
  lineCount?: number | null;
  onPick: (path: string) => void;
  onLine?: (line: number, column: number) => void;
  onSymbol?: (line: number) => void;
}) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);
  const listRef = useRef<HTMLUListElement | null>(null);
  useEffect(() => { if (open) { setQuery(initial); setIndex(0); } }, [open, initial]);
  useEffect(() => setIndex(0), [query]);
  const asked = parseQuickQuery(query);

  const close = () => onOpenChange(false);
  const rows = useMemo<Row[]>(() => {
    switch (asked.mode) {
      case "command":
        // Found by its label, its English name ("goLine" → "go line") or its keys.
        return commands.filter((command) => matchWords(`${command.label} ${command.id.replace(/([A-Z])/g, " $1")} ${command.hint || ""}`, asked.text)).map((command) => ({ key: command.id, icon: Terminal, title: command.label, hint: command.hint, disabled: command.disabled, pick: command.run }));
      case "symbol":
        return (symbols || []).filter((symbol) => matchWords(symbol.name, asked.text)).slice(0, 200).map((symbol) => ({ key: `${symbol.line}:${symbol.name}`, icon: Braces, title: symbol.name, detail: `${symbol.kind} · ${symbol.line}`, pick: () => onSymbol?.(symbol.line) }));
      case "line": {
        if (lineCount === null || asked.line === null) return [];
        const line = asked.line;
        const column = asked.column || 1;
        if (line < 1 || line > lineCount) return [{ key: "out", icon: Hash, title: t("ideMore.lineOut", { n: lineCount }), disabled: true, pick: () => undefined }];
        return [{ key: "line", icon: Hash, title: t("ideMore.lineGo", { line }), detail: asked.column ? `:${column}` : undefined, pick: () => onLine?.(line, column) }];
      }
      default: {
        const known = new Set(files || []);
        if (!asked.text.trim()) {
          // Nothing typed yet: the files opened lately (that still exist).
          return recent.filter((path) => files === null || known.has(path)).slice(0, 20).map((path) => fileRow(path, Clock, () => onPick(path)));
        }
        return quickOpen(files || [], asked.text).map((path) => fileRow(path, File, () => onPick(path)));
      }
    }
  }, [asked.mode, query, commands, symbols, lineCount, files, recent, t, onPick, onLine, onSymbol]); // eslint-disable-line react-hooks/exhaustive-deps

  const pick = (row: Row | undefined) => {
    if (!row || row.disabled) return;
    close();
    // After the dialog has closed, so focus can go back to the editor.
    window.setTimeout(row.pick, 0);
  };
  useEffect(() => {
    listRef.current?.querySelector(`[data-row="${index}"]`)?.scrollIntoView({ block: "nearest" });
  }, [index]);

  const title = asked.mode === "command" ? t("ideMore.commandsTitle") : asked.mode === "symbol" ? t("ideMore.symbolsTitle") : asked.mode === "line" ? t("ideMore.modeLine") : t("ide.quickOpen");
  const empty = asked.mode === "command" ? t("ideMore.noCommands")
    : asked.mode === "symbol" ? (symbols === null ? t("ideMore.noEditor") : t("ideMore.noSymbols"))
    : asked.mode === "line" ? (lineCount === null ? t("ideMore.noEditor") : t("ideMore.linePrompt"))
    : files === null ? t("ide.loading") : asked.text.trim() ? t("ide.quickOpenNone") : t("ide.quickOpenPlaceholder");
  const modes = [["", t("ideMore.modeFile")], [">", t("ideMore.modeCommand")], [":", t("ideMore.modeLine")], ["@", t("ideMore.modeSymbol")]] as const;
  const prefix = asked.mode === "command" ? ">" : asked.mode === "line" ? ":" : asked.mode === "symbol" ? "@" : "";
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="max-w-xl gap-2 p-3 sm:p-3"
        aria-describedby={undefined}
        data-testid="ide-quick-open"
        // The editor it was opened from may be gone or not focusable as the
        // dialog remembers it; focus left on the page loses the editor keys.
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          onClosed?.();
        }}
      >
        <DialogHeader><DialogTitle className="text-sm">{title}</DialogTitle></DialogHeader>
        <Input
          autoFocus
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          placeholder={t("ideMore.quickPlaceholder")}
          aria-label={t("ideMore.quickPlaceholder")}
          spellCheck={false}
          className="font-mono"
          onKeyDown={(event) => {
            if (event.key === "ArrowDown") { event.preventDefault(); setIndex((value) => Math.min(value + 1, rows.length - 1)); }
            else if (event.key === "ArrowUp") { event.preventDefault(); setIndex((value) => Math.max(value - 1, 0)); }
            else if (event.key === "Enter") { event.preventDefault(); pick(rows[index]); }
          }}
          data-testid="ide-quick-input"
        />
        <div className="flex gap-1 text-micro" role="group" aria-label={title}>
          {modes.map(([key, label]) => (
            <PlainButton key={key || "file"} type="button" aria-pressed={prefix === key} className={cn("rounded px-1.5 py-0.5 md:min-h-0", prefix === key ? "bg-muted font-medium text-foreground" : "text-muted-foreground hover:bg-muted/60")} onClick={() => setQuery(key + query.replace(/^[>:@]/, ""))}>
              {key && <span className="mr-0.5 font-mono">{key}</span>}{label}
            </PlainButton>
          ))}
        </div>
        {asked.mode === "file" && !asked.text.trim() && rows.length > 0 && <p className="px-2 text-micro font-medium text-muted-foreground">{t("ideMore.recent")}</p>}
        <ul ref={listRef} className="max-h-[50vh] overflow-y-auto text-xs" data-testid="ide-quick-list">
          {rows.length === 0 ? (
            <li className="px-2 py-1 text-muted-foreground">{empty}</li>
          ) : rows.map((row, at) => (
            <li key={row.key} data-row={at}>
              <PlainButton type="button" disabled={row.disabled} className={cn("flex w-full items-center gap-2 rounded px-2 py-1 text-left md:min-h-0", at === index ? "bg-muted" : "hover:bg-muted/60", row.disabled && "opacity-60")} onMouseEnter={() => setIndex(at)} onClick={() => pick(row)}>
                <row.icon className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                <span className="shrink-0 font-medium">{row.title}</span>
                {row.detail && <span className="min-w-0 truncate font-mono text-muted-foreground">{row.detail}</span>}
                {row.hint && <kbd className="ml-auto shrink-0 rounded border px-1 font-mono text-micro text-muted-foreground">{row.hint}</kbd>}
                {at === index && !row.hint && <CornerDownLeft className="ml-auto h-3 w-3 shrink-0 text-muted-foreground" aria-hidden />}
              </PlainButton>
            </li>
          ))}
        </ul>
        {truncated && asked.mode === "file" && <p className="text-micro text-muted-foreground">{t("ide.quickOpenMore")}</p>}
      </DialogContent>
    </Dialog>
  );
}

function fileRow(path: string, icon: typeof File, pick: () => void): Row {
  const slash = path.lastIndexOf("/");
  return { key: path, icon, title: path.slice(slash + 1), detail: slash > 0 ? path.slice(0, slash) : "", pick };
}
