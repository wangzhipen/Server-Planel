import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

// Dialogs and drawers size themselves to the visible page (--panel-viewport-height),
// which in the Windows client leaves out the title bar and status bar. A
// height in vh measures the whole window, so the dialog's bottom ran under the
// status bar.
function sources(root: string): string[] {
  return readdirSync(root, { withFileTypes: true }).flatMap((entry) => {
    const path = join(root, entry.name);
    if (entry.isDirectory()) return sources(path);
    return /\.tsx$/.test(entry.name) && !/\.test\.tsx$/.test(entry.name) ? [path] : [];
  });
}

describe("dialog heights", () => {
  it("are not set in vh on DialogContent or DrawerContent", () => {
    const root = join(process.cwd(), "src");
    const found = sources(root).flatMap((file) => {
      const text = readFileSync(file, "utf8");
      return [...text.matchAll(/<(?:Dialog|Drawer)Content\b[^>]*className="([^"]*)"/g)]
        .filter((match) => /\b(?:max-)?h-\[\d+d?vh\]/.test(match[1]))
        .map(() => relative(root, file).split("\\").join("/"));
    });
    expect(found).toEqual([]);
  });
});
