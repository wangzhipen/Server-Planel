import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// Listing a folder (after a delete, a rename or going elsewhere) drops the
// search results; the search box has to be emptied with them, or it keeps
// showing a term that no longer filters anything (found in acceptance, r389).
describe("file search reset", () => {
  it("empties the search box wherever listing drops the search", () => {
    const source = readFileSync(join(__dirname, "use-file-session.ts"), "utf8");
    const lines = source.split(/\r?\n/).filter((line) => line.includes("setSearch(null)"));
    expect(lines.length).toBeGreaterThan(0);
    for (const line of lines) expect(line).toContain('setSearchDraft("")');
  });
});
