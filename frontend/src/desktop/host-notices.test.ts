import { describe, expect, it } from "vitest";
import { hostChanges } from "@/desktop/host-notices";
import type { HealthStreak } from "@/desktop/health-streak";

describe("hostChanges", () => {
  it("does not announce what was already so at the first reading", () => {
    expect(hostChanges(new Map(), { a: "offline", b: "online" })).toEqual([]);
  });
  it("announces a host going down after two readings, once", () => {
    const streaks = new Map<string, HealthStreak>();
    hostChanges(streaks, { a: "online" });
    expect(hostChanges(streaks, { a: "offline" })).toEqual([]);
    expect(hostChanges(streaks, { a: "offline" })).toEqual([{ id: "a", online: false }]);
    expect(hostChanges(streaks, { a: "offline" })).toEqual([]);
  });
  it("announces recovery", () => {
    const streaks = new Map<string, HealthStreak>();
    hostChanges(streaks, { a: "offline" });
    hostChanges(streaks, { a: "online" });
    expect(hostChanges(streaks, { a: "online" })).toEqual([{ id: "a", online: true }]);
  });
  it("ignores one odd reading and other states", () => {
    const streaks = new Map<string, HealthStreak>();
    hostChanges(streaks, { a: "online" });
    hostChanges(streaks, { a: "offline" });
    expect(hostChanges(streaks, { a: "online" })).toEqual([]);
    expect(hostChanges(streaks, { a: "checking" })).toEqual([]);
    expect(hostChanges(streaks, { a: "offline" })).toEqual([]);
  });
});
