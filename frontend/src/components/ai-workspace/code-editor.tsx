// CodeMirror 6 for the workspace window (AG6, decision D3). This module and
// the language packs load only when the window opens; colours come from the
// panel's theme variables, so light and dark both follow the panel.
import { useEffect, useRef } from "react";
import { Compartment, EditorState, type Extension } from "@codemirror/state";
import { EditorView, crosshairCursor, drawSelection, highlightActiveLine, highlightActiveLineGutter, keymap, lineNumbers, rectangularSelection } from "@codemirror/view";
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import { bracketMatching, foldGutter, foldKeymap, HighlightStyle, indentOnInput, indentUnit, StreamLanguage, syntaxHighlighting, type StreamParser } from "@codemirror/language";
import { highlightSelectionMatches, search, searchKeymap } from "@codemirror/search";
import { acceptCompletion, closeBrackets, closeBracketsKeymap } from "@codemirror/autocomplete";
import { MergeView, unifiedMergeView } from "@codemirror/merge";
import { tags } from "@lezer/highlight";
import { languageOf, type LanguageKey } from "@/lib/ai-workspace";
import { lspOffset, minimalChange } from "@/lib/ai-lsp";
import { lspExtensions, relint, type EditorLSP } from "@/components/ai-workspace/editor-lsp";
import { basicCompletion } from "@/components/ai-workspace/basic-complete";
import { conflictMarkers, setConflictSwap, type ConflictLabels } from "@/components/ai-workspace/conflict-markers";
import { inlineSuggest, type InlineFetcher } from "@/components/ai-workspace/inline-suggest";
import { breakpointGutter, setDebugMarks } from "@/components/ai-workspace/breakpoints";
import { gitGutter, setGitBase } from "@/components/ai-workspace/git-gutter";
import { lineEnding, withLineEnding } from "@/lib/ide-nav";
import { storedLanguage } from "@/i18n";
import { CODEMIRROR_ZH } from "@/i18n/pages/codemirror-phrases";

function phrases(): Extension {
  return storedLanguage() === "en-US" ? [] : EditorState.phrases.of(CODEMIRROR_ZH);
}

const color = (name: string, alpha?: number) => (alpha === undefined ? `hsl(var(--${name}))` : `hsl(var(--${name}) / ${alpha})`);

/** The panel's monospace face (tailwind font-mono), so code and its pop-ups match the rest of the panel. */
const MONO = '"JetBrains Mono", "Cascadia Mono", "Cascadia Code", Consolas, "Sarasa Mono SC", "Microsoft YaHei UI", "Microsoft YaHei", "PingFang SC", ui-monospace, SFMono-Regular, Menlo, monospace';

// Completion kinds as small coloured letters instead of CodeMirror's symbols and emoji.
const KIND_ICONS: Record<string, [string, string]> = {
  keyword: ["K", "primary-2"], function: ["ƒ", "primary"], method: ["ƒ", "primary"], class: ["C", "warning"], interface: ["I", "warning"],
  type: ["T", "warning"], enum: ["E", "warning"], variable: ["x", "info"], constant: ["c", "info"], property: ["p", "info"],
  namespace: ["{}", "muted-foreground"], text: ["ab", "muted-foreground"],
};
const kindIconRules = Object.fromEntries(Object.entries(KIND_ICONS).map(([kind, [glyph, tone]]) => [
  `.cm-completionIcon-${kind}`, { color: color(tone), backgroundColor: color(tone, 0.14), "&:after": { content: `'${glyph}'`, fontSize: "inherit", verticalAlign: "baseline" } },
]));

