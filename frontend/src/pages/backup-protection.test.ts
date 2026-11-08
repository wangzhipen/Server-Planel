import { describe, expect, it } from "vitest";
import { uncoveredHosts, type Protection } from "./backup-protection";
import { englishServerMessage } from "@/errors/server-messages";

const policy = (hostId: string, enabled = true): Protection => ({ policyId: hostId || "panel", name: "p", source: { hostId }, schedule: "daily", enabled, intervalSeconds: 86400, state: "ok", ageSeconds: 10, lastFailed: false });

describe("backup protection", () => {
  it("lists hosts that no enabled policy covers", () => {
    const hosts = [{ id: "a", name: "web01" }, { id: "b", name: "web03" }, { id: "c", name: "db" }];
    expect(uncoveredHosts(hosts, [policy("a"), policy("b", false), policy("")]).map((host) => host.id)).toEqual(["b", "c"]);
  });

  it("translates drill steps and details", () => {
    expect(englishServerMessage("恢复步骤 4 步，原位置已有数据")).toBe("4 restore steps; data already exists at the original location");
    expect(englishServerMessage("恢复步骤 3 步")).toBe("3 restore steps");
    expect(englishServerMessage("校验和与归档完整性")).toBe("Checksum and archive integrity");
  });
});
