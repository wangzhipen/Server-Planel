import { describe, expect, it } from "vitest";
import { covered, policyFor, volumeMatters, type Found } from "./missing-scan";

const site: Found = { kind: "site", hostId: "h", name: "a.com", path: "/var/www/a.com/" };
const database: Found = { kind: "database", hostId: "h", name: "app", engine: "mysql", port: 3306, credentialId: "c" };
const volume: Found = { kind: "volume", hostId: "h", name: "data", path: "/var/lib/docker/volumes/data/_data", usedBy: ["web"], size: "" };
const files = (path: string, more = {}) => ({ kind: "files", hostId: "h", path, includes: [], excludes: [], ...more });

describe("what a backup covers", () => {
  it("counts the folder itself and whole parent folders only", () => {
    expect(covered(site, [])).toBe(false);
    expect(covered(site, [files("/var/www/a.com")])).toBe(true);
    expect(covered(site, [files("/var/www")])).toBe(true);
    expect(covered(site, [files("/var/ww")])).toBe(false);
    expect(covered({ ...site, name: "b.com" }, [files("/var/www", { includes: ["*.conf"] })])).toBe(false);
    expect(covered(site, [files("/var/www", { excludes: ["a.com"] })])).toBe(false);
    expect(covered(site, [files("/var/www", { hostId: "other" })])).toBe(false);
    expect(covered(site, [files("", { id: "site-a.com" })])).toBe(true);
  });
  it("matches databases by name and volumes by folder", () => {
    expect(covered(database, [{ kind: "database", hostId: "h", engine: "mariadb", database: "app" }])).toBe(true);
    expect(covered(database, [{ kind: "database", hostId: "h", engine: "postgresql", database: "app" }])).toBe(false);
    expect(covered(volume, [files("/etc")])).toBe(false);
    expect(covered(volume, [files("/var/lib/docker/volumes")])).toBe(true);
  });
  it("makes a policy that covers what it was made for", () => {
    const tx = (zh: string) => zh;
    for (const item of [site, database, volume]) expect(covered(item, [policyFor(item, tx).source])).toBe(true);
  });
  it("leaves out volumes nobody named or uses, and those that are not local folders", () => {
    const anonymous = { name: "0".repeat(64), driver: "local", mountpoint: "/v" };
    expect(volumeMatters(anonymous)).toBe(false);
    expect(volumeMatters({ ...anonymous, usedBy: ["web"] })).toBe(true);
    expect(volumeMatters({ name: "nfs", driver: "nfs", mountpoint: "" })).toBe(false);
  });
});
