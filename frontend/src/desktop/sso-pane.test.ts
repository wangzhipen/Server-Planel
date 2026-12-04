import { describe, expect, it } from "vitest";
import { ssoStep } from "./sso-pane";

describe("desktop single sign-on", () => {
  it("turns the panel's answers into what the client does next", () => {
    expect(ssoStep({ status: "pending" })).toBe("wait");
    expect(ssoStep({ status: "pending", identified: true })).toBe("identified");
    expect(ssoStep({ status: "approved" })).toEqual({ kind: "approved" });
    expect(ssoStep({ status: "mfa", token: "tok", username: "alice" })).toEqual({ kind: "mfa", token: "tok", username: "alice" });
    expect(ssoStep({ status: "mfa" })).toEqual({ kind: "stop", reason: "failed" });
    expect(ssoStep({ status: "used" })).toEqual({ kind: "stop", reason: "expired" });
    expect(ssoStep({ status: "denied" })).toEqual({ kind: "stop", reason: "denied" });
    expect(ssoStep({ status: "failed", message: "x" })).toEqual({ kind: "stop", reason: "failed", message: "x" });
  });
});
