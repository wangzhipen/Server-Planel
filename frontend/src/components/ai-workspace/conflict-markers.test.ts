import { describe, expect, it } from "vitest";
import { EditorState } from "@codemirror/state";
import { findConflicts, resolveChange } from "@/components/ai-workspace/conflict-markers";

const doc = (text: string) => EditorState.create({ doc: text }).doc;
const apply = (text: string, choice: "top" | "bottom" | "both") => {
  const d = doc(text);
  const change = resolveChange(d, findConflicts(d)[0], choice);
  return text.slice(0, change.from) + change.insert + text.slice(change.to);
};

const merged = "a\n<<<<<<< HEAD\nmine\n=======\ntheirs\n>>>>>>> origin/main\nz\n";

// Conflicts had to be fixed by hand-deleting the markers (r535).
describe("conflict blocks", () => {
  it("finds each side", () => {
    const [block] = findConflicts(doc(merged));
    expect(block).toMatchObject({ start: 2, middle: 4, end: 6, top: "mine\n", bottom: "theirs\n" });
  });

  it("keeps one side or both", () => {
    expect(apply(merged, "top")).toBe("a\nmine\nz\n");
    expect(apply(merged, "bottom")).toBe("a\ntheirs\nz\n");
    expect(apply(merged, "both")).toBe("a\nmine\ntheirs\nz\n");
  });

  it("handles the base section of diff3 and a block at the end without a line break", () => {
    const text = "<<<<<<< ours\nA\n||||||| base\nO\n=======\nB\n>>>>>>> theirs";
    const [block] = findConflicts(doc(text));
    expect(block).toMatchObject({ top: "A\n", bottom: "B\n", base: 3 });
    expect(apply(text, "bottom")).toBe("B");
  });

  it("ignores half blocks and plain text", () => {
    expect(findConflicts(doc("<<<<<<< HEAD\nx\n=======\ny\n"))).toEqual([]);
    expect(findConflicts(doc("a = '<<<<<<<'\n"))).toEqual([]);
  });

  it("finds several blocks", () => {
    expect(findConflicts(doc(merged + merged))).toHaveLength(2);
  });
});
