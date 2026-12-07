// The open file's outline from the language server: its classes,
// functions, fields and so on, nested; a tap moves the cursor there.
import { useEffect, useMemo, useState } from "react";
import { Loader2 } from "lucide-react";
import { PlainButton } from "@/components/ui/plain-button";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import type { LSPStatus, LSPSymbol } from "@/lib/ai-lsp";
import { languageOf } from "@/lib/ai-workspace";
import { simpleOutline } from "@/lib/ide";

const SYMBOL_KIND = { function: "ide.symbolFunction", class: "ide.symbolClass", method: "ide.symbolMethod", type: "ide.symbolType", heading: "ide.symbolHeading" } as const;

/** Without a language service the outline comes from the code's shape
 * (text), so it is there at once; the service's own replaces it. */
export function IDEOutline({ path, running, version, load, onJump, text = "", line = 0 }: { path: string; running: boolean; version: number; load: () => Promise<LSPStatus | null>; onJump: (line: number) => void; text?: string; line?: number }) {
  const { t } = useI18n();
  const [symbols, setSymbols] = useState<LSPSymbol[] | null>(null);
  const [failed, setFailed] = useState("");
  useEffect(() => {
    if (!path || !running) return;
    let cancelled = false;
    setSymbols(null);
    setFailed("");
    load()
      .then((status) => { if (!cancelled) setSymbols(status?.symbols || []); })
      .catch((error) => { if (!cancelled) { setSymbols([]); setFailed(errorMessage(error, t)); } });
    return () => { cancelled = true; };
    // load changes with the file; version is a save.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [path, running, version]);

  const simple = useMemo(() => (running || !path ? [] : simpleOutline(text, languageOf(path)).map((item) => ({ name: item.name, kind: t(SYMBOL_KIND[item.kind]), line: item.line, depth: item.depth, detail: "" }) as LSPSymbol)), [running, path, text, t]);
  const note = (message: string) => <p className="px-3 text-xs text-muted-foreground">{message}</p>;
  if (!path) return note(t("ide.outlineNoFile"));
  if (!running) {
    if (simple.length === 0) return note(t("ide.outlineNeedsLsp"));
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        <SymbolList symbols={simple} line={line} onJump={onJump} />
        <p className="shrink-0 border-t px-3 py-1.5 text-micro text-muted-foreground">{t("ide.outlineSimple")}</p>
      </div>
    );
  }
  if (failed) return <p className="px-3 text-xs text-destructive">{failed}</p>;
  if (symbols === null) return <p className="flex items-center gap-2 px-3 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{t("ide.loading")}</p>;
  if (symbols.length === 0) return note(t("ide.outlineNone"));
  return <SymbolList symbols={symbols} line={line} onJump={onJump} />;
}

/** The symbols; the one the cursor is in is marked. */
function SymbolList({ symbols, line, onJump }: { symbols: LSPSymbol[]; line: number; onJump: (line: number) => void }) {
  const here = symbols.reduce((best, symbol, index) => (symbol.line <= line && (best < 0 || symbol.line >= symbols[best].line) ? index : best), -1);
  return (
    <ul className="min-h-0 flex-1 overflow-y-auto px-1 pb-3 text-xs" data-testid="ide-outline">
      {symbols.map((symbol, index) => (
        <li key={`${symbol.line}:${symbol.name}:${index}`}>
          <PlainButton type="button" aria-current={index === here ? "true" : undefined} className={`flex w-full items-center gap-1.5 rounded px-2 py-0.5 text-left hover:bg-muted md:min-h-0${index === here ? " bg-muted font-medium" : ""}`} style={{ paddingLeft: `${0.5 + (symbol.depth || 0) * 0.75}rem` }} title={symbol.detail || symbol.name} onClick={() => onJump(symbol.line)}>
            <span className="w-14 shrink-0 truncate text-micro text-muted-foreground">{symbol.kind}</span>
            <span className="min-w-0 flex-1 truncate font-mono">{symbol.name}</span>
            <span className="shrink-0 tabular-nums text-micro text-muted-foreground">{symbol.line}</span>
          </PlainButton>
        </li>
      ))}
    </ul>
  );
}
