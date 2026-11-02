import { describe, expect, it } from "vitest";
import { osIconKey } from "@/components/os-icon";
import { bytesToGiB, gibToBytes } from "./dashboard-host-plan";
import { agentText, daysLeft, expiryState, flagCode, latencyText, latencyTone, lossText, lossTone, pickLines, placeText, priceText, systemName, trafficPercent, uptimeText, usageTone, usedOfTotal, type HostLine, type LineSample , worseTone } from "./dashboard-host-card";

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

describe("host plan on the card", () => {
  const now = new Date(2026, 10, 1, 23, 30);

  it("counts days in the viewer's calendar and says when a date has passed", () => {
    expect(daysLeft("2026-11-01", now)).toBe(0);
    expect(daysLeft("2026-11-08", now)).toBe(7);
    expect(daysLeft("2026-10-30", now)).toBe(-2);
    expect(daysLeft("nonsense", now)).toBeUndefined();
    expect(expiryState({ expiresAt: "2026-12-31" }, now)?.tone).toBe("normal");
    expect(expiryState({ expiresAt: "2026-11-08" }, now)?.tone).toBe("warn");
    expect(expiryState({ expiresAt: "2026-11-01" }, now)?.tone).toBe("bad");
    expect(expiryState({ expiresAt: "2026-10-30" }, now)?.tone).toBe("bad");
  });

  it("has no expiry to report when none was entered, unless the price says it is paid up", () => {
    expect(expiryState(undefined, now)).toBeUndefined();
    expect(expiryState({ trafficLimitBytes: 100 }, now)).toBeUndefined();
    expect(expiryState({ price: 5, cycle: "once" }, now)?.date).toBe("");
    expect(expiryState({ cycle: "free" }, now)?.tone).toBe("normal");
  });

  it("writes the price with its currency and cycle", () => {
    expect(priceText(undefined)).toBe("");
    expect(priceText({ cycle: "month" })).toBe("");
    expect(priceText({ cycle: "free" })).not.toBe("");
    expect(priceText({ price: 1, currency: "$", cycle: "5year" })).toMatch(/^\$1 \/ /);
    expect(priceText({ price: 9.9, currency: "¥" })).toBe("¥9.9");
  });

  it("works out the allowance only with a limit and a count", () => {
    const traffic = { periodStart: "2026-11-01", receiveBytes: 0, transmitBytes: 0, usedBytes: 50 };
    expect(trafficPercent({ trafficLimitBytes: 200 }, traffic)).toBe(25);
    expect(trafficPercent({ trafficLimitBytes: 200 }, undefined)).toBeUndefined();
    expect(trafficPercent({}, traffic)).toBeUndefined();
    expect(trafficPercent(undefined, traffic)).toBeUndefined();
  });

  it("takes sizes in GB and refuses what is not one", () => {
    expect(gibToBytes("")).toBe(0);
    expect(gibToBytes("1")).toBe(1024 ** 3);
    expect(gibToBytes("abc")).toBeUndefined();
    expect(gibToBytes("-1")).toBeUndefined();
    expect(bytesToGiB(1024 ** 4)).toBe("1024");
    expect(bytesToGiB(0)).toBe("");
  });
});

describe("host identity on the card", () => {
  it("says which Agent runs, and SSH hosts run none", () => {
    expect(agentText({ collectionMode: "agent", detail: { agentVersion: "1.2.3" } })).toBe("Agent v1.2.3");
    expect(agentText({ collectionMode: "agent", detail: { agentVersion: "v1.2.3" } })).toBe("Agent v1.2.3");
    expect(agentText({ collectionMode: "agent" })).toBe("Agent");
    expect(agentText({ collectionMode: "ssh" })).toBe("SSH");
  });

  it("uses a flag only for a real country code", () => {
    expect(flagCode({ countryCode: "jp" })).toBe("JP");
    expect(flagCode({ countryCode: "" })).toBe("");
    expect(flagCode({ countryCode: "../x" })).toBe("");
    expect(flagCode(undefined)).toBe("");
    expect(placeText({ country: "新加坡", region: "新加坡", city: "" })).toBe("新加坡");
  });

  it("finds the system's logo, with Tux for other Linux and nothing when unknown", () => {
    expect(osIconKey("Ubuntu")).toBe("ubuntu");
    expect(osIconKey("Microsoft Windows Server 2022")).toBe("windows");
    expect(osIconKey("Red Hat Enterprise Linux")).toBe("redhat");
    expect(osIconKey("Rocky Linux")).toBe("rocky");
    expect(osIconKey("OpenCloudOS")).toBe("linux");
    expect(osIconKey("")).toBe("");
    expect(osIconKey(undefined)).toBe("");
  });

  it("orders carrier lines by carrier whatever they are named, ahead of the user's own", () => {
    const own = line("Zeta");
    const mobile = { ...line("三网 · 移动 · hk"), carrier: "mobile" };
    const unicom = { ...line("三网 · 联通 · hk"), carrier: "unicom" };
    const telecom = { ...line("something"), carrier: "telecom" };
    const { shown, hidden } = pickLines([own, mobile, telecom, unicom]);
    expect(shown.map((item) => item.carrier)).toEqual(["unicom", "telecom", "mobile"]);
    expect(hidden).toBe(1);
  });
});

describe("worseTone", () => {
  const run = { at: "t", ok: true, latencyMs: 20, lossPercent: 0, skipped: false };
  it("shows the worse of latency and loss", () => {
    expect(worseTone(run)).toBe("good");
    expect(worseTone({ ...run, lossPercent: 12 })).toBe("bad");
    expect(worseTone({ ...run, latencyMs: 200 })).toBe("warn");
    expect(worseTone({ ...run, ok: false })).toBe("bad");
    expect(worseTone({ ...run, skipped: true })).toBe("none");
  });
});
