import { describe, expect, it } from "vitest";
import { formatPanelValue, layoutSeries, niceTicks, seriesStats, timeTicks } from "@/pages/monitoring-chart";

const series = (name: string, points: number[][], negate = false) => ({ name, nameZh: name, points, negate });

describe("layoutSeries", () => {
  it("leaves a gap where a series has no sample", () => {
    const { times, rows } = layoutSeries([series("a", [[0, 1], [30, 2]]), series("b", [[0, 5], [15, 6], [30, 7]])], new Set(), false);
    expect(times).toEqual([0, 15, 30]);
    expect(rows[0].values).toEqual([1, null, 2]);
  });

  it("stacks each series on the ones before it", () => {
    const { rows } = layoutSeries([series("a", [[0, 1], [15, 2]]), series("b", [[0, 3], [15, 4]])], new Set(), true);
    expect(rows[1].lower).toEqual([1, 2]);
    expect(rows[1].values).toEqual([4, 6]);
  });

  it("leaves a hidden series out of the stack and the timeline", () => {
    const { times, rows } = layoutSeries([series("a", [[0, 1], [99, 1]]), series("b", [[0, 3]])], new Set([0]), true);
    expect(times).toEqual([0]);
    expect(rows[1].values).toEqual([3]);
  });

  it("draws a negated series below the axis", () => {
    expect(layoutSeries([series("out", [[0, 8]], true)], new Set(), false).rows[0].values).toEqual([-8]);
  });
});

describe("niceTicks", () => {
  it("divides a percent axis evenly", () => {
    expect(niceTicks(0, 100, "percent")).toEqual([0, 25, 50, 75, 100]);
  });
  it("covers both sides of the axis", () => {
    const ticks = niceTicks(-7, 7, "count");
    expect(ticks[0]).toBeLessThanOrEqual(-7);
    expect(ticks[ticks.length - 1]).toBeGreaterThanOrEqual(7);
    expect(ticks).toContain(0);
  });
  it("uses powers of 1024 for bytes", () => {
    const gb = 1024 ** 3;
    expect(niceTicks(0, 4 * gb, "bytes")).toEqual([0, gb, 2 * gb, 3 * gb, 4 * gb]);
  });
  it("rounds to the next byte unit instead of 1000 KB", () => {
    const mb = 1024 ** 2;
    expect(niceTicks(0, 2.5 * mb, "bytesPerSecond")).toEqual([0, mb, 2 * mb, 3 * mb]);
  });
  it("still has an axis when everything is zero", () => {
    expect(niceTicks(0, 0, "count").length).toBeGreaterThan(1);
  });
});

describe("formatPanelValue", () => {
  it("shows a negated value as an amount", () => {
    expect(formatPanelValue(-1024, "bytes")).toBe(formatPanelValue(1024, "bytes"));
  });
  it("uses the panel's unit", () => {
    expect(formatPanelValue(42.123, "percent")).toBe("42.1%");
    expect(formatPanelValue(1500, "perSecond")).toBe("1.5k/s");
    expect(formatPanelValue(2500, "ms")).toBe("2.5 s");
    expect(formatPanelValue(null, "percent")).toBe("—");
  });
});

describe("seriesStats", () => {
  it("reads last, average and maximum", () => {
    expect(seriesStats([[0, 1], [1, 5], [2, 3]])).toEqual({ last: 3, avg: 3, max: 5 });
    expect(seriesStats([])).toEqual({ last: null, avg: null, max: null });
  });
});

describe("timeTicks", () => {
  it("stays inside the window and fits the width", () => {
    const { ticks } = timeTicks(1000, 1000 + 3600, 480);
    expect(ticks.length).toBeLessThanOrEqual(6);
    expect(ticks.every((tick) => tick >= 1000 && tick <= 4600)).toBe(true);
  });
});
