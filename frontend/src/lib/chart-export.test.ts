import { describe, expect, it } from "vitest";
import { fileSafe, seriesToCsv, unusualStretches } from "./chart-export";

describe("chart export", () => {
  it("lines series up by time", () => {
    const csv = seriesToCsv([{ name: "a", points: [[0, 1], [60, 2]] }, { name: "b,c", points: [[60, 5]] }]);
    expect(csv).toBe('time,a,"b,c"\n1970-01-01T00:00:00.000Z,1,\n1970-01-01T00:01:00.000Z,2,5\n');
  });
  it("makes a file name", () => {
    expect(fileSafe("CPU 使用率 / web01")).toBe("CPU-使用率-web01");
  });
  it("finds where a series left its usual range", () => {
    const points = [[0, 10], [60, 11], [120, 40], [180, 42], [240, 10], [300, 50]];
    expect(unusualStretches(points, 10, 2)).toEqual([{ from: 120, to: 180 }, { from: 300, to: 300 }]);
    expect(unusualStretches(points, 10, 0)).toEqual([]);
  });
});
