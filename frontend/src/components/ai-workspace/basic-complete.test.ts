import { describe, expect, it } from "vitest";
import { CompletionContext } from "@codemirror/autocomplete";
import { EditorState } from "@codemirror/state";
import { python } from "@codemirror/lang-python";
import { basicCompletion, basicSource, documentWords } from "@/components/ai-workspace/basic-complete";

function ask(doc: string, language: string, lspOn = false, explicit = false) {
  const state = EditorState.create({ doc, extensions: language === "python" ? [python()] : [] });
  const source = basicSource({ current: language }, { current: lspOn });
  return source(new CompletionContext(state, doc.length, explicit));
}

const labels = (result: ReturnType<typeof ask>) => (result ? result.options.map((option) => option.label) : []);

// Typing showed nothing without a language server (user request, r535).
describe("completion while typing", () => {
  it("offers the language's keywords and snippets", () => {
    const result = ask("class A {\n  pub", "java");
    expect(result?.from).toBe("class A {\n  ".length);
    expect(labels(result)).toEqual(expect.arrayContaining(["public", "sout", "main"]));
  });

  it("offers words already in the file, but not the one being typed", () => {
    const result = ask("total_amount = 1\nprint(tot", "python");
    expect(labels(result)).toContain("total_amount");
    expect(labels(result)).not.toContain("tot");
  });

  it("does not offer a keyword twice", () => {
    const found = labels(ask("public class A {}\npu", "java"));
    expect(found.filter((label) => label === "public")).toHaveLength(1);
    expect(labels(ask("import os\nim", "python"))).not.toContain("import");
  });

  it("leaves the file's words to a running language server", () => {
    expect(labels(ask("total_amount = 1\ntot", "python", true))).not.toContain("total_amount");
  });

  it("stays quiet inside strings and comments unless asked", () => {
    expect(ask("x = 'tot", "python")).toBeNull();
    expect(ask("# tot", "python")).toBeNull();
    expect(labels(ask("total = 1\nx = 'tot", "python", false, true))).toContain("total");
  });

  it("does not open on an empty spot unless asked", () => {
    expect(ask("x = ", "java")).toBeNull();
  });

  it("registers one source for the editor's life", () => {
    // A new function on every look reset the completion each keystroke, so
    // the list never opened in the editor.
    const state = EditorState.create({ doc: "pub", extensions: [basicCompletion({ current: "java" }, { current: false })] });
    const first = state.languageDataAt("autocomplete", 3);
    const again = state.update({ changes: { from: 3, insert: "l" } }).state.languageDataAt("autocomplete", 4);
    expect(first).toHaveLength(1);
    expect(again[0]).toBe(first[0]);
  });

  it("collects each word once", () => {
    const words = documentWords(EditorState.create({ doc: "alpha beta alpha gamma ab" }).doc);
    expect(words).toEqual(["alpha", "beta", "gamma"]);
  });
});
