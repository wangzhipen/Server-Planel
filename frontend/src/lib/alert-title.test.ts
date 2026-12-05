import { describe, expect, it } from "vitest";
import { alertRowTitle, withoutHostSuffix } from "@/lib/alert-title";

describe("alert titles in lists", () => {
  it("drops the host the row already shows", () => {
    expect(withoutHostSuffix("告警触发 · 磁盘使用率超过 85% · 面板主机 (vm)", "面板主机 (vm)")).toBe("告警触发 · 磁盘使用率超过 85%");
    expect(withoutHostSuffix("磁盘 · web01", "web02")).toBe("磁盘 · web01");
    expect(withoutHostSuffix("web01", "web01")).toBe("web01");
    expect(withoutHostSuffix("磁盘 · web01", undefined)).toBe("磁盘 · web01");
  });
  it("drops the firing prefix next to a state badge", () => {
    expect(alertRowTitle("告警触发 · 磁盘使用率超过 85% · 面板主机 (vm)", "面板主机 (vm)")).toBe("磁盘使用率超过 85%");
    expect(alertRowTitle("审计日志完整性校验失败 / Audit log integrity check failed", "x")).toBe("审计日志完整性校验失败 / Audit log integrity check failed");
  });
});
