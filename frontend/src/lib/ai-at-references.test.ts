import { describe, expect, it } from "vitest";
import { AT_TOTAL_LIMIT, atFolder, atQuery, lastError, placeReference, referenceBlock, tail, withReferences, type ReferenceWords } from "@/lib/ai-at-references";

const words: ReferenceWords = { file: "File {label}", dir: "Folder {label}", terminal: "Terminal {label}", error: "Error {label}", partial: "(start only)", tooLong: "(more left out)" };

describe("ai-at-references", () => {
  it("finds the @word before the caret", () => {
    expect(atQuery("look at @src/ma", 15)).toEqual({ query: "src/ma", start: 8 });
    expect(atQuery("@", 1)).toEqual({ query: "", start: 0 });
    expect(atQuery("mail me@example.com", 19)).toBeNull();
    expect(atQuery("look at @src now", 16)).toBeNull();
    expect(atQuery("a @x b", 4)).toEqual({ query: "x", start: 2 });
  });

  it("splits the folder from the name being typed", () => {
    expect(atFolder("")).toEqual({ dir: ".", name: "" });
    expect(atFolder("src/comp")).toEqual({ dir: "src", name: "comp" });
    expect(atFolder("./src/")).toEqual({ dir: "src", name: "" });
  });

  it("puts the picked label in place of the query", () => {
    expect(placeReference("see @sr and more", 4, 7, "src/main.go")).toEqual({ text: "see @src/main.go and more", caret: 17 });
  });

  it("finds the last error", () => {
    expect(lastError([
      { role: "tool", tool: { toolName: "ws_exec", status: "error", result: { error: "exit 1: test failed" } } },
      { role: "assistant", content: "ok" },
    ])).toBe("ws_exec: exit 1: test failed");
    expect(lastError([{ role: "assistant", content: "boom", failed: true }])).toBe("boom");
    expect(lastError([{ role: "assistant", content: "fine" }])).toBe("");
  });

  it("formats and bounds the attachments", () => {
    const block = referenceBlock({ kind: "file", workspaceId: "w", path: "a.go", label: "a.go" }, "package main", true, words);
    expect(block).toBe("File @a.go (start only):\n```go\npackage main\n```");
    expect(referenceBlock({ kind: "error", text: "x", label: "Last error" }, "has ``` inside", false, words)).toContain("````\nhas ``` inside\n````");
    expect(withReferences("hi", [], words.tooLong)).toBe("hi");
    const big = "x".repeat(AT_TOTAL_LIMIT);
    expect(withReferences("hi", ["one", big], words.tooLong)).toBe("hi\n\none\n\n(more left out)");
  });

  it("keeps the end of a long output from a line start", () => {
    expect(tail("short", 10)).toEqual({ text: "short", truncated: false });
    expect(tail("line one\nline two\nline three", 15)).toEqual({ text: "line three", truncated: true });
  });
});
