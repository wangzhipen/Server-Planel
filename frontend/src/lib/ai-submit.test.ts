import { describe, expect, it } from "vitest";
import { canSubmitAIChat, optionalAIHostId } from "@/lib/ai-submit";

describe("AI chat submission readiness", () => {
  it("allows provider-backed general chat without a host capability result", () => {
    expect(canSubmitAIChat("hello", { id: "provider-1" })).toBe(true);
  });

  it("rejects empty input or a missing provider", () => {
    expect(canSubmitAIChat("   ", { id: "provider-1" })).toBe(false);
    expect(canSubmitAIChat("hello", undefined)).toBe(false);
  });

  it("does not add an implicit host scope to general AI requests", () => {
    expect(optionalAIHostId("   ")).toEqual({});
    expect(optionalAIHostId(" host-1 ")).toEqual({ hostId: "host-1" });
  });
});
