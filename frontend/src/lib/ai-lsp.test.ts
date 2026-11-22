import { describe, expect, it } from "vitest";
import { Text } from "@codemirror/state";
import { lspLanguage, lspOffset, lspWhere, problemRange } from "@/lib/ai-lsp";

const doc = Text.of(["package main", "", "\tvar 名字 = handle(x)", "😀ab"]);

describe("ai-lsp", () => {
  it("knows which files have a language server", () => {
    expect(lspLanguage("src/main.go")).toBe("go");
    expect(lspLanguage("web/App.TSX")).toBe("typescript");
    expect(lspLanguage("lib/x.hpp")).toBe("c");
    expect(lspLanguage("README.md")).toBe("");
    expect(lspLanguage("Makefile")).toBe("");
  });

  it("underlines the word at a problem", () => {
    // line 3, column 11 is "handle" (characters, not bytes)
    const range = problemRange(doc, { line: 3, column: 11 });
    expect(doc.sliceString(range.from, range.to)).toBe("handle");
    // Past the end of a line: the last character.
    const end = problemRange(doc, { line: 1, column: 99 });
    expect(doc.sliceString(end.from, end.to)).toBe("n");
    // An empty line stays empty but valid.
    const empty = problemRange(doc, { line: 2, column: 1 });
    expect(empty.to - empty.from).toBe(0);
    // A line past the end goes to the last line.
    expect(problemRange(doc, { line: 50, column: 2 }).from).toBe(doc.line(4).from + 2);
  });

  it("turns positions into lines and columns in characters", () => {
    const at = doc.line(3).from + "\tvar 名字 = ".length;
    expect(lspWhere(doc, at)).toEqual({ line: 3, column: 11 });
    expect(lspOffset(doc, 3, 11)).toBe(at);
    // An emoji is one character but two code units.
    expect(lspWhere(doc, doc.line(4).from + 2)).toEqual({ line: 4, column: 2 });
    expect(lspOffset(doc, 4, 2)).toBe(doc.line(4).from + 2);
  });
});
