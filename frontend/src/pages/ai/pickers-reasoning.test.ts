import { describe, expect, it } from "vitest";
import { showsReasoningEffort } from "@/pages/ai/pickers";

describe("showsReasoningEffort", () => {
  it("shows the reasoning level with Deep thinking", () => {
    expect(showsReasoningEffort("deep", "")).toBe(true);
  });
  it("hides it in Fast and Standard while it follows the mode", () => {
    expect(showsReasoningEffort("fast", "")).toBe(false);
    expect(showsReasoningEffort("standard", "")).toBe(false);
  });
  it("keeps a chosen level visible in any mode, so it is never applied unseen", () => {
    expect(showsReasoningEffort("fast", "high")).toBe(true);
    expect(showsReasoningEffort("standard", "low")).toBe(true);
  });
});
