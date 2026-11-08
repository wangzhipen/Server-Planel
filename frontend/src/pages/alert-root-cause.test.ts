import { describe, expect, it } from "vitest";
import { evidenceTitle, rootCausePrompt, type Evidence } from "@/pages/alert-root-cause";

describe("root cause prompt", () => {
  it("cites every piece of evidence by ID", () => {
    const evidence: Evidence[] = [
      { id: "E1", kind: "change", at: "2026-11-08T10:00:00Z", title: "变更：升级 nginx", titleEn: "Change: upgrade nginx", score: 0.82 },
      { id: "E2", kind: "metric", title: "CPU 偏高", titleEn: "CPU is high", detail: "4.1σ", score: 0.66 },
    ];
    const prompt = rootCausePrompt({ title: "502 on site", firstAt: "2026-11-08T10:05:00Z" }, "web01", evidence);
    expect(prompt).toContain("[E1]");
    expect(prompt).toContain("[E2]");
    expect(prompt).toContain("82%");
    expect(prompt).toContain("web01");
  });
});

describe("evidence titles", () => {
  it("names audit codes", () => {
    expect(evidenceTitle({ id: "E1", kind: "change", title: "变更：runbook.exec", titleEn: "Change: runbook.exec", score: 0.9 })).not.toContain("runbook.exec");
    expect(evidenceTitle({ id: "E2", kind: "change", title: "变更：nginx 配置", titleEn: "Change: edited nginx.conf here", score: 0.9 })).toContain("nginx");
  });
});
