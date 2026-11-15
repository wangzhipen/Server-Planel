import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

// Deletes that cannot be undone ask first everywhere; removing the client's
// synced settings and an AI memory were one click (item 5 of the r391
// optimisation list, alongside B13's Compose down).
describe("deletes that cannot be undone", () => {
  const before = (file: string, call: string) => {
    const source = readFileSync(file, "utf8");
    const at = source.indexOf(call);
    expect(at).toBeGreaterThan(0);
    return source.slice(Math.max(0, at - 400), at);
  };
  it("ask before removing the synced settings", () => {
    expect(before("src/desktop/client-sync.tsx", 'await v8Api.call("DELETE", PATH)')).toMatch(/await confirm\(t\("clientSync\.removeAsk"\)/);
  });
  it("ask before deleting an AI memory", () => {
    expect(before("src/pages/ai/use-ai-conversation.tsx", "await v8Api.deleteAIMemory(id)")).toMatch(/await confirm\(t\("aiMemory\.removeAsk"\)/);
  });
});
