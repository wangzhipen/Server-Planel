// Conflicts in the editor, as git leaves them in a file after a merge,
// rebase or stash: each block between <<<<<<< and >>>>>>> gets its two sides
// coloured and a row of buttons above it to keep one side or both.
import { RangeSetBuilder, StateEffect, StateField, type EditorState, type Extension, type Text } from "@codemirror/state";
import { Decoration, EditorView, WidgetType, type DecorationSet } from "@codemirror/view";

export type ConflictBlock = {
  /** Start of the <<<<<<< line and end of the >>>>>>> line (with its line break). */
  from: number;
  to: number;
  /** Line numbers (1-based) of the markers. */
  start: number;
  middle: number;
  end: number;
  base?: number;
  /** The text of each side, line breaks included. */
  top: string;
  bottom: string;
};

const START = /^<{7}( |$)/;
const BASE = /^\|{7}( |$)/;
const MIDDLE = /^={7}$/;
const END = /^>{7}( |$)/;

/** The complete conflict blocks in a document. */
export function findConflicts(doc: Text): ConflictBlock[] {
  const blocks: ConflictBlock[] = [];
  if (!doc.toString().includes("<<<<<<<")) return blocks;
  let open: { start: number; base?: number; middle?: number } | null = null;
  for (let number = 1; number <= doc.lines; number++) {
    const text = doc.line(number).text.replace(/\r$/, "");
    if (START.test(text)) open = { start: number };
    else if (open && open.middle === undefined && BASE.test(text)) open.base = number;
    else if (open && open.middle === undefined && MIDDLE.test(text)) open.middle = number;
    else if (open && open.middle !== undefined && END.test(text)) {
      const between = (first: number, last: number) => (last < first ? "" : doc.sliceString(doc.line(first).from, doc.line(last).to) + "\n");
      const endLine = doc.line(number);
      blocks.push({
        from: doc.line(open.start).from,
        to: Math.min(doc.length, endLine.to + 1),
        start: open.start,
        middle: open.middle,
        end: number,
        base: open.base,
        top: between(open.start + 1, (open.base ?? open.middle) - 1),
        bottom: between(open.middle + 1, number - 1),
      });
      open = null;
    }
  }
  return blocks;
}

export type ConflictChoice = "top" | "bottom" | "both";

/** The change that replaces a block with the side or sides chosen. */
export function resolveChange(doc: Text, block: ConflictBlock, choice: ConflictChoice) {
  let insert = choice === "top" ? block.top : choice === "bottom" ? block.bottom : block.top + block.bottom;
  // The >>>>>>> line was the file's last and had no line break after it.
  if (block.to === doc.length && doc.sliceString(block.to - 1, block.to) !== "\n") insert = insert.replace(/\n$/, "");
  return { from: block.from, to: block.to, insert };
}

/** Which side is the person's own: in a rebase git puts theirs on top. */
export const setConflictSwap = StateEffect.define<boolean>();

export type ConflictLabels = { mine: string; theirs: string; both: string; mineSide: string; theirsSide: string };
type Labels = ConflictLabels;
const ENGLISH: Labels = { mine: "Keep mine", theirs: "Keep theirs", both: "Keep both", mineSide: "mine", theirsSide: "theirs" };

class ConflictBar extends WidgetType {
  constructor(readonly block: ConflictBlock, readonly swap: boolean, readonly labels: Labels) {
    super();
  }
  eq(other: ConflictBar) {
    return other.block.from === this.block.from && other.block.to === this.block.to && other.swap === this.swap;
  }
  toDOM(view: EditorView) {
    const bar = document.createElement("div");
    bar.className = "cm-conflict-bar";
    bar.setAttribute("data-testid", "ide-conflict-bar");
    const mineChoice: ConflictChoice = this.swap ? "bottom" : "top";
    const theirsChoice: ConflictChoice = this.swap ? "top" : "bottom";
    const add = (label: string, choice: ConflictChoice) => {
      const button = document.createElement("button");
      button.type = "button";
      button.textContent = label;
      button.className = "cm-conflict-action";
      button.addEventListener("mousedown", (event) => {
        event.preventDefault();
        const current = findConflicts(view.state.doc).find((block) => block.start === this.block.start) || this.block;
        view.dispatch({ changes: resolveChange(view.state.doc, current, choice), userEvent: "input.conflict" });
        view.focus();
      });
      bar.appendChild(button);
    };
    add(this.labels.mine, mineChoice);
    add(this.labels.theirs, theirsChoice);
    add(this.labels.both, "both");
    return bar;
  }
  ignoreEvent() {
    return true;
  }
}

