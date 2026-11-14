import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// A hand-made underlined tab (border-b-2 pulled down with -mb-px) inside a
// scrolling row loses half of its line to the row's clipping; the security
// center's underline was barely visible in the client. Rows use NavTabs.
describe("underlined tab rows", () => {
  it("use NavTabs instead of a hand-made bottom border", () => {
    const offenders: string[] = [];
    const walk = (dir: string) => {
      for (const name of readdirSync(dir)) {
        const path = join(dir, name);
        if (statSync(path).isDirectory()) walk(path);
        else if (name.endsWith(".tsx") && !path.replace(/\\/g, "/").endsWith("components/ui/nav-tabs.tsx")) {
          const source = readFileSync(path, "utf8");
          if (/role="tab"/.test(source) && /"[^"]*-mb-px[^"]*border-b-2/.test(source)) offenders.push(path);
        }
      }
    };
    walk(join(__dirname, "..", ".."));
    expect(offenders).toEqual([]);
  });
});
