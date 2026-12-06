import { describe, expect, it } from "vitest";
import { suggestHere } from "@/components/ai-workspace/inline-suggest";
import { gitCanDiscard, gitMarks, parseGitStatus, validBranch } from "@/lib/ide-git";

describe("ide git", () => {
  it("reads the status", () => {
    const status = parseGitStatus({ git: true, repo: true, branch: "main", ahead: 2, behind: 0, files: [{ path: "src/a.go", index: " ", work: "M", status: "modified" }, { path: "", status: "added" }, { path: "x", status: "weird" }] });
    expect(status.branch).toBe("main");
    expect(status.ahead).toBe(2);
    expect(status.files.map((file) => `${file.path}:${file.status}`)).toEqual(["src/a.go:modified", "x:modified"]);
    expect(parseGitStatus({ git: true, repo: false }).repo).toBe(false);
    expect(parseGitStatus(null).files).toEqual([]);
  });

  it("marks folders with the strongest state under them", () => {
    const marks = gitMarks([
      { path: "src/new.ts", index: "?", work: "?", status: "untracked" },
      { path: "src/lib/a.ts", index: " ", work: "M", status: "modified" },
      { path: "docs/x.md", index: "U", work: "U", status: "conflict" },
    ]);
    expect(marks.files.get("src/new.ts")).toBe("untracked");
    expect(marks.dirs.get("src")).toBe("modified");
    expect(marks.dirs.get("src/lib")).toBe("modified");
    expect(marks.dirs.get("docs")).toBe("conflict");
    expect(marks.dirs.has("src/new.ts")).toBe(false);
  });

  it("knows what can be discarded and which branch names work", () => {
    expect(gitCanDiscard({ path: "a", index: " ", work: "M", status: "modified" })).toBe(true);
    expect(gitCanDiscard({ path: "a", index: "?", work: "?", status: "untracked" })).toBe(false);
    expect(gitCanDiscard({ path: "a", index: "A", work: " ", status: "added" })).toBe(false);
    expect(validBranch("feature/login-fix")).toBe(true);
    for (const bad of ["", "-x", "a b", "a..b", "x.lock", "a:b", "a~1", "end/"]) expect(validBranch(bad)).toBe(false);
  });

  it("suggests only at the end of what was typed", () => {
    expect(suggestHere("  fmt.Pr", 8)).toBe(true);
    expect(suggestHere("call(x)", 6)).toBe(true);
    expect(suggestHere("foo bar", 3)).toBe(false);
    expect(suggestHere("    ", 4)).toBe(false);
  });
});
