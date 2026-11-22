import { describe, expect, it } from "vitest";
import { composerCommand, initMatches, initPromptEntry } from "@/lib/ai-composer-commands";

describe("composer commands", () => {
  it("remembers a single line starting with #", () => {
    expect(composerCommand("# the API listens on 3000")).toEqual({ kind: "memory", content: "the API listens on 3000" });
    expect(composerCommand("#部署用 ws_deploy")).toEqual({ kind: "memory", content: "部署用 ws_deploy" });
    expect(composerCommand("## Heading")).toBeNull();
    expect(composerCommand("#!/bin/sh")).toBeNull();
    expect(composerCommand("# one\ntwo")).toBeNull();
    expect(composerCommand("#   ")).toBeNull();
    expect(composerCommand("what is # for?")).toBeNull();
    expect(composerCommand("# " + "x".repeat(2001))).toBeNull();
  });
  it("reads /init with an optional focus", () => {
    expect(composerCommand("/init")).toEqual({ kind: "init", focus: "" });
    expect(composerCommand("/init  focus on the API ")).toEqual({ kind: "init", focus: "focus on the API" });
    expect(composerCommand("/initial")).toBeNull();
  });
  it("offers /init in the / menu", () => {
    expect(initMatches("")).toBe(true);
    expect(initMatches("in")).toBe(true);
    expect(initMatches("deploy")).toBe(false);
    expect(initMatches(null)).toBe(false);
    // The space closes the menu, so Enter sends it.
    expect(initPromptEntry("x").body).toBe("/init ");
  });
});
