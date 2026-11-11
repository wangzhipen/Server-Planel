import { describe, expect, it } from "vitest";
import { coversDatabase, databasePolicy, hostConfigPolicy } from "./backup-defaults";
import { uncoveredHosts, waitingHosts, type Protection } from "./backup-protection";
import { sitePolicy } from "./website-backup";

const tx = (_zh: string, en: string, values?: Record<string, string | number>) => en.replace(/\{(\w+)\}/g, (match, key: string) => String(values?.[key] ?? match));

const protection = (patch: Partial<Protection>): Protection => ({ policyId: "p", name: "p", source: {}, schedule: "daily", enabled: true, intervalSeconds: 86400, state: "pending", ageSeconds: 0, lastFailed: false, ...patch });

describe("backups on by default", () => {
  it("backs a new site's folder up daily, seven kept", () => {
    const policy = sitePolicy("h1", "shop.example.com", "/var/www/shop", tx);
    expect(policy).toMatchObject({ schedule: "daily", retentionCount: 7, enabled: true, storageId: "local", source: { kind: "files", hostId: "h1", path: "/var/www/shop", id: "site-shop.example.com" } });
  });

  it("dumps a new database daily with the credential it was created with", () => {
    const policy = databasePolicy({ hostId: "h1", engine: "mysql", port: 3306, credentialId: "cred-1", database: "blog" }, tx);
    expect(policy).toMatchObject({ schedule: "daily", enabled: true, source: { kind: "database", hostId: "h1", engine: "mysql", port: 3306, credentialId: "cred-1", database: "blog" } });
    expect(coversDatabase(policy.source, "h1", "mysql", "blog")).toBe(true);
    for (const [host, engine, name] of [["h2", "mysql", "blog"], ["h1", "postgresql", "blog"], ["h1", "mysql", "shop"]]) {
      expect(coversDatabase(policy.source, host, engine, name)).toBe(false);
    }
    expect(coversDatabase({ ...policy.source, kind: "files" }, "h1", "mysql", "blog")).toBe(false);
  });

  it("saves an Agent host's /etc backup switched off until the host reports in", () => {
    const waiting = hostConfigPolicy("h9", "web-9", false, tx);
    expect(waiting).toMatchObject({ enabled: false, source: { id: "host-config-h9", kind: "files", hostId: "h9", path: "/etc" } });
    expect(waiting.name).toContain("starts once the host is online");
    expect(hostConfigPolicy("h9", "web-9", true, tx).name).not.toContain("starts once");
  });

  it("lists a host waiting for its first report as uncovered, and says why", () => {
    const items = [protection({ enabled: false, source: { id: "host-config-h9", hostId: "h9", kind: "files", path: "/etc" } }), protection({ enabled: false, source: { id: "files-etc", hostId: "h8", kind: "files" } })];
    expect(uncoveredHosts([{ id: "h9" }, { id: "h8" }], items).map((host) => host.id)).toEqual(["h9", "h8"]);
    expect([...waitingHosts(items)]).toEqual(["h9"]);
  });
});
