import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { statusLabel, statusText } from "./status";
import { createTranslator } from "./index";

// Pages showed status values as the server stored them ("cancelled",
// "critical", "unhealthy") in the Chinese interface (found in acceptance, r390).
describe("status words", () => {
  const t = createTranslator("zh-CN");
  it("names known values and keeps unknown ones", () => {
    expect(statusText("cancelled", t)).toBe("已取消");
    expect(statusText("critical", t)).not.toBe("critical");
    expect(statusText("expired", t)).toBe("已过期");
    expect(statusText("Bound", t)).toBe("Bound");
    expect(statusText("", t)).toBe("");
  });

  it("does not read unhealthy as healthy", () => {
    expect(statusLabel("unhealthy", t)).toBe("不健康");
    expect(statusLabel("healthy", t)).not.toBe("不健康");
  });

  it("is used for status badges", () => {
    const files: string[] = [];
    const walk = (dir: string) => {
      for (const name of readdirSync(dir)) {
        const path = join(dir, name);
        if (statSync(path).isDirectory()) { if (name !== "generated") walk(path); }
        else if (name.endsWith(".tsx") && !name.includes(".test.") && name !== "dev-components.tsx") files.push(path);
      }
    };
    walk("src");
    // A badge holding item.state, item.status, item.severity or item.health as it is; HTTP status numbers are fine.
    const raw = /<Badge[^>]*>\{(?!probe\.median\.status)[\w.?]+\.(?:state|status|severity|health)\}<\/Badge>/;
    expect(files.filter((path) => raw.test(readFileSync(path, "utf8")))).toEqual([]);
  });
});
