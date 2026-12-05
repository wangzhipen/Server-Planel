import { describe, expect, it } from "vitest";
import { openReadiness, outdatedAgents, READINESS_PATHS } from "./dashboard-readiness";

describe("openReadiness", () => {
  it("lists only the checks read as not done, in a fixed order", () => {
    expect(openReadiness({ mfa: false, cert: false, offsite: true })).toEqual(["cert", "mfa"]);
  });
  it("treats checks that could not be read as done", () => {
    expect(openReadiness({})).toEqual([]);
  });
  it("links every check to a page", () => {
    expect(Object.keys(READINESS_PATHS).sort()).toEqual(["agents", "cert", "channel", "mfa", "offsite"]);
  });
});

describe("outdatedAgents", () => {
  it("counts upgradable Agents only", () => {
    expect(outdatedAgents({ hosts: [{ mode: "agent", upgradable: true }, { mode: "agent", upgradable: false }, { mode: "direct", upgradable: true }] })).toBe(1);
  });
  it("is unknown when the list is missing", () => {
    expect(outdatedAgents(undefined)).toBeUndefined();
  });
});
