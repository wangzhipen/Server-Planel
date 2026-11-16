import { describe, expect, it } from "vitest";
import { recordText, suggestionText, type CategoryTrack } from "./aiops-trust-ladder";

const t = (key: string, values?: Record<string, string | number>) => `${key.split(".").pop()}${values ? JSON.stringify(values) : ""}`;
const base: CategoryTrack = { category: "disk_cleanup", mode: "suggest", risk: "L2", hosts: [], runs: 0, verified: 0, unresolved: 0, failed: 0, undone: 0, cancelled: 0, medianMinutes: 0, dryRuns: 0, followed: 0, agreement: -1, runbooks: [], byHost: [] };

describe("trust ladder", () => {
  it("says nothing for a category without a record", () => {
    expect(recordText(t, base)).toBe("");
    expect(recordText(t, undefined)).toBe("");
  });

  it("sums up the record in one line", () => {
    expect(recordText(t, { ...base, runs: 6, verified: 6, medianMinutes: 3.5 })).toBe(`record{"runs":6,"outcome":"allRecovered"} · medianMinutes{"n":3.5}`);
    expect(recordText(t, { ...base, runs: 6, verified: 4 })).toBe(`record{"runs":6,"outcome":"someRecovered{\\"verified\\":4}"}`);
    expect(recordText(t, { ...base, dryRuns: 5, agreement: 80 })).toBe(`dryRecord{"n":5} · agreement{"n":80}`);
    expect(recordText(t, { ...base, dryRuns: 2 })).toBe(`dryRecord{"n":2}`);
  });

  it("words each kind of suggestion with its evidence", () => {
    const name = (id?: string) => `host-${id}`;
    expect(suggestionText(t, { to: "dryrun", rule: "manual", hosts: ["h1"], count: 3, verified: 3, maxMinutes: 4, days: 30 }, name)).toBe(`suggestManual{"days":30,"count":3,"verified":3,"minutes":4}`);
    expect(suggestionText(t, { to: "auto", rule: "dryrun", hosts: ["h1"], count: 5, verified: 0, maxMinutes: 0, days: 8, agreement: 100 }, name)).toBe(`suggestDryRun{"count":5,"days":8,"agreement":100}`);
    expect(suggestionText(t, { to: "auto", rule: "host", hosts: ["h1", "h2"], addHosts: ["h2"], count: 3, verified: 3, maxMinutes: 2, days: 4 }, name)).toBe(`suggestHost{"hosts":"host-h2","count":3}`);
  });
});
