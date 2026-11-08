import { describe, expect, it } from "vitest";
import { assertionProblem, slaCsv, type SLAReportData } from "./probe-api";

const tx = (zh: string, en: string, values?: Record<string, string | number>) => Object.entries(values || {}).reduce((text, [key, value]) => text.replace(`{${key}}`, String(value)), en);

describe("probe API checks", () => {
  it("explains incomplete assertions", () => {
    expect(assertionProblem({ source: "json", path: "", op: "eq", value: "ok" }, tx)).toBe("Enter a path");
    expect(assertionProblem({ source: "json", path: "count", op: "gt", value: "x" }, tx)).toBe("This needs a number");
    expect(assertionProblem({ source: "body", op: "regex", value: "(" }, tx)).toBe("Invalid regex");
    expect(assertionProblem({ source: "json", path: "a", op: "exists" }, tx)).toBe("");
    expect(assertionProblem({ source: "time", op: "lt", value: "800" }, tx)).toBe("");
  });
  it("exports the SLA report as CSV", () => {
    const report: SLAReportData = { month: "2026-10", from: "", to: "", partial: false, overall: 99.5, met: 1, missed: 0, rows: [{ checkId: "a", name: 'shop "main"', kind: "http", target: "https://x", availability: 99.95, runs: 100, avgLatencyMs: 120, slo: 99.9, met: true, allowedMinutes: 44.6, downtimeMinutes: 2, incidents: 1, longestMinutes: 2 }] };
    const csv = slaCsv(report, tx);
    expect(csv.split("\n")).toHaveLength(2);
    expect(csv).toContain('"shop ""main"""');
    expect(csv).toContain('"99.950"');
  });
});
