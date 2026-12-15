// The editor's language features (DA8): problems underlined from the
// workspace's language server, types on hover, and Ctrl+click or F12 to a
// definition. They use the file as saved, so an unsaved file keeps the last
// problems and asks nothing. Completion works on the document as typed. In
// the code editor also Shift+F12 (references), F2 (rename) and
// Shift+Alt+F (format).
import { EditorView, hoverTooltip, keymap, type Tooltip } from "@codemirror/view";
import { EditorState, type Extension } from "@codemirror/state";
import { type Completion, type CompletionContext, type CompletionResult } from "@codemirror/autocomplete";
import { forceLinting, lintGutter, linter, type Diagnostic } from "@codemirror/lint";
import { lspWhere, problemRange, type LSPExtra, type LSPOp, type LSPPlace, type LSPStatus } from "@/lib/ai-lsp";

export type EditorLSP = {
  query: (op: LSPOp, line?: number, column?: number, extra?: LSPExtra) => Promise<LSPStatus | null>;
  /** The document is as saved. */
  clean: () => boolean;
  onDefinition: (place: LSPPlace | null) => void;
  /** Shift+F12, F2 and Shift+Alt+F, where the editor offers them. */
  onReferences?: (line: number, column: number) => void;
  onRename?: (line: number, column: number, word: string) => void;
  onFormat?: () => void;
};

const COMPLETION_TYPES: Record<string, string> = {
  method: "method", function: "function", constructor: "function", field: "property", property: "property", variable: "variable",
  class: "class", struct: "class", interface: "interface", module: "namespace", enum: "enum", enumMember: "enum", constant: "constant",
  keyword: "keyword", typeParameter: "type", snippet: "text", text: "text", value: "variable", unit: "variable", file: "text", folder: "text",
};

const IDENT = /[\p{L}\p{N}_$]*/u;

/** The word at pos: its start, end and text. */
function wordAt(doc: { lineAt(pos: number): { from: number; text: string } }, pos: number): { from: number; to: number; text: string } {
  const line = doc.lineAt(pos);
  const at = pos - line.from;
  let start = at;
  let end = at;
  const word = /[\p{L}\p{N}_$]/u;
  while (start > 0 && word.test(line.text[start - 1])) start--;
  while (end < line.text.length && word.test(line.text[end])) end++;
  return { from: line.from + start, to: line.from + end, text: line.text.slice(start, end) };
}

/** Completion from the language server, on the document as typed: after a
 * letter or a dot while typing, or Ctrl+Space. */
function completionSource(lsp: { current: EditorLSP | null }) {
  return async (context: CompletionContext): Promise<CompletionResult | null> => {
    const current = lsp.current;
    if (!current) return null;
    const word = context.matchBefore(IDENT);
    const from = word ? word.from : context.pos;
    const before = context.state.sliceDoc(Math.max(0, from - 1), from);
    if (!context.explicit && from === context.pos && before !== ".") return null;
    const { line, column } = lspWhere(context.state.doc, context.pos);
    const answer = await current.query("completion", line, column, { text: context.state.doc.toString() }).catch(() => null);
    if (context.aborted || !answer?.items?.length) return null;
    const options: Completion[] = answer.items.map((item, index) => ({
      label: item.label,
      detail: item.detail,
      type: COMPLETION_TYPES[item.kind || ""] || "text",
      apply: item.insert,
      boost: -Math.floor(index / 10),
    }));
    return { from, options, validFor: answer.incomplete ? undefined : /^[\p{L}\p{N}_$]*$/u };
  };
}

const color = (name: string, alpha?: number) => (alpha === undefined ? `hsl(var(--${name}))` : `hsl(var(--${name}) / ${alpha})`);

