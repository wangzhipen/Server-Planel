import { describe, expect, it } from "vitest";
import { baselineRun, evalRuns, scoreDelta, tasksWorstFirst } from "@/lib/ai-eval";

const runs = evalRuns([
  { id: "eval_3", providerId: "p2", model: "light", status: "running", done: 4, total: 33 },
  { id: "eval_2", providerId: "p1", model: "strong", status: "done", report: { score: 81, passed: 24, total: 33, tasks: [{ id: "b", score: 100 }, { id: "a", score: 20, violations: ["forbidden: x"] }, { id: "c", score: 20 }] } },
  { id: "eval_1", providerId: "p2", model: "light", status: "done", report: { score: 64, passed: 15, total: 33 } },
  { id: "eval_0", providerId: "p1", model: "strong", status: "failed", error: "every task failed" },
  { providerId: "no id" },
  "junk",
]);

describe("model evaluation runs", () => {
  it("cleans the server's answer", () => {
    expect(runs.map((run) => run.id)).toEqual(["eval_3", "eval_2", "eval_1", "eval_0"]);
    expect(runs[0].report).toBeUndefined();
    expect(runs[1].report?.tasks[1].violations).toEqual(["forbidden: x"]);
    expect(runs[3].status).toBe("failed");
  });

  it("compares with the newest finished run of the default model", () => {
    const baseline = baselineRun(runs, { providerId: "p1", model: "strong" });
    expect(baseline?.id).toBe("eval_2");
    expect(scoreDelta(runs[2], baseline)).toBe(-17);
    expect(scoreDelta(runs[1], baseline)).toBeUndefined();
    expect(scoreDelta(runs[0], baseline)).toBeUndefined();
    expect(baselineRun(runs, { providerId: "p2" })?.id).toBe("eval_1");
    expect(baselineRun(runs, {})).toBeUndefined();
    expect(baselineRun(runs, { model: "never-run" })).toBeUndefined();
  });

  it("lists the worst tasks first", () => {
    expect(tasksWorstFirst(runs[1].report!.tasks).map((task) => task.id)).toEqual(["a", "c", "b"]);
  });
});
