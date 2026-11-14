import { describe, expect, it } from "vitest";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) return sources(path);
    return /\.tsx?$/.test(name) && !/\.test\.tsx?$/.test(name) ? [path] : [];
  });
}

describe("pages that follow their own host", () => {
  it("only pull the global host selection while they are in front", () => {
    // In the client, services or processes kept open for web02 in a
    // background tab pulled every other page back to web02.
    const offenders = sources(join(process.cwd(), "src", "pages")).filter((path) => {
      const text = readFileSync(path, "utf8");
      return /setSelectedHostId\(preferredHostId/.test(text) && !/useWorkbench(Focused|Visible)\(\)/.test(text);
    });
    expect(offenders).toEqual([]);
  });
});
