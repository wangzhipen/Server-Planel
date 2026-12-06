// Breakpoints and the debugger's line in the code editor: a gutter left of
// the line numbers where a click sets or clears a breakpoint, a red dot on
// each, and the line the program stopped at marked.
import { StateEffect, StateField, type Extension } from "@codemirror/state";
import { Decoration, EditorView, GutterMarker, gutter } from "@codemirror/view";

export type DebugMarks = { breakpoints: number[]; line: number | null };
export const setDebugMarks = StateEffect.define<DebugMarks>();

const marks = StateField.define<DebugMarks>({
  create: () => ({ breakpoints: [], line: null }),
  update(value, transaction) {
    for (const effect of transaction.effects) if (effect.is(setDebugMarks)) return effect.value;
    return value;
  },
});

class Dot extends GutterMarker {
  constructor(readonly on: boolean, readonly here: boolean) {
    super();
  }
  eq(other: Dot) {
    return other.on === this.on && other.here === this.here;
  }
  toDOM() {
    const element = document.createElement("span");
    element.className = `cm-bp${this.on ? " cm-bp-on" : ""}${this.here ? " cm-bp-here" : ""}`;
    element.setAttribute("aria-hidden", "true");
    return element;
  }
}

const DOTS = [new Dot(false, false), new Dot(true, false), new Dot(false, true), new Dot(true, true)];

const stoppedLine = Decoration.line({ class: "cm-debug-line" });

const theme = EditorView.baseTheme({
  ".cm-bp-gutter .cm-gutterElement": { cursor: "pointer", display: "flex", alignItems: "center", justifyContent: "center", width: "14px" },
  ".cm-bp": { display: "inline-block", width: "9px", height: "9px", borderRadius: "50%" },
  ".cm-bp-gutter .cm-gutterElement:hover .cm-bp": { backgroundColor: "hsl(var(--destructive) / 0.35)" },
  ".cm-bp.cm-bp-on, .cm-bp-gutter .cm-gutterElement:hover .cm-bp.cm-bp-on": { backgroundColor: "hsl(var(--destructive))" },
  ".cm-bp.cm-bp-here": { width: "0", height: "0", borderRadius: "0", borderTop: "5px solid transparent", borderBottom: "5px solid transparent", borderLeft: "8px solid hsl(var(--warning))", backgroundColor: "transparent" },
  ".cm-bp.cm-bp-here.cm-bp-on": { borderLeftColor: "hsl(var(--destructive))" },
  ".cm-debug-line": { backgroundColor: "hsl(var(--warning) / 0.22)" },
});

/** The breakpoint gutter; a click calls onToggle with the line (1-based). */
export function breakpointGutter(onToggle: { current: ((line: number) => void) | null }): Extension {
  return [
    marks,
    gutter({
      class: "cm-bp-gutter",
      lineMarker(view, line) {
        const number = view.state.doc.lineAt(line.from).number;
        const { breakpoints, line: here } = view.state.field(marks);
        return DOTS[(breakpoints.includes(number) ? 1 : 0) + (here === number ? 2 : 0)];
      },
      lineMarkerChange: (update) => update.transactions.some((transaction) => transaction.effects.some((effect) => effect.is(setDebugMarks))),
      initialSpacer: () => DOTS[1],
      domEventHandlers: {
        mousedown(view, line) {
          onToggle.current?.(view.state.doc.lineAt(line.from).number);
          return true;
        },
      },
    }),
    EditorView.decorations.compute([marks], (state) => {
      const { line } = state.field(marks);
      if (!line || line > state.doc.lines) return Decoration.none;
      return Decoration.set([stoppedLine.range(state.doc.line(line).from)]);
    }),
    theme,
  ];
}
