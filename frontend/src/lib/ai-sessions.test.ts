import { describe, expect, it } from "vitest";
import { addTab, closeTab, MAX_TABS, sessionChanges, sessionStates, type SessionState } from "@/lib/ai-sessions";
import type { AIRun } from "@/lib/ai-runs";

const now = Date.parse("2026-11-22T12:00:00Z");
const run = (conversationId: string, status: string, finishedAt?: string): AIRun => ({ id: conversationId + status, conversationId, title: "", status, steps: 1, waiting: 0, tokens: 0, startedAt: "2026-11-22T11:00:00Z", updatedAt: finishedAt || "2026-11-22T11:59:00Z", finishedAt });

describe("sessions", () => {
  it("reads each conversation's newest run", () => {
    const runs = [run("a", "running"), run("b", "waiting"), run("c", "done", "2026-11-22T11:50:00Z"), run("d", "attention", "2026-11-22T11:40:00Z"), run("e", "cancelled", "2026-11-22T11:40:00Z"), run("a", "done", "2026-11-22T10:00:00Z"), run("f", "done", "2026-11-20T10:00:00Z")];
    const states = sessionStates(runs, {}, now);
    expect(Object.fromEntries(states)).toEqual({ a: "running", b: "waiting", c: "done", d: "failed" });
    // Opened after it finished: no longer marked, and an older run doesn't bring it back.
    const seen = sessionStates([run("c", "done", "2026-11-22T11:50:00Z"), run("c", "attention", "2026-11-22T09:00:00Z")], { c: "2026-11-22T11:55:00Z" }, now);
    expect(seen.has("c")).toBe(false);
  });
  it("finds what started waiting or finished", () => {
    const before = new Map<string, SessionState>([["a", "running"], ["b", "running"], ["c", "waiting"], ["d", "done"]]);
    const after = new Map<string, SessionState>([["a", "waiting"], ["b", "done"], ["c", "failed"], ["d", "done"]]);
    expect(sessionChanges(before, after)).toEqual({ waiting: ["a"], finished: ["b", "c"] });
  });
  it("keeps a bounded list of tabs", () => {
    let tabs: string[] = [];
    for (let i = 0; i < MAX_TABS; i++) tabs = addTab(tabs, "t" + i);
    expect(addTab(tabs, "t3")).toEqual(tabs);
    const busy = new Map<string, SessionState>([["t0", "running"]]);
    const more = addTab(tabs, "new", busy);
    expect(more.length).toBe(MAX_TABS);
    expect(more).toContain("t0");
    expect(more).not.toContain("t1");
    expect(more[more.length - 1]).toBe("new");
    expect(closeTab(["a", "b", "c"], "b", "b")).toEqual({ tabs: ["a", "c"], show: "c" });
    expect(closeTab(["a", "b", "c"], "c", "c")).toEqual({ tabs: ["a", "b"], show: "b" });
    expect(closeTab(["a"], "a", "a")).toEqual({ tabs: [], show: "" });
    expect(closeTab(["a", "b"], "a", "b")).toEqual({ tabs: ["b"] });
  });
});
