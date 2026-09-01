import { describe, expect, it } from "vitest";
import { canSubmitAIChat } from "@/lib/ai-submit";

describe("AI chat submission readiness", () => {
  it("allows provider-backed general chat without a host capability result", () => {
    expect(canSubmitAIChat("hello", { id: "provider-1" })).toBe(true);
  });

  it("rejects empty input or a missing provider", () => {
    expect(canSubmitAIChat("   ", { id: "provider-1" })).toBe(false);
    expect(canSubmitAIChat("hello", undefined)).toBe(false);
  });
});
