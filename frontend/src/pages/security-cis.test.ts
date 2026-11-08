import { describe, expect, it } from "vitest";
import { gaps, missingChecks, readCIS, type CISReport } from "./security-cis";

const report: CISReport = {
  generatedAt: "2026-11-09T00:00:00Z", skipped: [], pass: 1, fail: 3, unknown: 2,
  controls: [
    { id: "ssh_x11", chapter: "5", title: "x11", want: "no", fix: "ssh", extra: false, severity: "low" },
    { id: "firewall", chapter: "3", title: "fw", want: "deny", fix: "firewall", extra: false, severity: "high" },
    { id: "updates", chapter: "1", title: "up", want: "0", fix: "vuln", extra: false, severity: "high" },
    { id: "integrity", chapter: "1", title: "int", want: "base", fix: "integrity", extra: false, severity: "medium" },
  ],
  hosts: [
    { hostId: "a", name: "web01", pass: 1, fail: 2, unknown: 1, percent: 33, results: [{ id: "ssh_x11", status: "fail", current: "x11forwarding yes" }, { id: "firewall", status: "fail" }, { id: "updates", status: "unknown" }, { id: "integrity", status: "pass" }] },
    { hostId: "b", name: "web03", pass: 0, fail: 2, unknown: 2, percent: 0, results: [{ id: "ssh_x11", status: "fail" }, { id: "firewall", status: "unknown" }, { id: "updates", status: "unknown" }, { id: "integrity", status: "fail" }] },
  ],
};

describe("CIS gap report", () => {
  it("lists gaps most severe first with the hosts that miss them", () => {
    const rows = gaps(report);
    expect(rows.map((row) => row.control.id)).toEqual(["firewall", "integrity", "ssh_x11"]);
    expect(rows[2].hosts.map((item) => [item.host.name, item.current])).toEqual([["web01", "x11forwarding yes"], ["web03", ""]]);
  });
  it("names the read-only checks that fill unknown controls, never integrity", () => {
    expect(missingChecks(report)).toEqual({ vuln: ["a", "b"], firewall: ["b"] });
  });
  it("reads the response defensively", () => {
    expect(readCIS({})).toBeNull();
    expect(readCIS({ report: { ...report, skipped: undefined } })?.skipped).toEqual([]);
  });
});
