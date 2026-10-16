import { describe, expect, it } from "vitest";
import { describeExpr, exprToPlan, nextRuns, parseSystemCron, planToExpr, unwrapCommand, wrapCommand, DEFAULT_PLAN } from "./cron-schedule";

const tx = (zh: string, _en: string, values?: Record<string, string | number>) => zh.replace(/\{(\w+)\}/g, (_, key) => String(values?.[key] ?? ""));

describe("cron schedule", () => {
  it("round-trips builder plans", () => {
    for (const plan of [
      { ...DEFAULT_PLAN, freq: "minutes" as const, every: 5 },
      { ...DEFAULT_PLAN, freq: "hourly" as const, every: 6, minute: 15 },
      { ...DEFAULT_PLAN, freq: "daily" as const, hour: 3, minute: 30 },
      { ...DEFAULT_PLAN, freq: "weekly" as const, weekdays: [5, 1], hour: 8, minute: 0 },
      { ...DEFAULT_PLAN, freq: "monthly" as const, monthDay: 15, hour: 4, minute: 5 },
    ]) {
      const expr = planToExpr(plan);
      expect(planToExpr(exprToPlan(expr))).toBe(expr);
    }
    expect(planToExpr({ ...DEFAULT_PLAN, freq: "weekly", weekdays: [5, 1] })).toBe("0 2 * * 1,5");
    expect(exprToPlan("0 0 1 1 *").freq).toBe("custom");
  });

  it("describes and computes next runs", () => {
    expect(describeExpr("*/5 * * * *", tx)).toBe("每 5 分钟");
    expect(describeExpr("30 3 * * *", tx)).toBe("每天 03:30");
    expect(describeExpr("0 8 * * 1,3", tx)).toBe("每周一、周三 08:00");
    expect(describeExpr("bad", tx)).toBe("无效的表达式");
    const from = new Date(2026, 9, 16, 10, 7); // Fri 16 Oct 2026 10:07
    expect(nextRuns("*/15 * * * *", 2, from).map((d) => d.getMinutes())).toEqual([15, 30]);
    const daily = nextRuns("30 3 * * *", 2, from);
    expect([daily[0].getDate(), daily[0].getHours(), daily[1].getDate()]).toEqual([17, 3, 18]);
    const monday = nextRuns("0 8 * * 1", 1, from)[0];
    expect([monday.getDay(), monday.getDate()]).toEqual([1, 19]);
    // Both day fields restricted: either matches (1st of month or any Sunday).
    const either = nextRuns("0 0 1 * 0", 2, from);
    expect(either.map((d) => d.getDate())).toEqual([18, 25]);
    expect(nextRuns("0 0 31 2 *", 1, from)).toEqual([]);
  });

  it("wraps and unwraps logged commands", () => {
    const wrapped = wrapCommand("backup", "user", "tar -czf /tmp/a.tgz /var/www && echo done");
    expect(unwrapCommand(wrapped)).toEqual({ command: "tar -czf /tmp/a.tgz /var/www && echo done", logged: true });
    expect(unwrapCommand("echo hi")).toEqual({ command: "echo hi", logged: false });
    expect(wrapCommand("x", "system", "true")).toContain('D="/var/log/server-panel-cron"');
  });

  it("parses system cron files", () => {
    const tasks = parseSystemCron("/etc/cron.d/server-panel-sync:0 3 * * * root /usr/bin/sync-it --at 50\\% # panel:sync\n/etc/cron.d/server-panel-old.disabled:*/5 * * * * root echo hi # panel:old\nnoise");
    expect(tasks).toEqual([
      { name: "sync", schedule: "0 3 * * *", command: "/usr/bin/sync-it --at 50%", enabled: true },
      { name: "old", schedule: "*/5 * * * *", command: "echo hi", enabled: false },
    ]);
  });
});
