import { describe, expect, it } from "vitest";
import {
  addWorkbenchPath,
  recentWorkbenchPaths,
  clampWorkbenchSplitRatio,
  closeWorkbenchPath,
  focusWorkbenchPath,
  reorderWorkbenchPaths,
} from "./workbench-state";

describe("workbench tab state", () => {
  it("adds each route once", () => {
    expect(addWorkbenchPath(["/hosts/a/terminal"], "/hosts/a/terminal")).toEqual([
      "/hosts/a/terminal",
    ]);
    expect(addWorkbenchPath(["/hosts/a/terminal"], "/hosts/b/files")).toEqual([
      "/hosts/a/terminal",
      "/hosts/b/files",
    ]);
  });

  it("reorders tabs without dropping their paths", () => {
    expect(
      reorderWorkbenchPaths(
        ["/hosts/a/terminal", "/hosts/a/files", "/hosts/b/monitoring"],
        "/hosts/a/terminal",
        "/hosts/b/monitoring",
      ),
    ).toEqual([
      "/hosts/a/files",
      "/hosts/b/monitoring",
      "/hosts/a/terminal",
    ]);
  });

  it("chooses a neighboring tab on close and keeps one usable tab", () => {
    expect(
      closeWorkbenchPath(
        ["/hosts/a/terminal", "/hosts/a/files", "/hosts/b/monitoring"],
        "/hosts/a/files",
        "/hosts/a/files",
      ),
    ).toEqual({
      paths: ["/hosts/a/terminal", "/hosts/b/monitoring"],
      nextActive: "/hosts/a/terminal",
    });
    expect(closeWorkbenchPath(["/hosts/a/terminal"], "/hosts/a/terminal", "/hosts/a/terminal")).toEqual({
      paths: ["/"],
      nextActive: "/",
    });
  });

  it("bounds user-resized split ratios", () => {
    expect(clampWorkbenchSplitRatio(0.1)).toBe(0.2);
    expect(clampWorkbenchSplitRatio(0.6)).toBe(0.6);
    expect(clampWorkbenchSplitRatio(0.9)).toBe(0.8);
    expect(clampWorkbenchSplitRatio(Number.NaN)).toBe(0.5);
  });

  it("swaps the other route into the secondary pane when split focus changes", () => {
    expect(focusWorkbenchPath("/hosts/a/terminal", "/hosts/b/files", "/hosts/b/files")).toEqual({
      activePath: "/hosts/b/files",
      splitPath: "/hosts/a/terminal",
    });
    expect(focusWorkbenchPath("/hosts/a/terminal", "/hosts/b/files", "/hosts/c/monitoring")).toEqual({
      activePath: "/hosts/c/monitoring",
      splitPath: "/hosts/b/files",
    });
  });
});

describe("recentWorkbenchPaths", () => {
  it("moves the current page last and keeps only the most recent pages", () => {
    expect(recentWorkbenchPaths(["/a", "/b"], "/a")).toEqual(["/b", "/a"]);
    expect(recentWorkbenchPaths(["/1", "/2", "/3", "/4", "/5"], "/6")).toEqual(["/2", "/3", "/4", "/5", "/6"]);
    expect(recentWorkbenchPaths(["/1", "/2", "/3", "/4", "/5"], "/3")).toEqual(["/1", "/2", "/4", "/5", "/3"]);
  });
});
