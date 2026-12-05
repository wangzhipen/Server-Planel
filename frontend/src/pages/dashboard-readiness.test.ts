import { describe, expect, it } from "vitest";
import { openReadiness, READINESS_PATHS } from "./dashboard-readiness";

describe("openReadiness", () => {
  it("lists only the checks read as not done, in a fixed order", () => {
    expect(openReadiness({ mfa: false, cert: false, offsite: true })).toEqual(["cert", "mfa"]);
  });
  it("treats checks that could not be read as done", () => {
    expect(openReadiness({})).toEqual([]);
  });
  it("links every check to a page", () => {
    expect(Object.keys(READINESS_PATHS).sort()).toEqual(["cert", "channel", "mfa", "offsite"]);
  });
});