const panelTheme = EditorView.theme({
  "&": { height: "100%", backgroundColor: color("card"), color: color("foreground"), fontSize: "var(--ide-font-size, 13px)" },
  ".cm-scroller": { fontFamily: `var(--ide-font, ${MONO})`, lineHeight: "1.55" },
  // Pop-ups (completion list, its details, hover): panel colours and fonts in light and dark.
  ".cm-tooltip": { backgroundColor: color("card"), color: color("card-foreground"), border: `1px solid ${color("border")}`, borderRadius: "8px", boxShadow: "0 6px 20px rgb(0 0 0 / 0.18)" },
  ".cm-tooltip.cm-tooltip-autocomplete": { padding: "4px", overflow: "hidden" },
  "&.cm-editor .cm-tooltip.cm-tooltip-autocomplete > ul": { fontFamily: `var(--ide-font, ${MONO})`, fontSize: "var(--cm-complete-size, 13px)", maxHeight: "16em", minWidth: "220px", scrollbarWidth: "thin", scrollbarColor: `${color("muted-foreground", 0.35)} transparent` },
  "&.cm-editor .cm-tooltip.cm-tooltip-autocomplete > ul > li": { display: "flex", alignItems: "center", gap: "8px", padding: "3px 8px", lineHeight: "1.5", borderRadius: "5px", color: color("foreground") },
  "&.cm-editor .cm-tooltip.cm-tooltip-autocomplete > ul > li[aria-selected]": { backgroundColor: color("primary", 0.16), color: color("foreground") },
  "&.cm-editor .cm-tooltip.cm-tooltip-autocomplete-disabled > ul > li[aria-selected]": { backgroundColor: color("muted") },
  "&.cm-editor .cm-tooltip.cm-tooltip-autocomplete > ul > completion-section": { borderBottom: `1px solid ${color("border")}`, color: color("muted-foreground"), fontFamily: "inherit", padding: "2px 8px" },
  ".cm-completionIcon": { flex: "none", width: "18px", height: "18px", padding: "0", boxSizing: "border-box", borderRadius: "4px", display: "inline-flex", alignItems: "center", justifyContent: "center", fontSize: "11px", fontWeight: "600", opacity: "1", lineHeight: "1" },
  ...kindIconRules,
  ".cm-completionLabel": { flex: "1 1 auto", minWidth: "0", overflow: "hidden", textOverflow: "ellipsis" },
  ".cm-completionMatchedText": { textDecoration: "none", color: color("primary"), fontWeight: "600" },
  ".cm-completionDetail": { flex: "none", marginLeft: "auto", paddingLeft: "12px", fontStyle: "normal", fontFamily: "inherit", fontSize: "0.85em", color: color("muted-foreground") },
  ".cm-tooltip.cm-completionInfo": { padding: "6px 10px", fontSize: "12px", lineHeight: "1.5", maxWidth: "380px", marginLeft: "4px" },
  ".cm-completionListIncompleteTop:before, .cm-completionListIncompleteBottom:after": { color: color("muted-foreground") },
  ".cm-snippetField": { backgroundColor: color("primary", 0.14), borderRadius: "2px" },
  ".cm-content": { caretColor: color("foreground") },
  ".cm-cursor, .cm-dropCursor": { borderLeftColor: color("foreground") },
  "&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, ::selection": { backgroundColor: color("primary", 0.22) },
  ".cm-gutters": { backgroundColor: color("card"), color: color("muted-foreground", 0.8), border: "none" },
  ".cm-activeLine": { backgroundColor: color("muted", 0.45) },
  ".cm-activeLineGutter": { backgroundColor: color("muted", 0.45) },
  ".cm-selectionMatch": { backgroundColor: color("primary", 0.12) },
  ".cm-matchingBracket": { backgroundColor: color("primary", 0.18), outline: "none" },
  ".cm-panels": { backgroundColor: color("muted"), color: color("foreground") },
  ".cm-panels input, .cm-panels button": { fontSize: "12px" },
  ".cm-searchMatch": { backgroundColor: color("warning", 0.3) },
  ".cm-foldPlaceholder": { backgroundColor: color("muted"), border: "none", color: color("muted-foreground") },
  // The merge view's changed lines.
  ".cm-changedLine": { backgroundColor: color("warning", 0.1) },
  ".cm-deletedChunk": { backgroundColor: color("destructive", 0.12) },
  "&.cm-merge-b .cm-changedText": { background: color("success", 0.3) },
  "&.cm-merge-a .cm-changedText, .cm-deletedChunk .cm-deletedText": { background: color("destructive", 0.3) },
});

const highlight = HighlightStyle.define([
  { tag: [tags.keyword, tags.operatorKeyword, tags.modifier, tags.controlKeyword], color: color("primary-2") },
  { tag: [tags.string, tags.special(tags.string), tags.regexp], color: color("success") },
  { tag: [tags.number, tags.bool, tags.null, tags.atom], color: color("warning") },
  { tag: [tags.comment, tags.lineComment, tags.blockComment], color: color("muted-foreground"), fontStyle: "italic" },
  { tag: [tags.function(tags.variableName), tags.function(tags.propertyName)], color: color("primary") },
  { tag: [tags.typeName, tags.className, tags.namespace], color: color("primary"), fontWeight: "500" },
  { tag: [tags.tagName, tags.heading], color: color("primary-2"), fontWeight: "600" },
  { tag: [tags.attributeName, tags.propertyName], color: color("foreground", 0.85) },
  { tag: tags.link, textDecoration: "underline" },
  { tag: tags.invalid, color: color("destructive") },
]);

