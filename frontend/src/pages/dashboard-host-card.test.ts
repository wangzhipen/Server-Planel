import { describe, expect, it } from "vitest";
import { latencyText, latencyTone, lossText, lossTone, pickLines, systemName, uptimeText, usageTone, usedOfTotal, type HostLine, type LineSample } from "./dashboard-host-card";

const sample = (patch: Partial<LineSample>): LineSample => ({ at: "2026-11-01T00:00:00Z", ok: true, latencyMs: 10, ...patch });
const line = (name: string, kind = "ping"): HostLine => ({ checkId: name, name, kind, samples: [] });

describe("host status card", () => {
  it("colours usage by how full it is and leaves an unknown value neutral", () => {
    expect([usageTone(undefined), usageTone(10), usageTone(75), usageTone(90)]).toEqual(["none", "good", "warn", "bad"]);
  });

  it("judges a latency sample, and a skipped run is not a failure", () => {
    expect(latencyTone(sample({ latencyMs: 149 }))).toBe("good");
    expect(latencyTone(sample({ latencyMs: 150 }))).toBe("warn");
    expect(latencyTone(sample({ latencyMs: 250 }))).toBe("bad");
    expect(latencyTone(sample({ ok: false }))).toBe("bad");
    expect(latencyTone(sample({ ok: false, skipped: true }))).toBe("none");
  });

  it("judges loss only where a run measured it", () => {
    expect(lossTone(sample({ lossPercent: 0 }))).toBe("good");
    expect(lossTone(sample({ lossPercent: 5 }))).toBe("warn");
    expect(lossTone(sample({ lossPercent: 100, ok: false }))).toBe("bad");
    expect(lossTone(sample({}))).toBe("none");
    expect(lossTone(sample({ lossPercent: 100, skipped: true }))).toBe("none");
  });

  it("shows the last run a node could make, never a number it did not measure", () => {
    expect(latencyText([])).toBe("—");
    expect(latencyText([sample({ latencyMs: 177.6 }), sample({ skipped: true, latencyMs: 0 })])).toBe("178 ms");
    expect(latencyText([sample({ latencyMs: 0.2 })])).toBe("<1 ms");
    expect(latencyText([sample({ skipped: true })])).not.toMatch(/ms|NaN/);
    expect(latencyText([sample({ ok: false })])).not.toMatch(/ms|NaN/);
  });

  it("averages loss over the runs that measured it; TCP lines have none", () => {
    expect(lossText([sample({ lossPercent: 0 }), sample({ lossPercent: 25 }), sample({ skipped: true, lossPercent: 100 })])).toBe("12.5%");
    expect(lossText([sample({})])).toBe("—");
    expect(lossText([])).toBe("—");
  });

  it("puts the carriers first in the usual order and keeps three rows", () => {
    const { shown, hidden } = pickLines([line("Backup port", "tcp"), line("Zeta"), line("上海移动"), line("广州电信"), line("北京联通")]);
    expect(shown.map((item) => item.name)).toEqual(["北京联通", "广州电信", "上海移动"]);
    expect(hidden).toBe(2);
    expect(pickLines([line("Port", "tcp"), line("Zeta")]).shown.map((item) => item.name)).toEqual(["Zeta", "Port"]);
  });

  it("has nothing to say about missing samples rather than a false value", () => {
    expect(uptimeText(undefined)).toBe("");
    expect(uptimeText(0)).toBe("");
    expect(uptimeText(Number.NaN)).toBe("");
    expect(uptimeText(3 * 86400 + 5)).toContain("3");
    expect(usedOfTotal(undefined, undefined)).toBe("—");
    expect(usedOfTotal(0, 0)).toBe("—");
    expect(systemName(undefined)).toBe("");
  });

  it("names the system briefly", () => {
    expect(systemName({ os: "Ubuntu", osVersion: "22.04" })).toBe("Ubuntu 22.04");
    expect(systemName({ os: "Microsoft Windows Server 2022 Datacenter", osVersion: "10.0 (20348)" })).toBe("Windows Server 2022 Datacenter");
  });
});
