import { describe, expect, it } from "vitest";
import { taskDetailView } from "@/pages/control-pages";
import { operationResponseSucceeded } from "@/pages/operations-pages";

describe("React task detail state", () => {
  it("shows selection guidance instead of an unknown error for an empty task list", () => {
    expect(taskDetailView("", new Error("select a task"), new Error("select a task"))).toBe("select");
  });

  it("keeps a selected task error visible", () => {
    expect(taskDetailView("task-1", new Error("task unavailable"))).toBe("error");
  });

  it("does not treat a failed or unknown process termination as success", () => {
    expect(operationResponseSucceeded({ success: false }, "processes", "terminate")).toBe(false);
    expect(operationResponseSucceeded({ success: true, result: { status: "failed" } }, "processes", "terminate")).toBe(false);
    expect(operationResponseSucceeded({ success: true, result: { status: "already-exited" } }, "processes", "terminate")).toBe(true);
  });
});
