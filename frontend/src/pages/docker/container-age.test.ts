import { describe, expect, it } from "vitest";
import { createTranslator } from "@/i18n";
import "@/i18n/pages/docker-state";
import { containerAge } from "@/pages/docker/shared";

// The container list said "Up 3 hours" as of the last refresh for ever; it
// now counts from when the container started or stopped (r391 optimisation 9).
describe("container ages", () => {
  const t = createTranslator("zh-CN");
  const now = Date.parse("2026-11-15T12:00:00Z");
  it("count from the start of a running container and the stop of a stopped one", () => {
    expect(containerAge({ status: "Up 3 hours", startedAt: "2026-11-15T09:00:00Z" }, now, t)).toBe("已运行 3 小时");
    expect(containerAge({ status: "Up 3 hours", startedAt: "2026-11-15T09:00:00Z" }, now + 2 * 3600_000, t)).toBe("已运行 5 小时");
    expect(containerAge({ status: "Exited (0) 2 days ago", startedAt: "2026-11-01T00:00:00Z", finishedAt: "2026-11-12T12:00:00Z" }, now, t)).toBe("3 天前停止");
    expect(containerAge({ status: "Up 10 seconds", startedAt: "2026-11-15T11:59:50Z" }, now, t)).toBe("已运行 不到 1 分钟");
  });
  it("says nothing when an older Agent sent no times", () => {
    expect(containerAge({ status: "Up 3 hours" }, now, t)).toBe("");
    expect(containerAge({ status: "Exited (1) 1 hour ago", startedAt: "2026-11-15T09:00:00Z" }, now, t)).toBe("");
  });
});
