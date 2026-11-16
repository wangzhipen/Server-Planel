import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import { removeSiteBackups } from "@/pages/website-backup";

const deleted: string[] = [];
vi.mock("@/api/v8", () => ({
  v8Api: {
    listBackupPolicies: async () => ({ policies: [
      { id: "p1", source: { kind: "files", hostId: "h1", id: "site-sp-test.local", path: "/var/www/sp-test.local" } },
      { id: "p2", source: { kind: "files", hostId: "h1", id: "site-other.local", path: "/var/www/other.local" } },
      { id: "p3", source: { kind: "files", hostId: "h2", id: "site-sp-test.local", path: "/var/www/sp-test.local" } },
    ] }),
    deleteBackupPolicy: async (id: string) => { deleted.push(id); },
  },
}));

// The page module is imported statically (vi.mock is hoisted above it): an
// import inside the test counted against its 5 s limit and timed out in CI.
// Deleting a site left its daily backup policy behind (found in acceptance, r390).
describe("deleting a site", () => {
  it("deletes only that site's backup policies on that host", async () => {
    expect(await removeSiteBackups("h1", "sp-test.local", "/var/www/sp-test.local/")).toBe(1);
    expect(deleted).toEqual(["p1"]);
  });
  it("says so in the dialog and does it after the site is gone", () => {
    const page = readFileSync("src/pages/operations/product-website-page.tsx", "utf8");
    expect(page).toContain('t("siteDelete.backups")');
    expect(page.indexOf("await call(pending.action")).toBeLessThan(page.indexOf("await removeSiteBackups("));
  });
});
