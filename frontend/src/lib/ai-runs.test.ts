import { describe, expect, it } from "vitest";
import { groupRuns, parseRuns, runActions, runChecklist, runState, runToTray, type AIRun } from "@/lib/ai-runs";
import { isActiveStatus, isFailedStatus, newlyFinished, trayView } from "@/lib/task-tray";

const now = Date.parse("2026-11-13T10:00:00Z");
const run = (patch: Partial<AIRun> = {}): AIRun => ({ id: "r1", conversationId: "c1", title: "deploy site", status: "running", steps: 3, waiting: 0, tokens: 1200, startedAt: "2026-11-13T09:50:00Z", updatedAt: "2026-11-13T09:59:00Z", live: true, ...patch });

describe("AI runs in the task tray", () => {
  it("reads checklist progress and the step it is on", () => {
    const list = runChecklist(run({ todo: { items: [{ title: "a", status: "done" }, { title: "b", status: "skipped" }, { title: "c", status: "in_progress" }, { title: "d", status: "pending" }] } }));
    expect(list).toMatchObject({ done: 2, total: 4, current: "c" });
    expect(runChecklist(run())).toBeUndefined();
    expect(runChecklist(run({ todo: { items: [{ title: "x", status: "pending" }] } }))?.current).toBe("x");
    const tray = runToTray(run({ todo: { items: [{ title: "a", status: "done" }, { title: "b", status: "in_progress" }] } }), now);
    expect(tray).toMatchObject({ id: "ai:r1", source: "ai", status: "running", progress: 50, message: "b" });
  });

  it("keeps a run running after a panel restart, and shows waiting and paused runs as open for a day", () => {
    expect(runState(run({ status: "interrupted" }), now)).toBe("running");
    expect(runState(run({ status: "waiting" }), now)).toBe("waiting");
    expect(isActiveStatus(runState(run({ status: "waiting" }), now))).toBe(true);
    expect(isActiveStatus(runState(run({ status: "paused" }), now))).toBe(true);
    const old = { updatedAt: "2026-11-11T09:00:00Z" };
    expect(isActiveStatus(runState(run({ status: "waiting", ...old }), now))).toBe(false);
    expect(isActiveStatus(runState(run({ status: "paused", ...old }), now))).toBe(false);
  });

  it("reports a run stopped in the middle of a change as failed, never as done", () => {
    expect(isFailedStatus(runState(run({ status: "attention" }), now))).toBe(true);
    expect(runState(run({ status: "done" }), now)).toBe("completed");
    expect(isFailedStatus(runState(run({ status: "failed" }), now))).toBe(true);
  });

  it("offers pause only to a live run, continue only to a paused or interrupted one", () => {
    expect(runActions(run())).toEqual({ pause: true, resume: false, cancel: true });
    expect(runActions(run({ live: false }))).toMatchObject({ pause: false, cancel: true });
    expect(runActions(run({ status: "paused", live: false }))).toEqual({ pause: false, resume: true, cancel: true });
    expect(runActions(run({ status: "done" }))).toEqual({ pause: false, resume: false, cancel: false });
    expect(runActions(run({ status: "attention", live: false }))).toEqual({ pause: false, resume: true, cancel: false });
    expect(runActions(run({ status: "interrupted", live: true }))).toMatchObject({ resume: false, cancel: true });
  });

  it("announces a run once when it finishes", () => {
    const before = [runToTray(run(), now)];
    const seen = new Set(before.filter((task) => isActiveStatus(task.status)).map((task) => task.id));
    const after = [runToTray(run({ status: "done", finishedAt: "2026-11-13T09:59:30Z" }), now)];
    expect(newlyFinished(seen, after).map((task) => task.id)).toEqual(["ai:r1"]);
    expect(trayView(after, new Set(), now).recent).toHaveLength(1);
  });

  it("parses the history, newest first, without diagnostics or broken rows", () => {
    const runs = parseRuns({ runs: [run({ id: "a", startedAt: "2026-11-13T08:00:00Z" }), run({ id: "b" }), run({ id: "d", conversationId: "diagnostic:x" }), null, { title: "no id" }] });
    expect(runs.map((item) => item.id)).toEqual(["b", "a"]);
    expect(parseRuns({})).toEqual([]);
    expect(parseRuns(null)).toEqual([]);
  });
});

describe("the Agent panel run list", () => {
  const at = (status: string, id: string, updatedAt = "2026-11-13T09:59:00Z"): AIRun => ({ id, title: id, status, steps: 0, waiting: 0, tokens: 0, startedAt: updatedAt, updatedAt });
  it("groups runs into running, waiting for confirmation and finished", () => {
    const groups = groupRuns([at("running", "r"), at("paused", "p"), at("interrupted", "i"), at("waiting", "w"), at("done", "d"), at("failed", "f"), at("attention", "a"), at("cancelled", "c")], now);
    expect(groups.active.map((run) => run.id)).toEqual(["r", "p", "i"]);
    expect(groups.waiting.map((run) => run.id)).toEqual(["w"]);
    expect(groups.done.map((run) => run.id)).toEqual(["d", "f", "a", "c"]);
  });
  it("a confirmation nobody answered for a day no longer counts as waiting", () => {
    const groups = groupRuns([at("waiting", "old", "2026-11-12T08:00:00Z"), at("paused", "stale", "2026-11-12T08:00:00Z")], now);
    expect(groups.waiting).toEqual([]);
    expect(groups.active).toEqual([]);
    expect(groups.done.map((run) => run.id)).toEqual(["old", "stale"]);
  });
});
