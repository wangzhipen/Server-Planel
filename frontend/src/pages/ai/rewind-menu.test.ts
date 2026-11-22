import { describe, expect, it } from "vitest";
import { rewindRequest } from "@/pages/ai/rewind-menu";
import { editedPlan } from "@/pages/ai/plan-card";

describe("going back and the edited plan", () => {
  it("asks for files, the conversation or both", () => {
    expect(rewindRequest("both", { messageId: "m1", requestId: "r1" })).toEqual({ messageId: "m1", files: true, conversation: true });
    expect(rewindRequest("files", { requestId: "r1" })).toEqual({ requestId: "r1", files: true, conversation: false });
    expect(rewindRequest("conversation", { messageId: "m1" })).toEqual({ messageId: "m1", files: false, conversation: true });
  });
  it("sends a plan only when the person changed it", () => {
    expect(editedPlan("1. a", null)).toBeUndefined();
    expect(editedPlan("1. a", " 1. a \n")).toBeUndefined();
    expect(editedPlan("1. a", "   ")).toBeUndefined();
    expect(editedPlan("1. a", "1. a\n2. b")).toBe("1. a\n2. b");
  });
});
