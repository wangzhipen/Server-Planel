import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { createTranslator, loadLanguage } from "@/i18n";

// The dictionaries are ~70 KB each; a static import puts one back into the
// entry script every visit downloads (scripts/bundle-budget.mjs).
describe("dictionary loading", () => {
  const source = readFileSync(join(process.cwd(), "src", "i18n", "index.ts"), "utf8");

  it("keeps both dictionaries out of the entry script", () => {
    expect(source).not.toMatch(/^import\s+(?!type\b)[^;]*from\s+["']\.\/(zh-CN|en-US)["']/m);
    expect(source).toContain('import("./zh-CN")');
    expect(source).toContain('import("./en-US")');
  });

  it("loads each language on request", async () => {
    await loadLanguage("zh-CN");
    await loadLanguage("en-US");
    expect(createTranslator("zh-CN")("nav.dashboard.label")).toBe("总览");
    expect(createTranslator("en-US")("nav.dashboard.label")).toBe("Overview");
  });
});
