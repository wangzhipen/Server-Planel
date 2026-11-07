import { describe, expect, it } from "vitest";
import { pickLanguage } from "./agent-diagnose";

describe("pickLanguage", () => {
  it("picks the half for the current language", () => {
    expect(pickLanguage("在线 / Online", "zh-CN")).toBe("在线");
    expect(pickLanguage("在线 / Online", "en-US")).toBe("Online");
    expect(pickLanguage("a / b / c", "en-US")).toBe("b / c");
    expect(pickLanguage("plain", "en-US")).toBe("plain");
  });
});
