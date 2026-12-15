import { describe, expect, it } from "vitest";
import { addRecent, cleanOnSave, crumbs, EMPTY_HISTORY, isMarkdown, lineEnding, matchWords, navLeave, navMoved, navStep, parseQuickQuery, pushClosed, symbolAt, withLineEnding } from "./ide-nav";

describe("line endings", () => {
  it("tells LF, CRLF and mixed apart and converts", () => {
    expect(lineEnding("a\nb\n")).toBe("lf");
    expect(lineEnding("a\r\nb\r\n")).toBe("crlf");
    expect(lineEnding("a\r\nb\n")).toBe("mixed");
    expect(lineEnding("")).toBe("lf");
    expect(withLineEnding("a\r\nb\nc", "crlf")).toBe("a\r\nb\r\nc");
    expect(withLineEnding("a\r\nb\nc", "lf")).toBe("a\nb\nc");
  });

  it("cleans on save keeping the file's own line ending", () => {
    expect(cleanOnSave("a  \nb\t\n\n\n", { trimTrailing: true, finalNewline: true })).toBe("a\nb\n");
    expect(cleanOnSave("a  \r\nb", { trimTrailing: true, finalNewline: true })).toBe("a\r\nb\r\n");
    expect(cleanOnSave("a  \nb", { trimTrailing: false, finalNewline: true })).toBe("a  \nb\n");
    expect(cleanOnSave("a  ", { trimTrailing: true, finalNewline: false })).toBe("a");
    expect(cleanOnSave("", { trimTrailing: true, finalNewline: true })).toBe("");
    expect(cleanOnSave("x  \n", { trimTrailing: false, finalNewline: false })).toBe("x  \n");
  });
});

describe("back and forward", () => {
  const at = (path: string, line: number) => ({ path, line, column: 1 });
  it("goes back and forward through places", () => {
    let history = navLeave(EMPTY_HISTORY, at("a.go", 10));
    history = navLeave(history, at("b.go", 5));
    const back = navStep(history, at("c.go", 1), "back");
    expect(back?.to).toEqual(at("b.go", 5));
    const again = navStep(back!.history, back!.to, "back");
    expect(again?.to).toEqual(at("a.go", 10));
    expect(navStep(again!.history, again!.to, "back")).toBeNull();
    const forward = navStep(again!.history, again!.to, "forward");
    expect(forward?.to).toEqual(at("b.go", 5));
    // Leaving for a new place clears forward.
    expect(navLeave(forward!.history, at("b.go", 40)).forward).toEqual([]);
  });

  it("keeps one place for nearby lines, skips gone files and follows moves", () => {
    let history = navLeave(EMPTY_HISTORY, at("a.go", 10));
    history = navLeave(history, at("a.go", 11));
    expect(history.back).toEqual([at("a.go", 11)]);
    history = navLeave(history, at("gone.go", 3));
    expect(navStep(history, null, "back", (path) => path !== "gone.go")?.to).toEqual(at("a.go", 11));
    expect(navMoved(history, "a.go", "src/a.go").back[0].path).toBe("src/a.go");
    expect(navMoved(history, "a.go", null).back.map((place) => place.path)).toEqual(["gone.go"]);
  });
});

describe("recent and closed files", () => {
  it("keeps the newest first without repeats", () => {
    expect(addRecent(["a", "b", "c"], "b")).toEqual(["b", "a", "c"]);
    expect(pushClosed(["a", "b"], ["a", "c"])).toEqual(["b", "a", "c"]);
  });
});

describe("quick open", () => {
  it("reads what is asked for", () => {
    expect(parseQuickQuery("main")).toEqual({ mode: "file", text: "main" });
    expect(parseQuickQuery("> save all")).toEqual({ mode: "command", text: "save all" });
    expect(parseQuickQuery("@run")).toEqual({ mode: "symbol", text: "run" });
    expect(parseQuickQuery(":42")).toEqual({ mode: "line", line: 42, column: null });
    expect(parseQuickQuery(":42:7")).toEqual({ mode: "line", line: 42, column: 7 });
    expect(parseQuickQuery(":")).toEqual({ mode: "line", line: null, column: null });
    expect(matchWords("Save all files", "all save")).toBe(true);
    expect(matchWords("Save all files", "close")).toBe(false);
  });
});

describe("breadcrumbs", () => {
  it("splits a path and finds the symbol chain at a line", () => {
    expect(crumbs("src/app/main.go")).toEqual([
      { name: "src", path: "src", dir: true },
      { name: "app", path: "src/app", dir: true },
      { name: "main.go", path: "src/app/main.go", dir: false },
    ]);
    const symbols = [{ name: "A", line: 1, depth: 0 }, { name: "run", line: 2, depth: 2 }, { name: "main", line: 5, depth: 0 }];
    expect(symbolAt(symbols, 3).map((item) => item.name)).toEqual(["A", "run"]);
    expect(symbolAt(symbols, 6).map((item) => item.name)).toEqual(["main"]);
    expect(symbolAt(symbols, 0)).toEqual([]);
    expect(isMarkdown("README.md")).toBe(true);
    expect(isMarkdown("main.go")).toBe(false);
  });
});

describe("a CRLF file in the editor", () => {
  it("opens unchanged and stays CRLF when edited (no blank line added)", async () => {
    const { EditorState } = await import("@codemirror/state");
    const { minimalChange } = await import("./ai-lsp");
    const file = "line1\r\nline2\r\nline3\r\n";
    let state = EditorState.create({ doc: file });
    // What the editor does when the file's text arrives: nothing changes.
    expect(minimalChange(state.doc.toString(), withLineEnding(file, "lf"))).toBeNull();
    // Typing a new line in the middle, and pasting LF text.
    state = state.update({ changes: { from: 5, insert: "\nnew\nmore" } }).state;
    const reported = withLineEnding(state.doc.toString(), lineEnding(file) === "crlf" ? "crlf" : "lf");
    expect(reported).toBe("line1\r\nnew\r\nmore\r\nline2\r\nline3\r\n");
    expect(lineEnding(reported)).toBe("crlf");
  });
});
