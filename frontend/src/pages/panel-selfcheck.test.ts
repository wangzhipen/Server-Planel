import { describe, expect, it } from "vitest";
import { selfCheckAdvice, selfCheckLabel, selfCheckTally } from "./panel-selfcheck";

const tx = (zh: string, _en: string, values?: Record<string, string>) => Object.entries(values || {}).reduce((text, [key, value]) => text.replace(`{${key}}`, value), zh);

describe("panel self-check", () => {
  it("names disks by what they hold", () => {
    expect(selfCheckLabel("disk:data", tx)).toBe("磁盘（面板数据）");
    expect(selfCheckLabel("disk:backups", tx)).toBe("磁盘（备份）");
    expect(selfCheckLabel("disk:other", tx)).toBe("磁盘（other）");
    expect(selfCheckLabel("agents", tx)).toBe("Agent 连接");
    expect(selfCheckLabel("unknown", tx)).toBe("unknown");
  });

  it("only advises on checks that did not pass", () => {
    expect(selfCheckAdvice({ name: "memory", status: "healthy" }, tx)).toBe("");
    expect(selfCheckAdvice({ name: "disk:backups", status: "failed" }, tx)).toContain("清理旧备份");
    expect(selfCheckAdvice({ name: "process", status: "warning", suggestion: "server text" }, tx)).toBe("server text");
  });

  it("counts checks by status", () => {
    const tally = selfCheckTally({ checkedAt: "", overall: "warning", version: "", uptimeSec: 0, checks: [{ name: "a", status: "healthy" }, { name: "b", status: "warning" }, { name: "c", status: "healthy" }] });
    expect(tally).toEqual({ healthy: 2, warning: 1 });
  });
});
