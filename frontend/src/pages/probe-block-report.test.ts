import { describe, expect, it } from "vitest";
import { blockReport } from "./probe-parts";

describe("domain check report", () => {
  it("fills lists the server sent as null, so the page can render", () => {
    const report = blockReport({ target: "baidu.com", level: "warning", verdict: "境内无法访问", findings: ["x"], domestic: [{ node: "panel", nodeName: "面板", ok: false, latencyMs: 0, at: "" }], overseas: null, links: null });
    expect(report.overseas).toEqual([]);
    expect(report.links).toEqual([]);
    expect(report.domestic).toHaveLength(1);
    expect(report.pollution.node).toBe("panel");
  });
});
