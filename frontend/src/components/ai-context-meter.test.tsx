import { describe, expect, it } from "vitest";
import { contextUsageFrom } from "@/components/ai-context-meter";

describe("context meter", () => {
  it("reads the context event and ignores ones without a working size", () => {
    expect(contextUsageFrom({ tokens: 42000, window: 200000, working: 133616, compactions: 1, notes: 3 })).toEqual({ tokens: 42000, window: 200000, working: 133616, compactions: 1, notes: 3 });
    expect(contextUsageFrom({ tokens: 10 })).toBeNull();
    expect(contextUsageFrom(null)).toBeNull();
  });
});
