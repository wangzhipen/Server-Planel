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
  it("leaves unknown messages alone", () => {
    expect(englishServerMessage("完全未知的提示")).toBe("");
  });
});
