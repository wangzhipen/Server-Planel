import { describe, expect, it } from "vitest";
import { RECENT_MS, activeSplit, newlyFinished, toTrayTask, trayView, type TrayTask } from "./task-tray";

const now = Date.parse("2026-11-08T10:00:00Z");
const task = (id: string, status: string, extra: Partial<TrayTask> = {}): TrayTask => ({ id, name: id, source: "docker", status, ...extra });

describe("toTrayTask", () => {
  it("normalises status and clamps progress", () => {
    expect(toTrayTask({ id: "a", status: "RUNNING", progress: 140.4 })).toMatchObject({ id: "a", status: "running", progress: 100, name: "a" });
    expect(toTrayTask({ status: "running" })).toBeNull();
    expect(toTrayTask({ id: "b", progress: "x" })?.progress).toBeUndefined();
  });
});

describe("trayView", () => {
  it("lists running work newest first and recent finishes", () => {
    const tasks = [
      task("old-run", "running", { createdAt: "2026-11-08T09:00:00Z" }),
      task("new-run", "queued", { createdAt: "2026-11-08T09:59:00Z" }),
      task("done", "success", { finishedAt: new Date(now - 60_000).toISOString() }),
      task("stale", "failed", { finishedAt: new Date(now - RECENT_MS - 1).toISOString() }),
      task("hidden", "success", { finishedAt: new Date(now - 1000).toISOString() }),
      task("no-time", "success"),
    ];
    const view = trayView(tasks, new Set(["hidden"]), now);
    expect(view.active.map((item) => item.id)).toEqual(["new-run", "old-run"]);
    expect(view.recent.map((item) => item.id)).toEqual(["done"]);
  });
  it("keeps at most five recent", () => {
    const tasks = Array.from({ length: 8 }, (_, index) => task(`t${index}`, "success", { finishedAt: new Date(now - index * 1000).toISOString() }));
    expect(trayView(tasks, new Set(), now).recent).toHaveLength(5);
  });
});

describe("newlyFinished", () => {
  it("announces only work that was seen running", () => {
    const tasks = [task("a", "success"), task("b", "running"), task("c", "failed")];
    expect(newlyFinished(new Set(["a", "b"]), tasks).map((item) => item.id)).toEqual(["a"]);
  });
});

describe("activeSplit", () => {
  it("does not count runs waiting on a card as running", () => {
    expect(activeSplit([task("a", "waiting"), task("b", "waiting")])).toEqual({ running: 0, waiting: 2 });
    expect(activeSplit([task("a", "running"), task("b", "waiting"), task("c", "paused")])).toEqual({ running: 2, waiting: 1 });
    expect(activeSplit([])).toEqual({ running: 0, waiting: 0 });
  });
});
