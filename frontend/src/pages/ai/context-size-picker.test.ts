import { describe, expect, it } from "vitest";
import { contextSizeLabel, DEFAULT_CONTEXT_WINDOW, normalizeContextWindow, parseCustomContext } from "@/pages/ai/context-size-picker";

describe("context size", () => {
  it("defaults to one million tokens and keeps automatic", () => {
    expect(normalizeContextWindow(undefined)).toBe(DEFAULT_CONTEXT_WINDOW);
    expect(normalizeContextWindow("junk")).toBe(DEFAULT_CONTEXT_WINDOW);
    expect(normalizeContextWindow(0)).toBe(0);
    expect(normalizeContextWindow(100)).toBe(8_000);
    expect(normalizeContextWindow(1e12)).toBe(100_000_000);
    expect(parseCustomContext("100000")).toBe(100_000_000);
  });
  it("reads a custom size in thousands", () => {
    expect(parseCustomContext("300")).toBe(300_000);
    expect(parseCustomContext("")).toBeNull();
    expect(parseCustomContext("-5")).toBeNull();
  });
  it("labels sizes", () => {
    expect(contextSizeLabel(1_000_000)).toBe("1M");
    expect(contextSizeLabel(1_500_000)).toBe("1.5M");
    expect(contextSizeLabel(256_000)).toBe("256K");
    expect(contextSizeLabel(100_000_000)).toBe("100M");
  });
});
