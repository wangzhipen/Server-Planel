import { describe, expect, it } from "vitest";
import { groupTaskSteps } from "@/pages/software-market";

const log = (stream: string, message: string) => ({ stream, message });

describe("groupTaskSteps", () => {
  it("puts each output line under the step it ran in and marks unused steps skipped", () => {
    const { steps, intro } = groupTaskSteps(
      [
        log("system", "install htop repo → web01"),
        log("stage", "preflight"),
        log("stdout", "==> 预检 / preflight: htop"),
        log("stage", "installing"),
        log("stdout", "    installing packages: htop"),
        log("stdout", ""),
        log("stage", "configuring"),
        log("stage", "verifying_runtime"),
        log("stdout", "    version: htop 2.2.0"),
        log("result", "[]"),
      ],
      "install",
      "success",
      "completed",
    );
    expect(intro.map((entry) => entry.message)).toEqual(["install htop repo → web01"]);
    const byId = Object.fromEntries(steps.map((step) => [step.id, step]));
    expect(byId.preflight.state).toBe("done");
    expect(byId.downloading.state).toBe("skipped");
    expect(byId.installing.lines.map((entry) => entry.message)).toEqual(["    installing packages: htop"]);
    expect(byId.verifying_runtime.state).toBe("done");
    expect(byId.configuring.state).toBe("skipped");
  });

  it("shows the step a running task is in and the one a failed task stopped at", () => {
    const running = groupTaskSteps([log("stage", "preflight"), log("stage", "downloading")], "install", "running", "downloading").steps;
    expect(running.find((step) => step.id === "downloading")?.state).toBe("current");
    expect(running.find((step) => step.id === "installing")?.state).toBe("pending");
    const failed = groupTaskSteps([log("stage", "preflight"), log("stage", "downloading"), log("stderr", "download failed")], "install", "failed", "downloading").steps;
    expect(failed.find((step) => step.id === "downloading")?.state).toBe("failed");
  });

  it("uses the uninstall steps for an uninstall", () => {
    const { steps } = groupTaskSteps([log("stage", "preflight"), log("stage", "installing"), log("stage", "verifying_runtime")], "uninstall", "success", "completed");
    expect(steps.map((step) => step.id)).toEqual(["preflight", "installing", "verifying_runtime"]);
  });
});
