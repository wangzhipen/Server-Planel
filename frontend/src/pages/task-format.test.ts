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
    expect(englishServerMessage("审计：网站攻击 · 面板主机 (hcss-ecs-45fc)")).toBe("Audit: Website attack · 面板主机 (hcss-ecs-45fc)");
    expect(englishServerMessage("审计：SSH 暴力破解（web02）")).toBe("Audit: SSH brute force (web02)");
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

describe("bilingual names and English errors in data", () => {
  it("keeps one language of a 中文 / English name inside a sentence", async () => {
    const { embeddedBilingual } = await import("./task-format");
    expect(embeddedBilingual("自动处置「重启失败的服务 / Restart failed services」（面板主机）")).toBe("自动处置「重启失败的服务」（面板主机）");
    expect(embeddedBilingual("回滚：检查并重载 Nginx / Check and reload Nginx · web02")).toBe("回滚：检查并重载 Nginx · web02");
    expect(embeddedBilingual("web02：新版本启动后没有连上面板，已自动恢复旧版本 / The new version did not reach the panel after starting; the old version was restored · 12:00")).toBe("web02：新版本启动后没有连上面板，已自动恢复旧版本 · 12:00");
    // Paths and commands with a slash are left alone.
    expect(embeddedBilingual("删除 /tmp/a / 已完成")).toBe("删除 /tmp/a / 已完成");
  });
  it("keeps one language of a title whose English half follows a quoted name", async () => {
    const { bilingualText } = await import("./task-format");
    expect(bilingualText("处置失败：「校准系统时间 / Sync the clock」/ Fix failed")).toBe("处置失败：「校准系统时间」");
  });
  it("reads known English errors in Chinese and leaves unknown text as is", async () => {
    const { chineseErrorPhrases } = await import("@/errors/english-phrases");
    expect(chineseErrorPhrases("所有节点都无法执行检测：web03: 无法在该节点执行：agent is offline")).toBe("所有节点都无法执行检测：web03: 无法在该节点执行：Agent 离线");
    expect(chineseErrorPhrases("AI provider retry budget exhausted")).toBe("AI 服务多次出错，已停止重试");
    expect(chineseErrorPhrases("host agent is offline")).toBe("主机 Agent 离线");
    expect(chineseErrorPhrases("disk full")).toBe("disk full");
  });
  it("leaves braces in stored data alone (data is not copy with placeholders)", async () => {
    const { bilingualText } = await import("./task-format");
    expect(bilingualText("重载 {site} 配置 / Reload {site} config")).toBe("重载 {site} 配置");
  });
  it("keeps one language of a runbook step error that has both side by side", async () => {
    const { bilingualText } = await import("./task-format");
    expect(bilingualText("第 2 步「重启失败的服务」失败：检查未通过 check failed: 退出码 exit code 1")).toBe("第 2 步「重启失败的服务」失败：检查未通过: 退出码 1");
    expect(bilingualText("检查未通过 checked")).toBe("检查未通过 checked");
  });
  it("keeps one language of host insight alert titles", async () => {
    const { bilingualText } = await import("./task-format");
    expect(bilingualText("windows-10 CPU 明显高于平常 cpu far above normal")).toBe("windows-10 CPU 明显高于平常");
    expect(bilingualText("web02 磁盘预计 3.5 天后写满 Disk full in about 3.5 days")).toBe("web02 磁盘预计 3.5 天后写满");
    expect(bilingualText("已恢复正常 Back to normal")).toBe("已恢复正常");
  });
});
