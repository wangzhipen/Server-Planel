import { describe, expect, it } from "vitest";
import { englishServerMessage } from "./server-messages";

describe("server messages in English", () => {
  it("translates fixed messages", () => {
    expect(englishServerMessage("告警中心暂时不可用")).toBe("The alert center is unavailable for now");
  });
  it("keeps values and translates known ones inside", () => {
    expect(englishServerMessage("升级节点 web03 失败：升级超时")).toBe("Upgrading node web03 failed: The upgrade timed out");
    expect(englishServerMessage("无法连接集群：dial tcp: timeout")).toBe("Cannot connect to the cluster: dial tcp: timeout");
  });
  it("translates what a panel restore drill found wrong with a bundle", () => {
    expect(englishServerMessage("面板备份包不完整: 缺少 database.dump")).toBe("The panel backup bundle is incomplete: database.dump is missing");
    expect(englishServerMessage("面板备份包不完整: SHA256SUMS 列出的 etc/server-panel.env 不在归档里")).toBe("The panel backup bundle is incomplete: etc/server-panel.env, listed in SHA256SUMS, is not in the archive");
  });
  it("translates the step, tool and reason for a stopped plan", () => {
    expect(englishServerMessage("第 2 步（host_job_start）任务仍在执行。后续步骤已停止，请先核对回执，勿重放已执行的操作")).toBe(
      "Step 2 (host_job_start) stopped because the task is still running. Later steps were skipped. Check the receipt before continuing. Do not repeat completed actions.",
    );
  });
  it("leaves unknown messages alone", () => {
    expect(englishServerMessage("完全未知的提示")).toBe("");
  });
});
