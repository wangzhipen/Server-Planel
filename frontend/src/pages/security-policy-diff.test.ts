import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { diffRows, runnableHosts, type HostPreview } from "@/pages/security-policy-diff";

// The preview named only what changes, on one line in a confirm box; it is
// now a current → target table with the settings already in place, and a
// host can go back to the version before (r391 optimisation 11).
describe("policy preview table", () => {
  const changes = [{ setting: "PermitRootLogin", current: "yes", target: "prohibit-password" }];
  const unchanged = [{ setting: "MaxAuthTries", current: "4", target: "4" }];
  it("lists changes first and the unchanged settings only on request", () => {
    expect(diffRows(changes, unchanged, false)).toEqual([{ ...changes[0], changed: true }]);
    expect(diffRows(changes, unchanged, true).map((row) => [row.setting, row.changed])).toEqual([["PermitRootLogin", true], ["MaxAuthTries", false]]);
  });
  it("applies only to hosts without a blocker or a failed preview", () => {
    const host = (hostId: string, extra: Partial<HostPreview> = {}): HostPreview => ({ hostId, name: hostId, changes, unchanged, warnings: [], blockers: [], ...extra });
    expect(runnableHosts({ version: 2, rollback: false, hosts: [host("a"), host("b", { blockers: ["no report"] }), host("c", { error: "timeout" }), host("d", { changes: [] })] })).toEqual(["a", "d"]);
  });
  it("offers SSH a rollback to the previous applied version and the others an undo on the host", () => {
    const source = readFileSync("src/pages/security-policy.tsx", "utf8");
    expect(source).toContain("showPreview(state.previousVersion || 0, [state.hostId], true)");
    expect(source).toContain('kind === "firewall" ? "fw-rollback" : "hardening-rollback"');
  });
});
