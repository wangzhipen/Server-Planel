import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// After 结束 failed on the host, the confirmation stayed open over the error
// (found in acceptance, r390).
describe("process terminate dialog", () => {
  it("closes after a failed attempt as well as a successful one", () => {
    const source = readFileSync(join(__dirname, "processes-page.tsx"), "utf8").replace(/\r\n/g, "\n");
    const start = source.indexOf("async function terminate()");
    const body = source.slice(start, source.indexOf("return (", start));
    const closed = body.indexOf("setSelected(null);");
    expect(closed).toBeGreaterThan(body.indexOf("confirm: true"));
    expect(closed).toBeLessThan(body.indexOf("if (ok)"));
    expect(body).not.toMatch(/if \(ok\) \{[^}]*setSelected\(null\)/);
  });
});
