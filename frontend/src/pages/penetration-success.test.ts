import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

// The "mapping is created and works" panel stayed after the mapping was
// deleted (found in acceptance, r390).
describe("tunnel success panel", () => {
  it("closes once its mapping, seen in the list, is gone", () => {
    const page = readFileSync("src/pages/penetration-page.tsx", "utf8");
    expect(page).toMatch(/if \(listed\.includes\(created\.id\)\) seenListed\.current = true;\s*else if \(seenListed\.current\) onClose\(\);/);
    expect(page).toContain("listed={listedIds}");
  });
});
