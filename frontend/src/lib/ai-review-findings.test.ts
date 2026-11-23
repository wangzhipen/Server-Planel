import { describe, expect, it } from "vitest";
import { findingPlace, fixAllPrompt, fixPrompt, parseReview, type FixWords } from "./ai-review-findings";

const words: FixWords = { one: "Fix this:", all: "Fix these:", severity: { high: "High", medium: "Medium", low: "Low" } };

describe("review findings", () => {
  it("reads the result and orders it by severity", () => {
    const review = parseReview({ result: { scope: "uncommitted", summary: "two issues", findings: [
      { severity: "low", title: "naming" },
      { severity: "high", title: "SQL injection", file: "db.go", line: 12, fix: "use a placeholder" },
      { severity: "bogus", title: "odd" },
      { severity: "medium", title: "" },
    ] } });
    expect(review?.findings.map((item) => item.title)).toEqual(["SQL injection", "naming", "odd"]);
    expect(review?.counts).toEqual({ high: 1, medium: 0, low: 2 });
    expect(review?.scope).toBe("uncommitted");
    expect(parseReview({ other: 1 })).toBeNull();
  });

  it("writes the fix messages", () => {
    const review = parseReview({ findings: [{ severity: "high", title: "SQL injection", file: "db.go", line: 12, detail: "user input in query", fix: "use a placeholder" }, { severity: "low", title: "naming" }] })!;
    expect(findingPlace(review.findings[0])).toBe("db.go:12");
    expect(fixPrompt(review.findings[0], words)).toBe("Fix this:\n\n[High] db.go:12 SQL injection\nuser input in query\n→ use a placeholder");
    const all = fixAllPrompt(review.findings, words);
    expect(all).toContain("1. [High] db.go:12 SQL injection");
    expect(all).not.toContain("naming");
  });
});
