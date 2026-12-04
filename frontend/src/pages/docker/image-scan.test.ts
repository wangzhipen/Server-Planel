import { describe, expect, it } from "vitest";
import { scanName, scanSummary, type ImageScan } from "./image-scan";

const base: ImageScan = { image: "x", status: "done", startedAt: "", critical: 0, high: 0, medium: 0, low: 0, unknown: 0, fixable: 0, findings: [] };

describe("image scans", () => {
  it("names a row by repository and tag, or by id when untagged", () => {
    expect(scanName({ repository: "nginx", tag: "1.25", imageId: "sha256:1" })).toBe("nginx:1.25");
    expect(scanName({ repository: "<none>", tag: "<none>", imageId: "sha256:1" })).toBe("sha256:1");
  });

  it("puts the worst severity on the badge", () => {
    expect(scanSummary({ ...base, critical: 1, high: 2 })).toEqual({ tone: "danger", count: 3 });
    expect(scanSummary({ ...base, high: 2, low: 9 })).toEqual({ tone: "warning", count: 2 });
    expect(scanSummary({ ...base, medium: 1, low: 2 })).toEqual({ tone: "secondary", count: 3 });
    expect(scanSummary(base)).toEqual({ tone: "success", count: 0 });
  });
});
