import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

// Chinese text that is data rather than UI copy: matching keywords for
// model/server output, prompts sent to the model, and the language's own name.
const ALLOWED: Record<string, RegExp> = {
  "components/header.tsx": /^中文$/,
  "lib/ai-retry.ts": /./,
  "lib/host-import.ts": /./,
  "pages/ai-assistant-page.tsx": /^\[操作结果\]$|^错误：|^执行\$\{ok|^执行失败。错误：|^已生成待确认的操作|^\[已获取 /,
  "pages/deployments-page.tsx": /^恢复失败$/,
  "pages/diagnostic-page.tsx": /./,
  "pages/operations-pages.tsx": /^每天 |^每分钟$|^无法解析，仍可编辑$/,
};

const CJK = /[\u4e00-\u9fff]/;
const LITERAL = String.raw`(?:"(?:\\.|[^"\\])*"|\x60[^\x60]*\x60|'(?:\\.|[^'\\])*')`;
const BILINGUAL_CALL = new RegExp(String.raw`(?:\btx|\blocalize)\(\s*` + LITERAL + String.raw`\s*,\s*` + LITERAL, "g");
const PAIR = /\[\s*"[^"\n]*"\s*,\s*"[^"\n]*"\s*\]|"[^"\n]*"\s*,\s*en:\s*"[^"\n]*"/g;
const SEGMENT = /"((?:\\.|[^"\\\n])*)"|`((?:\\.|[^`\\])*)`|(?<=[>}])([^<>{}"`]*)(?=[<{])/g;

function sourceFiles(root: string): string[] {
  return readdirSync(root, { withFileTypes: true }).flatMap((entry) => {
    const path = join(root, entry.name);
    if (entry.isDirectory()) return entry.name === "i18n" ? [] : sourceFiles(path);
    return /\.(ts|tsx)$/.test(entry.name) && !/\.test\.tsx?$/.test(entry.name) ? [path] : [];
  });
}

describe("bilingual UI copy", () => {
  it("has no hard-coded Chinese outside tx()/localize(), [zh, en] pairs or { …, en } entries", () => {
    const root = join(process.cwd(), "src");
    const found: string[] = [];
    for (const file of sourceFiles(root)) {
      const name = relative(root, file).replace(/\\/g, "/");
      const source = readFileSync(file, "utf8")
        .replace(BILINGUAL_CALL, "")
        .replace(PAIR, "")
        .replace(/^\s*(\/\/|\*|\/\*).*$/gm, "");
      for (const match of source.matchAll(SEGMENT)) {
        const text = (match[1] ?? match[2] ?? match[3] ?? "").trim();
        if (CJK.test(text) && !ALLOWED[name]?.test(text)) found.push(`${name}: ${text.slice(0, 60)}`);
      }
    }
    expect(found).toEqual([]);
  });
});
