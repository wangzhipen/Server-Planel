import { describe, expect, it } from "vitest";
import { usefulMessage } from "@/pages/audit-describe";

const event = (message: string, outcome = "success") => ({ id: "1", userId: "u", username: "u", role: "admin", action: "x", outcome, message, createdAt: "" });

describe("usefulMessage", () => {
  it("drops a failure message that only repeats the title", () => {
    expect(usefulMessage(event("website create failed", "failed"))).toBe("");
  });
  it("reads a new-device sign-in in Chinese", () => {
    expect(usefulMessage(event("sign-in from a new device: Chrome/Windows, 203.0.113.0/24"))).toBe("新设备登录：Chrome/Windows，网段 203.0.113.0/24");
  });
  it("keeps a message that says something", () => {
    expect(usefulMessage(event("nginx: config test failed", "failed"))).toBe("nginx: config test failed");
  });
});
