// Lines changed since the last commit, as a thin bar beside the line
// numbers: green added, amber changed, a red mark where lines were deleted.
// The base (the file in HEAD) is set by the page; the marks follow typing.
// Clicking a mark opens the file's comparison with HEAD.
import { RangeSet, StateEffect, StateField, Text, type Extension } from "@codemirror/state";
import { EditorView, gutter, GutterMarker } from "@codemirror/view";
import { Chunk } from "@codemirror/merge";

export type GitLineKind = "added" | "modified" | "deleted";

/** The base text, or null for no marks (not in a repository, binary). */
export const setGitBase = StateEffect.define<string | null>();

/** Files longer than this get no marks (the diff would slow typing). */
const MAX_LINES = 20_000;

/** Line numbers (1-based) of the changes from base to now. */
export function gitLineMarks(base: Text, now: Text): Map<number, GitLineKind> {
  const marks = new Map<number, GitLineKind>();
  if (base.lines > MAX_LINES || now.lines > MAX_LINES) return marks;
  // A file new since the last commit: every line is added.
  if (base.length === 0) {
    if (now.length > 0) for (let line = 1; line <= now.lines; line++) marks.set(line, "added");
    return marks;
  }
  for (const chunk of Chunk.build(base, now, { scanLimit: 2000, timeout: 80 })) {
    if (chunk.fromB === chunk.toB) {
      // Lines removed: marked on the line that now stands where they were.
      const at = Math.min(chunk.fromB, now.length);
      const line = now.lineAt(at).number;
      if (!marks.has(line)) marks.set(line, "deleted");
      continue;
    }
    const kind: GitLineKind = chunk.fromA === chunk.toA ? "added" : "modified";
    const first = now.lineAt(chunk.fromB).number;
    const last = now.lineAt(Math.max(chunk.fromB, Math.min(chunk.endB, now.length))).number;
    for (let line = first; line <= last; line++) marks.set(line, kind);
  }
  return marks;
}

class GitMarker extends GutterMarker {
  constructor(readonly kind: GitLineKind) { super(); }
  eq(other: GutterMarker) { return other instanceof GitMarker && other.kind === this.kind; }
  toDOM() {
    const element = document.createElement("div");
    element.className = `cm-git-mark cm-git-${this.kind}`;
    return element;
  }
}

const MARKERS = { added: new GitMarker("added"), modified: new GitMarker("modified"), deleted: new GitMarker("deleted") };

type GitState = { base: Text | null; marks: RangeSet<GutterMarker> };

function build(base: Text | null, doc: Text): RangeSet<GutterMarker> {
  if (!base) return RangeSet.empty;
  const lines = gitLineMarks(base, doc);
  const ranges = [...lines.entries()].sort((a, b) => a[0] - b[0]).map(([line, kind]) => MARKERS[kind].range(doc.line(line).from));
  return RangeSet.of(ranges);
}

const gitField = StateField.define<GitState>({
  create: () => ({ base: null, marks: RangeSet.empty }),
  update(value, transaction) {
    let base = value.base;
    let changed = false;
    for (const effect of transaction.effects) {
      if (effect.is(setGitBase)) {
        base = effect.value === null ? null : Text.of(effect.value.split(/\r\n?|\n/));
        changed = true;
      }
    }
    if (!changed && !transaction.docChanged) return value;
    return { base, marks: build(base, transaction.state.doc) };
  },
});

const gitTheme = EditorView.baseTheme({
  ".cm-git-gutter": { width: "4px", paddingLeft: "1px", cursor: "pointer" },
  ".cm-git-gutter .cm-gutterElement": { padding: "0" },
  ".cm-git-mark": { height: "100%", width: "3px", borderRadius: "1px" },
  ".cm-git-added": { backgroundColor: "hsl(var(--success))" },
  ".cm-git-modified": { backgroundColor: "hsl(var(--warning))" },
  ".cm-git-deleted": { height: "0", borderTop: "4px solid transparent", borderBottom: "4px solid transparent", borderLeft: "4px solid hsl(var(--destructive))", width: "0", marginTop: "-4px" },
});

/** The gutter; onOpen is called with the clicked line. */
export function gitGutter(onOpen: { current: ((line: number) => void) | null }): Extension {
  return [
    gitField,
    gutter({
      class: "cm-git-gutter",
      markers: (view) => view.state.field(gitField).marks,
      domEventHandlers: {
        mousedown(view, block) {
          const marks = view.state.field(gitField).marks;
          let hit = false;
          marks.between(block.from, block.from, () => { hit = true; });
          if (!hit || !onOpen.current) return false;
          onOpen.current(view.state.doc.lineAt(block.from).number);
          return true;
        },
      },
    }),
    gitTheme,
  ];
}

/** How many lines of each kind are marked now (for tests and the status). */
export function gitMarkCount(view: EditorView): number {
  let count = 0;
  const marks = view.state.field(gitField, false)?.marks;
  marks?.between(0, view.state.doc.length, () => { count++; });
  return count;
}
