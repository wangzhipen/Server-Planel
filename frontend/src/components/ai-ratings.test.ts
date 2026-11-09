import { describe, expect, it } from "vitest";
import { helpfulShare } from "./ai-usage-panel";
import { ratingKey } from "@/pages/ai-assistant-page";

describe("answer ratings", () => {
  it("shares helpful answers as a whole percentage", () => {
    expect(helpfulShare(3, 1)).toBe(75);
    expect(helpfulShare(0, 0)).toBeNull();
  });
  it("keys a rating by the stored answer, else by its turn", () => {
    expect(ratingKey({ messageId: "m1", requestId: "r1" })).toBe("m1");
    expect(ratingKey({ requestId: "r1" })).toBe("request:r1");
    expect(ratingKey({})).toBe("");
  });
});
