import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";

const deleted: string[] = [];
vi.mock("@/api/v8", () => ({
  v8Api: {
    listBackupPolicies: async () => ({ policies: [
      { id: "p1", source: { kind: "database", hostId: "h1", engine: "mysql", database: "shop" } },
      { id: "p2", source: { kind: "database", hostId: "h1", engine: "mysql", database: "blog" } },
      { id: "p3", source: { kind: "database", hostId: "h2", engine: "mysql", database: "shop" } },
      { id: "p4", source: { kind: "database", hostId: "h1", engine: "postgresql", database: "shop" } },
    ] }),
    deleteBackupPolicy: async (id: string) => { deleted.push(id); },
  },
}));

// Deleting a database left its daily backup policy failing every night
// (the same gap as B16 for websites, found in acceptance, r390).
describe("deleting a database", () => {
  it("deletes only that database's backup policies on that host and engine", async () => {
    const { removeDatabaseBackups } = await import("@/pages/backup-defaults");
    expect(await removeDatabaseBackups("h1", "mysql", "shop")).toBe(1);
    expect(deleted).toEqual(["p1"]);
  });
  it("says so and does it only after the database is gone", () => {
    const page = readFileSync("src/pages/database/database-management-page.tsx", "utf8");
    expect(page).toContain('t("databaseDelete.policies")');
    expect(page.indexOf("v8Api.deleteDatabase(")).toBeLessThan(page.indexOf("await removeDatabaseBackups("));
  });
});
