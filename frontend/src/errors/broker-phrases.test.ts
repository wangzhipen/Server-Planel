import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { beforeAll, describe, expect, it } from "vitest";
import { chineseErrorPhrases } from "@/errors/english-phrases";
import { errorMessage } from "@/errors";
import { createTranslator, loadLanguage } from "@/i18n";

beforeAll(() => loadLanguage("en-US"));

// The Docker broker's English project errors reached the Chinese interface as
// they were ("Managed project data could not be removed"), found in
// acceptance, r390. Every failure("...") it can send has Chinese.
describe("Docker broker errors", () => {
  const dir = "../internal/dockerbroker";
  const messages = new Set<string>();
  for (const name of readdirSync(dir)) {
    if (!name.endsWith(".go") || name.endsWith("_test.go")) continue;
    for (const match of readFileSync(join(dir, name), "utf8").matchAll(/failure\("([^"]+)"/g)) messages.add(match[1]);
  }

  it("each read in Chinese", () => {
    expect(messages.size).toBeGreaterThan(30);
    const untranslated = [...messages].filter((message) => /[A-Za-z]{3,}/.test(chineseErrorPhrases(message).replace(/CPU/g, "")));
    expect(untranslated).toEqual([]);
  });

  it("is shown in Chinese under a Chinese heading and kept in English otherwise", () => {
    const error = Object.assign(new Error("Managed project data could not be removed"), { code: "CONFLICT" });
    expect(errorMessage(error, createTranslator("zh-CN"))).not.toMatch(/Managed project/);
    expect(errorMessage(error, createTranslator("en-US"))).toMatch(/Managed project data could not be removed/);
  });
});
