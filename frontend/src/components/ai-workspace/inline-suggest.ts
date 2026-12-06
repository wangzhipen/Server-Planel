// AI inline suggestions: when the person pauses typing at the end of what
// they wrote, the suggestion for the cursor shows in grey; Tab takes it,
// Esc or anything else drops it. The fetcher is read through a ref, so
// turning the feature on or off needs no new editor.
import { Prec, StateEffect, StateField, type Extension } from "@codemirror/state";
import { Decoration, EditorView, ViewPlugin, WidgetType, keymap, type ViewUpdate } from "@codemirror/view";

export type InlineFetcher = (before: string, after: string, signal: AbortSignal) => Promise<string>;
type Suggestion = { from: number; text: string };

const DELAY = 700;
const BEFORE = 6000;
const AFTER = 2000;

const setSuggestion = StateEffect.define<Suggestion | null>();

class Ghost extends WidgetType {
  constructor(readonly text: string) {
    super();
  }
  eq(other: Ghost) {
    return other.text === this.text;
  }
  toDOM() {
    const span = document.createElement("span");
    span.className = "cm-inline-suggestion";
    span.textContent = this.text;
    return span;
  }
  ignoreEvent() {
    return true;
  }
}

const suggestionField = StateField.define<Suggestion | null>({
  create: () => null,
  update(value, transaction) {
    for (const effect of transaction.effects) if (effect.is(setSuggestion)) return effect.value;
    return transaction.docChanged || transaction.selection ? null : value;
  },
  provide: (field) => EditorView.decorations.from(field, (value) => (value ? Decoration.set([Decoration.widget({ widget: new Ghost(value.text), side: 1 }).range(value.from)]) : Decoration.none)),
});

/** Whether a suggestion fits here: one cursor, nothing selected, and only
 * spaces or closing brackets after it on the line. */
export function suggestHere(line: string, column: number): boolean {
  return /^[\s)\]}>"'`;,]*$/.test(line.slice(column)) && line.slice(0, column).trim() !== "";
}

export function inlineSuggest(fetcher: { current: InlineFetcher | null }): Extension {
  const plugin = ViewPlugin.fromClass(class {
    timer = 0;
    abort: AbortController | null = null;
    constructor(readonly view: EditorView) {}
    update(update: ViewUpdate) {
      if (!update.docChanged && !update.selectionSet) return;
      this.cancel();
      const typed = update.transactions.some((transaction) => transaction.isUserEvent("input.type") || transaction.isUserEvent("input.paste") || transaction.isUserEvent("delete"));
      if (!typed || !fetcher.current) return;
      this.timer = window.setTimeout(() => void this.ask(), DELAY);
    }
    cancel() {
      window.clearTimeout(this.timer);
      this.abort?.abort();
      this.abort = null;
    }
    async ask() {
      const fetch = fetcher.current;
      const state = this.view.state;
      const selection = state.selection;
      if (!fetch || selection.ranges.length !== 1 || !selection.main.empty) return;
      const head = selection.main.head;
      const line = state.doc.lineAt(head);
      if (!suggestHere(line.text, head - line.from)) return;
      const abort = new AbortController();
      this.abort = abort;
      try {
        const text = await fetch(state.doc.sliceString(Math.max(0, head - BEFORE), head), state.doc.sliceString(head, Math.min(state.doc.length, head + AFTER)), abort.signal);
        if (abort.signal.aborted || this.view.state.doc !== state.doc || this.view.state.selection.main.head !== head || !text.trim()) return;
        this.view.dispatch({ effects: setSuggestion.of({ from: head, text }) });
      } catch {
        // No suggestion this time.
      }
    }
    destroy() {
      this.cancel();
    }
  });
  const accept = (view: EditorView) => {
    const value = view.state.field(suggestionField, false);
    if (!value) return false;
    view.dispatch({ changes: { from: value.from, insert: value.text }, selection: { anchor: value.from + value.text.length }, userEvent: "input.complete" });
    return true;
  };
  const dismiss = (view: EditorView) => {
    if (!view.state.field(suggestionField, false)) return false;
    view.dispatch({ effects: setSuggestion.of(null) });
    return true;
  };
  return [
    suggestionField,
    plugin,
    Prec.highest(keymap.of([{ key: "Tab", run: accept }, { key: "Escape", run: dismiss }])),
    EditorView.baseTheme({ ".cm-inline-suggestion": { opacity: "0.45", whiteSpace: "pre", fontStyle: "italic" } }),
  ];
}
