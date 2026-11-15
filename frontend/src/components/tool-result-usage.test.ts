import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// Module pages showed an action's result as the AI tool card's raw fields
// (Compose, found in acceptance, r390). The card is for AI tool results; a
// page may only keep it folded away under its own result view.
describe("tool result card", () => {
  it("is used only by the AI chat and folded under page result views", () => {
    const files: string[] = [];
    const walk = (dir: string) => {
      for (const name of readdirSync(dir)) {
        const path = join(dir, name);
        if (statSync(path).isDirectory()) walk(path);
        else if (name.endsWith(".tsx") && !name.includes(".test.")) files.push(path.split("\\").join("/"));
      }
    };
    walk("src");
    const users = files.filter((path) => readFileSync(path, "utf8").includes("<ToolResultRenderer"));
    expect(users.sort()).toEqual(["src/components/ai-message/result-card.tsx", "src/pages/compose-result.tsx"]);
    expect(readFileSync("src/pages/compose-result.tsx", "utf8")).toMatch(/<details[\s\S]*<ToolResultRenderer/);
  });
});
