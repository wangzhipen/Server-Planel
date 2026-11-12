import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { beforeAll, describe, expect, it } from "vitest";
import { createTranslator, loadLanguage } from "@/i18n";

// Page dictionaries register themselves when their page loads; load them all.
import.meta.glob("./pages/*.ts", { eager: true });

beforeAll(() => loadLanguage("en-US"));

function sourceFiles(root: string): string[] {
  return readdirSync(root, { withFileTypes: true }).flatMap((entry) => {
    const path = join(root, entry.name);
    if (entry.isDirectory()) return sourceFiles(path);
    return /\.(ts|tsx)$/.test(entry.name) && !entry.name.endsWith(".test.ts")
      ? [path]
      : [];
  });
}

describe("translation key completeness", () => {
  it("has a zh-CN and en-US value for every static t() call", () => {
    const root = join(process.cwd(), "src");
    const keys = new Map<string, string>();
    const call = /\bt\(\s*["']([^"']+)["']/g;
    for (const file of sourceFiles(root)) {
      const content = readFileSync(file, "utf8");
      for (const match of content.matchAll(call))
        keys.set(match[1], relative(root, file));
    }
    const missing: string[] = [];
    for (const [key, file] of keys) {
      if (createTranslator("zh-CN")(key) === key)
        missing.push(`zh-CN:${key} (${file})`);
      if (createTranslator("en-US")(key) === key)
        missing.push(`en-US:${key} (${file})`);
    }
    expect(missing).toEqual([]);
  });
});
