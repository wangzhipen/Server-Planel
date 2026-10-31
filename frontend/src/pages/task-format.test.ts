import { describe, expect, it } from "vitest";
import { englishServerMessage } from "@/errors/server-messages";
import { taskDuration, taskTitle } from "./task-format";

describe("taskTitle", () => {
  it("rewrites internal producer names", () => {
    expect(taskTitle("install market:redis")).toBe("安装 redis");
    expect(taskTitle("uninstall market:htop")).toBe("卸载 htop");
    expect(taskTitle("Docker image_pull nginx:1.27")).toBe("拉取镜像 nginx:1.27");
    expect(taskTitle("Docker create acc-web")).toBe("创建容器 acc-web");
  });
  it("translates the security center's names in English", () => {
    expect(englishServerMessage("安全中心 · 系统加固检查 · web03")).toBe("Security · Hardening check · web03");
    expect(englishServerMessage("安全中心 · 卸载 ClamAV（2 台主机）")).toBe("Security · Uninstall ClamAV (2 hosts)");
  });
  it("keeps human names", () => {
    expect(taskTitle("备份 网站 a.com")).toBe("备份 网站 a.com");
    expect(taskTitle("Docker something odd")).toBe("Docker something odd");
  });
  it("formats durations", () => {
    expect(taskDuration("2026-01-01T00:00:00Z", "2026-01-01T00:01:05Z")).toBe("1 分 5 秒");
    expect(taskDuration("", "x")).toBe("");
    expect(taskDuration("0001-01-01T00:00:00Z", "2026-10-19T00:00:00Z")).toBe("");
  });
});
