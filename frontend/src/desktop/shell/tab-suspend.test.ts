import { describe, expect, it } from "vitest";
import { keepsRunning, suspendedPaths, SUSPEND_AFTER_MS } from "./tab-suspend";

describe("background tab suspension", () => {
  const now = 1_000_000_000;
  const old = now - SUSPEND_AFTER_MS - 1;

  it("suspends a page hidden for longer than the limit", () => {
    expect(suspendedPaths(["/monitoring", "/alerts"], ["/alerts"], { "/monitoring": old, "/alerts": now }, now)).toEqual(["/monitoring"]);
  });

  it("never suspends a visible page, however old its stamp", () => {
    expect(suspendedPaths(["/monitoring"], ["/monitoring"], { "/monitoring": old }, now)).toEqual([]);
  });

  it("keeps a page hidden for less than the limit", () => {
    expect(suspendedPaths(["/monitoring"], [], { "/monitoring": now - 1000 }, now)).toEqual([]);
  });

  it("keeps a page with no stamp yet", () => {
    expect(suspendedPaths(["/monitoring"], [], {}, now)).toEqual([]);
  });

  it("keeps terminals, files, transfers, remote desktops, the lab and the assistant running", () => {
    const paths = ["/app/hosts/h1/terminal", "/app/hosts/h1/files", "/transfers", "/app/hosts/h1/remote", "/vmlab", "/ai", "/terminal?host=h1"];
    for (const path of paths) expect(keepsRunning(path)).toBe(true);
    expect(suspendedPaths(paths, [], Object.fromEntries(paths.map((path) => [path, old])), now)).toEqual([]);
  });

  it("does not mistake a page whose name only contains those words", () => {
    expect(keepsRunning("/aiops-report")).toBe(false);
    expect(keepsRunning("/profiles")).toBe(false);
  });
});