function build(state: EditorState, swap: boolean, words: { current?: Labels }): DecorationSet {
  const labels = words.current || ENGLISH;
  const blocks = findConflicts(state.doc);
  const builder = new RangeSetBuilder<Decoration>();
  for (const block of blocks) {
    builder.add(block.from, block.from, Decoration.widget({ widget: new ConflictBar(block, swap, labels), block: true, side: -1 }));
    for (let number = block.start; number <= block.end; number++) {
      const line = state.doc.line(number);
      const marker = number === block.start || number === block.middle || number === block.end || number === block.base;
      const topSide = number < (block.base ?? block.middle);
      const inBase = block.base !== undefined && number > block.base && number < block.middle;
      const mine = topSide !== swap;
      const className = marker
        ? "cm-conflict-marker"
        : inBase
          ? "cm-conflict-base"
          : mine
            ? "cm-conflict-mine"
            : "cm-conflict-theirs";
      const attributes: Record<string, string> = marker && number === block.start ? { "data-side": swap ? labels.theirsSide : labels.mineSide } : marker && number === block.end ? { "data-side": swap ? labels.mineSide : labels.theirsSide } : {};
      builder.add(line.from, line.from, Decoration.line({ class: className, attributes }));
    }
  }
  return builder.finish();
}

const theme = EditorView.baseTheme({
  ".cm-conflict-bar": { display: "flex", gap: "10px", padding: "2px 6px", fontSize: "11px", fontFamily: "inherit" },
  ".cm-conflict-action": { background: "none", border: "none", padding: "0", cursor: "pointer", color: "hsl(var(--primary))", textDecoration: "underline", textUnderlineOffset: "2px", fontSize: "11px" },
  ".cm-conflict-action:hover": { color: "hsl(var(--foreground))" },
  ".cm-conflict-mine": { backgroundColor: "hsl(var(--success) / 0.18)", boxShadow: "inset 3px 0 hsl(var(--success))" },
  ".cm-conflict-theirs": { backgroundColor: "hsl(var(--info) / 0.18)", boxShadow: "inset 3px 0 hsl(var(--info))" },
  ".cm-conflict-base": { backgroundColor: "hsl(var(--muted-foreground) / 0.08)" },
  ".cm-conflict-marker": { backgroundColor: "hsl(var(--muted-foreground) / 0.16)", opacity: "0.85" },
  ".cm-conflict-marker[data-side]::after": { content: "' ← ' attr(data-side)", color: "hsl(var(--muted-foreground))", fontStyle: "italic" },
});

/** Conflict blocks with buttons; labels are the interface's words. */
export function conflictMarkers(labels: { current?: Labels }): Extension {
  const swapField = StateField.define<boolean>({
    create: () => false,
    update: (value, transaction) => {
      for (const effect of transaction.effects) if (effect.is(setConflictSwap)) return effect.value;
      return value;
    },
  });
  const decorations = StateField.define<DecorationSet>({
    create: (state) => build(state, false, labels),
    update: (value, transaction) => {
      const swapChanged = transaction.effects.some((effect) => effect.is(setConflictSwap));
      if (!transaction.docChanged && !swapChanged) return value;
      return build(transaction.state, transaction.state.field(swapField), labels);
    },
    provide: (field) => EditorView.decorations.from(field),
  });
  return [swapField, decorations, theme];
}