/** The language pack for a file, loaded on first use. Languages without a
 * full parser use the legacy stream modes (highlighting only). */
export async function loadLanguage(key: LanguageKey): Promise<Extension> {
  const legacy = async <T,>(load: () => Promise<StreamParser<T>>) => StreamLanguage.define(await load());
  switch (key) {
    case "javascript":
    case "jsx":
    case "typescript":
    case "tsx": {
      const { javascript } = await import("@codemirror/lang-javascript");
      return javascript({ typescript: key === "typescript" || key === "tsx", jsx: key === "jsx" || key === "tsx" });
    }
    case "html":
    case "vue":
      return (await import("@codemirror/lang-html")).html();
    case "css":
      return (await import("@codemirror/lang-css")).css();
    case "json":
      return (await import("@codemirror/lang-json")).json();
    case "python":
      return (await import("@codemirror/lang-python")).python();
    case "go":
      return (await import("@codemirror/lang-go")).go();
    case "markdown":
      return (await import("@codemirror/lang-markdown")).markdown();
    case "yaml":
      return (await import("@codemirror/lang-yaml")).yaml();
    case "java":
      return (await import("@codemirror/lang-java")).java();
    case "php":
      return (await import("@codemirror/lang-php")).php();
    case "rust":
      return (await import("@codemirror/lang-rust")).rust();
    case "cpp":
      return (await import("@codemirror/lang-cpp")).cpp();
    case "sql":
      return (await import("@codemirror/lang-sql")).sql();
    case "xml":
      return (await import("@codemirror/lang-xml")).xml();
    case "kotlin":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/clike")).kotlin);
    case "csharp":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/clike")).csharp);
    case "scala":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/clike")).scala);
    case "dart":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/clike")).dart);
    case "shell":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/shell")).shell);
    case "powershell":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/powershell")).powerShell);
    case "dockerfile":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/dockerfile")).dockerFile);
    case "nginx":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/nginx")).nginx);
    case "toml":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/toml")).toml);
    case "properties":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/properties")).properties);
    case "ruby":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/ruby")).ruby);
    case "lua":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/lua")).lua);
    case "perl":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/perl")).perl);
    case "r":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/r")).r);
    case "swift":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/swift")).swift);
    case "diff":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/diff")).diff);
    case "protobuf":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/protobuf")).protobuf);
    case "groovy":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/groovy")).groovy);
    case "haskell":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/haskell")).haskell);
    case "erlang":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/erlang")).erlang);
    case "elixir":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/ruby")).ruby);
    case "clojure":
      return legacy(async () => (await import("@codemirror/legacy-modes/mode/clojure")).clojure);
  }
  return [];
}

/** How the code editor (IDE) shows text: font size, indent and line wrapping. */
export type EditorLook = { fontSize: number; tabSize: number; wrap: boolean };

function lookExtensions(look?: EditorLook): Extension[] {
  if (!look) return [];
  return [
    // The completion list follows the editor's font size.
    EditorView.theme({ "& .cm-scroller": { fontSize: `${look.fontSize}px` }, "&": { "--cm-complete-size": `${look.fontSize}px` } }),
    EditorState.tabSize.of(look.tabSize),
    indentUnit.of(" ".repeat(look.tabSize)),
    look.wrap ? EditorView.lineWrapping : [],
  ];
}

/** Where the cursor is (1-based) and what is selected, for the status bar
 * and the assistant. */
export type EditorCursor = { line: number; column: number; selected: number; fromLine: number; toLine: number };

function cursorOf(state: EditorState): EditorCursor {
  const range = state.selection.main;
  const line = state.doc.lineAt(range.head);
  return { line: line.number, column: range.head - line.from + 1, selected: range.to - range.from, fromLine: state.doc.lineAt(range.from).number, toLine: state.doc.lineAt(range.to).number };
}

function baseExtensions(readOnly: boolean): Extension[] {
  return [
    lineNumbers(),
    foldGutter(),
    drawSelection(),
    highlightActiveLine(),
    highlightActiveLineGutter(),
    highlightSelectionMatches(),
    bracketMatching(),
    syntaxHighlighting(highlight),
    search({ top: true }),
    // Several cursors: Alt+click adds one, Shift+Alt+drag selects a column,
    // Ctrl+D adds the next match (Ctrl+click is go to definition).
    EditorState.allowMultipleSelections.of(true),
    EditorView.clickAddsSelectionRange.of((event) => event.altKey),
    rectangularSelection({ eventFilter: (event) => event.altKey && event.shiftKey }),
    crosshairCursor({ key: "Alt" }),
    panelTheme,
    phrases(),
    EditorState.readOnly.of(readOnly),
    EditorView.editable.of(!readOnly),
  ];
}

