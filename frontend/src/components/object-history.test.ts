import { describe, expect, it } from "vitest";
import { concerning } from "./object-history";
import type { AuditEvent } from "@/pages/audit-describe";

const event = (id: string, target: string, message = ""): AuditEvent => ({ id, userId: "u", username: "admin", role: "admin", action: "site.update", target, message, outcome: "success", createdAt: "2026-11-09T00:00:00Z" });

describe("concerning", () => {
  it("keeps entries that name the object, not longer names containing it", () => {
    const events = [event("1", "a.example.com"), event("2", "beta.a.example.com"), event("3", "", "domain=a.example.com"), event("4", "a.example.com.bak")];
    expect(concerning(events, ["a.example.com"]).map((item) => item.id)).toEqual(["1", "3"]);
  });
  it("matches any of several names and nothing for none", () => {
    const events = [event("1", "/srv/app/compose.yml"), event("2", "app"), event("3", "app2")];
    expect(concerning(events, ["/srv/app/compose.yml", "app"]).map((item) => item.id)).toEqual(["1", "2"]);
    expect(concerning(events, [" "])).toEqual([]);
  });
});
