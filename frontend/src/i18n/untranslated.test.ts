import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

// Chinese text that is data rather than UI copy: matching keywords for
// model/server output, prompts sent to the model, and the language's own name.
const ALLOWED: Record<string, RegExp> = {
  "components/header.tsx": /^中文$/,
  "lib/ai-retry.ts": /./,
  // The server's own summary line for a file change (internal/aitools/config.go).
  "lib/ai-file-proposals.ts": /^新建文件$/,
  "lib/host-import.ts": /./,
  // The task name the security batch gives an Agent rollout (internal/security BatchActions).
  "lib/pending.ts": /^升级 Agent 到面板版本$/,
  // Notes the assistant sends the model, not UI copy.
  "pages/ai/transcript.ts": /^\[操作结果\]$|^已生成待确认的操作|^\[已获取 |^（客户端工具结果：$|^工具$|用户框选的截图|待我确认|^。执行失败：$|^。已执行$/,
  "pages/deployments/shared.tsx": /^恢复失败$/,
  "pages/diagnostic-page.tsx": /./,
  // Matching the Chinese half of stored server text (runbook step errors, "中文 / English" names).
  "pages/task-format.ts": /^检查未通过$|^退出码$|^const embeddedPair = |^明显高于平常$|^磁盘预计 \$1 天后写满$|^已恢复正常$/,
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
