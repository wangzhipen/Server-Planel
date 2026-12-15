import { describe, expect, it } from "vitest";
import { Text } from "@codemirror/state";
import { gitLineMarks } from "./git-gutter";

const doc = (text: string) => Text.of(text.split("\n"));

describe("git line marks", () => {
  it("marks added, changed and deleted lines", () => {
    const base = doc("a\nb\nc\nd\ne\n");
    expect([...gitLineMarks(base, doc("a\nb\nc\nd\ne\n"))]).toEqual([]);
    expect([...gitLineMarks(base, doc("a\nb\nNEW\nc\nd\ne\n"))]).toEqual([[3, "added"]]);
    expect([...gitLineMarks(base, doc("a\nB\nc\nd\ne\n"))]).toEqual([[2, "modified"]]);
    expect([...gitLineMarks(base, doc("a\nb\nd\ne\n"))]).toEqual([[3, "deleted"]]);
    expect([...gitLineMarks(doc(""), doc("x\ny"))].map(([, kind]) => kind)).toEqual(["added", "added"]);
  });
});