/** An editor for one file. Its document follows `value` when the file is
 * (re)loaded; typing reports through onChange; Ctrl/Cmd+S calls onSave.
 * With lsp (DA8) it underlines problems, shows types on hover and jumps to
 * definitions; revision changing (a save) asks for problems again, and
 * reveal moves the cursor to a line and column. */
export function CodeEditor({ path, value, onChange, onSave, readOnly = false, lsp = null, revision = 0, reveal, look, onView, onCursor, inline = null, breakpoints, debugLine = null, onBreakpoint, gitBase, onGitMark, conflicts }: { path: string; value: string; onChange: (text: string) => void; onSave: () => void; readOnly?: boolean; lsp?: EditorLSP | null; inline?: InlineFetcher | null; revision?: number; reveal?: { line: number; column: number; seq: number; length?: number }; look?: EditorLook; onView?: (view: EditorView | null) => void; onCursor?: (cursor: EditorCursor) => void; breakpoints?: number[]; debugLine?: number | null; onBreakpoint?: (line: number) => void; /** The file in the last commit: lines changed since are marked. */ gitBase?: string | null; onGitMark?: (line: number) => void; /** Words for the conflict buttons; rebasing swaps which side is the person's. */ conflicts?: { labels: ConflictLabels; rebasing: boolean } }) {
  const host = useRef<HTMLDivElement | null>(null);
  const view = useRef<EditorView | null>(null);
  const language = useRef(new Compartment());
  const intelligence = useRef(new Compartment());
  const looks = useRef(new Compartment());
  const lookRef = useRef(look);
  lookRef.current = look;
  const handlers = useRef({ onChange, onSave });
  handlers.current = { onChange, onSave };
  const extra = useRef({ onView, onCursor });
  extra.current = { onView, onCursor };
  const lspRef = useRef<EditorLSP | null>(lsp);
  lspRef.current = lsp;
  const lspOn = Boolean(lsp);
  const conflictWords = useRef<ConflictLabels | undefined>(conflicts?.labels);
  conflictWords.current = conflicts?.labels;
  const lspOnRef = useRef(lspOn);
  lspOnRef.current = lspOn;
  const languageId = useRef(languageOf(path));
  languageId.current = languageOf(path);
  const inlineRef = useRef<InlineFetcher | null>(inline);
  inlineRef.current = inline;
  const debugging = useRef(new Compartment());
  const breakpointRef = useRef<((line: number) => void) | null>(onBreakpoint || null);
  breakpointRef.current = onBreakpoint || null;
  const canBreak = Boolean(onBreakpoint);
  const gitOpen = useRef<((line: number) => void) | null>(onGitMark || null);
  gitOpen.current = onGitMark || null;
  // A file keeps its own line endings: the editor works in LF and a CRLF
  // file's text is handed back with CRLF, so typing and pasting stay CRLF.
  // (The editor used to give "\n" back for a CRLF file, which marked it
  // changed on opening, added a blank line and saved it as LF.) Mixed
  // files are shown with LF and saved so once edited.
  const crlf = lineEnding(value) === "crlf";
  const crlfRef = useRef(crlf);
  crlfRef.current = crlf;

  useEffect(() => {
    if (!host.current) return;
    const editor = new EditorView({
      parent: host.current,
      state: EditorState.create({
        doc: value,
        extensions: [
          ...baseExtensions(readOnly),
          history(),
          indentOnInput(),
          closeBrackets(),
          language.current.of([]),
          looks.current.of(lookExtensions(lookRef.current)),
          intelligence.current.of(lspRef.current ? lspExtensions(lspRef) : []),
          readOnly ? [] : inlineSuggest(inlineRef),
          debugging.current.of(breakpointRef.current ? breakpointGutter(breakpointRef) : []),
          readOnly ? [] : gitGutter(gitOpen),
          readOnly ? [] : basicCompletion(languageId, lspOnRef),
          readOnly ? [] : conflictMarkers(conflictWords),
          // Tab takes an offered completion, as Enter does; otherwise it indents.
          keymap.of([{ key: "Mod-s", preventDefault: true, run: () => { handlers.current.onSave(); return true; } }, { key: "Tab", run: acceptCompletion }, indentWithTab, ...closeBracketsKeymap, ...defaultKeymap, ...searchKeymap, ...historyKeymap, ...foldKeymap]),
          EditorView.updateListener.of((update) => {
            if (update.docChanged) {
              const text = update.state.doc.toString();
              handlers.current.onChange(crlfRef.current ? withLineEnding(text, "crlf") : text);
            }
            if (update.docChanged || update.selectionSet) extra.current.onCursor?.(cursorOf(update.state));
          }),
        ],
      }),
    });
    view.current = editor;
    extra.current.onView?.(editor);
    extra.current.onCursor?.(cursorOf(editor.state));
    let cancelled = false;
    void loadLanguage(languageOf(path)).then((extension) => {
      if (!cancelled) editor.dispatch({ effects: language.current.reconfigure(extension) });
    });
    return () => {
      cancelled = true;
      extra.current.onView?.(null);
      editor.destroy();
      view.current = null;
    };
    // One editor per file and mode; the document is synced below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [path, readOnly]);

  useEffect(() => {
    const editor = view.current;
    if (!editor) return;
    // Only what changed, so the cursor and the scroll stay (another pane
    // typing in the same file, a reload, formatting).
    const change = minimalChange(editor.state.doc.toString(), withLineEnding(value, "lf"));
    if (change) editor.dispatch({ changes: change });
  }, [value]);

  // The file in the last commit, for the change marks.
  useEffect(() => {
    if (!readOnly) view.current?.dispatch({ effects: setGitBase.of(gitBase ?? null) });
  }, [gitBase, path, readOnly]);

  // In a rebase git puts the person's own commit below the line, not above.
  const rebasing = conflicts?.rebasing === true;
  useEffect(() => {
    if (!readOnly) view.current?.dispatch({ effects: setConflictSwap.of(rebasing) });
  }, [rebasing, path, readOnly]);

  const lookKey = look ? `${look.fontSize}/${look.tabSize}/${look.wrap}` : "";
  useEffect(() => {
    view.current?.dispatch({ effects: looks.current.reconfigure(lookExtensions(lookRef.current)) });
  }, [lookKey]);

  // The language server turned on or off.
  useEffect(() => {
    view.current?.dispatch({ effects: intelligence.current.reconfigure(lspOn ? lspExtensions(lspRef) : []) });
  }, [lspOn]);

  useEffect(() => {
    if (lspOn) relint(view.current);
  }, [revision, lspOn]);

  // Breakpoints and the stopped line, when the file can be debugged.
  useEffect(() => {
    view.current?.dispatch({ effects: debugging.current.reconfigure(canBreak ? breakpointGutter(breakpointRef) : []) });
  }, [canBreak]);
  const marksKey = `${canBreak}|${(breakpoints || []).join(",")}|${debugLine ?? ""}`;
  useEffect(() => {
    if (canBreak) view.current?.dispatch({ effects: setDebugMarks.of({ breakpoints: breakpoints || [], line: debugLine }) });
    // marksKey stands for breakpoints and debugLine.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [marksKey, path]);

  useEffect(() => {
    const editor = view.current;
    if (!editor || !reveal) return;
    const at = lspOffset(editor.state.doc, reveal.line, reveal.column);
    // A search hit is selected, so the word itself shows.
    const head = reveal.length ? Math.min(at + reveal.length, editor.state.doc.lineAt(at).to) : at;
    editor.dispatch({ selection: { anchor: at, head }, effects: EditorView.scrollIntoView(at, { y: "center" }) });
    editor.focus();
  }, [reveal, path]);

  return <div ref={host} className="h-full min-h-0 overflow-hidden" data-testid="code-editor" />;
}

/** Before and after, side by side (unified on narrow screens). */
export function DiffView({ path, before, after, unified }: { path: string; before: string; after: string; unified: boolean }) {
  const host = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    if (!host.current) return;
    let cancelled = false;
    let destroy = () => {};
    void (async () => {
      const lang = await loadLanguage(languageOf(path));
      if (cancelled || !host.current) return;
      const extensions = [...baseExtensions(true), lang];
      if (unified) {
        const editor = new EditorView({ parent: host.current, state: EditorState.create({ doc: after, extensions: [...extensions, unifiedMergeView({ original: before, mergeControls: false, highlightChanges: true })] }) });
        destroy = () => editor.destroy();
        return;
      }
      const merge = new MergeView({ parent: host.current, a: { doc: before, extensions }, b: { doc: after, extensions }, highlightChanges: true, gutter: true, collapseUnchanged: { margin: 3, minSize: 8 } });
      destroy = () => merge.destroy();
    })();
    return () => {
      cancelled = true;
      destroy();
    };
  }, [path, before, after, unified]);
  return <div ref={host} className="h-full min-h-0 overflow-auto [&_.cm-mergeView]:h-full [&_.cm-mergeViewEditors]:min-h-full" data-testid="diff-view" />;
}
