import { describe, expect, it } from "vitest";
import { notifyProblems } from "./notify-health";
import type { Channel } from "./system-settings";

const tx = (_zh: string, en: string, values?: Record<string, string | number>) => en.replace(/\{(\w+)\}/g, (match, key: string) => String(values?.[key] ?? match));
const channel = (patch: Partial<Channel>): Channel => ({ id: "c", type: "dingtalk", name: "ops", enabled: true, events: [], ...patch });

describe("notification health", () => {
  it("is quiet when channels work, are untested or are all off", () => {
    expect(notifyProblems([], tx)).toEqual([]);
    expect(notifyProblems([channel({ lastStatus: "success" }), channel({ id: "d" })], tx)).toEqual([]);
    expect(notifyProblems([channel({ enabled: false, lastStatus: "failed" })], tx)).toEqual([]);
  });

  it("names a failing channel with its reason and streak", () => {
    const problems = notifyProblems([channel({ lastStatus: "failed", lastError: "HTTP 404", failStreak: 5 }), channel({ id: "m", type: "email", name: "mail", lastStatus: "success", fallback: true })], tx);
    expect(problems).toEqual(["ops failed 5 times in a row: HTTP 404"]);
  });

  it("warns loudest when nothing delivers, and when no backup channel works", () => {
    expect(notifyProblems([channel({ lastStatus: "failed", lastError: "timeout" })], tx)[0]).toContain("No channel delivered");
    const problems = notifyProblems([channel({ lastStatus: "failed", lastError: "timeout" }), channel({ id: "w", name: "wecom", lastStatus: "success" })], tx);
    expect(problems.at(-1)).toContain("no working backup channel");
  });
});
