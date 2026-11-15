import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// Saving a new interface language confirmed it in the old one ("Saved" after
// switching to Chinese), because the page's own translator still belonged to
// the language being left (found in acceptance, r390).
describe("interface preferences save", () => {
  it("confirms in the language just chosen", () => {
    const source = readFileSync(join(__dirname, "settings-page.tsx"), "utf8");
    const line = source.split(/\r?\n/).find((item) => item.includes("setLanguage(languageDraft)"));
    expect(line).toBeDefined();
    expect(line).toContain('createInlineTranslator(languageDraft)("已保存", "Saved")');
  });
});
