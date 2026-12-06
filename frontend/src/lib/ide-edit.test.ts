import { describe, expect, it } from "vitest";
import { minimalChange, problemCounts } from "@/lib/ai-lsp";
import { cleanPrefs, replaceAllIn, searchPattern } from "@/lib/ide";

describe("editor edits", () => {
  it("changes only what differs", () => {
    expect(minimalChange("abc", "abc")).toBeNull();
    expect(minimalChange("func  main()", "func main()")).toEqual({ from: 5, to: 6, insert: "" });
    expect(minimalChange("aa", "aaa")).toEqual({ from: 2, to: 2, insert: "a" });
    const change = minimalChange("x = 1\ny = 2\n", "x = 1\ny = 3\nz\n")!;
    const before = "x = 1\ny = 2\n";
    expect(before.slice(0, change.from) + change.insert + before.slice(change.to)).toBe("x = 1\ny = 3\nz\n");
  });

  it("counts errors and warnings", () => {
    expect(problemCounts([
      { path: "a.go", line: 1, column: 1, severity: "error", message: "x" },
      { path: "a.go", line: 2, column: 1, severity: "warning", message: "y" },
      { path: "b.go", line: 2, column: 1, severity: "hint", message: "z" },
    ])).toEqual({ errors: 1, warnings: 1 });
  });

  it("builds the search pattern", () => {
    expect(searchPattern("a.b", { regex: false, matchCase: true })!.test("axb")).toBe(false);
    expect(searchPattern("a.b", { regex: true, matchCase: true })!.test("axb")).toBe(true);
    expect(searchPattern("Foo", { regex: false, matchCase: false })!.flags).toContain("i");
    expect(searchPattern("(", { regex: true, matchCase: false })).toBeNull();
    expect(searchPattern("", { regex: false, matchCase: false })).toBeNull();
  });

  it("replaces every match, with groups for a regular expression", () => {
    expect(replaceAllIn("a.b a.b", searchPattern("a.b", { regex: false, matchCase: true })!, "$1", false)).toEqual({ text: "$1 $1", count: 2 });
    expect(replaceAllIn("foo(1) foo(22)", searchPattern("foo\\((\\d+)\\)", { regex: true, matchCase: true })!, "bar[$1]", true)).toEqual({ text: "bar[1] bar[22]", count: 2 });
    expect(replaceAllIn("名字 名字", searchPattern("名字", { regex: true, matchCase: true })!, "<$&>", true)).toEqual({ text: "<名字> <名字>", count: 2 });
    expect(replaceAllIn("none", searchPattern("x", { regex: false, matchCase: true })!, "y", false)).toEqual({ text: "none", count: 0 });
  });

  it("keeps format on save off unless turned on", () => {
    expect(cleanPrefs({}).formatOnSave).toBe(false);
    expect(cleanPrefs({ formatOnSave: true }).formatOnSave).toBe(true);
  });
});
