import { describe, expect, it } from "vitest";
import { appendLivePoint, liveGaps, livePointFromSample } from "./monitoring-live";

describe("live monitoring window", () => {
  it("sums physical interface rates and ignores loopback and container bridges", () => {
    const point = livePointFromSample({
      capturedAt: "2026-10-12T08:00:00Z",
      cpu: { usage: 12.5, iowait: 1 },
      memory: { usage: 40 },
      load: { one: 0.5 },
      network: [
        { interface: "lo", receiveRateBytes: 9999, transmitRateBytes: 9999 },
        { interface: "eth0", receiveRateBytes: 100, transmitRateBytes: 50 },
        { interface: "docker0", receiveRateBytes: 7777, transmitRateBytes: 7777 },
        { interface: "ens33", receiveRateBytes: 20, transmitRateBytes: 5 },
      ],
      diskIO: [{ device: "sda", readRateBytes: 10, writeRateBytes: 30 }],
    });
    expect(point).toMatchObject({ cpu: 12.5, memory: 40, load: 0.5, rx: 120, tx: 55, read: 10, write: 30, iowait: 1 });
    expect(point.at).toBe(Date.parse("2026-10-12T08:00:00Z"));
  });

  it("skips repeated samples and keeps a bounded window", () => {
    let points = appendLivePoint([], { at: 1, cpu: 1 }, 3);
    points = appendLivePoint(points, { at: 1, cpu: 2 }, 3);
    expect(points).toHaveLength(1);
    for (const at of [2, 3, 4]) points = appendLivePoint(points, { at, cpu: at }, 3);
    expect(points.map((point) => point.at)).toEqual([2, 3, 4]);
  });
});

describe("live chart gaps (B6-02)", () => {
  it("starts a new segment after a stretch without samples", () => {
    const at = [0, 5, 10, 15, 75, 80].map((seconds) => ({ at: seconds * 1000 }));
    expect(liveGaps(at as never)).toEqual([false, false, false, false, true, false]);
  });
  it("joins evenly spaced samples", () => {
    expect(liveGaps([0, 5, 10].map((seconds) => ({ at: seconds * 1000 })) as never)).toEqual([false, false, false]);
  });
});
