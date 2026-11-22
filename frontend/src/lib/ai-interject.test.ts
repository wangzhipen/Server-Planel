import { describe, expect, it } from "vitest";
import { interjectionId, interjectionText, leftoverText } from "@/lib/ai-interject";

describe("ai interjections", () => {
  it("reads a stored interjection", () => {
    expect(interjectionText({ id: "ij_1", text: "也看看磁盘" })).toBe("也看看磁盘");
    expect(interjectionId({ id: "ij_1", text: "x" })).toBe("ij_1");
    expect(interjectionText(null)).toBe("");
  });
  it("sends what was not read once every message reached the panel", () => {
    expect(leftoverText([])).toBeNull();
    expect(leftoverText([{ key: "a", content: "one", urgent: false }])).toBeNull();
    expect(leftoverText([{ key: "a", id: "ij_1", content: "one", urgent: false }, { key: "b", late: true, content: "two", urgent: true }])).toBe("one\n\ntwo");
  });
});
