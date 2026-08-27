import { describe, expect, it } from "vitest";
import { splitDiagnosticReport } from "./diagnostic-page";

describe("splitDiagnosticReport", () => {
  it("maps the AI report into product sections", () => {
    const result = splitDiagnosticReport("当前状态\nCPU 使用率持续偏高\n可能原因：\n进程负载集中\n优化建议\n检查高 CPU 进程");
    expect(result.problem).toContain("CPU 使用率");
    expect(result.cause).toContain("进程负载");
    expect(result.recommendation).toContain("检查高 CPU");
  });

  it("keeps an unstructured report visible", () => {
    const result = splitDiagnosticReport("只读诊断结果");
    expect(result.problem).toBe("只读诊断结果");
    expect(result.recommendation).toContain("保持只读观察");
  });
});
