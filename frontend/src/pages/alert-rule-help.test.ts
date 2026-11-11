import { describe, expect, it } from "vitest";
import { metricLabels } from "./alert-center-page";

describe("alert rule help", () => {
  it("explains every metric and suggests a threshold in both languages", () => {
    for (const [metric, label] of Object.entries(metricLabels)) {
      for (const text of [...label.meaning, ...label.advice]) {
        expect(text.trim().length, metric).toBeGreaterThan(5);
      }
    }
  });

  it("suggests the host's own usual range for load, not one fixed line", () => {
    expect(metricLabels.load_1.advice[1]).toContain("Unusual by 3σ");
    expect(metricLabels.disk_percent.advice[1]).toContain("85%");
  });
});
