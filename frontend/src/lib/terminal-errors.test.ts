import { describe, expect, it } from "vitest";
import { lastErrorLine } from "@/lib/terminal-errors";

describe("errors in terminal output", () => {
  it("finds the last error line near the end", () => {
    expect(lastErrorLine("$ ngnix -t\nbash: ngnix: command not found\n$ ")).toBe("bash: ngnix: command not found");
    expect(lastErrorLine("Job for nginx.service failed because the control process exited.\nSee journalctl -xeu nginx\n$")).toContain("failed");
    expect(lastErrorLine("cat: /etc/x: No such file or directory")).toBe("cat: /etc/x: No such file or directory");
    expect(lastErrorLine("E: Unable to locate package foo")).toBe("E: Unable to locate package foo");
    expect(lastErrorLine("mkdir: 无法创建目录: 权限不够")).toBe("mkdir: 无法创建目录: 权限不够");
  });

  it("stays quiet for normal output and old errors", () => {
    expect(lastErrorLine("$ ls\nindex.html  app.js\n$ ")).toBeUndefined();
    expect(lastErrorLine("Build finished with 0 errors\n$")).toBeUndefined();
    expect(lastErrorLine("grep --error-format x")).toBeUndefined();
    expect(lastErrorLine(["error: old", ...Array.from({ length: 20 }, (_, i) => `line ${i}`)].join("\n"))).toBeUndefined();
    expect(lastErrorLine("")).toBeUndefined();
  });
});
