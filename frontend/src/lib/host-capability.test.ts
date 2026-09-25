import { describe, expect, it } from "vitest";
import { capabilityUnavailableMessage } from "./host-capability";

const t = (key: string) => key;

describe("host capability messaging", () => {
  it("explains Agent support boundaries for cron and websites", () => {
    expect(capabilityUnavailableMessage("cron", "agent", t)).toBe("core.agentCronUnavailable");
    expect(capabilityUnavailableMessage("website", "agent", t)).toBe("core.agentWebsiteUnavailable");
  });

  it("keeps generic messaging for other missing capabilities and direct hosts", () => {
    expect(capabilityUnavailableMessage("docker", "agent", t)).toBe("core.noCapability");
    expect(capabilityUnavailableMessage("cron", "direct", t)).toBe("core.noCapability");
  });

  it("explains when a Direct host has no server-owned SFTP roots", () => {
    expect(
      capabilityUnavailableMessage(
        "files",
        "direct",
        t,
        "server-owned Direct SFTP roots are not configured",
      ),
    ).toBe("core.directFileRootsUnavailable");
  });
});
