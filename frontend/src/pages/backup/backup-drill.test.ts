import { describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { createTranslator } from "@/i18n";
import "@/i18n/pages/backup-drill";

// Every key the drill runner and the manifest checks write (Go:
// internal/restoredrill/runner.go, internal/backupcenter/manifest.go) and
// every skip reason and status has text in both languages.
const goSources = ["../internal/restoredrill/runner.go", "../internal/backupcenter/manifest.go"].map((file) => readFileSync(file, "utf8")).join("\n");

describe("restore drills (design V)", () => {
  it("names every step the server writes, in both languages", () => {
    const keys = new Set<string>();
    for (const match of goSources.matchAll(/Key: "([a-zA-Z]+)"/g)) keys.add(match[1]);
    for (const match of goSources.matchAll(/s\.begin\("([a-zA-Z]+)"/g)) keys.add(match[1]);
    for (const match of goSources.matchAll(/step\.Key(?:, step\.Detail)? = "([a-zA-Z]+)"/g)) keys.add(match[1]);
    for (const match of goSources.matchAll(/step\.OK, step\.Key = true, "([a-zA-Z]+)"/g)) keys.add(match[1]);
    expect(keys.size).toBeGreaterThan(20);
    for (const language of ["zh-CN", "en-US"] as const) {
      const t = createTranslator(language);
      for (const key of keys) expect(t(`backupDrill.step_${key}`), key).not.toBe(`backupDrill.step_${key}`);
    }
  });

  it("explains every skip and status", () => {
    const skips = [...goSources.matchAll(/Skip[A-Za-z]+\s+= "([a-z_]+)"/g)].map((match) => match[1]);
    expect(skips.length).toBe(9);
    for (const language of ["zh-CN", "en-US"] as const) {
      const t = createTranslator(language);
      for (const skip of skips) expect(t(`backupDrill.skip_${skip}`)).not.toBe(`backupDrill.skip_${skip}`);
      for (const status of ["running", "passed", "failed", "cancelled", "skipped"]) expect(t(`backupDrill.status_${status}`)).not.toBe(`backupDrill.status_${status}`);
    }
    const en = createTranslator("en-US");
    expect(en("backupDrill.step_rowsOff", { n: 1, tables: "orders 10 → 2" })).toBe("Rows off by more than ±5% in 1 tables: orders 10 → 2");
    expect(en("backupDrill.realRestored", { days: 3 })).toBe("Really restored · 3 days ago");
  });
});