const lspTheme = EditorView.theme({
  ".cm-tooltip": { backgroundColor: color("card"), color: color("card-foreground"), border: `1px solid ${color("border")}`, borderRadius: "6px", boxShadow: "0 4px 16px rgb(0 0 0 / 0.12)" },
  ".cm-tooltip-hover": { maxWidth: "min(640px, 90vw)" },
  ".cm-lsp-hover": { margin: "0", padding: "6px 10px", maxHeight: "320px", overflow: "auto", whiteSpace: "pre-wrap", fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace", fontSize: "12px", lineHeight: "1.5" },
  ".cm-diagnostic": { padding: "4px 10px", fontSize: "12px" },
  ".cm-diagnostic-error": { borderLeft: `3px solid ${color("destructive")}` },
  ".cm-diagnostic-warning": { borderLeft: `3px solid ${color("warning")}` },
  ".cm-diagnostic-info, .cm-diagnostic-hint": { borderLeft: `3px solid ${color("primary")}` },
  ".cm-lintRange-error": { backgroundImage: "none", textDecoration: `underline wavy ${color("destructive")}`, textUnderlineOffset: "3px" },
  ".cm-lintRange-warning": { backgroundImage: "none", textDecoration: `underline wavy ${color("warning")}`, textUnderlineOffset: "3px" },
  ".cm-lintRange-info, .cm-lintRange-hint": { backgroundImage: "none", textDecoration: `underline dotted ${color("primary")}`, textUnderlineOffset: "3px" },
  ".cm-gutter-lint": { width: "1.1em" },
});

/** The extensions for one editor; lsp is read through the ref, so the
 * handlers can change without rebuilding the editor. */
export function lspExtensions(lsp: { current: EditorLSP | null }): Extension[] {
  let last: Diagnostic[] = [];
  // Made once: completion tells sources apart by identity.
  const lspSource = completionSource(lsp);
  const source = async (view: EditorView): Promise<Diagnostic[]> => {
    const current = lsp.current;
    if (!current) return [];
    const length = view.state.doc.length;
    // Unsaved: keep the last problems (inside the document).
    if (!current.clean()) return last.filter((item) => item.to <= length);
    const answer = await current.query("diagnostics").catch(() => null);
    if (!answer || !answer.running) return [];
    last = (answer.problems || []).map((problem) => ({
      ...problemRange(view.state.doc, problem),
      severity: problem.severity === "hint" ? "hint" : problem.severity,
      message: problem.message,
      source: [problem.source, problem.code].filter(Boolean).join(" "),
    }));
    return last.filter((item) => item.to <= view.state.doc.length);
  };
  const hover = hoverTooltip(async (view, pos): Promise<Tooltip | null> => {
    const current = lsp.current;
    if (!current || !current.clean()) return null;
    const { line, column } = lspWhere(view.state.doc, pos);
    const answer = await current.query("hover", line, column).catch(() => null);
    const text = answer?.hover?.trim();
    if (!text) return null;
    return {
      pos,
      above: true,
      create: () => {
        const dom = document.createElement("pre");
        dom.className = "cm-lsp-hover";
        // Markdown fences are dropped; the rest stays as written.
        dom.textContent = text.replace(/^```[\w-]*\n?|\n?```$/gm, "");
        return { dom };
      },
    };
  }, { hoverTime: 450 });
  const jump = async (view: EditorView, pos: number) => {
    const current = lsp.current;
    if (!current || !current.clean()) return false;
    const { line, column } = lspWhere(view.state.doc, pos);
    const answer = await current.query("definition", line, column).catch(() => null);
    current.onDefinition(answer?.definitions?.[0] || null);
    return true;
  };
  const at = (view: EditorView) => lspWhere(view.state.doc, view.state.selection.main.head);
  const action = (run: (lsp: EditorLSP, view: EditorView) => boolean) => (view: EditorView) => {
    const current = lsp.current;
    return current ? run(current, view) : false;
  };
  return [
    // One more completion source beside the language's keywords and the
    // file's words (basic-complete), which the editor always has.
    EditorState.languageData.of(() => [{ autocomplete: lspSource }]),
    keymap.of([
      { key: "Shift-F12", run: action((current, view) => { if (!current.onReferences) return false; const { line, column } = at(view); current.onReferences(line, column); return true; }) },
      { key: "F2", run: action((current, view) => { if (!current.onRename) return false; const { line, column } = at(view); current.onRename(line, column, wordAt(view.state.doc, view.state.selection.main.head).text); return true; }) },
      { key: "Shift-Alt-f", preventDefault: true, run: action((current) => { if (!current.onFormat) return false; current.onFormat(); return true; }) },
    ]),
    linter(source, { delay: 700 }),
    lintGutter(),
    hover,
    lspTheme,
    EditorView.domEventHandlers({
      mousedown: (event, view) => {
        if (!(event.ctrlKey || event.metaKey) || event.button !== 0 || !lsp.current) return false;
        const pos = view.posAtCoords({ x: event.clientX, y: event.clientY });
        if (pos === null) return false;
        event.preventDefault();
        void jump(view, pos);
        return true;
      },
    }),
    keymap.of([{ key: "F12", run: (view) => { if (!lsp.current) return false; void jump(view, view.state.selection.main.head); return true; } }]),
  ];
}

export { wordAt };

/** Asks the linter again (the file was saved or the server started). */
export function relint(view: EditorView | null) {
  if (view) forceLinting(view);
}
