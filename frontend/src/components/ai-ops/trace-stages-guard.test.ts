import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { stageLabel } from "./traces-tab";

// Every step the AI service writes into a trace reads as words in the trace
// view (provider_unknown_tool was shown as is).
function serverStages() {
  const dir = join(__dirname, "..", "..", "..", "..", "internal", "ai");
  const stages = new Set<string>();
  for (const name of readdirSync(dir)) {
    if (!name.endsWith(".go") || name.endsWith("_test.go")) continue;
    const source = readFileSync(join(dir, name), "utf8");
    for (const match of source.matchAll(/Stage:\s*"([a-z_]+)"/g)) stages.add(match[1]);
    for (const match of source.matchAll(/emitProviderTrace\(ctx, started, "([a-z_]+)"\)/g)) stages.add(match[1]);
    // Local helpers that record a step by name (stream.go's spent, the HTTP trace's emit).
    for (const match of source.matchAll(/\b(?:spent|emit)\("([a-z_]+)"\)/g)) stages.add(match[1]);
  }
  return [...stages];
}

describe("AI trace stage labels", () => {
  it("labels every stage the AI service records", () => {
    const stages = serverStages();
    expect(stages.length).toBeGreaterThan(5);
    expect(stages.filter((stage) => !stageLabel(stage))).toEqual([]);
  });
  it("reads an HTTP status stage and leaves unknown codes unlabelled", () => {
    expect(stageLabel("provider_http_429")?.[0]).toBe("模型返回 HTTP 429");
    expect(stageLabel("provider_http_abc")).toBeUndefined();
  });
});
