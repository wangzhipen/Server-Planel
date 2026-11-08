import { describe, expect, it } from "vitest";
import { runStats, adoptName, parseExternalCron, parseSystemExternalCron, describeExpr, exprToPlan, nextRuns, parseSystemCron, planToExpr, unwrapCommand, wrapCommand, DEFAULT_PLAN } from "./cron-schedule";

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
    expect(unwrapCommand(wrapped)).toEqual({ command: "tar -czf /tmp/a.tgz /var/www && echo done", logged: true, timeout: 0, lock: false });
    expect(unwrapCommand("echo hi")).toEqual({ command: "echo hi", logged: false, timeout: 0, lock: false });
    expect(wrapCommand("x", "system", "true")).toContain('D="/var/log/server-panel-cron"');
  });

  it("keeps the time limit and lock through a round trip", () => {
    const command = "echo 'it''s' && sleep 5";
    const wrapped = wrapCommand("sync", "system", command, { timeout: 1800, lock: true });
    expect(wrapped).toContain("timeout -k 10 1800 sh -c ");
    expect(wrapped).toContain('flock -n 9');
    expect(unwrapCommand(wrapped)).toEqual({ command, logged: true, timeout: 1800, lock: true });
    expect(unwrapCommand(wrapCommand("sync", "user", command, { timeout: 0, lock: true }))).toEqual({ command, logged: true, timeout: 0, lock: true });
    expect(unwrapCommand(wrapCommand("sync", "user", command, { timeout: 60, lock: false }))).toEqual({ command, logged: true, timeout: 60, lock: false });
  });

  it("sums up run history", () => {
    const stats = runStats([{ started: "a", exitCode: 0, seconds: 10 }, { started: "b", exitCode: 1, seconds: 30 }, { started: "c", skipped: true }, { started: "d", exitCode: 124, seconds: 60 }, { started: "e" }]);
    expect(stats).toMatchObject({ total: 3, ok: 1, failed: 2, skipped: 1, timedOut: 1, median: 30, longest: 60 });
  });

  it("parses system cron files", () => {
    const tasks = parseSystemCron("/etc/cron.d/server-panel-sync:0 3 * * * root /usr/bin/sync-it --at 50\\% # panel:sync\n/etc/cron.d/server-panel-old.disabled:*/5 * * * * root echo hi # panel:old\nnoise");
    expect(tasks).toEqual([
      { name: "sync", schedule: "0 3 * * *", command: "/usr/bin/sync-it --at 50%", enabled: true },
      { name: "old", schedule: "*/5 * * * *", command: "echo hi", enabled: false },
    ]);
  });
});

describe("existing cron jobs", () => {
  it("reads unmanaged crontab lines and keeps the command's spacing", () => {
    const list = parseExternalCron(["SHELL=/bin/bash", "# a comment", "0 3 * * *   /usr/bin/backup.sh  --full", "@reboot /opt/start.sh", "*/5 * * * * date +\%F"]);
    expect(list.map((entry) => [entry.schedule, entry.command, entry.adoptable])).toEqual([
      ["0 3 * * *", "/usr/bin/backup.sh  --full", true],
      ["@reboot", "/opt/start.sh", false],
      ["*/5 * * * *", "date +%F", true],
    ]);
  });
  it("lists /etc/crontab and cron.d entries but not the panel's own files", () => {
    const output = "/etc/crontab:SHELL=/bin/bash\n/etc/cron.d/0hourly:01 * * * * root run-parts /etc/cron.hourly\n/etc/cron.d/server-panel-x:* * * * * root echo # panel:x";
    const list = parseSystemExternalCron(output);
    expect(list).toHaveLength(1);
    expect(list[0]).toMatchObject({ user: "root", command: "run-parts /etc/cron.hourly", file: "/etc/cron.d/0hourly", adoptable: false });
  });
  it("derives a free task name", () => {
    expect(adoptName("/usr/bin/backup.sh --full", ["backup-sh"])).toBe("backup-sh-2");
  });
});
