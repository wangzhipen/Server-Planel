import { describe, expect, it } from "vitest";
import { historyRows } from "@/pages/core-pages";

describe("historyRows", () => {
  it("groups per-metric range samples into one row per timestamp", () => {
    const rows = historyRows([
      { capturedAt: "2026-10-13T18:14:40Z", metric: "cpu", value: 1.2 },
      { capturedAt: "2026-10-13T18:09:40Z", metric: "cpu", value: 1.3 },
      { capturedAt: "2026-10-13T18:09:40Z", metric: "memory", value: 57.5 },
      { capturedAt: "2026-10-13T18:09:40Z", metric: "disk", value: 58 },
      { capturedAt: "2026-10-13T18:09:40Z", metric: "network_receive", value: 616 },
      { capturedAt: "2026-10-13T18:09:40Z", metric: "unknown", value: 1 },
    ]);
    expect(rows).toEqual([
      { capturedAt: "2026-10-13T18:09:40Z", cpu: 1.3, memory: 57.5, diskUsage: 58, networkReceive: 616 },
      { capturedAt: "2026-10-13T18:14:40Z", cpu: 1.2 },
    ]);
  });

  it("leaves rows that are already one per timestamp unchanged", () => {
    const wide = [{ capturedAt: "t", cpu: 1, memory: 2 }];
    expect(historyRows(wide)).toBe(wide);
  });
});
