// The editor's language features (DA8): problems underlined from the
// workspace's language server, types on hover, and Ctrl+click or F12 to a
// definition. They use the file as saved, so an unsaved file keeps the last
// problems and asks nothing.
import { EditorView, hoverTooltip, keymap, type Tooltip } from "@codemirror/view";
import type { Extension } from "@codemirror/state";
import { forceLinting, lintGutter, linter, type Diagnostic } from "@codemirror/lint";
import { lspWhere, problemRange, type LSPOp, type LSPPlace, type LSPStatus } from "@/lib/ai-lsp";

export type EditorLSP = {
  query: (op: LSPOp, line?: number, column?: number) => Promise<LSPStatus | null>;
  /** The document is as saved. */
  clean: () => boolean;
  onDefinition: (place: LSPPlace | null) => void;
};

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
  return [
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

/** Asks the linter again (the file was saved or the server started). */
export function relint(view: EditorView | null) {
  if (view) forceLinting(view);
}
