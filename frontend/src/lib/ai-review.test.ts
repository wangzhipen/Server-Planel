import { describe, expect, it } from "vitest";
import { hunkLine, parseStaged, pickedBlocks, rewindCounts } from "@/lib/ai-review";

const sample = {
  success: true,
  result: {
    workspaceId: "ws1",
    staged: [
      { id: "stg_1", path: "src/a.go", kind: "edit", conversationId: "c1", added: 2, removed: 1, hunks: [{ index: 0, line: 3, lines: ["  x", "- y", "+ Y"] }, { index: 1, line: 9, lines: ["+ z"] }] },
      { id: "stg_2", path: "b.md", kind: "create", conversationId: "c2", added: 4, removed: 0, hunks: [] },
      { path: "no-id" },
    ],
  },
};

describe("ai review", () => {
  it("parses staged edits and keeps the conversation's", () => {
    expect(parseStaged(sample).map((file) => file.id)).toEqual(["stg_1", "stg_2"]);
    const files = parseStaged(sample, "c1");
    expect(files).toHaveLength(1);
    expect(files[0].hunks[1]).toEqual({ index: 1, line: 9, lines: ["+ z"] });
    expect(parseStaged(null)).toEqual([]);
  });
  it("reads block lines", () => {
    expect(hunkLine("+ new")).toEqual({ kind: "add", text: "new" });
    expect(hunkLine("- old")).toEqual({ kind: "remove", text: "old" });
    expect(hunkLine("  same")).toEqual({ kind: "context", text: "same" });
  });
  it("sends blocks only for a partial accept", () => {
    const [file] = parseStaged(sample, "c1");
    expect(pickedBlocks(file, undefined)).toBeUndefined();
    expect(pickedBlocks(file, new Set([0, 1]))).toBeUndefined();
    expect(pickedBlocks(file, new Set([1]))).toEqual([1]);
    expect(pickedBlocks(file, new Set([7, 0]))).toEqual([0]);
  });
  it("counts what a rewind restored", () => {
    expect(rewindCounts([{ workspaceId: "a", result: { restored: [1, 2], skipped: [3] } }, { workspaceId: "b", error: "x" }])).toEqual({ restored: 2, skipped: 1 });
    expect(rewindCounts(undefined)).toEqual({ restored: 0, skipped: 0 });
  });
});
