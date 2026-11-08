import { describe, expect, it } from "vitest";
import { migrationBundle, tally, type MigrationHost } from "./panel-migration";

describe("panel migration", () => {
  const bundles = [
    { name: "panel-backup-20261109T010000Z.tar.gz", size: 1, createdAt: "2026-11-09T01:00:00Z" },
    { name: "panel-backup-20261109T030000Z.tar.gz", size: 1, createdAt: "2026-11-09T03:00:00Z" },
    { name: "panel-backup-20261109T020000Z.tar.gz", size: 1, createdAt: "2026-11-09T02:00:00Z" },
  ];
  it("uses only a backup made after the migration started", () => {
    expect(migrationBundle(bundles, "2026-11-09T01:30:00Z")?.name).toBe("panel-backup-20261109T030000Z.tar.gz");
    expect(migrationBundle(bundles, "2026-11-09T04:00:00Z")).toBeUndefined();
    expect(migrationBundle(bundles, undefined)).toBeUndefined();
  });
  it("counts hosts by outcome", () => {
    const host = (state: string): MigrationHost => ({ hostId: state, hostName: state, platform: "linux", state, at: "" });
    expect(tally(["switched", "staged", "waiting", "offline", "failed", "expired", "unknown", "ssh", "local", "skipped"].map(host))).toEqual({ switched: 1, pending: 3, failed: 3, other: 3 });
  });
});
