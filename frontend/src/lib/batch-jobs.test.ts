import { describe, expect, it } from "vitest";
import { groupResults, missingParams, normalizeOutput, placeholders, renderCommand, scriptsForHost, waveCount } from "./batch-jobs";

describe("placeholders", () => {
  it("finds distinct names in order", () => {
    expect(placeholders("{{b}} {{ a }} {{b}} {{1x}}")).toEqual(["b", "a"]);
  });
  it("reports missing and multi-line values", () => {
    expect(missingParams("echo {{a}} {{b}} {{c}}", { a: "x", b: " ", c: "1\n2" })).toEqual(["b", "c"]);
  });
  it("renders filled values and keeps the rest", () => {
    expect(renderCommand("restart {{unit}} on {{ host }}", { unit: "nginx" })).toBe("restart nginx on {{ host }}");
  });
});

describe("waveCount", () => {
  it("splits hosts into waves", () => {
    expect(waveCount(10, 0)).toBe(1);
    expect(waveCount(10, 3)).toBe(4);
    expect(waveCount(2, 5)).toBe(1);
    expect(waveCount(0, 2)).toBe(0);
  });
});

describe("groupResults", () => {
  it("groups identical outcomes, biggest first, skipping unfinished hosts", () => {
    const groups = groupResults([
      { hostId: "a", hostName: "a", state: "success", exitCode: 0, output: "v1.2 \n" },
      { hostId: "b", hostName: "b", state: "success", exitCode: 0, output: "v1.2" },
      { hostId: "c", hostName: "c", state: "failed", exitCode: 1, output: "v1.2" },
      { hostId: "d", hostName: "d", state: "success", exitCode: 0, output: "v1.3" },
      { hostId: "e", hostName: "e", state: "running", exitCode: -1 },
    ]);
    expect(groups.map((group) => group.hosts.map((host) => host.hostId))).toEqual([["a", "b"], ["d"], ["c"]]);
    expect(groups[0].output).toBe("v1.2");
  });
  it("normalizes line ends", () => {
    expect(normalizeOutput("\n a  \r\nb\t\n\n")).toBe("a\nb");
  });
});

describe("scriptsForHost", () => {
  it("offers untagged scripts everywhere and tagged ones on matching hosts", () => {
    const scripts = [{ id: "a" }, { id: "b", hostTags: ["web"] }, { id: "c", hostTags: ["db", "web"] }, { id: "d", hostTags: [] }];
    expect(scriptsForHost(scripts, ["db"]).map((item) => item.id)).toEqual(["a", "c", "d"]);
    expect(scriptsForHost(scripts, []).map((item) => item.id)).toEqual(["a", "d"]);
  });
});
